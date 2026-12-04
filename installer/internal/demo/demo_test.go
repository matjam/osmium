package demo

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/secret"
)

// The demo must be unable to touch a disk. These tests check the runner
// executes nothing, and that the package's source has no way to: it
// imports nothing that runs programs or opens files, and uses the
// installer's packages only for their types.

func TestRunnerExecutesNothing(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(dir, "created")
	var log bytes.Buffer
	r := NewRunner(slog.New(slog.NewTextHandler(&log, nil)))
	ctx := context.Background()

	if err := r.Run(ctx, "rm", "-f", victim); err != nil {
		t.Fatal(err)
	}
	if err := r.RunInput(ctx, "x", "touch", created); err != nil {
		t.Fatal(err)
	}
	out, err := r.Output(ctx, "sh", "-c", "touch "+created+"; echo hi")
	if err != nil || len(out) != 0 {
		t.Fatalf("Output = %q, %v", out, err)
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "keep me" {
		t.Errorf("victim changed: %q, %v", b, err)
	}
	if _, err := os.Stat(created); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a command ran: %s exists (%v)", created, err)
	}
	want := []string{"rm -f " + victim, "touch " + created, "sh -c touch " + created + "; echo hi"}
	if got := r.Ran(); !slices.Equal(got, want) {
		t.Errorf("Ran = %q, want %q", got, want)
	}
	if !strings.Contains(log.String(), "msg=run") {
		t.Errorf("commands not logged: %s", log.String())
	}
}

// Imports a demo must never have: anything that runs programs, opens
// devices or files, or reaches the real installer's machinery.
var forbiddenImports = []string{
	"os", "os/exec", "syscall", "unsafe", "net", "plugin",
	"golang.org/x/sys/unix",
	"github.com/matjam/osmium/installer/internal/sysexec",
	"github.com/matjam/osmium/installer/internal/boot",
	"github.com/matjam/osmium/installer/internal/plan",
	"github.com/matjam/osmium/installer/internal/migrate",
}

// The installer packages the demo may name, and the only identifiers it
// may use from each (types and sentinel errors, no functions that act).
var allowedSelectors = map[string][]string{
	"install": {"Result", "SecureBootResult", "AccountResult"},
	"secret":  {"Secret"},
	"disk":    {"Disk", "Part", "Candidate", "ErrInUse"},
	"answers": {"Answers"},
}

func TestSourceCannotExecute(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if slices.Contains(forbiddenImports, path) {
				t.Errorf("%s imports %s", f, path)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if allowed, named := allowedSelectors[pkg.Name]; named && !slices.Contains(allowed, sel.Sel.Name) {
				t.Errorf("%s: uses %s.%s", fset.Position(sel.Pos()), pkg.Name, sel.Sel.Name)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no source files checked")
	}
}

func TestInstallSimulates(t *testing.T) {
	tests := []struct {
		name    string
		encrypt bool
		fail    bool
	}{
		{"encrypted", true, false},
		{"plain", false, false},
		{"failure", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var log bytes.Buffer
			in := &Installer{Log: &log, Encrypt: tt.encrypt, Speed: 1e6, Fail: tt.fail}
			var steps []string
			a := answers.Answers{Disk: "/dev/nvme0n1", Hostname: "box", Timezone: "UTC", Keymap: "us",
				UserName: "alice", RealName: "Alice", Password: secret.Secret("demo-Passw0rd")}
			res, err := in.Install(context.Background(), a, func(s string) { steps = append(steps, s) })
			if tt.fail {
				if !errors.Is(err, ErrDemoFailure) {
					t.Fatalf("err = %v, want the demo failure", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if steps[0] != "Erasing /dev/nvme0n1" || steps[len(steps)-1] != "Unmounting" {
				t.Errorf("steps = %q", steps)
			}
			if res.Encrypted != tt.encrypt {
				t.Errorf("Encrypted = %v", res.Encrypted)
			}
			key := regexp.MustCompile(`^([cbdefghijklnrtuv]{8}-){7}[cbdefghijklnrtuv]{8}$`)
			if tt.encrypt != key.MatchString(res.RecoveryKey) {
				t.Errorf("recovery key %q", res.RecoveryKey)
			}
			if !strings.Contains(log.String(), "installing linux...") {
				t.Error("no package output in the log")
			}
			if res.Account.UserName != "alice" || !slices.Contains(steps, "Creating the account alice") {
				t.Errorf("account not simulated: %+v, steps %q", res.Account, steps)
			}
			if strings.Contains(log.String(), "demo-Passw0rd") || strings.Contains(strings.Join(in.Runner.Ran(), "\n"), "demo-Passw0rd") {
				t.Error("the demo logged the password")
			}
			if !slices.Contains(in.Runner.Ran(), "wipefs --all --force /dev/nvme0n1") {
				t.Errorf("commands did not go through the runner: %q", in.Runner.Ran())
			}
		})
	}
}

func TestInstallCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in := &Installer{Log: io.Discard}
	_, err := in.Install(ctx, answers.Answers{Disk: "/dev/sda"}, func(string) {})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

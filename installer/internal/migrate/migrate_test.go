package migrate

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestParseName(t *testing.T) {
	tests := []struct {
		name string
		want int
		ok   bool
	}{
		{"0001-etc-osmium", 1, true},
		{"12-x.sh", 12, true},
		{"0001", 0, false},
		{"0001-", 0, false},
		{"-x", 0, false},
		{"a001-x", 0, false},
		{"+1-x", 0, false},
		{".0001-x", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, err := ParseName(tt.name)
			if (err == nil) != tt.ok || n != tt.want {
				t.Errorf("ParseName = %d, %v", n, err)
			}
			if err != nil && !errors.Is(err, ErrBadName) {
				t.Errorf("error %v is not ErrBadName", err)
			}
		})
	}
}

func TestUserState(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
		ok   bool
	}{
		{"xdg", map[string]string{"XDG_STATE_HOME": "/s", "HOME": "/h"}, "/s/osmium/migrations", true},
		{"home", map[string]string{"HOME": "/h"}, "/h/.local/state/osmium/migrations", true},
		{"relative xdg ignored", map[string]string{"XDG_STATE_HOME": "s", "HOME": "/h"}, "/h/.local/state/osmium/migrations", true},
		{"no home", map[string]string{}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UserState(func(k string) string { return tt.env[k] })
			if (err == nil) != tt.ok || got != tt.want {
				t.Errorf("UserState = %q, %v", got, err)
			}
		})
	}
}

func writeMigrations(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestListOrder(t *testing.T) {
	dir := writeMigrations(t, "10-ten", "0002-two", "README", "0001-one", "0002-a-two")
	ms, err := List(dir, quiet)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	want := []string{"0001-one", "0002-a-two", "0002-two", "10-ten"}
	if !slices.Equal(ids, want) {
		t.Errorf("order = %v, want %v", ids, want)
	}
	if ms, err := List(filepath.Join(dir, "missing"), quiet); err != nil || ms != nil {
		t.Errorf("missing dir = %v, %v", ms, err)
	}
}

// recorder is an Executor that records calls and fails for IDs in fail.
type recorder struct {
	calls []string
	fail  map[string]bool
}

func (r *recorder) exec(_ context.Context, m Migration, _ io.Writer) error {
	r.calls = append(r.calls, m.ID)
	if r.fail[m.ID] {
		return errors.New("boom")
	}
	return nil
}

func TestRunOnceInOrder(t *testing.T) {
	dir := writeMigrations(t, "0001-a", "0002-b", "0003-c")
	state := filepath.Join(t.TempDir(), "nested", "state")
	rec := &recorder{fail: map[string]bool{"0002-b": true}}
	r := Runner{Dir: dir, StateFile: state, Exec: rec.exec, Log: quiet, Out: io.Discard}

	// 0002 fails: 0001 is recorded, 0003 never runs.
	res, err := r.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "0002-b") {
		t.Fatalf("err = %v", err)
	}
	if !slices.Equal(res.Ran, []string{"0001-a"}) || !slices.Equal(rec.calls, []string{"0001-a", "0002-b"}) {
		t.Errorf("first run: ran %v, calls %v", res.Ran, rec.calls)
	}

	// Fixed: 0002 and 0003 run, 0001 does not run again.
	rec.fail, rec.calls = nil, nil
	res, err = r.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rec.calls, []string{"0002-b", "0003-c"}) || res.Skipped != 1 {
		t.Errorf("second run: calls %v, skipped %d", rec.calls, res.Skipped)
	}

	// Nothing left.
	rec.calls = nil
	res, err = r.Run(context.Background())
	if err != nil || len(rec.calls) != 0 || res.Skipped != 3 {
		t.Errorf("third run: calls %v, skipped %d, %v", rec.calls, res.Skipped, err)
	}
	b, _ := os.ReadFile(state)
	if string(b) != "0001-a\n0002-b\n0003-c\n" {
		t.Errorf("state = %q", b)
	}
}

func TestRunNoMigrationsWritesNoState(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	r := Runner{Dir: t.TempDir(), StateFile: state, Exec: (&recorder{}).exec, Log: quiet, Out: io.Discard}
	if _, err := r.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("state file created: %v", err)
	}
}

// TestExecRealScripts runs real shell scripts: the environment carries
// the migration ID, and a non-zero exit is a failure.
func TestExecRealScripts(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	os.WriteFile(filepath.Join(dir, "0001-ok"), []byte("#!/bin/sh\necho \"$OSMIUM_MIGRATION\" >> "+out+"\n"), 0o755)
	os.WriteFile(filepath.Join(dir, "0002-fail"), []byte("#!/bin/sh\nexit 3\n"), 0o755)
	r := Runner{Dir: dir, StateFile: filepath.Join(t.TempDir(), "state"), Exec: Exec, Log: quiet, Out: io.Discard}
	res, err := r.Run(context.Background())
	if err == nil || !slices.Equal(res.Ran, []string{"0001-ok"}) {
		t.Fatalf("ran %v, err %v", res.Ran, err)
	}
	if b, _ := os.ReadFile(out); string(b) != "0001-ok\n" {
		t.Errorf("script saw OSMIUM_MIGRATION=%q", b)
	}
}

// TestShippedMigrations runs the migrations Osmium ships against a
// scratch root and home: each must succeed, and running it a second
// time (after deleting the state) must leave the files as the first run
// did, and must not overwrite a file the user changed.
func TestShippedMigrations(t *testing.T) {
	pkgs := filepath.Join("..", "..", "..", "packages")
	repo := filepath.Join(pkgs, "osmium-base", "root", "usr", "share", "osmium", "migrations")
	for _, kind := range []string{"system", "user"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(repo, kind)
			ms, err := List(dir, quiet)
			if err != nil || len(ms) == 0 {
				t.Fatalf("no %s migrations in %s: %v", kind, dir, err)
			}
			root, home := t.TempDir(), t.TempDir()
			// Defaults the migrations copy from, as osmium-base installs them.
			share := filepath.Join(root, "usr/share/osmium")
			os.MkdirAll(share, 0o755)
			for f, src := range map[string]string{
				"boot.conf":   filepath.Join(pkgs, "osmium-boot", "root", "usr", "share", "osmium", "boot.conf"),
				"user-README": filepath.Join(pkgs, "osmium-base", "root", "usr", "share", "osmium", "user-README"),
			} {
				b, err := os.ReadFile(src)
				if err != nil {
					t.Fatal(err)
				}
				os.WriteFile(filepath.Join(share, f), b, 0o644)
			}
			t.Setenv("OSMIUM_ROOT", root)
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", "")
			run := func() {
				r := Runner{Dir: dir, StateFile: filepath.Join(t.TempDir(), "state"), Exec: Exec, Log: quiet, Out: io.Discard}
				if _, err := r.Run(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			run()
			var made string
			switch kind {
			case "system":
				made = filepath.Join(root, "etc/osmium/boot.conf")
			case "user":
				made = filepath.Join(home, ".config/osmium/README")
			}
			if _, err := os.Stat(made); err != nil {
				t.Fatalf("migration did not create %s: %v", made, err)
			}
			os.WriteFile(made, []byte("user's own\n"), 0o644)
			run()
			if b, _ := os.ReadFile(made); string(b) != "user's own\n" {
				t.Errorf("second run overwrote %s: %q", made, b)
			}
		})
	}
}

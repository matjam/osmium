// Package migrate runs Osmium's numbered migrations.
//
// Packages ship migrations as executables named NNNN-description in a
// migrations directory, one for the system (run as root from a pacman
// hook) and one for users (run by each user's systemd user manager at
// login, when a homed home is mounted). Each migration runs once: the IDs
// of those that succeeded are recorded in a state file, so later runs skip
// them. Migrations must be idempotent and must never overwrite a file the
// user may have changed; the runner cannot check that, it only guarantees
// order and once-only success.
//
// Migrations run in ascending number. The first failure stops the run and
// is not recorded, so it and everything after it are retried next time.
package migrate

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Directories migrations are shipped in.
const (
	SystemDir = "/usr/share/osmium/migrations/system"
	UserDir   = "/usr/share/osmium/migrations/user"
	// SystemState records the system migrations that have run.
	SystemState = "/var/lib/osmium/migrations/system"
)

// UserState returns the user's state file: $XDG_STATE_HOME/osmium/migrations,
// which lives in the user's home.
func UserState(env func(string) string) (string, error) {
	if d := env("XDG_STATE_HOME"); filepath.IsAbs(d) {
		return filepath.Join(d, "osmium", "migrations"), nil
	}
	home := env("HOME")
	if !filepath.IsAbs(home) {
		return "", errors.New("HOME is not set to an absolute path")
	}
	return filepath.Join(home, ".local", "state", "osmium", "migrations"), nil
}

// Migration is one migration file.
type Migration struct {
	// ID is the file name, e.g. "0001-etc-osmium". It is what the state
	// file records.
	ID     string
	Number int
	Path   string
}

// ErrBadName is returned by ParseName for a file that is not a migration.
var ErrBadName = errors.New("migration names must look like NNNN-description")

// ParseName returns the number of a migration file name: one or more
// digits, a dash, and a non-empty description.
func ParseName(name string) (int, error) {
	digits, rest, ok := strings.Cut(name, "-")
	if !ok || digits == "" || rest == "" || strings.HasPrefix(name, ".") {
		return 0, fmt.Errorf("%w: %q", ErrBadName, name)
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n < 0 || strings.TrimLeft(digits, "0123456789") != "" {
		return 0, fmt.Errorf("%w: %q", ErrBadName, name)
	}
	return n, nil
}

// List returns the migrations in dir in the order they run. Files whose
// names are not migration names are skipped and logged. A missing
// directory has no migrations.
func List(dir string, log *slog.Logger) ([]Migration, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	var ms []Migration
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n, err := ParseName(e.Name())
		if err != nil {
			log.Warn("ignoring file in migrations directory", "dir", dir, "err", err)
			continue
		}
		ms = append(ms, Migration{ID: e.Name(), Number: n, Path: filepath.Join(dir, e.Name())})
	}
	slices.SortFunc(ms, func(a, b Migration) int {
		return cmp.Or(cmp.Compare(a.Number, b.Number), strings.Compare(a.ID, b.ID))
	})
	return ms, nil
}

// Executor runs one migration. Output goes to out.
type Executor func(ctx context.Context, m Migration, out io.Writer) error

// Exec runs the migration file as a program with OSMIUM_MIGRATION set to
// its ID.
func Exec(ctx context.Context, m Migration, out io.Writer) error {
	cmd := exec.CommandContext(ctx, m.Path)
	cmd.Env = append(os.Environ(), "OSMIUM_MIGRATION="+m.ID)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run %s: %w", m.Path, err)
	}
	return nil
}

// Runner runs the migrations in Dir that StateFile does not list.
type Runner struct {
	Dir       string
	StateFile string
	Exec      Executor
	Log       *slog.Logger
	Out       io.Writer
}

// Result says what a run did.
type Result struct {
	Ran     []string // IDs run successfully in this run
	Skipped int      // already recorded
}

// Run runs every pending migration in order and records each success
// immediately, so a failure later never causes an earlier migration to run
// twice. It holds an exclusive lock on the state file for the whole run.
func (r Runner) Run(ctx context.Context) (Result, error) {
	var res Result
	ms, err := List(r.Dir, r.Log)
	if err != nil || len(ms) == 0 {
		return res, err
	}
	if err := os.MkdirAll(filepath.Dir(r.StateFile), 0o755); err != nil {
		return res, fmt.Errorf("create state directory: %w", err)
	}
	f, err := os.OpenFile(r.StateFile, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return res, fmt.Errorf("open state file: %w", err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return res, fmt.Errorf("lock %s: %w", r.StateFile, err)
	}
	done, err := readState(f)
	if err != nil {
		return res, err
	}
	for _, m := range ms {
		if done[m.ID] {
			res.Skipped++
			continue
		}
		r.Log.InfoContext(ctx, "running migration", "id", m.ID)
		if err := r.Exec(ctx, m, r.Out); err != nil {
			return res, fmt.Errorf("migration %s failed (it and later ones run again next time): %w", m.ID, err)
		}
		if _, err := fmt.Fprintln(f, m.ID); err != nil {
			return res, fmt.Errorf("record migration %s: %w", m.ID, err)
		}
		if err := f.Sync(); err != nil {
			return res, fmt.Errorf("record migration %s: %w", m.ID, err)
		}
		res.Ran = append(res.Ran, m.ID)
	}
	return res, nil
}

func readState(r io.Reader) (map[string]bool, error) {
	done := map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if id := strings.TrimSpace(sc.Text()); id != "" && !strings.HasPrefix(id, "#") {
			done[id] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read state file: %w", err)
	}
	return done, nil
}

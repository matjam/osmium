// Package demo runs the installer's interface against a pretend machine:
// made-up disks and an install that only prints what it would do. It
// cannot touch a disk: nothing in this package executes a program, opens a
// device or writes a file (demo_test.go checks the source for that), and
// its Runner, the only thing that is handed "commands", just logs them.
package demo

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"

	"github.com/matjam/osmium/installer/internal/secret"
)

// Runner has the shape of the installer's command runner but executes
// nothing: each command is logged the way the real runner logs it and
// recorded, and reports success.
type Runner struct {
	log *slog.Logger
	mu  sync.Mutex
	// ran lists every command line "run", in order.
	ran []string
}

// NewRunner returns a runner that logs to log.
func NewRunner(log *slog.Logger) *Runner {
	return &Runner{log: log}
}

// Run pretends to run name with args.
func (r *Runner) Run(ctx context.Context, name string, args ...string) error {
	r.record(ctx, name, args)
	return ctx.Err()
}

// RunInput pretends to run name with args and stdin; stdin is discarded.
func (r *Runner) RunInput(ctx context.Context, _ string, name string, args ...string) error {
	r.record(ctx, name, args)
	return ctx.Err()
}

// RunSecretEnv pretends to run name with args and a secret in its
// environment; the secret is not looked at.
func (r *Runner) RunSecretEnv(ctx context.Context, _ string, _ secret.Secret, name string, args ...string) error {
	r.record(ctx, name, args)
	return ctx.Err()
}

// Output pretends to run name with args. It has no output.
func (r *Runner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	r.record(ctx, name, args)
	return nil, ctx.Err()
}

// Ran returns the command lines recorded so far.
func (r *Runner) Ran() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ran...)
}

func (r *Runner) record(ctx context.Context, name string, args []string) {
	cmdline := name + " " + strings.Join(args, " ")
	r.mu.Lock()
	r.ran = append(r.ran, cmdline)
	r.mu.Unlock()
	r.log.InfoContext(ctx, "run", "cmd", cmdline)
}

// lineWriter writes command "output" lines to the log stream.
type lineWriter struct {
	w  io.Writer
	mu sync.Mutex
}

func (l *lineWriter) printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.w, format+"\n", args...)
}

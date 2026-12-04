// Package sysexec runs external commands, logging each one and its output.
package sysexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unsafe"

	"github.com/matjam/osmium/installer/internal/secret"
)

// Runner executes commands. Command output goes to the log writer so the
// install log has everything; Output additionally returns stdout.
type Runner struct {
	log    *slog.Logger
	output io.Writer
	mu     sync.Mutex
}

// New returns a runner that logs through log and copies command output
// (stdout and stderr) to output.
func New(log *slog.Logger, output io.Writer) *Runner {
	return &Runner{log: log, output: output}
}

// ExitError reports a command that ran and failed.
type ExitError struct {
	Cmd    string
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	msg := fmt.Sprintf("%s: exit status %d", e.Cmd, e.Code)
	if s := strings.TrimSpace(e.Stderr); s != "" {
		msg += ": " + lastLines(s, 5)
	}
	return msg
}

// Run runs name with args.
func (r *Runner) Run(ctx context.Context, name string, args ...string) error {
	_, err := r.run(ctx, nil, false, nil, name, args...)
	return err
}

// RunInput runs name with args, feeding stdin to it.
func (r *Runner) RunInput(ctx context.Context, stdin string, name string, args ...string) error {
	_, err := r.run(ctx, strings.NewReader(stdin), false, nil, name, args...)
	return err
}

// RunSecretEnv runs name with args and one extra environment variable,
// key=value, that holds a secret. Neither the value nor the variable is
// logged (only the command line is, as always). The variable is built in
// a buffer that is wiped when the command ends; the runtime's own copy
// for the child cannot be reached.
func (r *Runner) RunSecretEnv(ctx context.Context, key string, value secret.Secret, name string, args ...string) error {
	buf := make([]byte, 0, len(key)+1+len(value))
	buf = append(append(append(buf, key...), '='), value...)
	defer clear(buf)
	// A string over buf rather than a copy of it, so wiping buf wipes
	// it too. Nothing keeps the string once the command has run.
	kv := unsafe.String(unsafe.SliceData(buf), len(buf))
	_, err := r.run(ctx, nil, false, []string{kv}, name, args...)
	return err
}

// Output runs name with args and returns its stdout, which is not
// copied to the log (callers may be reading secrets).
func (r *Runner) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.run(ctx, nil, true, nil, name, args...)
}

// run runs name with args. env, if set, is added to the installer's own
// environment and is never logged.
func (r *Runner) run(ctx context.Context, stdin io.Reader, capture bool, env []string, name string, args ...string) ([]byte, error) {
	cmdline := name + " " + strings.Join(args, " ")
	r.log.InfoContext(ctx, "run", "cmd", cmdline)

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	logw := &lockedWriter{w: r.output, mu: &r.mu}
	if capture {
		cmd.Stdout = &stdout
	} else {
		cmd.Stdout = logw
	}
	cmd.Stderr = io.MultiWriter(&stderr, logw)

	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		e := &ExitError{Cmd: cmdline, Code: exitErr.ExitCode(), Stderr: stderr.String()}
		r.log.ErrorContext(ctx, "command failed", "cmd", cmdline, "code", e.Code)
		return stdout.Bytes(), e
	}
	r.log.ErrorContext(ctx, "command did not run", "cmd", cmdline, "err", err)
	return nil, fmt.Errorf("run %s: %w", name, err)
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

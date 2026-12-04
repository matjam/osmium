// Command osmium is Osmium's system tool:
//
//	osmium migrate system   run pending system migrations (as root; from a pacman hook)
//	osmium migrate user     run the calling user's pending migrations (from a systemd user unit)
//	osmium presets apply    apply Osmium's systemd preset rules that are due (as root; from a
//	                        pacman hook, which passes the unit files it installed on stdin)
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/matjam/osmium/installer/internal/migrate"
	"github.com/matjam/osmium/installer/internal/presets"
)

const usage = `usage: osmium migrate system|user
       osmium presets apply [--root DIR] < targets
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "osmium: %v\n", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("bad arguments")

func run(ctx context.Context, args []string) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	switch {
	case len(args) == 2 && args[0] == "migrate":
		return runMigrate(ctx, log, args[1])
	case len(args) >= 2 && args[0] == "presets" && args[1] == "apply":
		root := "/"
		switch rest := args[2:]; {
		case len(rest) == 2 && rest[0] == "--root":
			root = rest[1]
		case len(rest) != 0:
			fmt.Fprint(os.Stderr, usage)
			return errUsage
		}
		return runPresets(ctx, log, root)
	}
	fmt.Fprint(os.Stderr, usage)
	return errUsage
}

func runMigrate(ctx context.Context, log *slog.Logger, kind string) error {
	r := migrate.Runner{Exec: migrate.Exec, Log: log, Out: os.Stdout}
	switch kind {
	case "system":
		if os.Geteuid() != 0 {
			return errors.New("system migrations must run as root")
		}
		r.Dir, r.StateFile = migrate.SystemDir, migrate.SystemState
	case "user":
		if os.Geteuid() == 0 {
			return errors.New("user migrations run as the user, not root")
		}
		state, err := migrate.UserState(os.Getenv)
		if err != nil {
			return err
		}
		r.Dir, r.StateFile = migrate.UserDir, state
	default:
		fmt.Fprint(os.Stderr, usage)
		return errUsage
	}
	res, err := r.Run(ctx)
	if len(res.Ran) > 0 {
		log.InfoContext(ctx, "migrations done", "kind", kind, "ran", res.Ran, "already_done", res.Skipped)
	}
	return err
}

func runPresets(ctx context.Context, log *slog.Logger, root string) error {
	if os.Geteuid() != 0 {
		return errors.New("presets must be applied as root")
	}
	var targets []string
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice == 0 {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			targets = append(targets, sc.Text())
		}
		if err := sc.Err(); err != nil {
			return fmt.Errorf("read hook targets: %w", err)
		}
	}
	applied, err := presets.Run(ctx, root, targets, presets.ExecSystemctl(os.Stdout))
	for _, r := range applied {
		log.InfoContext(ctx, "applied preset", "scope", r.Scope, "action", r.Action, "unit", r.Unit)
	}
	return err
}

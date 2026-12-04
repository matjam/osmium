// Command osmium is Osmium's system tool. For now it runs migrations:
//
//	osmium migrate system   run pending system migrations (as root; from a pacman hook)
//	osmium migrate user     run the calling user's pending migrations (from a systemd user unit)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/matjam/osmium/installer/internal/migrate"
)

const usage = `usage: osmium migrate system|user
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
	if len(args) != 2 || args[0] != "migrate" {
		fmt.Fprint(os.Stderr, usage)
		return errUsage
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	r := migrate.Runner{Exec: migrate.Exec, Log: log, Out: os.Stdout}
	switch args[1] {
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
		log.InfoContext(ctx, "migrations done", "kind", args[1], "ran", res.Ran, "already_done", res.Skipped)
	}
	return err
}

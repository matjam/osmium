// Command osmium-boot keeps an installed Osmium system's Secure Boot chain
// consistent. It runs from pacman and mkinitcpio hooks and at boot; the
// user runs it (as osmium-secureboot-enroll) to enrol keys into firmware.
//
//	osmium-boot update        regenerate snapshot entries, rehash limine.conf,
//	                          re-enrol and re-sign Limine
//	osmium-boot setup         create sbctl keys if missing, then update
//	osmium-boot enroll-keys   enrol keys into firmware in Setup Mode
//	osmium-boot reseal-tpm    seal the disk key to PCR 7 once Secure Boot is on
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/matjam/osmium/installer/internal/boot"
	"github.com/matjam/osmium/installer/internal/sysexec"
)

const usage = `usage: osmium-boot <command>

  update        regenerate snapshot entries, rehash limine.conf, re-enrol its
                hash into Limine, re-sign Limine
  setup         create Secure Boot keys if missing, then update
  enroll-keys   enrol this machine's Secure Boot keys (and Microsoft's) into
                firmware that is in Setup Mode [--no-reseal]
  reseal-tpm    seal the disk key to PCR 7 once Secure Boot is on (run at boot)
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1], os.Args[2:])
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "osmium-boot: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cmd string, args []string) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	t := boot.New(sysexec.New(log, os.Stderr), log, os.Stdout)
	if os.Geteuid() != 0 {
		return errors.New("must be run as root")
	}
	switch cmd {
	case "update":
		err := t.Update(ctx)
		if errors.Is(err, boot.ErrNoBootConfig) {
			// Installed by pacstrap before the installer wrote
			// limine.conf: the installer runs setup itself.
			fmt.Println("osmium-boot: no limine.conf yet, nothing to update")
			return nil
		}
		return err
	case "setup":
		return t.Setup(ctx)
	case "enroll-keys":
		fs := flag.NewFlagSet("enroll-keys", flag.ContinueOnError)
		noReseal := fs.Bool("no-reseal", false, "leave the TPM2 key slot alone (the installer seals it itself)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		return enrollKeys(ctx, t, !*noReseal)
	case "reseal-tpm":
		return t.ResealTPM(ctx)
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func enrollKeys(ctx context.Context, t *boot.Tool, reseal bool) error {
	fw, err := boot.ReadFirmware(t.EFIVars)
	if err != nil {
		return err
	}
	if fw.SecureBoot && !fw.SetupMode {
		fmt.Println("Secure Boot is already on.")
		return nil
	}
	pending, err := t.EnrollKeys(ctx, reseal)
	if errors.Is(err, boot.ErrNotSetupMode) {
		fmt.Print(`The firmware is not in Setup Mode, so keys cannot be enrolled yet.

  1. Reboot into the firmware settings (systemctl reboot --firmware-setup).
  2. In the Secure Boot section, choose "Reset to Setup Mode" or "Clear
     Secure Boot keys" (the wording varies). Leave Secure Boot enabled.
  3. Boot Osmium again and rerun: sudo osmium-secureboot-enroll

`)
		return err
	}
	if err != nil {
		return err
	}
	fmt.Println("Done. Reboot to start using Secure Boot.")
	if pending {
		fmt.Println("On that boot the disk key is resealed to the TPM with Secure Boot on.")
		fmt.Println("If the firmware does not turn Secure Boot on by itself, turn it on in its settings.")
	}
	return nil
}

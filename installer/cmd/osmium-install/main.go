// Command osmium-install installs Osmium. Run without flags on the live ISO
// it is an interactive TUI; with --answers it installs unattended. With
// --demo it shows the TUI on any machine against pretend disks and changes
// nothing.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/disk"
	"github.com/matjam/osmium/installer/internal/install"
	"github.com/matjam/osmium/installer/internal/plan"
	"github.com/matjam/osmium/installer/internal/sysexec"
	"github.com/matjam/osmium/installer/internal/tui"
)

const (
	defaultLog    = "/var/log/osmium-install.log"
	defaultTarget = "/mnt"
	sysClassTPM   = "/sys/class/tpm"
	// paletteFile remembers the TUI palette for this boot.
	paletteFile = "/run/osmium-install.palette"
)

type options struct {
	answersFile string
	logFile     string
	target      string
	iKnow       bool
	dryRun      bool
	demo        bool
	demoFail    bool
	noAnim      bool
	palette     string
}

func main() {
	var o options
	flag.StringVar(&o.answersFile, "answers", "", "install unattended using this answers file (JSON)")
	flag.StringVar(&o.logFile, "log", defaultLog, "write the install log here")
	flag.StringVar(&o.target, "target", defaultTarget, "mount point for the new system")
	flag.BoolVar(&o.iKnow, "i-know-what-im-doing", false, "allow running outside the Osmium live ISO (loop devices only)")
	flag.BoolVar(&o.dryRun, "dry-run", false, "validate the answers file and print the plan; change nothing")
	flag.BoolVar(&o.demo, "demo", false, "show the installer on this machine with pretend disks; nothing is executed or written")
	flag.BoolVar(&o.demoFail, "demo-fail", false, "with --demo, make the pretend install fail")
	flag.BoolVar(&o.noAnim, "no-anim", false, "turn off animations")
	flag.StringVar(&o.palette, "palette", "", "colour palette: grid or phosphor (F2 switches)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, o)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "osmium-install: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, o options) error {
	// The demo goes its own way before anything that could reach a disk
	// is set up: it never builds a command runner.
	if o.demo {
		return runDemo(ctx, o)
	}
	env := disk.Environment{Live: disk.IsLive(), IKnowWhatImDoing: o.iKnow}
	if !env.Live && !env.IKnowWhatImDoing && !o.dryRun {
		return fmt.Errorf("%w: refusing to run (pass --i-know-what-im-doing with a loop device to test outside the ISO)", disk.ErrNotLive)
	}
	if !o.dryRun && os.Geteuid() != 0 {
		return errors.New("must be run as root")
	}

	logw := io.Discard
	var feed *tui.LogFeed
	if !o.dryRun {
		if err := os.MkdirAll(filepath.Dir(o.logFile), 0o755); err != nil {
			return fmt.Errorf("create log directory: %w", err)
		}
		f, err := os.OpenFile(o.logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return fmt.Errorf("open log: %w", err)
		}
		defer f.Close()
		logw = f
		if o.answersFile == "" {
			// The TUI shows the log's tail as it is written.
			feed = tui.NewLogFeed()
			logw = io.MultiWriter(f, feed)
		}
	}
	log := slog.New(slog.NewTextHandler(logw, nil))
	runner := sysexec.New(log, logw)
	catalog := answers.SystemCatalog()
	encrypt := install.HasTPM2(sysClassTPM)
	log.InfoContext(ctx, "starting", "live", env.Live, "tpm2", encrypt)

	inst := func(ctx context.Context, a answers.Answers, progress func(string)) (install.Result, error) {
		candidates, err := disk.Candidates(ctx, runner, env)
		if err != nil {
			return install.Result{}, err
		}
		if err := checkDisk(candidates, a.Disk); err != nil {
			return install.Result{}, err
		}
		in := install.New(runner, log, o.target, "/run")
		in.Progress = progress
		p := planFor(a, encrypt)
		log.InfoContext(ctx, "plan", "disk", p.Disk, "hostname", p.Hostname, "timezone", p.Timezone, "keymap", p.Keymap,
			"encrypt", p.Encrypt, "user", accountName(p))
		return in.Install(ctx, p)
	}

	if o.answersFile != "" {
		return runUnattended(ctx, o, catalog, encrypt, runner, env, inst)
	}
	if o.dryRun {
		return errors.New("--dry-run needs --answers")
	}

	candidates, err := disk.Candidates(ctx, runner, env)
	if err != nil {
		return err
	}
	out, err := tui.Run(ctx, tui.Config{
		Candidates:  candidates,
		Timezones:   catalog.Timezones(),
		Keymaps:     catalog.Keymaps(),
		Encrypt:     encrypt,
		Install:     inst,
		Version:     version(),
		Log:         feed,
		NoAnim:      o.noAnim,
		Palette:     o.palette,
		PaletteFile: paletteFile,
	})
	if err != nil {
		return err
	}
	if out.Err != nil {
		return out.Err
	}
	if out.Reboot {
		return runner.Run(context.WithoutCancel(ctx), "systemctl", "reboot")
	}
	return nil
}

// planFor turns answers into a plan. The plan's account shares the
// answers' password bytes, so wiping either wipes both.
func planFor(a answers.Answers, encrypt bool) plan.Plan {
	p := plan.Plan{
		Disk:                 a.Disk,
		Hostname:             a.Hostname,
		Timezone:             a.Timezone,
		Keymap:               a.Keymap,
		Encrypt:              encrypt,
		KernelCmdlineExtra:   a.KernelCmdlineExtra,
		SkipSecureBootEnroll: a.SkipSecureBootEnroll,
	}
	if a.HasAccount() {
		p.Account = &plan.Account{UserName: a.UserName, RealName: a.RealName, Password: a.Password}
	}
	return p
}

// accountName is the account the plan creates, for the log.
func accountName(p plan.Plan) string {
	if p.Account == nil {
		return "(at first boot)"
	}
	return p.Account.UserName
}

// checkDisk re-checks the chosen disk immediately before erasing it.
func checkDisk(candidates []disk.Candidate, path string) error {
	for _, c := range candidates {
		if c.Disk.Path == path {
			if c.Problem != nil {
				return fmt.Errorf("cannot install to %s: %w", path, c.Problem)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: %s", disk.ErrNoSuchDisk, path)
}

func runUnattended(ctx context.Context, o options, catalog *answers.FSCatalog, encrypt bool,
	runner *sysexec.Runner, env disk.Environment, inst tui.InstallFunc) error {
	f, err := os.Open(o.answersFile)
	if err != nil {
		return fmt.Errorf("open answers: %w", err)
	}
	a, err := answers.Parse(f)
	f.Close()
	defer a.Password.Wipe()
	if err != nil {
		return err
	}
	if err := a.Validate(catalog); err != nil {
		return fmt.Errorf("invalid answers in %s:\n%w", o.answersFile, err)
	}

	if o.dryRun {
		p := planFor(a, encrypt)
		fmt.Printf("disk %s: ESP %s (%d MiB), root %s, encrypted=%v\n", p.Disk, p.ESP(), plan.ESPSizeMiB, p.RootPartition(), p.Encrypt)
		fmt.Printf("kernel cmdline: %s\n", p.KernelCmdline("<btrfs-uuid>"))
		fmt.Print(p.MkinitcpioConf())
		fmt.Printf("account: %s\n", accountName(p))
		candidates, err := disk.Candidates(ctx, runner, env)
		if err == nil {
			err = checkDisk(candidates, a.Disk)
		}
		if err != nil {
			fmt.Printf("disk check: %v\n", err)
		} else {
			fmt.Println("disk check: ok")
		}
		return nil
	}

	res, err := inst(ctx, a, func(s string) { fmt.Println("==> " + s) })
	if err != nil {
		return err
	}
	fmt.Println("==> Osmium is installed.")
	if res.Encrypted {
		fmt.Printf("Recovery key (shown once): %s\n", res.RecoveryKey)
		if a.RecoveryKeyFile != "" {
			if err := os.WriteFile(a.RecoveryKeyFile, []byte(res.RecoveryKey+"\n"), 0o600); err != nil {
				return fmt.Errorf("write recovery key file: %w", err)
			}
		}
	} else {
		fmt.Println("No TPM2: the system disk is not encrypted.")
	}
	fmt.Println(install.SecureBootSummary(res.SecureBoot))
	fmt.Println(install.AccountSummary(res.Account))
	return nil
}

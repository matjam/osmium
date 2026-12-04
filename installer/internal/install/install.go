// Package install performs an Osmium installation from a validated plan.
package install

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/matjam/osmium/installer/internal/plan"
)

// Runner executes external commands.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) error
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
	RunInput(ctx context.Context, stdin string, name string, args ...string) error
}

// Result is what the user needs to know after a successful install.
type Result struct {
	Encrypted bool
	// RecoveryKey unlocks root if the TPM refuses. Empty when unencrypted.
	RecoveryKey string
}

// Installer carries out a plan against the disk named in it. Callers
// must have run the safety checks in package disk first; Install
// re-checks nothing about the disk itself.
type Installer struct {
	run    Runner
	log    *slog.Logger
	target string // mount point of the new system, normally /mnt
	keyDir string // tmpfs directory for the temporary LUKS key file
	// Progress, if set, is called with a short description as each step
	// starts.
	Progress func(step string)
}

// New returns an installer that mounts the new system at target.
func New(run Runner, log *slog.Logger, target, keyDir string) *Installer {
	return &Installer{run: run, log: log, target: target, keyDir: keyDir}
}

func (in *Installer) step(ctx context.Context, s string) {
	in.log.InfoContext(ctx, "step", "step", s)
	if in.Progress != nil {
		in.Progress(s)
	}
}

// Install erases p.Disk and installs Osmium on it.
func (in *Installer) Install(ctx context.Context, p plan.Plan) (res Result, err error) {
	res.Encrypted = p.Encrypt
	defer func() {
		if err != nil {
			in.cleanup(context.WithoutCancel(ctx), p)
		}
	}()

	if err := in.partition(ctx, p); err != nil {
		return res, err
	}
	if p.Encrypt {
		key, err := in.setupLUKS(ctx, p)
		if err != nil {
			return res, err
		}
		res.RecoveryKey = key
	}
	if err := in.makeFilesystems(ctx, p); err != nil {
		return res, err
	}
	uuids, err := in.readUUIDs(ctx, p)
	if err != nil {
		return res, err
	}
	if err := in.preConfigure(ctx, p, uuids); err != nil {
		return res, err
	}
	in.step(ctx, "Installing packages (this takes a while)")
	args := append([]string{"-K", in.target}, plan.Packages...)
	if err := in.run.Run(ctx, "pacstrap", args...); err != nil {
		return res, fmt.Errorf("pacstrap: %w", err)
	}
	if err := in.configure(ctx, p, uuids); err != nil {
		return res, err
	}
	if err := in.installBootloader(ctx, p, uuids); err != nil {
		return res, err
	}
	in.step(ctx, "Unmounting")
	if err := in.unmount(ctx, p); err != nil {
		return res, err
	}
	return res, nil
}

func (in *Installer) partition(ctx context.Context, p plan.Plan) error {
	in.step(ctx, "Erasing "+p.Disk)
	// Signatures on old partitions first, so nothing stale is detected
	// at the new partitions' offsets, then the disk itself.
	out, err := in.run.Output(ctx, "lsblk", "--noheadings", "--list", "--paths", "--output", "NAME,TYPE", p.Disk)
	if err != nil {
		return fmt.Errorf("list partitions of %s: %w", p.Disk, err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == "part" {
			if err := in.run.Run(ctx, "wipefs", "--all", "--force", f[0]); err != nil {
				return fmt.Errorf("wipe %s: %w", f[0], err)
			}
		}
	}
	if err := in.run.Run(ctx, "wipefs", "--all", "--force", p.Disk); err != nil {
		return fmt.Errorf("wipe %s: %w", p.Disk, err)
	}

	in.step(ctx, "Partitioning "+p.Disk)
	if err := in.run.RunInput(ctx, plan.SfdiskScript(), "sfdisk", "--wipe", "always", "--wipe-partitions", "always", p.Disk); err != nil {
		return fmt.Errorf("partition %s: %w", p.Disk, err)
	}
	if err := in.run.Run(ctx, "udevadm", "settle"); err != nil {
		return fmt.Errorf("wait for udev: %w", err)
	}
	return nil
}

func (in *Installer) makeFilesystems(ctx context.Context, p plan.Plan) error {
	in.step(ctx, "Creating file systems")
	if err := in.run.Run(ctx, "mkfs.fat", "-F", "32", "-n", "ESP", p.ESP()); err != nil {
		return fmt.Errorf("format ESP: %w", err)
	}
	if err := in.run.Run(ctx, "mkfs.btrfs", "--force", "--label", plan.BtrfsLabel, p.RootDevice()); err != nil {
		return fmt.Errorf("format root: %w", err)
	}

	in.step(ctx, "Creating btrfs subvolumes")
	if err := in.run.Run(ctx, "mount", "-t", "btrfs", p.RootDevice(), in.target); err != nil {
		return fmt.Errorf("mount root: %w", err)
	}
	for _, s := range plan.Subvolumes {
		if err := in.run.Run(ctx, "btrfs", "subvolume", "create", filepath.Join(in.target, s.Name)); err != nil {
			return fmt.Errorf("create subvolume %s: %w", s.Name, err)
		}
	}
	if err := in.run.Run(ctx, "umount", in.target); err != nil {
		return fmt.Errorf("unmount top-level subvolume: %w", err)
	}

	in.step(ctx, "Mounting the new system")
	for _, s := range plan.Subvolumes { // @ is first, so / exists before the rest
		dir := filepath.Join(in.target, s.Mount)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		if err := in.run.Run(ctx, "mount", "-t", "btrfs", "-o", plan.SubvolOptions(s), p.RootDevice(), dir); err != nil {
			return fmt.Errorf("mount %s: %w", s.Name, err)
		}
	}
	boot := filepath.Join(in.target, "boot")
	if err := os.MkdirAll(boot, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", boot, err)
	}
	if err := in.run.Run(ctx, "mount", "-t", "vfat", "-o", "umask=0077", p.ESP(), boot); err != nil {
		return fmt.Errorf("mount ESP: %w", err)
	}
	return nil
}

// UUIDs of the new file systems and LUKS container.
type UUIDs struct {
	ESP   string
	Btrfs string
	LUKS  string // empty when unencrypted
}

func (in *Installer) readUUIDs(ctx context.Context, p plan.Plan) (UUIDs, error) {
	var u UUIDs
	var err error
	if u.ESP, err = in.uuid(ctx, p.ESP()); err != nil {
		return u, err
	}
	if u.Btrfs, err = in.uuid(ctx, p.RootDevice()); err != nil {
		return u, err
	}
	if p.Encrypt {
		if u.LUKS, err = in.uuid(ctx, p.RootPartition()); err != nil {
			return u, err
		}
	}
	return u, nil
}

func (in *Installer) uuid(ctx context.Context, dev string) (string, error) {
	out, err := in.run.Output(ctx, "blkid", "--probe", "--match-tag", "UUID", "--output", "value", dev)
	if err != nil {
		return "", fmt.Errorf("read UUID of %s: %w", dev, err)
	}
	u := strings.TrimSpace(string(out))
	if u == "" {
		return "", fmt.Errorf("read UUID of %s: %w", dev, errNoUUID)
	}
	return u, nil
}

var errNoUUID = errors.New("no UUID found")

// unmount unmounts the target and closes the LUKS mapping.
func (in *Installer) unmount(ctx context.Context, p plan.Plan) error {
	if err := in.run.Run(ctx, "sync"); err != nil {
		return fmt.Errorf("sync: %w", err)
	}
	// pacstrap -K starts a gpg-agent for the new keyring, which keeps
	// files under the target open.
	_ = in.run.Run(ctx, "gpgconf", "--homedir", filepath.Join(in.target, "etc/pacman.d/gnupg"), "--kill", "all")
	var err error
	for attempt := range 10 {
		if err = in.run.Run(ctx, "umount", "--recursive", in.target); err == nil {
			break
		}
		in.log.WarnContext(ctx, "target busy, retrying unmount", "attempt", attempt+1, "users", usersOf(in.target))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if err != nil {
		return fmt.Errorf("unmount %s (in use by %v): %w", in.target, usersOf(in.target), err)
	}
	if p.Encrypt {
		if err := in.run.Run(ctx, "cryptsetup", "close", plan.MapperName); err != nil {
			return fmt.Errorf("close LUKS: %w", err)
		}
	}
	return nil
}

// cleanup undoes mounts after a failure so the user can retry.
func (in *Installer) cleanup(ctx context.Context, p plan.Plan) {
	in.log.WarnContext(ctx, "install failed, cleaning up")
	_ = in.run.Run(ctx, "umount", "--recursive", in.target)
	if p.Encrypt {
		_ = in.run.Run(ctx, "cryptsetup", "close", plan.MapperName)
	}
}

func writeTemp(dir, pattern, content string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", fmt.Errorf("create temp file: %w", err)
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", fmt.Errorf("write %s: %w", f.Name(), err)
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("close %s: %w", f.Name(), err)
	}
	return f.Name(), nil
}

// usersOf lists processes whose root, working directory or an open file
// is inside dir, as "pid:comm:path", to explain a busy unmount.
func usersOf(dir string) []string {
	var users []string
	procs, _ := os.ReadDir("/proc")
	for _, e := range procs {
		pid := e.Name()
		if pid[0] < '0' || pid[0] > '9' {
			continue
		}
		links := []string{"root", "cwd"}
		if fds, err := os.ReadDir(filepath.Join("/proc", pid, "fd")); err == nil {
			for _, fd := range fds {
				links = append(links, "fd/"+fd.Name())
			}
		}
		for _, link := range links {
			t, err := os.Readlink(filepath.Join("/proc", pid, link))
			if err == nil && (t == dir || strings.HasPrefix(t, dir+"/")) {
				comm, _ := os.ReadFile(filepath.Join("/proc", pid, "comm"))
				users = append(users, pid+":"+strings.TrimSpace(string(comm))+":"+t)
				break
			}
		}
	}
	return users
}

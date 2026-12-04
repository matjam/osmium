package install

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/matjam/osmium/installer/internal/boot"
	"github.com/matjam/osmium/installer/internal/plan"
)

// writeFile writes content to path inside the target, creating parents.
func (in *Installer) writeFile(rel, content string, mode os.FileMode) error {
	path := filepath.Join(in.target, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create directory for %s: %w", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}
	// WriteFile only applies mode to new files.
	if err := os.Chmod(path, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", rel, err)
	}
	return nil
}

// preConfigured lists the files preConfigure writes, relative to the root.
func (in *Installer) preConfigured(p plan.Plan) []string {
	files := []string{"etc/vconsole.conf", "etc/mkinitcpio.conf.d/osmium.conf"}
	if p.Encrypt {
		files = append(files, "etc/crypttab")
	}
	return files
}

// preConfigure writes the files mkinitcpio reads, before pacstrap installs
// the kernel, so the initramfs pacstrap builds is already the right one.
// pacman keeps a configuration file it finds already there (systemd ships
// /etc/crypttab) and installs its own copy as .pacnew.
func (in *Installer) preConfigure(ctx context.Context, p plan.Plan, u UUIDs) error {
	in.step(ctx, "Preparing initramfs configuration")
	content := map[string]string{
		"etc/vconsole.conf":                 p.VconsoleConf(),
		"etc/mkinitcpio.conf.d/osmium.conf": p.MkinitcpioConf(),
		"etc/crypttab":                      plan.Crypttab(u.LUKS),
	}
	for _, rel := range in.preConfigured(p) {
		mode := os.FileMode(0o644)
		if rel == "etc/crypttab" {
			mode = 0o600
		}
		if err := in.writeFile(rel, content[rel], mode); err != nil {
			return err
		}
	}
	return nil
}

func (in *Installer) chroot(ctx context.Context, args ...string) error {
	return in.run.Run(ctx, "arch-chroot", append([]string{in.target}, args...)...)
}

// configure sets up the installed system after pacstrap.
func (in *Installer) configure(ctx context.Context, p plan.Plan, u UUIDs) error {
	in.step(ctx, "Configuring the system")
	files := []struct {
		rel, content string
		mode         os.FileMode
	}{
		{"etc/fstab", plan.Fstab(u.ESP, u.Btrfs), 0o644},
		{"etc/hostname", p.Hostname + "\n", 0o644},
		{"etc/hosts", p.Hosts(), 0o644},
		{"etc/locale.gen", p.LocaleGen(), 0o644},
		{"etc/locale.conf", p.LocaleConf(), 0o644},
		{"etc/conf.d/snapper", plan.SnapperConfD(), 0o644},
	}
	for _, f := range files {
		if err := in.writeFile(f.rel, f.content, f.mode); err != nil {
			return err
		}
	}
	// snapper's root config starts as osmium-base's template.
	tmpl, err := os.ReadFile(filepath.Join(in.target, plan.SnapperTemplate))
	if err != nil {
		return fmt.Errorf("read snapper template: %w", err)
	}
	if err := in.writeFile("etc/snapper/configs/"+plan.SnapperConfigName, string(tmpl), 0o640); err != nil {
		return err
	}
	if err := in.configurePacman(ctx); err != nil {
		return err
	}
	// snapper wants /.snapshots readable by root only; SYNC_ACL then
	// grants the allowed groups access.
	if err := os.Chmod(filepath.Join(in.target, ".snapshots"), 0o750); err != nil {
		return fmt.Errorf("chmod /.snapshots: %w", err)
	}

	localtime := filepath.Join(in.target, "etc/localtime")
	_ = os.Remove(localtime)
	if err := os.Symlink(filepath.Join("/usr/share/zoneinfo", p.Timezone), localtime); err != nil {
		return fmt.Errorf("set timezone: %w", err)
	}
	if err := in.chroot(ctx, "locale-gen"); err != nil {
		return fmt.Errorf("generate locales: %w", err)
	}

	// Osmium's packages carry systemd preset files saying which units are
	// on; on a new system every unit starts from the presets.
	in.step(ctx, "Enabling services")
	if err := in.run.Run(ctx, "systemctl", "--root="+in.target, "preset-all"); err != nil {
		return fmt.Errorf("apply systemd presets: %w", err)
	}
	if err := in.run.Run(ctx, "systemctl", "--root="+in.target, "--global", "preset-all"); err != nil {
		return fmt.Errorf("apply systemd user presets: %w", err)
	}

	// No root password: the first user (in wheel) administers via sudo.
	if err := in.chroot(ctx, "passwd", "--lock", "root"); err != nil {
		return fmt.Errorf("lock root account: %w", err)
	}
	// Without a machine ID the first boot is a "first boot", which is what
	// starts systemd-homed-firstboot to create the user.
	if err := os.Remove(filepath.Join(in.target, "etc/machine-id")); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove machine-id: %w", err)
	}
	return nil
}

// installBootloader writes limine.conf, then has osmium-boot (copied into
// the new system) create the machine's Secure Boot keys, hash the kernel
// and initramfs into limine.conf, and install Limine at both its locations
// with the config hash enrolled and signed. It also adds a firmware boot
// entry for Limine.
func (in *Installer) installBootloader(ctx context.Context, p plan.Plan, u UUIDs) error {
	in.step(ctx, "Installing the Limine boot loader")
	conf := plan.DefaultLimineConfig(p.KernelCmdline(u.Btrfs)).Render()
	if err := in.writeFile(filepath.Join("boot", plan.LimineConfName), conf, 0o644); err != nil {
		return err
	}
	in.step(ctx, "Signing the boot loader for Secure Boot")
	if err := in.chroot(ctx, plan.BootTool, "setup"); err != nil {
		return fmt.Errorf("set up the signed boot chain: %w", err)
	}

	// The fallback path boots without NVRAM; the entry makes it explicit
	// and named. A firmware that refuses NVRAM writes is not fatal.
	if _, err := os.Stat(in.EFIVars); err != nil {
		in.log.WarnContext(ctx, "no EFI variables; skipping firmware boot entry")
		return nil
	}
	out, err := in.run.Output(ctx, "efibootmgr")
	if err != nil {
		in.log.WarnContext(ctx, "cannot read firmware boot entries", "err", err)
		return nil
	}
	for _, num := range BootEntriesNamed(string(out), plan.BootEntryLabel) {
		if err := in.run.Run(ctx, "efibootmgr", "--quiet", "--bootnum", num, "--delete-bootnum"); err != nil {
			in.log.WarnContext(ctx, "cannot delete old boot entry", "bootnum", num, "err", err)
		}
	}
	if err := in.run.Run(ctx, "efibootmgr", "--quiet", "--create", "--disk", p.Disk, "--part", "1",
		"--label", plan.BootEntryLabel, "--loader", plan.LimineLoaderPath); err != nil {
		in.log.WarnContext(ctx, "cannot create firmware boot entry", "err", err)
	}
	return nil
}

// enrollSecureBoot enrols the machine's keys into firmware when it is in
// Setup Mode. The installer cannot put firmware into Setup Mode; otherwise
// the system is left signed and osmium-secureboot-enroll does this later.
// A failed enrolment is reported, not fatal: the system still boots with
// Secure Boot off.
func (in *Installer) enrollSecureBoot(ctx context.Context, p plan.Plan) (SecureBootResult, error) {
	fw, err := boot.ReadFirmware(in.EFIVars)
	if err != nil {
		return SecureBootResult{}, err
	}
	res := SecureBootResult{Capable: fw.UEFI && fw.SecureBootCapable}
	in.log.InfoContext(ctx, "firmware", "uefi", fw.UEFI, "secure_boot_capable", fw.SecureBootCapable,
		"secure_boot", fw.SecureBoot, "setup_mode", fw.SetupMode)
	if !res.Capable || !fw.SetupMode {
		return res, nil
	}
	if p.SkipSecureBootEnroll {
		in.log.InfoContext(ctx, "firmware is in Setup Mode, but enrolment was turned off in the answers")
		return res, nil
	}
	in.step(ctx, "Enrolling Secure Boot keys (firmware is in Setup Mode)")
	if err := in.chroot(ctx, plan.BootTool, "enroll-keys", "--no-reseal"); err != nil {
		in.log.WarnContext(ctx, "Secure Boot key enrolment failed", "err", err)
		res.EnrollError = err.Error()
		return res, nil
	}
	res.Enrolled = true
	return res, nil
}

// snapshot takes the first root snapshot, of the system as installed.
func (in *Installer) snapshot(ctx context.Context) error {
	in.step(ctx, "Taking the first snapshot")
	if err := in.chroot(ctx, "snapper", "--no-dbus", "-c", plan.SnapperConfigName,
		"create", "--description", "Fresh install"); err != nil {
		return fmt.Errorf("create first snapshot: %w", err)
	}
	return nil
}

// configurePacman gives the new system the Osmium repository: a copy of
// the one on the ISO at plan.RepoDir, listed in pacman.conf above [core].
func (in *Installer) configurePacman(ctx context.Context) error {
	in.step(ctx, "Adding the Osmium package repository")
	dst := filepath.Join(in.target, plan.RepoDir)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	if err := in.run.Run(ctx, "cp", "-rT", "--preserve=mode,timestamps", in.RepoSource, dst); err != nil {
		return fmt.Errorf("copy the Osmium repository: %w", err)
	}
	confPath := filepath.Join(in.target, "etc/pacman.conf")
	stock, err := os.ReadFile(confPath)
	if err != nil {
		return fmt.Errorf("read pacman.conf: %w", err)
	}
	conf, err := plan.PacmanConf(string(stock))
	if err != nil {
		return err
	}
	return in.writeFile("etc/pacman.conf", conf, 0o644)
}

// BootEntriesNamed returns the boot numbers (e.g. "0003") of efibootmgr
// entries whose label is exactly label.
func BootEntriesNamed(efibootmgrOutput, label string) []string {
	var nums []string
	for _, line := range strings.Split(efibootmgrOutput, "\n") {
		rest, ok := strings.CutPrefix(line, "Boot")
		if !ok || len(rest) < 5 || rest[4] != '*' && rest[4] != ' ' {
			continue
		}
		num := rest[:4]
		if strings.ContainsAny(num, "-:") || strings.HasPrefix(rest, "Current") || strings.HasPrefix(rest, "Order") {
			continue
		}
		name := strings.TrimLeft(rest[5:], "* ")
		// efibootmgr appends the device path after a tab.
		name, _, _ = strings.Cut(name, "\t")
		if strings.TrimSpace(name) == label {
			nums = append(nums, num)
		}
	}
	return nums
}

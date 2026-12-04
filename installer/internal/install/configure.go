package install

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// preConfigure writes the files mkinitcpio reads, before pacstrap installs
// the kernel, so the initramfs pacstrap builds is already the right one.
func (in *Installer) preConfigure(ctx context.Context, p plan.Plan, u UUIDs) error {
	in.step(ctx, "Preparing initramfs configuration")
	files := []struct {
		rel, content string
	}{
		{"etc/vconsole.conf", p.VconsoleConf()},
		{"etc/mkinitcpio.conf.d/osmium.conf", p.MkinitcpioConf()},
	}
	if p.Encrypt {
		files = append(files, struct{ rel, content string }{"etc/crypttab.initramfs", plan.CrypttabInitramfs(u.LUKS)})
	}
	for _, f := range files {
		if err := in.writeFile(f.rel, f.content, 0o644); err != nil {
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
		{"etc/systemd/homed.conf.d/osmium.conf", plan.HomedConf(), 0o644},
		{"etc/systemd/system/systemd-homed-firstboot.service.d/osmium.conf", plan.HomedFirstbootDropIn(), 0o644},
		{"etc/sudoers.d/10-osmium-wheel", plan.SudoersWheel(), 0o440},
		{"etc/systemd/zram-generator.conf", plan.ZramConf(), 0o644},
		{"etc/pacman.d/mirrorlist", plan.Mirrorlist(), 0o644},
		{"etc/snapper/configs/" + plan.SnapperConfigName, plan.SnapperRootConfig(), 0o640},
		{"etc/conf.d/snapper", plan.SnapperConfD(), 0o644},
	}
	for _, f := range files {
		if err := in.writeFile(f.rel, f.content, f.mode); err != nil {
			return err
		}
	}
	for _, f := range plan.BootChainFiles() {
		if err := in.writeSystemFile(f); err != nil {
			return err
		}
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

	in.step(ctx, "Enabling services")
	units := append(slices.Clone(plan.EnabledUnits), plan.BootChainUnits...)
	if err := in.run.Run(ctx, "systemctl", append([]string{"--root=" + in.target, "enable"}, units...)...); err != nil {
		return fmt.Errorf("enable units: %w", err)
	}
	if err := in.run.Run(ctx, "systemctl", append([]string{"--root=" + in.target, "mask"}, plan.MaskedUnits...)...); err != nil {
		return fmt.Errorf("mask units: %w", err)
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
	tool, err := os.ReadFile(in.BootTool)
	if err != nil {
		return fmt.Errorf("read osmium-boot: %w", err)
	}
	if err := in.writeFile(plan.BootTool, string(tool), 0o755); err != nil {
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

// writeSystemFile writes f into the target.
func (in *Installer) writeSystemFile(f plan.SystemFile) error {
	rel := strings.TrimPrefix(f.Path, "/")
	if f.Symlink == "" {
		return in.writeFile(rel, f.Content, os.FileMode(f.Mode))
	}
	path := filepath.Join(in.target, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create directory for %s: %w", rel, err)
	}
	_ = os.Remove(path)
	if err := os.Symlink(f.Symlink, path); err != nil {
		return fmt.Errorf("symlink %s: %w", rel, err)
	}
	return nil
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

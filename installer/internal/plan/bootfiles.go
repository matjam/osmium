package plan

import "fmt"

// BootTool is where osmium-boot is installed on the target. It keeps the
// Secure Boot chain consistent after updates (see package boot).
const BootTool = "/usr/local/bin/osmium-boot"

// SystemFile is a file the installer writes into the target.
type SystemFile struct {
	Path    string // absolute path on the installed system
	Content string
	Mode    uint32
	// Symlink, when set, makes Path a symlink to it instead (Content is
	// ignored).
	Symlink string
}

// BootChainFiles are the hooks and units that rerun "osmium-boot update"
// whenever something Limine loads or verifies changes:
//
//   - mkinitcpio post hook: every initramfs build (pacman's own
//     mkinitcpio hook on kernel, firmware or hook updates, and manual
//     "mkinitcpio -P"). /etc/initcpio/post runs before /usr/lib/initcpio/post,
//     so sbctl's post hook, which signs the kernel in place and would
//     change its hash after ours ran, is masked with a non-executable
//     shadow of the same name. The kernel needs no signature: Limine
//     loads it, not the firmware, and checks it by hash.
//   - pacman hook: a new Limine binary (and, as a backstop, a new kernel).
//     Named to sort after sbctl's zz-sbctl.hook.
//   - path unit: limine.conf edited by hand (or by a future snapshot-entry
//     tool).
func BootChainFiles() []SystemFile {
	return []SystemFile{
		{Path: "/etc/initcpio/post/sbctl", Symlink: "/dev/null"},
		{Path: "/etc/initcpio/post/osmium-boot", Content: MkinitcpioPostHook(), Mode: 0o755},
		{Path: "/etc/pacman.d/hooks/zzz-osmium-boot.hook", Content: PacmanBootHook(), Mode: 0o644},
		{Path: "/etc/systemd/system/osmium-boot-update.path", Content: BootUpdatePathUnit(), Mode: 0o644},
		{Path: "/etc/systemd/system/osmium-boot-update.service", Content: BootUpdateServiceUnit(), Mode: 0o644},
		{Path: "/etc/systemd/system/osmium-tpm-reseal.service", Content: TPMResealUnit(), Mode: 0o644},
		{Path: "/usr/local/bin/osmium-secureboot-enroll", Content: SecureBootEnrollScript(), Mode: 0o755},
	}
}

// BootChainUnits are enabled on the target.
var BootChainUnits = []string{"osmium-boot-update.path", "osmium-tpm-reseal.service"}

// MkinitcpioPostHook renders /etc/initcpio/post/osmium-boot.
func MkinitcpioPostHook() string {
	return fmt.Sprintf(`#!/bin/sh
# Written by the Osmium installer. mkinitcpio runs this after building an
# initramfs: refresh limine.conf's hashes, re-enrol and re-sign Limine.
exec %s update
`, BootTool)
}

// PacmanBootHook renders /etc/pacman.d/hooks/zzz-osmium-boot.hook.
func PacmanBootHook() string {
	return fmt.Sprintf(`# Written by the Osmium installer.
[Trigger]
Type = Path
Operation = Install
Operation = Upgrade
Target = usr/share/limine/BOOTX64.EFI
Target = usr/lib/modules/*/vmlinuz

[Action]
Description = Updating Limine hashes, enrolled config and signatures...
When = PostTransaction
Exec = %s update
`, BootTool)
}

// BootUpdatePathUnit renders osmium-boot-update.path.
func BootUpdatePathUnit() string {
	return `# Written by the Osmium installer.
[Unit]
Description=Watch limine.conf for changes

[Path]
PathChanged=/boot/limine.conf
Unit=osmium-boot-update.service

[Install]
WantedBy=paths.target
`
}

// BootUpdateServiceUnit renders osmium-boot-update.service.
func BootUpdateServiceUnit() string {
	return fmt.Sprintf(`# Written by the Osmium installer.
[Unit]
Description=Update Limine hashes, enrolled config and signatures
RequiresMountsFor=/boot

[Service]
Type=oneshot
ExecStart=%s update
`, BootTool)
}

// TPMResealUnit renders osmium-tpm-reseal.service. It runs only while a
// reseal is pending (after Secure Boot keys were enrolled).
func TPMResealUnit() string {
	return fmt.Sprintf(`# Written by the Osmium installer.
[Unit]
Description=Seal the disk key to the TPM with Secure Boot on (PCR 7)
ConditionPathExists=/var/lib/osmium/tpm-reseal-pending
After=local-fs.target tpm2.target
Wants=tpm2.target

[Service]
Type=oneshot
ExecStart=%s reseal-tpm

[Install]
WantedBy=multi-user.target
`, BootTool)
}

// SecureBootEnrollScript renders /usr/local/bin/osmium-secureboot-enroll.
func SecureBootEnrollScript() string {
	return fmt.Sprintf(`#!/bin/sh
# Written by the Osmium installer. Enrols this machine's Secure Boot keys
# (and Microsoft's) once the firmware is in Setup Mode, and prepares the
# disk key so the next boot still unlocks by itself.
exec %s enroll-keys "$@"
`, BootTool)
}

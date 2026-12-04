// Package plan decides the disk layout and renders every configuration file
// the installer writes. It is pure: no I/O, so all of it is unit tested.
package plan

import (
	"fmt"
	"strings"
	"unicode"
)

// Plan is the full set of choices for one install.
type Plan struct {
	Disk     string
	Hostname string
	Timezone string
	Keymap   string
	Locale   string
	// Encrypt is true when root goes on LUKS2 unlocked by the TPM.
	Encrypt bool
	// KernelCmdlineExtra is appended to the kernel command line.
	KernelCmdlineExtra string
	// SkipSecureBootEnroll leaves firmware keys alone even in Setup Mode.
	SkipSecureBootEnroll bool
}

const (
	// ESPSizeMiB is the size of the EFI system partition, which is also
	// /boot: Limine reads the kernel and initramfs from it.
	ESPSizeMiB = 1024
	// MapperName is the name of the unlocked root LUKS device.
	MapperName = "root"
	// DefaultLocale is the only locale generated; it is not asked.
	DefaultLocale = "en_US.UTF-8"
	// BtrfsLabel labels the root file system.
	BtrfsLabel = "osmium"
	// btrfsOptions are mount options for every root subvolume.
	btrfsOptions = "noatime,compress=zstd:1"

	// GPT partition type GUIDs (Discoverable Partitions Specification).
	espTypeGUID  = "C12A7328-F81F-11D2-BA4B-00A0C93EC93B"
	rootTypeGUID = "4F68BCE3-E8CD-4DB1-96E7-FBCAF984B709" // Linux root (x86-64)
)

// Subvolume is a btrfs subvolume and where it is mounted.
type Subvolume struct {
	Name  string
	Mount string
}

// Subvolumes is the root file system layout. @ must stay first: it is
// mounted before the others are created under it. @snapshots is where
// snapper keeps root snapshots.
var Subvolumes = []Subvolume{
	{Name: "@", Mount: "/"},
	{Name: "@home", Mount: "/home"},
	{Name: "@var_log", Mount: "/var/log"},
	{Name: "@var_tmp", Mount: "/var/tmp"},
	{Name: "@pkg", Mount: "/var/cache/pacman/pkg"},
	{Name: "@snapshots", Mount: "/.snapshots"},
}

// Packages is the base set pacstrap installs.
var Packages = []string{
	"base", "linux", "linux-firmware", "amd-ucode", "intel-ucode",
	"btrfs-progs", "cryptsetup", "dosfstools", "tpm2-tss",
	"limine", "efibootmgr", "sbctl",
	"snapper", "snap-pac",
	"networkmanager", "sudo", "zram-generator",
	"man-db", "nano", "less",
}

// EnabledUnits are enabled in the installed system.
var EnabledUnits = []string{
	"NetworkManager.service",
	"systemd-homed.service",
	"systemd-homed-firstboot.service",
	"systemd-timesyncd.service",
	"fstrim.timer",
	"snapper-cleanup.timer",
}

// MaskedUnits are masked in the installed system. systemd-firstboot would
// prompt for things the installer already set (and a root password, which
// Osmium does not use).
var MaskedUnits = []string{"systemd-firstboot.service"}

// PartitionPath returns the device path of partition n on disk, following
// the kernel's naming: a "p" separator when the disk name ends in a digit
// (nvme0n1p1, mmcblk0p1, loop0p1), none otherwise (sda1, vda1).
func PartitionPath(disk string, n int) string {
	if disk != "" && unicode.IsDigit(rune(disk[len(disk)-1])) {
		return fmt.Sprintf("%sp%d", disk, n)
	}
	return fmt.Sprintf("%s%d", disk, n)
}

// ESP returns the EFI system partition's device path.
func (p Plan) ESP() string { return PartitionPath(p.Disk, 1) }

// RootPartition returns the root partition's device path.
func (p Plan) RootPartition() string { return PartitionPath(p.Disk, 2) }

// RootDevice is the block device holding btrfs: the LUKS mapping when
// encrypted, the partition itself otherwise.
func (p Plan) RootDevice() string {
	if p.Encrypt {
		return "/dev/mapper/" + MapperName
	}
	return p.RootPartition()
}

// SfdiskScript is the sfdisk input that creates the GPT layout: the ESP,
// then root filling the rest of the disk.
func SfdiskScript() string {
	return fmt.Sprintf(`label: gpt
size=%dMiB, type=%s, name="ESP"
type=%s, name="root"
`, ESPSizeMiB, espTypeGUID, rootTypeGUID)
}

// SubvolOptions returns the mount options for subvolume s.
func SubvolOptions(s Subvolume) string {
	return fmt.Sprintf("%s,subvol=/%s", btrfsOptions, s.Name)
}

// Fstab renders /etc/fstab.
func Fstab(espUUID, btrfsUUID string) string {
	var b strings.Builder
	b.WriteString("# /etc/fstab: written by the Osmium installer.\n")
	b.WriteString("# <device>\t<dir>\t<type>\t<options>\t<dump>\t<fsck>\n")
	for _, s := range Subvolumes {
		fmt.Fprintf(&b, "UUID=%s\t%s\tbtrfs\t%s\t0\t0\n", btrfsUUID, s.Mount, SubvolOptions(s))
	}
	fmt.Fprintf(&b, "UUID=%s\t/boot\tvfat\tumask=0077,noatime\t0\t2\n", espUUID)
	return b.String()
}

// CrypttabInitramfs renders /etc/crypttab.initramfs, which mkinitcpio's
// sd-encrypt hook copies into the initramfs. The TPM unlocks the volume;
// if the TPM refuses (PCR 7 changed), systemd-cryptsetup asks for the
// recovery key.
func CrypttabInitramfs(luksUUID string) string {
	return fmt.Sprintf("# Written by the Osmium installer.\n%s\tUUID=%s\tnone\ttpm2-device=auto,discard\n", MapperName, luksUUID)
}

// KernelCmdline is the command line Limine passes to the kernel.
func (p Plan) KernelCmdline(btrfsUUID string) string {
	root := "root=UUID=" + btrfsUUID
	if p.Encrypt {
		root = "root=/dev/mapper/" + MapperName
	}
	args := []string{root, "rootflags=subvol=/@", "rw"}
	if extra := strings.TrimSpace(p.KernelCmdlineExtra); extra != "" {
		args = append(args, extra)
	}
	return strings.Join(args, " ")
}

// MkinitcpioHooks returns the HOOKS array for a systemd-based initramfs.
func (p Plan) MkinitcpioHooks() []string {
	hooks := []string{"base", "systemd", "autodetect", "microcode", "modconf", "kms", "keyboard", "sd-vconsole", "block"}
	if p.Encrypt {
		hooks = append(hooks, "sd-encrypt")
	}
	return append(hooks, "filesystems", "fsck")
}

// MkinitcpioConf renders /etc/mkinitcpio.conf.d/osmium.conf.
func (p Plan) MkinitcpioConf() string {
	return fmt.Sprintf("# Written by the Osmium installer.\nHOOKS=(%s)\n", strings.Join(p.MkinitcpioHooks(), " "))
}

// VconsoleConf renders /etc/vconsole.conf.
func (p Plan) VconsoleConf() string { return fmt.Sprintf("KEYMAP=%s\n", p.Keymap) }

// LocaleGen renders /etc/locale.gen.
func (p Plan) LocaleGen() string {
	return fmt.Sprintf("# Written by the Osmium installer.\n%s %s\n", p.locale(), charset(p.locale()))
}

// LocaleConf renders /etc/locale.conf.
func (p Plan) LocaleConf() string { return fmt.Sprintf("LANG=%s\n", p.locale()) }

func (p Plan) locale() string {
	if p.Locale == "" {
		return DefaultLocale
	}
	return p.Locale
}

func charset(locale string) string {
	if _, cs, ok := strings.Cut(locale, "."); ok {
		return cs
	}
	return "ISO-8859-1"
}

// Hosts renders /etc/hosts.
func (p Plan) Hosts() string {
	return fmt.Sprintf("127.0.0.1\tlocalhost\n::1\t\tlocalhost\n127.0.1.1\t%s.localdomain\t%s\n", p.Hostname, p.Hostname)
}

// HomedConf renders /etc/systemd/homed.conf.d/osmium.conf. LUKS must be
// set explicitly: homed's automatic choice picks "subvolume" when /home is
// already on an encrypted device, which it is on the TPM path.
func HomedConf() string {
	return "# Written by the Osmium installer.\n[Home]\nDefaultStorage=luks\nDefaultFileSystemType=btrfs\n"
}

// HomedFirstbootDropIn overrides systemd-homed-firstboot.service so the
// user created at first boot gets online discard (homed.conf has no
// setting for it) and wheel membership (for sudo), and so first boot
// cannot finish without a user: homectl firstboot accepts an empty name
// as "skip", and with root locked that would leave a machine nobody can
// log in to. The prompt repeats until homed manages at least one home.
func HomedFirstbootDropIn() string {
	return `# Written by the Osmium installer.
[Service]
ExecStart=
ExecStart=/bin/sh -c 'until homectl list --no-legend 2>/dev/null | grep -q .; do homectl firstboot --prompt-new-user --prompt-shell=no --prompt-groups=no --mute-console=yes --luks-discard=yes --member-of=wheel || sleep 2; homectl list --no-legend 2>/dev/null | grep -q . || echo "Osmium needs a user account to finish setting up."; done'
`
}

// SudoersWheel renders /etc/sudoers.d/10-osmium-wheel.
func SudoersWheel() string { return "%wheel ALL=(ALL:ALL) ALL\n" }

// ZramConf renders /etc/systemd/zram-generator.conf. Swap is zram only.
func ZramConf() string {
	return "[zram0]\nzram-size = min(ram / 2, 8192)\ncompression-algorithm = zstd\n"
}

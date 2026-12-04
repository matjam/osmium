package demo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/disk"
	"github.com/matjam/osmium/installer/internal/install"
)

// Candidates are the pretend disks: a laptop's NVMe drive with Windows on
// it, a data disk, and the USB stick the ISO booted from (refused).
func Candidates() []disk.Candidate {
	nvme := disk.Disk{
		Path: "/dev/nvme0n1", Name: "nvme0n1", Size: 2000398934016, Model: "Samsung SSD 990 PRO 2TB",
		Serial: "S7DNNJ0X104242K", Transport: "nvme", Type: "disk",
		Children: []disk.Part{
			{Path: "/dev/nvme0n1p1", Size: 104857600, FSType: "vfat", Label: "SYSTEM"},
			{Path: "/dev/nvme0n1p2", Size: 16777216},
			{Path: "/dev/nvme0n1p3", Size: 1342177280000, FSType: "ntfs", Label: "Windows"},
			{Path: "/dev/nvme0n1p4", Size: 654311424000, FSType: "ntfs", Label: "Games"},
			{Path: "/dev/nvme0n1p5", Size: 1073741824, FSType: "ntfs", Label: "Recovery"},
		},
	}
	hdd := disk.Disk{
		Path: "/dev/sda", Name: "sda", Size: 4000787030016, Model: "WDC WD40EFPX-68C6CN0",
		Serial: "WD-WX52D84NAA7L", Transport: "sata", Type: "disk",
		Children: []disk.Part{{Path: "/dev/sda1", Size: 4000785104896, FSType: "ext4", Label: "archive"}},
	}
	usb := disk.Disk{
		Path: "/dev/sdb", Name: "sdb", Size: 30752636928, Model: "SanDisk Ultra Fit",
		Transport: "usb", Removable: true, Type: "disk",
		Children: []disk.Part{{Path: "/dev/sdb1", Size: 1258291200, FSType: "iso9660", Label: "OSMIUM_202612", Mountpoint: []string{"/run/archiso/bootmnt"}}},
	}
	return []disk.Candidate{
		{Disk: nvme},
		{Disk: hdd},
		{Disk: usb, Problem: fmt.Errorf("%w: /dev/sdb1 is mounted at /run/archiso/bootmnt", disk.ErrInUse)},
	}
}

// Timezones and Keymaps stand in when the machine has no zoneinfo or kbd
// data to list.
var (
	Timezones = []string{"America/Chicago", "America/Los_Angeles", "America/New_York", "Asia/Tokyo",
		"Australia/Sydney", "Europe/Berlin", "Europe/London", "Europe/Paris", "UTC"}
	Keymaps = []string{"de-latin1", "dvorak", "fr-latin1", "jp106", "uk", "us"}
)

// ErrDemoFailure is the failure a demo install reports when asked to fail.
var ErrDemoFailure = errors.New("pacstrap: exit status 1: error: failed to commit transaction (conflicting files) [demo]")

// Installer simulates an install: it walks the real installer's steps,
// "runs" plausible commands through a Runner that executes nothing, and
// writes plausible output to Log.
type Installer struct {
	Log     io.Writer
	Encrypt bool
	// SecureBoot is the result to report (the demo reflects the machine's
	// firmware state).
	SecureBoot install.SecureBootResult
	// Speed scales the pauses: 2 is twice as fast. 0 means 1.
	Speed float64
	// Fail makes the install fail during the package step.
	Fail bool
	// Runner receives the pretend commands; NewRunner is used if nil.
	Runner *Runner
}

// Install pretends to install a, reporting steps through progress.
func (in *Installer) Install(ctx context.Context, a answers.Answers, progress func(string)) (install.Result, error) {
	log := slog.New(slog.NewTextHandler(in.Log, nil))
	out := &lineWriter{w: in.Log}
	r := in.Runner
	if r == nil {
		r = NewRunner(log)
		in.Runner = r
	}
	speed := in.Speed
	if speed <= 0 {
		speed = 1
	}
	pause := func(d time.Duration) error {
		t := time.NewTimer(time.Duration(float64(d) / speed))
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
	step := func(s string) {
		log.InfoContext(ctx, "step", "step", s)
		progress(s)
	}
	run := func(d time.Duration, name string, args ...string) error {
		if err := r.Run(ctx, name, args...); err != nil {
			return err
		}
		return pause(d)
	}

	res := install.Result{Encrypted: in.Encrypt, SecureBoot: in.SecureBoot}
	dev := a.Disk
	part := func(n int) string {
		if strings.HasPrefix(dev, "/dev/nvme") {
			return fmt.Sprintf("%sp%d", dev, n)
		}
		return fmt.Sprintf("%s%d", dev, n)
	}
	root := part(2)
	log.InfoContext(ctx, "plan", "disk", dev, "hostname", a.Hostname, "timezone", a.Timezone, "keymap", a.Keymap, "encrypt", in.Encrypt)

	step("Erasing " + dev)
	if err := run(300*time.Millisecond, "wipefs", "--all", "--force", dev); err != nil {
		return res, err
	}
	out.printf("%s: 8 bytes were erased at offset 0x00000200 (gpt): 45 46 49 20 50 41 52 54", dev)
	step("Partitioning " + dev)
	if err := run(600*time.Millisecond, "sfdisk", "--wipe", "always", "--wipe-partitions", "always", dev); err != nil {
		return res, err
	}
	for _, l := range []string{
		"Checking that no-one is using this disk right now ... OK",
		"Created a new GPT disklabel (GUID: 6B1C9E52-0D0F-4E4F-9A3B-2C1D7E5F8A90).",
		part(1) + ": Created a new partition 1 of type 'EFI System' and of size 2 GiB.",
		part(2) + ": Created a new partition 2 of type 'Linux root (x86-64)'.",
		"The partition table has been altered.",
	} {
		out.printf("%s", l)
	}
	if in.Encrypt {
		step("Encrypting the root partition")
		if err := run(1500*time.Millisecond, "cryptsetup", "luksFormat", "--type", "luks2", "--batch-mode", root, "-"); err != nil {
			return res, err
		}
		if err := run(400*time.Millisecond, "cryptsetup", "open", root, "root", "--key-file", "-"); err != nil {
			return res, err
		}
		step("Generating the recovery key")
		if err := run(900*time.Millisecond, "systemd-cryptenroll", "--recovery-key", root); err != nil {
			return res, err
		}
		res.RecoveryKey = recoveryKey()
		root = "/dev/mapper/root"
	}
	step("Creating file systems")
	if err := run(300*time.Millisecond, "mkfs.fat", "-F", "32", "-n", "OSMIUM", part(1)); err != nil {
		return res, err
	}
	if err := run(500*time.Millisecond, "mkfs.btrfs", "--force", "--label", "osmium", root); err != nil {
		return res, err
	}
	out.printf("btrfs-progs v7.3\nLabel:              osmium\nUUID:               4f3c2a8e-91b7-4d0e-b5a2-7c1e9f3d6a41\nNode size:          16384\nSector size:        4096\nFilesystem size:    1.82TiB")
	step("Creating btrfs subvolumes")
	for _, sv := range []string{"@", "@home", "@var_log", "@var_tmp", "@pkg", "@snapshots"} {
		if err := run(60*time.Millisecond, "btrfs", "subvolume", "create", "/mnt/"+sv); err != nil {
			return res, err
		}
		out.printf("Create subvolume '/mnt/%s'", sv)
	}
	step("Mounting the new system")
	for _, mnt := range []string{"/mnt", "/mnt/home", "/mnt/var/log", "/mnt/var/tmp", "/mnt/var/cache/pacman/pkg", "/mnt/.snapshots"} {
		if err := run(50*time.Millisecond, "mount", "-t", "btrfs", "-o", "noatime,compress=zstd:1", root, mnt); err != nil {
			return res, err
		}
	}
	if err := run(50*time.Millisecond, "mount", "-t", "vfat", "-o", "umask=0077", part(1), "/mnt/boot"); err != nil {
		return res, err
	}
	step("Preparing initramfs configuration")
	if err := pause(200 * time.Millisecond); err != nil {
		return res, err
	}

	step("Installing packages (this takes a while)")
	if err := r.Run(ctx, "pacstrap", "-K", "/mnt", "osmium-base", "osmium-boot"); err != nil {
		return res, err
	}
	for _, l := range []string{
		"==> Creating install root at /mnt", "==> Generating pacman master key. This may take some time.",
		"gpg: Generating pacman keyring master key...", "gpg: Done", "==> Installing packages to /mnt",
		":: Synchronizing package databases...", " osmium downloading...", " core downloading...", " extra downloading...",
		"resolving dependencies...", "looking for conflicting packages...",
	} {
		out.printf("%s", l)
		if err := pause(120 * time.Millisecond); err != nil {
			return res, err
		}
	}
	out.printf("Packages (%d) %s", len(packages), strings.Join(packages, "  "))
	out.printf("Total Download Size:    780.88 MiB")
	out.printf(":: Proceed with installation? [Y/n] ")
	out.printf(":: Retrieving packages...")
	if err := pause(1500 * time.Millisecond); err != nil {
		return res, err
	}
	out.printf(":: Processing package changes...")
	for i, p := range packages {
		if in.Fail && i == len(packages)*2/3 {
			out.printf("error: failed to commit transaction (conflicting files)")
			out.printf("%s: /usr/lib/libfake.so exists in filesystem", p)
			log.ErrorContext(ctx, "command failed", "cmd", "pacstrap -K /mnt osmium-base osmium-boot", "code", 1)
			return res, ErrDemoFailure
		}
		out.printf("installing %s...", p)
		d := 70 * time.Millisecond
		if strings.HasPrefix(p, "linux") {
			d = 400 * time.Millisecond
		}
		if err := pause(d); err != nil {
			return res, err
		}
	}
	for _, l := range []string{":: Running post-transaction hooks...", "(1/14) Creating system user accounts...",
		"(7/14) Updating linux initcpios...", "==> Building image from preset: /etc/mkinitcpio.d/linux.preset: 'default'",
		"==> Image generation successful", "(14/14) Performing snapper post snapshots..."} {
		out.printf("%s", l)
		if err := pause(250 * time.Millisecond); err != nil {
			return res, err
		}
	}

	step("Configuring the system")
	if err := run(200*time.Millisecond, "arch-chroot", "/mnt", "locale-gen"); err != nil {
		return res, err
	}
	step("Adding the Osmium package repository")
	if err := run(200*time.Millisecond, "cp", "-rT", "--preserve=mode,timestamps", "/var/lib/osmium/repo", "/mnt/var/lib/osmium/repo"); err != nil {
		return res, err
	}
	step("Enabling services")
	if err := run(300*time.Millisecond, "systemctl", "--root=/mnt", "preset-all"); err != nil {
		return res, err
	}
	out.printf("Created symlink '/mnt/etc/systemd/system/multi-user.target.wants/NetworkManager.service' → '/usr/lib/systemd/system/NetworkManager.service'.")
	step("Installing the Limine boot loader")
	if err := run(300*time.Millisecond, "efibootmgr", "--quiet", "--create", "--disk", dev, "--part", "1", "--label", "Osmium", "--loader", `\EFI\limine\BOOTX64.EFI`); err != nil {
		return res, err
	}
	step("Signing the boot loader for Secure Boot")
	if err := run(800*time.Millisecond, "arch-chroot", "/mnt", "/usr/bin/osmium-boot", "setup"); err != nil {
		return res, err
	}
	if in.SecureBoot.Enrolled {
		step("Enrolling Secure Boot keys (firmware is in Setup Mode)")
		if err := run(700*time.Millisecond, "arch-chroot", "/mnt", "sbctl", "enroll-keys", "--microsoft"); err != nil {
			return res, err
		}
	}
	if in.Encrypt {
		step("Sealing the disk key to the TPM")
		if err := run(1200*time.Millisecond, "systemd-cryptenroll", "--tpm2-device=auto", "--tpm2-pcrs=7", part(2)); err != nil {
			return res, err
		}
	}
	if a.UserName != "" {
		step("Creating the account " + a.UserName)
		create := []string{"create", a.UserName, "--match=any", "--storage=luks", "--fs-type=btrfs",
			"--luks-discard=yes", "--image-path=/home/" + a.UserName + ".home", "--member-of=wheel"}
		if a.RealName != "" {
			create = append(create, "--real-name="+a.RealName)
		}
		for _, c := range [][]string{
			{"systemctl", "start", "systemd-homed.service"},
			{"mount", "--bind", "/mnt/home", "/home"},
			{"mount", "--bind", "/mnt/etc/skel", "/etc/skel"},
		} {
			if err := run(150*time.Millisecond, c[0], c[1:]...); err != nil {
				return res, err
			}
		}
		if err := r.RunSecretEnv(ctx, "NEWPASSWORD", a.Password, "homectl", create...); err != nil {
			return res, err
		}
		if err := pause(2500 * time.Millisecond); err != nil {
			return res, err
		}
		for _, c := range [][]string{
			{"homectl", "deactivate", a.UserName},
			{"umount", "/etc/skel"},
			{"umount", "/home"},
			{"homectl", "unregister", a.UserName},
		} {
			if err := run(150*time.Millisecond, c[0], c[1:]...); err != nil {
				return res, err
			}
		}
		res.Account = install.AccountResult{UserName: a.UserName}
	}
	step("Taking the first snapshot")
	if err := run(300*time.Millisecond, "arch-chroot", "/mnt", "snapper", "--no-dbus", "-c", "root", "create", "--description", "Fresh install"); err != nil {
		return res, err
	}
	step("Adding the snapshot to the boot menu")
	if err := run(300*time.Millisecond, "arch-chroot", "/mnt", "/usr/bin/osmium-boot", "update"); err != nil {
		return res, err
	}
	step("Unmounting")
	if err := run(400*time.Millisecond, "umount", "--recursive", "/mnt"); err != nil {
		return res, err
	}
	if in.Encrypt {
		if err := run(200*time.Millisecond, "cryptsetup", "close", "root"); err != nil {
			return res, err
		}
	}
	return res, nil
}

// recoveryKey makes a key in systemd-cryptenroll's format: eight groups
// of eight modhex characters.
func recoveryKey() string {
	const modhex = "cbdefghijklnrtuv"
	groups := make([]string, 8)
	for i := range groups {
		b := make([]byte, 8)
		for j := range b {
			b[j] = modhex[rand.IntN(len(modhex))]
		}
		groups[i] = string(b)
	}
	return strings.Join(groups, "-")
}

// packages is a plausible package list for the pretend pacstrap.
var packages = strings.Fields(`iana-etc filesystem linux-api-headers tzdata glibc libgcc libstdc++ gcc-libs
ncurses readline bash acl attr libcap coreutils zlib bzip2 xz zstd lz4 libxcrypt pam pambase
util-linux-libs util-linux e2fsprogs openssl libffi libtasn1 p11-kit ca-certificates-utils
ca-certificates-mozilla ca-certificates brotli libnghttp2 libpsl libssh2 krb5 curl gpgme
libarchive pacman-mirrorlist archlinux-keyring pacman sed grep gawk findutils tar gzip less
file diffutils procps-ng psmisc shadow kmod hwdata pciutils dbus systemd-libs systemd
systemd-sysvcompat iproute2 iputils kbd mkinitcpio-busybox mkinitcpio linux-firmware-whence
linux-firmware-amdgpu linux-firmware-intel linux-firmware-nvidia linux-firmware linux
amd-ucode intel-ucode btrfs-progs dosfstools cryptsetup tpm2-tss efibootmgr limine sbctl
snapper snap-pac networkmanager wpa_supplicant zram-generator sudo nano man-db python
osmium-keyring osmium-boot osmium-base`)

package plan

import (
	"strings"
	"testing"
)

func TestPartitionPath(t *testing.T) {
	tests := []struct {
		disk string
		n    int
		want string
	}{
		{"/dev/vda", 1, "/dev/vda1"},
		{"/dev/sda", 2, "/dev/sda2"},
		{"/dev/nvme0n1", 1, "/dev/nvme0n1p1"},
		{"/dev/mmcblk0", 2, "/dev/mmcblk0p2"},
		{"/dev/loop7", 2, "/dev/loop7p2"},
	}
	for _, tt := range tests {
		t.Run(tt.disk, func(t *testing.T) {
			if got := PartitionPath(tt.disk, tt.n); got != tt.want {
				t.Errorf("PartitionPath(%q, %d) = %q, want %q", tt.disk, tt.n, got, tt.want)
			}
		})
	}
}

func TestDevices(t *testing.T) {
	tests := []struct {
		name               string
		p                  Plan
		esp, rootPart, dev string
	}{
		{"encrypted nvme", Plan{Disk: "/dev/nvme0n1", Encrypt: true}, "/dev/nvme0n1p1", "/dev/nvme0n1p2", "/dev/mapper/root"},
		{"plain virtio", Plan{Disk: "/dev/vda"}, "/dev/vda1", "/dev/vda2", "/dev/vda2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.p.ESP(); got != tt.esp {
				t.Errorf("ESP = %q, want %q", got, tt.esp)
			}
			if got := tt.p.RootPartition(); got != tt.rootPart {
				t.Errorf("RootPartition = %q, want %q", got, tt.rootPart)
			}
			if got := tt.p.RootDevice(); got != tt.dev {
				t.Errorf("RootDevice = %q, want %q", got, tt.dev)
			}
		})
	}
}

func TestSfdiskScript(t *testing.T) {
	want := `label: gpt
size=1024MiB, type=C12A7328-F81F-11D2-BA4B-00A0C93EC93B, name="ESP"
type=4F68BCE3-E8CD-4DB1-96E7-FBCAF984B709, name="root"
`
	if got := SfdiskScript(); got != want {
		t.Errorf("SfdiskScript =\n%s\nwant\n%s", got, want)
	}
}

func TestSubvolumes(t *testing.T) {
	if Subvolumes[0].Name != "@" || Subvolumes[0].Mount != "/" {
		t.Fatal("@ must be the first subvolume and mounted at /")
	}
	seen := map[string]bool{}
	for _, s := range Subvolumes {
		if seen[s.Mount] {
			t.Errorf("mount point %s used twice", s.Mount)
		}
		seen[s.Mount] = true
	}
	for _, m := range []string{"/home", "/var/log", "/var/cache/pacman/pkg", "/.snapshots"} {
		if !seen[m] {
			t.Errorf("no subvolume for %s", m)
		}
	}
}

func TestFstab(t *testing.T) {
	got := Fstab("AAAA-BBBB", "1111-2222")
	for _, want := range []string{
		"UUID=1111-2222\t/\tbtrfs\tnoatime,compress=zstd:1,subvol=/@\t0\t0\n",
		"UUID=1111-2222\t/home\tbtrfs\tnoatime,compress=zstd:1,subvol=/@home\t0\t0\n",
		"UUID=1111-2222\t/.snapshots\tbtrfs\tnoatime,compress=zstd:1,subvol=/@snapshots\t0\t0\n",
		"UUID=AAAA-BBBB\t/boot\tvfat\tumask=0077,noatime\t0\t2\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("fstab missing %q:\n%s", want, got)
		}
	}
}

func TestCrypttab(t *testing.T) {
	got := CrypttabInitramfs("abcd")
	if !strings.Contains(got, "root\tUUID=abcd\tnone\ttpm2-device=auto,discard\n") {
		t.Errorf("crypttab = %q", got)
	}
}

func TestKernelCmdline(t *testing.T) {
	tests := []struct {
		name string
		p    Plan
		want string
	}{
		{"encrypted", Plan{Encrypt: true}, "root=/dev/mapper/root rootflags=subvol=/@ rw"},
		{"plain", Plan{}, "root=UUID=u rootflags=subvol=/@ rw"},
		{"extra", Plan{KernelCmdlineExtra: " console=ttyS0,115200 "}, "root=UUID=u rootflags=subvol=/@ rw console=ttyS0,115200"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.p.KernelCmdline("u"); got != tt.want {
				t.Errorf("KernelCmdline = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMkinitcpio(t *testing.T) {
	tests := []struct {
		name string
		p    Plan
		want string
	}{
		{"encrypted", Plan{Encrypt: true}, "HOOKS=(base systemd autodetect microcode modconf kms keyboard sd-vconsole block sd-encrypt filesystems fsck)\n"},
		{"plain", Plan{}, "HOOKS=(base systemd autodetect microcode modconf kms keyboard sd-vconsole block filesystems fsck)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.p.MkinitcpioConf(); !strings.HasSuffix(got, tt.want) {
				t.Errorf("MkinitcpioConf = %q, want suffix %q", got, tt.want)
			}
		})
	}
}

func TestSmallFiles(t *testing.T) {
	p := Plan{Hostname: "box", Keymap: "de-latin1"}
	tests := []struct {
		name, got, want string
	}{
		{"vconsole", p.VconsoleConf(), "KEYMAP=de-latin1\n"},
		{"locale.conf", p.LocaleConf(), "LANG=en_US.UTF-8\n"},
		{"locale.gen", p.LocaleGen(), "en_US.UTF-8 UTF-8\n"},
		{"locale.gen latin1", Plan{Locale: "de_DE"}.LocaleGen(), "de_DE ISO-8859-1\n"},
		{"hosts", p.Hosts(), "127.0.1.1\tbox.localdomain\tbox\n"},
		{"homed storage", HomedConf(), "DefaultStorage=luks\n"},
		{"homed fs", HomedConf(), "DefaultFileSystemType=btrfs\n"},
		{"firstboot discard", HomedFirstbootDropIn(), "--luks-discard=yes"},
		{"firstboot wheel", HomedFirstbootDropIn(), "--member-of=wheel"},
		{"firstboot reset", HomedFirstbootDropIn(), "ExecStart=\n"},
		{"sudoers", SudoersWheel(), "%wheel ALL=(ALL:ALL) ALL\n"},
		{"zram", ZramConf(), "[zram0]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.got, tt.want) {
				t.Errorf("%q does not contain %q", tt.got, tt.want)
			}
		})
	}
}

func TestLimine(t *testing.T) {
	got := DefaultLimineConfig("root=/dev/mapper/root rw").Render()
	want := `# Written by the Osmium installer.
timeout: 3

/Osmium
    protocol: linux
    path: boot():/vmlinuz-linux
    cmdline: root=/dev/mapper/root rw
    module_path: boot():/initramfs-linux.img

/Osmium (fallback initramfs)
    protocol: linux
    path: boot():/vmlinuz-linux
    cmdline: root=/dev/mapper/root rw
    module_path: boot():/initramfs-linux-fallback.img
`
	if got != want {
		t.Errorf("limine.conf =\n%s\nwant\n%s", got, want)
	}

	hashed := LimineConfig{TimeoutSeconds: 0, Entries: []LimineEntry{{
		Title:   "X",
		Kernel:  BootFile{Path: "/vmlinuz-linux", Hash: "abc"},
		Modules: []BootFile{{Path: "initramfs-linux.img", Hash: "def"}},
	}}}.Render()
	for _, w := range []string{"path: boot():/vmlinuz-linux#abc\n", "module_path: boot():/initramfs-linux.img#def\n"} {
		if !strings.Contains(hashed, w) {
			t.Errorf("hashed config missing %q:\n%s", w, hashed)
		}
	}
}

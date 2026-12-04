package install

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/matjam/osmium/installer/internal/plan"
)

const sampleKey = "fvthbbkj-rctfnrjr-ejihhjdb-ntvhvbjj-lukhudtd-iiekgrvd-chdbdhcf-dtufrcjk"

func TestExtractRecoveryKey(t *testing.T) {
	tests := []struct {
		name    string
		out     string
		want    string
		wantErr bool
	}{
		{"bare", sampleKey + "\n", sampleKey, false},
		{"with text", "A secret recovery key has been generated:\n\n    " + sampleKey + "\n\nPlease save it.", sampleKey, false},
		{"none", "nothing here", "", true},
		{"wrong alphabet", strings.ReplaceAll(sampleKey, "f", "a"), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExtractRecoveryKey([]byte(tt.out))
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("ExtractRecoveryKey = %q, %v; want %q, err %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestBootEntriesNamed(t *testing.T) {
	out := `BootCurrent: 0001
Timeout: 0 seconds
BootOrder: 0003,0001,0000,0004
Boot0000* UiApp	FvVol(7cb8bdc9-f8eb-4f34-aaea-3ee4af6516a1)/FvFile(462caa21-7614-4503-836e-8ab6f4662331)
Boot0001* UEFI QEMU DVD-ROM QM00003 	PciRoot(0x0)/Pci(0x1,0x1)/Ata(0,0,0){auto_created_boot_option}
Boot0003* Osmium	HD(1,GPT,c7a1...,0x800,0x200000)/\EFI\BOOT\BOOTX64.EFI
Boot0004  Osmium	HD(1,GPT,0000...,0x800,0x200000)/\EFI\BOOT\BOOTX64.EFI
Boot0005* Osmium Old	HD(1,GPT,1111...)
`
	got := BootEntriesNamed(out, "Osmium")
	if !slices.Equal(got, []string{"0003", "0004"}) {
		t.Errorf("BootEntriesNamed = %v", got)
	}
}

func TestHasTPM2(t *testing.T) {
	dir := t.TempDir()
	if HasTPM2(filepath.Join(dir, "missing")) {
		t.Error("missing dir reported a TPM")
	}
	os.MkdirAll(filepath.Join(dir, "tpm0"), 0o755)
	os.WriteFile(filepath.Join(dir, "tpm0", "tpm_version_major"), []byte("1\n"), 0o644)
	if HasTPM2(dir) {
		t.Error("TPM 1.2 reported as TPM2")
	}
	os.MkdirAll(filepath.Join(dir, "tpm1"), 0o755)
	os.WriteFile(filepath.Join(dir, "tpm1", "tpm_version_major"), []byte("2\n"), 0o644)
	if !HasTPM2(dir) {
		t.Error("TPM2 not found")
	}
}

// fakeEFIVars makes an efivarfs-like directory with the Secure Boot
// variables.
func fakeEFIVars(t *testing.T, secureBoot, setupMode bool) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, v bool) {
		b := []byte{6, 0, 0, 0, 0}
		if v {
			b[4] = 1
		}
		if err := os.WriteFile(filepath.Join(dir, name+"-8be4df61-93ca-11d2-aa0d-00e098032b8c"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("SecureBoot", secureBoot)
	write("SetupMode", setupMode)
	return dir
}

// fakeRunner records commands and fakes the outputs install reads.
type fakeRunner struct {
	target string
	cmds   []string
}

func (f *fakeRunner) record(name string, args []string) string {
	c := strings.Join(append([]string{name}, args...), " ")
	f.cmds = append(f.cmds, c)
	return c
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) error {
	f.record(name, args)
	if name == "pacstrap" {
		// pacstrap would install Limine and a machine-id.
		efi := filepath.Join(f.target, plan.LimineEFISource)
		os.MkdirAll(filepath.Dir(efi), 0o755)
		os.WriteFile(efi, []byte("MZ-limine"), 0o644)
		os.WriteFile(filepath.Join(f.target, "etc/machine-id"), []byte("abc\n"), 0o444)
	}
	return nil
}

func (f *fakeRunner) RunInput(_ context.Context, stdin string, name string, args ...string) error {
	f.record(name, args)
	f.cmds = append(f.cmds, "stdin:"+stdin)
	return nil
}

func (f *fakeRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	f.record(name, args)
	switch name {
	case "lsblk":
		return []byte("/dev/vda disk\n/dev/vda1 part\n/dev/vda2 part\n"), nil
	case "blkid":
		return []byte("uuid-of-" + filepath.Base(args[len(args)-1]) + "\n"), nil
	case "systemd-cryptenroll":
		return []byte(sampleKey + "\n"), nil
	}
	return nil, nil
}

func (f *fakeRunner) has(prefix string) bool {
	return slices.ContainsFunc(f.cmds, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func (f *fakeRunner) index(prefix string) int {
	return slices.IndexFunc(f.cmds, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func TestInstall(t *testing.T) {
	tests := []struct {
		name      string
		encrypt   bool
		setupMode bool
	}{
		{"tpm2 encrypted", true, false},
		{"no tpm plain", false, false},
		{"tpm2 encrypted, firmware in setup mode", true, true},
		{"no tpm plain, firmware in setup mode", false, true},
		{"tpm2 encrypted, setup mode, enrolment skipped", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, keyDir := t.TempDir(), t.TempDir()
			fr := &fakeRunner{target: target}
			in := New(fr, slog.New(slog.NewTextHandler(io.Discard, nil)), target, keyDir)
			in.BootTool = filepath.Join(t.TempDir(), "osmium-boot")
			os.WriteFile(in.BootTool, []byte("ELF-osmium-boot"), 0o755)
			in.EFIVars = fakeEFIVars(t, false, tt.setupMode)
			var steps []string
			in.Progress = func(s string) { steps = append(steps, s) }
			skip := strings.Contains(tt.name, "skipped")
			p := plan.Plan{Disk: "/dev/vda", Hostname: "box", Timezone: "Europe/London", Keymap: "us", Encrypt: tt.encrypt,
				SkipSecureBootEnroll: skip}
			enrolled := tt.setupMode && !skip

			res, err := in.Install(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			if len(steps) == 0 {
				t.Error("no progress reported")
			}

			// Old partitions are wiped before the disk, and the disk before partitioning.
			p1 := slices.Index(fr.cmds, "wipefs --all --force /dev/vda1")
			whole := slices.Index(fr.cmds, "wipefs --all --force /dev/vda")
			if p1 < 0 || whole < 0 || p1 > whole {
				t.Error("partitions not wiped before disk")
			}
			if fr.index("wipefs") > fr.index("sfdisk") {
				t.Error("sfdisk ran before wipefs")
			}

			if tt.encrypt {
				if res.RecoveryKey != sampleKey || !res.Encrypted {
					t.Errorf("result = %+v", res)
				}
				for _, c := range []string{
					"cryptsetup luksFormat --type luks2",
					"systemd-cryptenroll --unlock-key-file=",
					"cryptsetup luksRemoveKey --batch-mode /dev/vda2",
					"mkfs.btrfs --force --label osmium /dev/mapper/root",
					"cryptsetup close root",
				} {
					if !fr.has(c) {
						t.Errorf("missing command %q", c)
					}
				}
				// Sealed to PCR 7 normally; to no PCRs, with the reseal
				// marker, when Secure Boot keys were enrolled (PCR 7 at
				// first boot differs from now).
				wantSeal := "--tpm2-device=auto --tpm2-pcrs=7 /dev/vda2"
				if enrolled {
					wantSeal = "--tpm2-device=auto --tpm2-pcrs= /dev/vda2"
				}
				seal := slices.IndexFunc(fr.cmds, func(c string) bool { return strings.HasSuffix(c, wantSeal) })
				if seal < 0 {
					t.Errorf("TPM2 not enrolled with %q", wantSeal)
				}
				if fr.index("cryptsetup luksRemoveKey") < seal {
					t.Error("temporary key removed before TPM2 enrolment")
				}
				if enrolled && seal < fr.index("arch-chroot "+target+" /usr/local/bin/osmium-boot enroll-keys") {
					t.Error("TPM2 sealed before the Secure Boot keys were enrolled")
				}
				marker, err := os.ReadFile(filepath.Join(target, "var/lib/osmium/tpm-reseal-pending"))
				if enrolled && (err != nil || strings.TrimSpace(string(marker)) != "/dev/disk/by-uuid/uuid-of-vda2") {
					t.Errorf("reseal marker = %q, %v", marker, err)
				}
				if !enrolled && err == nil {
					t.Error("reseal marker written without Secure Boot enrolment")
				}
				if res.SecureBoot.Enrolled != enrolled || !res.SecureBoot.Capable {
					t.Errorf("secure boot result = %+v", res.SecureBoot)
				}
				ct, err := os.ReadFile(filepath.Join(target, "etc/crypttab.initramfs"))
				if err != nil || !strings.Contains(string(ct), "UUID=uuid-of-vda2") {
					t.Errorf("crypttab.initramfs = %q, %v", ct, err)
				}
			} else {
				if res.RecoveryKey != "" || res.Encrypted {
					t.Errorf("result = %+v", res)
				}
				if fr.has("cryptsetup") || fr.has("systemd-cryptenroll") {
					t.Error("LUKS used without a TPM")
				}
				if !fr.has("mkfs.btrfs --force --label osmium /dev/vda2") {
					t.Error("btrfs not on the raw partition")
				}
				if _, err := os.Stat(filepath.Join(target, "etc/crypttab.initramfs")); err == nil {
					t.Error("crypttab.initramfs written without encryption")
				}
			}

			// No key file is left behind.
			if left, _ := os.ReadDir(keyDir); len(left) != 0 {
				t.Errorf("files left in key dir: %v", left)
			}
			// mkinitcpio config exists before pacstrap builds the initramfs.
			mk, err := os.ReadFile(filepath.Join(target, "etc/mkinitcpio.conf.d/osmium.conf"))
			if err != nil || strings.Contains(string(mk), "sd-encrypt") != tt.encrypt {
				t.Errorf("mkinitcpio conf = %q, %v", mk, err)
			}
			if _, err := os.Stat(filepath.Join(target, "etc/machine-id")); !os.IsNotExist(err) {
				t.Error("machine-id not removed")
			}
			// Secure Boot: keys and signed Limine always, enrolment only
			// in Setup Mode, and never with the TPM step of enroll-keys.
			if !fr.has("arch-chroot " + target + " /usr/local/bin/osmium-boot setup") {
				t.Error("osmium-boot setup not run")
			}
			enroll := "arch-chroot " + target + " /usr/local/bin/osmium-boot enroll-keys --no-reseal"
			if fr.has(enroll) != enrolled {
				t.Errorf("enroll-keys run = %v, want %v", fr.has(enroll), enrolled)
			}
			if b, err := os.ReadFile(filepath.Join(target, "usr/local/bin/osmium-boot")); err != nil || string(b) != "ELF-osmium-boot" {
				t.Errorf("osmium-boot not copied: %q, %v", b, err)
			}
			if !fr.has("efibootmgr --quiet --create --disk /dev/vda --part 1 --label Osmium --loader \\EFI\\limine\\BOOTX64.EFI") {
				t.Errorf("firmware boot entry not created for EFI/limine: %v", fr.cmds)
			}
			for _, f := range plan.BootChainFiles() {
				st, err := os.Lstat(filepath.Join(target, f.Path))
				if err != nil {
					t.Errorf("boot chain file %s: %v", f.Path, err)
					continue
				}
				if f.Symlink != "" {
					if dst, _ := os.Readlink(filepath.Join(target, f.Path)); dst != f.Symlink {
						t.Errorf("%s -> %q, want %q", f.Path, dst, f.Symlink)
					}
				} else if st.Mode().Perm() != os.FileMode(f.Mode) {
					t.Errorf("%s mode %v, want %o", f.Path, st.Mode().Perm(), f.Mode)
				}
			}

			// Snapper, and the first snapshot after everything else.
			if b, err := os.ReadFile(filepath.Join(target, "etc/snapper/configs/root")); err != nil || !strings.Contains(string(b), `SUBVOLUME="/"`) {
				t.Errorf("snapper config = %q, %v", b, err)
			}
			if b, err := os.ReadFile(filepath.Join(target, "etc/conf.d/snapper")); err != nil || !strings.Contains(string(b), `SNAPPER_CONFIGS="root"`) {
				t.Errorf("snapper conf.d = %q, %v", b, err)
			}
			if st, err := os.Stat(filepath.Join(target, ".snapshots")); err != nil || st.Mode().Perm() != 0o750 {
				t.Errorf("/.snapshots = %v, %v", st, err)
			}
			snap := fr.index("arch-chroot " + target + " snapper --no-dbus -c root create")
			if snap < 0 || snap < fr.index("cryptsetup luksRemoveKey") || snap > fr.index("umount --recursive") {
				t.Error("first snapshot not taken at the end of the install")
			}
			if b, err := os.ReadFile(filepath.Join(target, "etc/pacman.d/mirrorlist")); err != nil || string(b) != plan.Mirrorlist() {
				t.Errorf("mirrorlist = %q, %v", b, err)
			}

			lc, err := os.ReadFile(filepath.Join(target, "boot/limine.conf"))
			if err != nil {
				t.Fatal(err)
			}
			wantRoot := "root=UUID=uuid-of-vda2"
			if tt.encrypt {
				wantRoot = "root=/dev/mapper/root"
			}
			if !strings.Contains(string(lc), "cmdline: "+wantRoot+" rootflags=subvol=/@ rw") {
				t.Errorf("limine.conf:\n%s", lc)
			}
			if lt, err := os.Readlink(filepath.Join(target, "etc/localtime")); err != nil || lt != "/usr/share/zoneinfo/Europe/London" {
				t.Errorf("localtime = %q, %v", lt, err)
			}
			if st, err := os.Stat(filepath.Join(target, "etc/sudoers.d/10-osmium-wheel")); err != nil || st.Mode().Perm() != 0o440 {
				t.Errorf("sudoers drop-in mode = %v, %v", st, err)
			}
			for _, c := range []string{"systemctl --root=" + target + " enable", "systemctl --root=" + target + " mask systemd-firstboot.service", "arch-chroot " + target + " locale-gen"} {
				if !fr.has(c) {
					t.Errorf("missing command %q", c)
				}
			}
			if !fr.has("pacstrap -K " + target + " base linux") {
				t.Error("pacstrap not run")
			}
			if fr.index("pacstrap") > fr.index("arch-chroot") {
				t.Error("chroot before pacstrap")
			}
		})
	}
}

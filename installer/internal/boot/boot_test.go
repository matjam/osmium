package boot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/matjam/osmium/installer/internal/plan"
)

func fakeHash(path string) (string, error) {
	if strings.Contains(path, "missing") {
		return "", os.ErrNotExist
	}
	return "h(" + path + ")", nil
}

func TestRehash(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr error
	}{
		{
			name: "adds hashes",
			in:   "timeout: 3\n\n/Osmium\n    protocol: linux\n    path: boot():/vmlinuz-linux\n    cmdline: root=/dev/mapper/root rw\n    module_path: boot():/initramfs-linux.img\n",
			want: "timeout: 3\n\n/Osmium\n    protocol: linux\n    path: boot():/vmlinuz-linux#h(vmlinuz-linux)\n    cmdline: root=/dev/mapper/root rw\n    module_path: boot():/initramfs-linux.img#h(initramfs-linux.img)\n",
		},
		{
			name: "replaces stale hashes",
			in:   "  path: boot():/vmlinuz-linux#0123abcd\n",
			want: "  path: boot():/vmlinuz-linux#h(vmlinuz-linux)\n",
		},
		{
			name: "keeps compression prefix and nested paths",
			in:   "\tmodule_path: $boot():/snap/12/initramfs.img.gz\n",
			want: "\tmodule_path: $boot():/snap/12/initramfs.img.gz#h(snap/12/initramfs.img.gz)\n",
		},
		{
			name: "leaves comments, cmdline and other options alone",
			in:   "# path: boot():/old\ncmdline: a#b path: boot():/x\nwallpaper_style: centered\n",
			want: "# path: boot():/old\ncmdline: a#b path: boot():/x\nwallpaper_style: centered\n",
		},
		{
			name: "no trailing newline",
			in:   "kernel_path:boot():/k",
			want: "kernel_path: boot():/k#h(k)",
		},
		{
			name: "upper-case key",
			in:   "PATH: boot():/k\n",
			want: "PATH: boot():/k#h(k)\n",
		},
		{name: "other volume", in: "path: uuid(1234):/k\n", wantErr: ErrUnsupportedPath},
		{name: "boot partition number", in: "path: boot(2):/k\n", wantErr: ErrUnsupportedPath},
		{name: "macro", in: "path: boot():/${KERNEL}\n", wantErr: ErrUnsupportedPath},
		{name: "missing file", in: "path: boot():/missing\n", wantErr: os.ErrNotExist},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Rehash(tt.in, fakeHash)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Rehash:\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestRehashRenderedConfig(t *testing.T) {
	conf := plan.DefaultLimineConfig("root=/dev/mapper/root rw").Render()
	got, err := Rehash(conf, fakeHash)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"path: boot():/vmlinuz-linux#h(vmlinuz-linux)\n",
		"module_path: boot():/initramfs-linux.img#h(initramfs-linux.img)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	again, err := Rehash(got, fakeHash)
	if err != nil || again != got {
		t.Errorf("Rehash is not idempotent: %v\n%s", err, again)
	}
}

func TestHashFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("abc"), 0o644)
	got, err := HashFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// b2sum of "abc" (BLAKE2b-512, RFC 7693 test vector).
	const want = "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d17d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923"
	if got != want || HashBytes([]byte("abc")) != want {
		t.Errorf("HashFile = %s", got)
	}
}

func writeVars(t *testing.T, dir string, vars map[string]byte) {
	t.Helper()
	for name, v := range vars {
		if err := os.WriteFile(filepath.Join(dir, name+"-"+globalVariableGUID), []byte{6, 0, 0, 0, v}, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadFirmware(t *testing.T) {
	tests := []struct {
		name string
		vars map[string]byte
		dir  bool
		want Firmware
	}{
		{"no uefi", nil, false, Firmware{}},
		{"no secure boot support", map[string]byte{}, true, Firmware{UEFI: true}},
		{"setup mode", map[string]byte{"SecureBoot": 0, "SetupMode": 1}, true, Firmware{UEFI: true, SecureBootCapable: true, SetupMode: true}},
		{"user mode, off", map[string]byte{"SecureBoot": 0, "SetupMode": 0}, true, Firmware{UEFI: true, SecureBootCapable: true}},
		{"on", map[string]byte{"SecureBoot": 1, "SetupMode": 0}, true, Firmware{UEFI: true, SecureBootCapable: true, SecureBoot: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "efivars")
			if tt.dir {
				os.Mkdir(dir, 0o755)
				writeVars(t, dir, tt.vars)
			}
			got, err := ReadFirmware(dir)
			if err != nil || got != tt.want {
				t.Errorf("ReadFirmware = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestLUKSDeviceFromCrypttab(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "crypttab")
	os.WriteFile(p, []byte("# Written by the Osmium installer.\n#root UUID=old none\nswap /dev/sdb2 none\nroot\tUUID=1234-abcd\tnone\ttpm2-device=auto,discard\n"), 0o644)
	got, err := LUKSDeviceFromCrypttab(p, "root")
	if err != nil || got != "/dev/disk/by-uuid/1234-abcd" {
		t.Errorf("got %q, %v", got, err)
	}
	got, err = LUKSDeviceFromCrypttab(filepath.Join(dir, "none"), "root")
	if err != nil || got != "" {
		t.Errorf("missing crypttab: got %q, %v", got, err)
	}
}

func TestHasTPM2Slot(t *testing.T) {
	if !HasTPM2Slot([]byte("SLOT TYPE    \n   0 recovery\n   1 tpm2\n")) {
		t.Error("tpm2 slot not found")
	}
	if HasTPM2Slot([]byte("SLOT TYPE\n   0 recovery\n   1 password\n")) {
		t.Error("tpm2 slot found where there is none")
	}
}

// fakeRunner records commands; fail makes commands with that prefix fail.
type fakeRunner struct {
	cmds  []string
	fail  string
	slots string
}

var errFake = errors.New("fake failure")

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) error {
	c := strings.Join(append([]string{name}, args...), " ")
	f.cmds = append(f.cmds, c)
	if f.fail != "" && strings.HasPrefix(c, f.fail) {
		return errFake
	}
	if name == "limine" || name == "sbctl" && args[0] == "sign" {
		// Mark the file the way enroll-config and signing change it.
		file := args[len(args)-1]
		if name == "limine" {
			file = args[len(args)-2]
		}
		b, _ := os.ReadFile(file)
		os.WriteFile(file, append(b, "+"+name...), 0o644)
	}
	return nil
}

func (f *fakeRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	f.cmds = append(f.cmds, strings.Join(append([]string{name}, args...), " "))
	if name == "systemd-cryptenroll" {
		return []byte(f.slots), nil
	}
	return nil, nil
}

func (f *fakeRunner) has(c string) bool { return slices.Contains(f.cmds, c) }

func newTestTool(t *testing.T, fr *fakeRunner, keys bool) *Tool {
	t.Helper()
	root := t.TempDir()
	tool := New(fr, slog.New(slog.NewTextHandler(io.Discard, nil)), io.Discard)
	tool.Root = root
	tool.EFIVars = filepath.Join(root, "efivars")
	os.Mkdir(tool.EFIVars, 0o755)
	tool.sbctlKeys = func(context.Context) (bool, error) { return keys, nil }
	return tool
}

func TestUpdate(t *testing.T) {
	for _, keys := range []bool{true, false} {
		t.Run(map[bool]string{true: "signed", false: "unsigned"}[keys], func(t *testing.T) {
			fr := &fakeRunner{}
			tool := newTestTool(t, fr, keys)
			esp := filepath.Join(tool.Root, "boot")
			os.MkdirAll(esp, 0o755)
			os.WriteFile(filepath.Join(esp, "vmlinuz-linux"), []byte("kernel"), 0o644)
			os.WriteFile(filepath.Join(esp, "initramfs-linux.img"), []byte("initramfs"), 0o644)
			conf := plan.DefaultLimineConfig("rw").Render()
			os.WriteFile(filepath.Join(esp, "limine.conf"), []byte(conf), 0o644)
			src := filepath.Join(tool.Root, plan.LimineEFISource)
			os.MkdirAll(filepath.Dir(src), 0o755)
			os.WriteFile(src, []byte("MZ"), 0o644)

			if err := tool.Update(context.Background()); err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(filepath.Join(esp, "limine.conf"))
			for _, want := range []string{
				"path: boot():/vmlinuz-linux#" + HashBytes([]byte("kernel")) + "\n",
				"module_path: boot():/initramfs-linux.img#" + HashBytes([]byte("initramfs")) + "\n",
			} {
				if !strings.Contains(string(got), want) {
					t.Errorf("limine.conf lacks %q:\n%s", want, got)
				}
			}
			confHash := HashBytes(got)
			for _, rel := range plan.LimineEFIPaths {
				dst := filepath.Join(esp, rel)
				if !fr.has("limine enroll-config --quiet " + dst + ".new " + confHash) {
					t.Errorf("config hash not enrolled into %s: %v", rel, fr.cmds)
				}
				if fr.has("sbctl sign "+dst+".new") != keys {
					t.Errorf("signed %s = %v, want %v", rel, !keys, keys)
				}
				b, err := os.ReadFile(dst)
				want := "MZ+limine"
				if keys {
					want += "+sbctl"
				}
				if err != nil || string(b) != want {
					t.Errorf("%s = %q, %v; want %q", rel, b, err, want)
				}
				if _, err := os.Stat(dst + ".new"); err == nil {
					t.Errorf("%s.new left behind", rel)
				}
			}

			// A changed initramfs gets a new hash and a new enrolment.
			os.WriteFile(filepath.Join(esp, "initramfs-linux.img"), []byte("initramfs 2"), 0o644)
			fr.cmds = nil
			if err := tool.Update(context.Background()); err != nil {
				t.Fatal(err)
			}
			got2, _ := os.ReadFile(filepath.Join(esp, "limine.conf"))
			if !strings.Contains(string(got2), "#"+HashBytes([]byte("initramfs 2"))+"\n") {
				t.Errorf("initramfs hash not refreshed:\n%s", got2)
			}
			if !fr.has("limine enroll-config --quiet " + filepath.Join(esp, plan.LimineEFIPaths[0]) + ".new " + HashBytes(got2)) {
				t.Errorf("new config hash not enrolled: %v", fr.cmds)
			}
		})
	}
}

func TestUpdateFailsWithoutTouchingLimine(t *testing.T) {
	fr := &fakeRunner{}
	tool := newTestTool(t, fr, true)
	esp := filepath.Join(tool.Root, "boot")
	os.MkdirAll(esp, 0o755)
	os.WriteFile(filepath.Join(esp, "limine.conf"), []byte("path: boot():/vmlinuz-linux\n"), 0o644)
	if err := tool.Update(context.Background()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want not-exist", err)
	}
	if len(fr.cmds) != 0 {
		t.Errorf("commands run despite the failure: %v", fr.cmds)
	}
}

func TestSbctlInstalled(t *testing.T) {
	tool := newTestTool(t, &fakeRunner{}, false)
	if ok, err := tool.sbctlInstalled(context.Background()); ok || err != nil {
		t.Errorf("no keys: %v, %v", ok, err)
	}
	key := filepath.Join(tool.Root, "var/lib/sbctl/keys/db/db.key")
	os.MkdirAll(filepath.Dir(key), 0o700)
	os.WriteFile(key, []byte("key"), 0o600)
	if ok, err := tool.sbctlInstalled(context.Background()); !ok || err != nil {
		t.Errorf("keys: %v, %v", ok, err)
	}
}

func TestSetupCreatesKeysOnce(t *testing.T) {
	for _, keys := range []bool{false, true} {
		fr := &fakeRunner{}
		tool := newTestTool(t, fr, keys)
		_ = tool.Setup(context.Background()) // Update fails: no limine.conf
		if fr.has("sbctl create-keys") == keys {
			t.Errorf("keys=%v: create-keys run = %v", keys, !keys)
		}
	}
}

func TestEnrollKeys(t *testing.T) {
	const dev = "/dev/disk/by-uuid/1234"
	tests := []struct {
		name       string
		vars       map[string]byte
		crypttab   bool
		slots      string
		reseal     bool
		fail       string
		wantErr    error
		wantCmds   []string
		wantNot    []string
		wantMarker bool
	}{
		{
			name: "not setup mode", vars: map[string]byte{"SecureBoot": 0, "SetupMode": 0},
			wantErr: ErrNotSetupMode, wantNot: []string{"sbctl enroll-keys --microsoft"},
		},
		{
			name: "no secure boot", vars: map[string]byte{},
			wantErr: ErrNoSecureBoot, wantNot: []string{"sbctl enroll-keys --microsoft"},
		},
		{
			name: "installer: keys only", vars: map[string]byte{"SecureBoot": 0, "SetupMode": 1},
			crypttab: true, slots: "1 tpm2\n",
			wantCmds: []string{"sbctl enroll-keys --microsoft"},
			wantNot:  []string{"systemd-cryptenroll " + dev},
		},
		{
			name: "tpm root: provisional slot before enrolment", vars: map[string]byte{"SecureBoot": 0, "SetupMode": 1},
			crypttab: true, slots: "0 recovery\n1 tpm2\n", reseal: true,
			wantCmds: []string{
				"systemd-cryptenroll --unlock-tpm2-device=auto --wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs= " + dev,
				"sbctl enroll-keys --microsoft",
			},
			wantMarker: true,
		},
		{
			name: "plain root", vars: map[string]byte{"SecureBoot": 0, "SetupMode": 1}, reseal: true,
			wantCmds: []string{"sbctl enroll-keys --microsoft"},
		},
		{
			name: "enrolment fails: slot back on PCR 7", vars: map[string]byte{"SecureBoot": 0, "SetupMode": 1},
			crypttab: true, slots: "1 tpm2\n", reseal: true, fail: "sbctl enroll-keys", wantErr: errFake,
			wantCmds: []string{
				"systemd-cryptenroll --unlock-tpm2-device=auto --wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs= " + dev,
				"sbctl enroll-keys --microsoft",
				"systemd-cryptenroll --unlock-tpm2-device=auto --wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs=7 " + dev,
			},
		},
		{
			name: "provisional seal fails: firmware untouched", vars: map[string]byte{"SecureBoot": 0, "SetupMode": 1},
			crypttab: true, slots: "1 tpm2\n", reseal: true, fail: "systemd-cryptenroll --unlock", wantErr: errFake,
			wantNot: []string{"sbctl enroll-keys --microsoft"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fr := &fakeRunner{fail: tt.fail, slots: tt.slots}
			tool := newTestTool(t, fr, true)
			writeVars(t, tool.EFIVars, tt.vars)
			if tt.crypttab {
				os.MkdirAll(filepath.Join(tool.Root, "etc"), 0o755)
				os.WriteFile(filepath.Join(tool.Root, "etc/crypttab"), []byte("root UUID=1234 none tpm2-device=auto,discard,x-initrd.attach\n"), 0o644)
			}
			pending, err := tool.EnrollKeys(context.Background(), tt.reseal)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			// wantCmds must appear in order.
			last := -1
			for _, c := range tt.wantCmds {
				i := slices.Index(fr.cmds, c)
				if i <= last {
					t.Errorf("command %q missing or out of order in %v", c, fr.cmds)
				}
				last = i
			}
			for _, c := range tt.wantNot {
				if fr.has(c) {
					t.Errorf("unexpected command %q", c)
				}
			}
			_, merr := os.Stat(filepath.Join(tool.Root, ResealMarker))
			if (merr == nil) != tt.wantMarker || pending != tt.wantMarker {
				t.Errorf("marker exists = %v, pending = %v; want %v", merr == nil, pending, tt.wantMarker)
			}
		})
	}
}

func TestResealTPM(t *testing.T) {
	const dev = "/dev/disk/by-uuid/1234"
	reseal := "systemd-cryptenroll --unlock-tpm2-device=auto --wipe-slot=tpm2 --tpm2-device=auto --tpm2-pcrs=7 " + dev
	tests := []struct {
		name       string
		marker     bool
		secureBoot byte
		fail       string
		wantErr    bool
		wantReseal bool
		wantMarker bool
		wantMotd   bool
	}{
		{name: "nothing pending"},
		{name: "secure boot on", marker: true, secureBoot: 1, wantReseal: true},
		{name: "secure boot still off", marker: true, wantMarker: true, wantMotd: true},
		{name: "reseal fails", marker: true, secureBoot: 1, fail: "systemd-cryptenroll", wantErr: true, wantReseal: true, wantMarker: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fr := &fakeRunner{fail: tt.fail}
			tool := newTestTool(t, fr, true)
			writeVars(t, tool.EFIVars, map[string]byte{"SecureBoot": tt.secureBoot, "SetupMode": 0})
			if tt.marker {
				if err := tool.WriteResealMarker(dev); err != nil {
					t.Fatal(err)
				}
			}
			err := tool.ResealTPM(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if fr.has(reseal) != tt.wantReseal {
				t.Errorf("resealed = %v, want %v (%v)", !tt.wantReseal, tt.wantReseal, fr.cmds)
			}
			if _, err := os.Stat(filepath.Join(tool.Root, ResealMarker)); (err == nil) != tt.wantMarker {
				t.Errorf("marker exists = %v, want %v", err == nil, tt.wantMarker)
			}
			if _, err := os.Stat(filepath.Join(tool.Root, motdWarning)); (err == nil) != tt.wantMotd {
				t.Errorf("motd warning exists = %v, want %v", err == nil, tt.wantMotd)
			}
		})
	}
}

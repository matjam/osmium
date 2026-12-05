package boot

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/matjam/osmium/installer/internal/plan"
)

// fakeBzImage returns bytes with a boot protocol header naming version,
// padded to size.
func fakeBzImage(version string, size int) []byte {
	b := make([]byte, max(size, 0x400))
	copy(b[0x202:], "HdrS")
	binary.LittleEndian.PutUint16(b[0x20E:], 0x100)
	copy(b[0x300:], version+" (linux@archlinux) #1 SMP PREEMPT_DYNAMIC\x00")
	return b
}

func TestKernelVersion(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name    string
		content []byte
		want    string
	}{
		{"bzImage", fakeBzImage("6.17.9-arch1-1", 0), "6.17.9-arch1-1"},
		{"signed bzImage", append(fakeBzImage("6.17.9-arch1-1", 0), "signature"...), "6.17.9-arch1-1"},
		{"no header", make([]byte, 0x400), ""},
		{"short", []byte("MZ"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(dir, tt.name)
			os.WriteFile(p, tt.content, 0o644)
			got, err := KernelVersion(p)
			if got != tt.want || (tt.want == "") != errors.Is(err, ErrNotBzImage) {
				t.Errorf("KernelVersion = %q, %v", got, err)
			}
		})
	}
}

func TestLoadBootConfig(t *testing.T) {
	tests := []struct {
		name       string
		share, etc string
		want       BootConfig
		wantErr    bool
	}{
		{"defaults", "", "", DefaultBootConfig, false},
		{"packaged", "SNAPSHOT_ENTRIES=5\nSNAPSHOT_ESP_BUDGET_MIB=512\n", "", BootConfig{5, 512}, false},
		{"admin override", "SNAPSHOT_ENTRIES=5\n", "# local\nSNAPSHOT_ENTRIES = \"2\"\n", BootConfig{2, 512}, false},
		{"off", "", "SNAPSHOT_ENTRIES=0\n", BootConfig{0, 512}, false},
		{"bad number", "", "SNAPSHOT_ENTRIES=many\n", BootConfig{}, true},
		{"negative", "", "SNAPSHOT_ESP_BUDGET_MIB=-1\n", BootConfig{}, true},
		{"unknown key", "", "SNAPSHOTS=1\n", BootConfig{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, s := range map[string]string{BootConfigFiles[0]: tt.share, BootConfigFiles[1]: tt.etc} {
				if s == "" {
					continue
				}
				os.MkdirAll(filepath.Join(root, filepath.Dir(rel)), 0o755)
				os.WriteFile(filepath.Join(root, rel), []byte(s), 0o644)
			}
			got, err := LoadBootConfig(root)
			if (err != nil) != tt.wantErr || (!tt.wantErr && got != tt.want) {
				t.Errorf("LoadBootConfig = %+v, %v", got, err)
			}
		})
	}
}

func TestShippedBootConfigIsTheDefault(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "packages", "osmium-boot", "root", "usr", "share", "osmium", "boot.conf"))
	if err != nil {
		t.Fatal(err)
	}
	var c BootConfig
	if err := parseBootConfig(string(b), &c); err != nil || c != DefaultBootConfig {
		t.Errorf("packaged boot.conf = %+v, %v; want %+v", c, err, DefaultBootConfig)
	}
}

// makeSnapshot creates snapshot n under root/.snapshots with a stock
// kernel of the given version (none if version is "").
func makeSnapshot(t *testing.T, root string, n int, typ, desc, version string) {
	t.Helper()
	dir := filepath.Join(root, ".snapshots", fmt.Sprint(n))
	snap := filepath.Join(dir, "snapshot")
	os.MkdirAll(snap, 0o755)
	info := fmt.Sprintf("<?xml version=\"1.0\"?>\n<snapshot>\n  <type>%s</type>\n  <num>%d</num>\n  <date>2026-12-0%d 10:3%d:00</date>\n  <description>%s</description>\n  <cleanup>number</cleanup>\n</snapshot>\n", typ, n, n%9+1, n%10, desc)
	os.WriteFile(filepath.Join(dir, "info.xml"), []byte(info), 0o644)
	if version != "" {
		mod := filepath.Join(snap, "usr/lib/modules", version)
		os.MkdirAll(mod, 0o755)
		os.WriteFile(filepath.Join(mod, "pkgbase"), []byte("linux\n"), 0o644)
		os.WriteFile(filepath.Join(mod, "vmlinuz"), fakeBzImage(version, 4096), 0o644)
	}
}

func TestListSnapshots(t *testing.T) {
	root := t.TempDir()
	makeSnapshot(t, root, 1, "single", "Fresh install", "6.1-arch1-1")
	makeSnapshot(t, root, 3, "post", "pacman -S linux", "6.2-arch1-1")
	makeSnapshot(t, root, 2, "pre", "pacman -S linux", "6.1-arch1-1")
	os.MkdirAll(filepath.Join(root, ".snapshots", "4"), 0o755) // being created: no info.xml
	got, err := ListSnapshots(filepath.Join(root, ".snapshots"))
	if err != nil {
		t.Fatal(err)
	}
	var nums []int
	for _, s := range got {
		nums = append(nums, s.Number)
	}
	if !slices.Equal(nums, []int{3, 2, 1}) {
		t.Errorf("snapshots = %v", nums)
	}
	if got[0].Type != "post" || got[0].Description != "pacman -S linux" ||
		!got[0].Date.Equal(time.Date(2026, 12, 4, 10, 33, 0, 0, time.UTC)) {
		t.Errorf("snapshot 3 = %+v", got[0])
	}
	if s, err := ListSnapshots(filepath.Join(root, "none")); err != nil || s != nil {
		t.Errorf("missing dir = %v, %v", s, err)
	}
}

func TestSnapshotTitle(t *testing.T) {
	e := SnapshotEntry{Snapshot: Snapshot{Number: 12, Type: "post", Date: time.Date(2026, 12, 4, 10, 31, 0, 0, time.UTC),
		Description: "pacman -U /var/cache/pacman/pkg/x#1.pkg"}}
	if got := e.Title(); got != "12  2026-12-04 10:31  post  pacman -U var cache pacman pkg x 1.pkg" {
		t.Errorf("title = %q", got)
	}
	e = SnapshotEntry{Snapshot: Snapshot{Number: 1, Type: "single", Description: "Fresh install"}}
	if got := e.Title(); got != "1  Fresh install" {
		t.Errorf("title = %q", got)
	}
}

func TestSnapshotCmdline(t *testing.T) {
	tests := []struct {
		name, main, want string
	}{
		{"encrypted", "root=/dev/mapper/root rootflags=subvol=/@ rw console=ttyS0",
			"root=/dev/mapper/root rootflags=subvol=/@snapshots/7/snapshot rw console=ttyS0 systemd.volatile=overlay systemd.mask=systemd-remount-fs.service"},
		{"other rootflags kept", "root=UUID=x rootflags=compress=zstd,subvolid=256 rw",
			"root=UUID=x rootflags=compress=zstd,subvol=/@snapshots/7/snapshot rw systemd.volatile=overlay systemd.mask=systemd-remount-fs.service"},
		{"no rootflags", "root=UUID=x rw", "root=UUID=x rw rootflags=subvol=/@snapshots/7/snapshot systemd.volatile=overlay systemd.mask=systemd-remount-fs.service"},
		{"quiet boot kept", "root=/dev/mapper/root rootflags=subvol=/@ rw quiet splash loglevel=3 rd.udev.log_level=3 console=ttyS0",
			"root=/dev/mapper/root rootflags=subvol=/@snapshots/7/snapshot rw quiet splash loglevel=3 rd.udev.log_level=3 console=ttyS0 " +
				"systemd.volatile=overlay systemd.mask=systemd-remount-fs.service"},
		{"volatile not doubled", "root=UUID=x systemd.volatile=state", "root=UUID=x rootflags=subvol=/@snapshots/7/snapshot systemd.volatile=overlay systemd.mask=systemd-remount-fs.service"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SnapshotCmdline(tt.main, 7); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestBlockRoundTrip(t *testing.T) {
	// The installer's own command line, quiet-boot parameters included.
	cmdline := plan.Plan{Encrypt: true}.KernelCmdline("x")
	conf := plan.DefaultLimineConfig(cmdline).Render()
	main, ok := MainCmdline(conf)
	if !ok || main != cmdline {
		t.Fatalf("MainCmdline = %q, %v", main, ok)
	}
	entries := []SnapshotEntry{
		{Snapshot: Snapshot{Number: 2, Type: "post", Description: "pacman -S linux"}, Kernel: "osmium/snapshots/vmlinuz-a", Initramfs: "osmium/snapshots/initramfs-a.img"},
		{Snapshot: Snapshot{Number: 1, Type: "single", Description: "Fresh install"}, Kernel: "osmium/snapshots/vmlinuz-a", Initramfs: "osmium/snapshots/initramfs-a.img"},
	}
	block := SnapshotBlock(entries, main)
	withBlock := ReplaceSnapshotBlock(conf, block)
	if !strings.HasPrefix(withBlock, conf) || !strings.HasSuffix(withBlock, block) || countEntries(withBlock) != 2 {
		t.Errorf("conf with block:\n%s", withBlock)
	}
	if !strings.Contains(withBlock, "//2  post  pacman -S linux\n    protocol: linux\n    path: boot():/osmium/snapshots/vmlinuz-a\n"+
		"    cmdline: root=/dev/mapper/root rootflags=subvol=/@snapshots/2/snapshot rw quiet splash loglevel=3 rd.udev.log_level=3 "+
		"systemd.volatile=overlay systemd.mask=systemd-remount-fs.service\n") {
		t.Errorf("entry 2 not rendered as expected:\n%s", withBlock)
	}
	// Idempotent, the main cmdline is still the main entry's, and a hand
	// edit after the block survives a regeneration.
	if again := ReplaceSnapshotBlock(withBlock, block); again != withBlock {
		t.Errorf("not idempotent:\n%s", again)
	}
	if m, _ := MainCmdline(withBlock); m != main {
		t.Errorf("MainCmdline with block = %q", m)
	}
	edited := withBlock + "\n/Other\n    protocol: efi\n    path: boot():/EFI/x.efi\n"
	regen := ReplaceSnapshotBlock(edited, SnapshotBlock(entries[:1], main))
	if !strings.Contains(regen, "/Other\n") || countEntries(regen) != 1 {
		t.Errorf("regenerated:\n%s", regen)
	}
	// No entries: the block goes, the rest stays as it was.
	if gone := ReplaceSnapshotBlock(withBlock, ""); gone != conf {
		t.Errorf("removed:\n%q\nwant\n%q", gone, conf)
	}
	if same := ReplaceSnapshotBlock(conf, ""); same != conf {
		t.Errorf("no block, nothing to remove: %q", same)
	}
	if SnapshotBlock(nil, main) != "" {
		t.Error("empty block rendered")
	}
}

// snapshotSystem is a fake installed system: ESP with Limine and the
// current kernel, and snapper snapshots.
type snapshotSystem struct {
	t    *testing.T
	tool *Tool
	fr   *fakeRunner
	esp  string
}

func newSnapshotSystem(t *testing.T) *snapshotSystem {
	fr := &fakeRunner{}
	tool := newTestTool(t, fr, true)
	tool.freeSpace = func(string) (int64, error) { return 1 << 30, nil }
	s := &snapshotSystem{t: t, tool: tool, fr: fr, esp: filepath.Join(tool.Root, "boot")}
	os.MkdirAll(s.esp, 0o755)
	conf := plan.DefaultLimineConfig("root=/dev/mapper/root rootflags=subvol=/@ rw").Render()
	os.WriteFile(filepath.Join(s.esp, "limine.conf"), []byte(conf), 0o644)
	src := filepath.Join(tool.Root, plan.LimineEFISource)
	os.MkdirAll(filepath.Dir(src), 0o755)
	os.WriteFile(src, []byte("MZ"), 0o644)
	return s
}

// kernel installs version as the current kernel, with its initramfs.
func (s *snapshotSystem) kernel(version string, size int) {
	os.WriteFile(filepath.Join(s.esp, "vmlinuz-linux"), append(fakeBzImage(version, size), "+signed"...), 0o644)
	os.WriteFile(filepath.Join(s.esp, "initramfs-linux.img"), []byte(strings.Repeat("i", size)+version), 0o644)
}

func (s *snapshotSystem) update() string {
	s.t.Helper()
	if err := s.tool.Update(context.Background()); err != nil {
		s.t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(s.esp, "limine.conf"))
	return string(b)
}

func (s *snapshotSystem) pool() []string {
	entries, _ := os.ReadDir(filepath.Join(s.esp, poolDir))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (s *snapshotSystem) countPool(prefix string) int {
	n := 0
	for _, p := range s.pool() {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

// entriesFor returns snapshot number -> (kernel, initramfs) paths from conf.
func entriesFor(conf string) map[int][2]string {
	got := map[int][2]string{}
	num := 0
	for _, line := range strings.Split(conf, "\n") {
		t := strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(t, "//"); ok {
			fmt.Sscan(title, &num)
			continue
		}
		if num == 0 {
			continue
		}
		if v, ok := strings.CutPrefix(t, "path: "); ok {
			e := got[num]
			e[0] = v
			got[num] = e
		}
		if v, ok := strings.CutPrefix(t, "module_path: "); ok {
			e := got[num]
			e[1] = v
			got[num] = e
		}
	}
	return got
}

func TestUpdateSnapshotEntries(t *testing.T) {
	s := newSnapshotSystem(t)
	root := s.tool.Root
	const a, b = "6.1.0-arch1-1", "6.2.0-arch1-1"

	// Fresh install: one snapshot, one kernel.
	s.kernel(a, 4096)
	makeSnapshot(t, root, 1, "single", "Fresh install", a)
	conf := s.update()
	got := entriesFor(conf)
	if len(got) != 1 || !strings.Contains(got[1][0], "vmlinuz-"+a+"-") || !strings.Contains(got[1][1], "initramfs-"+a+"-") {
		t.Fatalf("entries after install = %v\n%s", got, conf)
	}
	// Every snapshot path is hashed, so Secure Boot still holds.
	for _, p := range got[1] {
		file, hash, ok := strings.Cut(strings.TrimPrefix(p, "boot():/"), "#")
		if want, _ := HashFile(filepath.Join(s.esp, file)); !ok || hash != want {
			t.Errorf("%s not hashed with the file's hash", p)
		}
	}

	// A kernel update: pre snapshot on the old kernel, post on the new.
	makeSnapshot(t, root, 2, "pre", "pacman -S linux", a)
	s.kernel(b, 4096)
	makeSnapshot(t, root, 3, "post", "pacman -S linux", b)
	conf = s.update()
	got = entriesFor(conf)
	if len(got) != 3 {
		t.Fatalf("entries after kernel update = %v", got)
	}
	if got[1] != got[2] || got[3][0] == got[2][0] || !strings.Contains(got[2][1], "initramfs-"+a) || !strings.Contains(got[3][1], "initramfs-"+b) {
		t.Errorf("snapshots on the old kernel must share its files, the new one use the new files: %v", got)
	}
	// Identical files are stored once: one kernel and initramfs per version.
	if s.countPool("vmlinuz-") != 2 || s.countPool("initramfs-") != 2 {
		t.Errorf("pool = %v", s.pool())
	}
	if !strings.Contains(conf, "Osmium\n    protocol: linux\n    path: boot():/vmlinuz-linux#") {
		t.Errorf("main entry changed:\n%s", conf)
	}

	// A snapshot whose kernel has no recorded initramfs gets no entry,
	// nor does one without a kernel.
	makeSnapshot(t, root, 4, "single", "foreign kernel", "5.0.0-old")
	makeSnapshot(t, root, 5, "single", "no kernel", "")
	if got := entriesFor(s.update()); len(got) != 3 || got[4] != [2]string{} || got[5] != [2]string{} {
		t.Errorf("entries = %v", got)
	}

	// Keep only the newest: old kernel's files leave the pool.
	os.MkdirAll(filepath.Join(root, "etc/osmium"), 0o755)
	os.WriteFile(filepath.Join(root, "etc/osmium/boot.conf"), []byte("SNAPSHOT_ENTRIES=1\n"), 0o644)
	got = entriesFor(s.update())
	if len(got) != 1 || got[3] == [2]string{} {
		t.Errorf("entries with SNAPSHOT_ENTRIES=1: %v", got)
	}
	if s.countPool("vmlinuz-"+a) != 0 || s.countPool("initramfs-"+a) != 0 || s.countPool("initramfs-"+b) != 1 {
		t.Errorf("old kernel's files not pruned: %v", s.pool())
	}

	// Off: no block, empty pool.
	os.WriteFile(filepath.Join(root, "etc/osmium/boot.conf"), []byte("SNAPSHOT_ENTRIES=0\n"), 0o644)
	conf = s.update()
	if strings.Contains(conf, BlockBegin) || strings.Contains(conf, "Snapshots") || len(s.pool()) > 1 {
		t.Errorf("entries off: pool %v, conf:\n%s", s.pool(), conf)
	}
}

func TestUpdateSnapshotBudget(t *testing.T) {
	s := newSnapshotSystem(t)
	const a = "6.1.0-arch1-1"
	s.kernel(a, 600<<10)
	makeSnapshot(t, s.tool.Root, 1, "single", "Fresh install", a)
	os.WriteFile(filepath.Join(s.tool.Root, ".snapshots/1/snapshot/usr/lib/modules", a, "vmlinuz"), fakeBzImage(a, 600<<10), 0o644)
	os.MkdirAll(filepath.Join(s.tool.Root, "etc/osmium"), 0o755)

	// 1 MiB holds the current initramfs but not the snapshot's kernel too.
	os.WriteFile(filepath.Join(s.tool.Root, "etc/osmium/boot.conf"), []byte("SNAPSHOT_ESP_BUDGET_MIB=1\n"), 0o644)
	if got := entriesFor(s.update()); len(got) != 0 {
		t.Errorf("entries over budget: %v", got)
	}
	os.WriteFile(filepath.Join(s.tool.Root, "etc/osmium/boot.conf"), []byte("SNAPSHOT_ESP_BUDGET_MIB=2\n"), 0o644)
	if got := entriesFor(s.update()); len(got) != 1 {
		t.Errorf("entries within budget: %v", got)
	}

	// The ESP itself is nearly full: no copy, no entry, no error.
	s2 := newSnapshotSystem(t)
	s2.tool.freeSpace = func(string) (int64, error) { return spaceReserve, nil }
	s2.kernel(a, 4096)
	makeSnapshot(t, s2.tool.Root, 1, "single", "Fresh install", a)
	if got := entriesFor(s2.update()); len(got) != 0 {
		t.Errorf("entries with a full ESP: %v", got)
	}
}

func TestUpdateWithoutLimineConf(t *testing.T) {
	tool := newTestTool(t, &fakeRunner{}, true)
	if err := tool.Update(context.Background()); !errors.Is(err, ErrNoBootConfig) {
		t.Errorf("err = %v, want ErrNoBootConfig", err)
	}
}

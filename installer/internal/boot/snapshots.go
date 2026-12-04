package boot

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Snapshot boot entries
//
// osmium-boot gives Limine an entry for each of the newest snapper
// snapshots of / (newest first, SNAPSHOT_ENTRIES of them), under a
// "Snapshots" directory at the end of limine.conf. Limine reads only the
// ESP, so each entry needs a kernel and initramfs there:
//
//   - The kernel comes from the snapshot itself
//     (/.snapshots/N/snapshot/usr/lib/modules/<version>/vmlinuz).
//   - The initramfs is not in the snapshot (it lives only on the ESP), and
//     the ESP's copy is replaced at every kernel update. So whenever
//     osmium-boot runs it records the current initramfs-linux.img under
//     the kernel version it was built for, and a snapshot gets the
//     initramfs recorded for its kernel version. A snapshot whose kernel
//     version has no recorded initramfs gets no entry.
//
// Copies live in the pool, ESP/osmium/snapshots, named by kernel version
// and content hash, so identical files are stored once. The pool is kept
// under SNAPSHOT_ESP_BUDGET_MIB: older snapshots lose their entries first.
// Files no entry needs are deleted only after the new limine.conf is
// written and enrolled.
//
// Snapshots are read-only, so their entries boot with
// systemd.volatile=overlay: the initramfs mounts a tmpfs overlay over the
// snapshot, and changes last until shutdown.

// Snapshot-entry layout, relative to the ESP or the root.
const (
	poolDir       = "osmium/snapshots"
	poolIndexName = "index.json"
	snapshotsDir  = ".snapshots"
	mainKernel    = "vmlinuz-linux"
	mainInitramfs = "initramfs-linux.img"
	kernelPkgbase = "linux"

	// BlockBegin and BlockEnd delimit the generated entries in limine.conf.
	BlockBegin = "# >>> osmium-boot snapshot entries (generated: edits between these lines are lost)"
	BlockEnd   = "# <<< osmium-boot snapshot entries"

	// spaceReserve is ESP space left free when copying into the pool.
	spaceReserve = 32 << 20
)

// BootConfig is osmium-boot's configuration.
type BootConfig struct {
	// SnapshotEntries is how many of the newest snapshots get an entry.
	SnapshotEntries int
	// SnapshotBudgetMiB caps the ESP space the pool may use.
	SnapshotBudgetMiB int
}

// DefaultBootConfig is used for settings no file sets.
var DefaultBootConfig = BootConfig{SnapshotEntries: 5, SnapshotBudgetMiB: 512}

// BootConfigFiles are read in order, later ones overriding earlier ones:
// the packaged defaults, then the administrator's.
var BootConfigFiles = []string{"usr/share/osmium/boot.conf", "etc/osmium/boot.conf"}

// LoadBootConfig reads the boot configuration under root. Files are
// KEY=VALUE lines; # starts a comment. Missing files are skipped.
func LoadBootConfig(root string) (BootConfig, error) {
	c := DefaultBootConfig
	for _, rel := range BootConfigFiles {
		p := filepath.Join(root, rel)
		b, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return c, fmt.Errorf("read %s: %w", p, err)
		}
		if err := parseBootConfig(string(b), &c); err != nil {
			return c, fmt.Errorf("%s: %w", p, err)
		}
	}
	return c, nil
}

func parseBootConfig(s string, c *BootConfig) error {
	for i, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("line %d: not KEY=VALUE", i+1)
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		var dst *int
		switch k {
		case "SNAPSHOT_ENTRIES":
			dst = &c.SnapshotEntries
		case "SNAPSHOT_ESP_BUDGET_MIB":
			dst = &c.SnapshotBudgetMiB
		default:
			return fmt.Errorf("line %d: unknown setting %q", i+1, k)
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("line %d: %s must be a whole number, not %q", i+1, k, v)
		}
		*dst = n
	}
	return nil
}

// Snapshot is a snapper snapshot of /.
type Snapshot struct {
	Number      int
	Type        string // single, pre or post
	Date        time.Time
	Description string
}

type snapperInfo struct {
	Type        string `xml:"type"`
	Num         int    `xml:"num"`
	Date        string `xml:"date"`
	Description string `xml:"description"`
}

// ListSnapshots reads snapper's info.xml files under dir (normally
// /.snapshots) and returns the snapshots that have a snapshot subvolume,
// newest (highest number) first. A missing dir has no snapshots.
func ListSnapshots(dir string) ([]Snapshot, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	var snaps []Snapshot
	for _, e := range entries {
		n, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "snapshot")); err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "info.xml"))
		if err != nil {
			continue // being created or deleted
		}
		var info snapperInfo
		if err := xml.Unmarshal(b, &info); err != nil || info.Num != n {
			continue
		}
		s := Snapshot{Number: n, Type: info.Type, Description: info.Description}
		// snapper writes UTC.
		s.Date, _ = time.Parse(time.DateTime, info.Date)
		snaps = append(snaps, s)
	}
	slices.SortFunc(snaps, func(a, b Snapshot) int { return b.Number - a.Number })
	return snaps, nil
}

// SnapshotKernel finds the stock kernel in a root file system tree: the
// version directory under usr/lib/modules whose pkgbase is "linux", and
// its vmlinuz.
func SnapshotKernel(root string) (version, vmlinuz string, err error) {
	modules := filepath.Join(root, "usr/lib/modules")
	entries, err := os.ReadDir(modules)
	if err != nil {
		return "", "", fmt.Errorf("find kernel: %w", err)
	}
	for _, e := range slices.Backward(entries) {
		b, err := os.ReadFile(filepath.Join(modules, e.Name(), "pkgbase"))
		if err != nil || strings.TrimSpace(string(b)) != kernelPkgbase {
			continue
		}
		v := filepath.Join(modules, e.Name(), "vmlinuz")
		if _, err := os.Stat(v); err == nil {
			return e.Name(), v, nil
		}
	}
	return "", "", fmt.Errorf("find kernel: no %q kernel in %s", kernelPkgbase, modules)
}

// ErrNotBzImage is returned by KernelVersion for a file that is not an
// x86 Linux kernel image with a version string.
var ErrNotBzImage = errors.New("not a Linux bzImage with a version string")

// KernelVersion reads the version a Linux x86 bzImage was built as, from
// its boot protocol header (the kernel_version field at 0x20E points at
// the version string, offset by 0x200). A signature appended to the image
// does not change it.
func KernelVersion(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read kernel version: %w", err)
	}
	defer f.Close()
	hdr := make([]byte, 0x210)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return "", fmt.Errorf("read kernel version of %s: %w", path, ErrNotBzImage)
	}
	if string(hdr[0x202:0x206]) != "HdrS" {
		return "", fmt.Errorf("read kernel version of %s: %w", path, ErrNotBzImage)
	}
	off := binary.LittleEndian.Uint16(hdr[0x20E:])
	if off == 0 {
		return "", fmt.Errorf("read kernel version of %s: %w", path, ErrNotBzImage)
	}
	buf := make([]byte, 256)
	n, err := f.ReadAt(buf, int64(off)+0x200)
	if n == 0 {
		return "", fmt.Errorf("read kernel version of %s: %w", path, errors.Join(ErrNotBzImage, err))
	}
	s, _, _ := strings.Cut(string(buf[:n]), "\x00")
	v, _, _ := strings.Cut(s, " ")
	if v == "" {
		return "", fmt.Errorf("read kernel version of %s: %w", path, ErrNotBzImage)
	}
	return v, nil
}

// SnapshotEntry is a snapshot with the pool files its entry boots.
type SnapshotEntry struct {
	Snapshot
	KernelVersion string
	Kernel        string // ESP-relative paths
	Initramfs     string
}

// Title is the entry's menu title. Limine entry paths reserve /, \ and #.
func (e SnapshotEntry) Title() string {
	desc := strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', '#', '\n', '\r', '\t':
			return ' '
		}
		return r
	}, e.Description)
	desc = strings.Join(strings.Fields(desc), " ")
	if len(desc) > 60 {
		desc = desc[:60]
	}
	parts := []string{strconv.Itoa(e.Number)}
	if !e.Date.IsZero() {
		parts = append(parts, e.Date.Format("2006-01-02 15:04"))
	}
	if e.Type == "pre" || e.Type == "post" {
		parts = append(parts, e.Type)
	}
	if desc != "" {
		parts = append(parts, desc)
	}
	return strings.Join(parts, "  ")
}

// SnapshotCmdline derives a snapshot entry's kernel command line from the
// main entry's: the root subvolume becomes the snapshot's, and the root
// gets a tmpfs overlay because the snapshot is read-only, and
// systemd-remount-fs is masked.
func SnapshotCmdline(main string, number int) string {
	subvol := fmt.Sprintf("subvol=/@snapshots/%d/snapshot", number)
	var out []string
	found := false
	for _, f := range strings.Fields(main) {
		if strings.HasPrefix(f, "systemd.volatile=") || f == "systemd.mask=systemd-remount-fs.service" {
			continue
		}
		if v, ok := strings.CutPrefix(f, "rootflags="); ok {
			var opts []string
			for _, o := range strings.Split(v, ",") {
				if o != "" && !strings.HasPrefix(o, "subvol=") && !strings.HasPrefix(o, "subvolid=") {
					opts = append(opts, o)
				}
			}
			f = "rootflags=" + strings.Join(append(opts, subvol), ",")
			found = true
		}
		out = append(out, f)
	}
	if !found {
		out = append(out, "rootflags="+subvol)
	}
	// systemd-remount-fs would remount / with the fstab's btrfs options,
	// which the overlay root does not take.
	return strings.Join(append(out, "systemd.volatile=overlay", "systemd.mask=systemd-remount-fs.service"), " ")
}

// MainCmdline returns the cmdline of the first top-level entry in conf
// outside the generated block.
func MainCmdline(conf string) (string, bool) {
	inEntry := false
	for _, line := range strings.Split(ReplaceSnapshotBlock(conf, ""), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "//"):
			inEntry = false
		case strings.HasPrefix(t, "/"):
			if inEntry {
				return "", false
			}
			inEntry = true
		case inEntry:
			k, v, ok := strings.Cut(t, ":")
			k = strings.ToLower(strings.TrimSpace(k))
			if ok && (k == "cmdline" || k == "kernel_cmdline") {
				return strings.TrimSpace(v), true
			}
		}
	}
	return "", false
}

// SnapshotBlock renders the generated limine.conf section, or "" when
// there are no entries (an empty directory entry is not valid).
func SnapshotBlock(entries []SnapshotEntry, mainCmdline string) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(BlockBegin + "\n")
	b.WriteString("/Snapshots\n")
	b.WriteString("    comment: Read-only snapshots of the system; changes made while booted are lost at shutdown.\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "//%s\n", e.Title())
		b.WriteString("    protocol: linux\n")
		fmt.Fprintf(&b, "    path: boot():/%s\n", e.Kernel)
		fmt.Fprintf(&b, "    cmdline: %s\n", SnapshotCmdline(mainCmdline, e.Number))
		fmt.Fprintf(&b, "    module_path: boot():/%s\n", e.Initramfs)
	}
	b.WriteString(BlockEnd + "\n")
	return b.String()
}

// ReplaceSnapshotBlock returns conf with its generated block replaced by
// block (appended at the end, after one blank line), or removed when
// block is "".
func ReplaceSnapshotBlock(conf, block string) string {
	var kept []string
	inBlock := false
	lines := strings.SplitAfter(conf, "\n")
	for _, line := range lines {
		t := strings.TrimRight(line, "\r\n")
		switch {
		case t == BlockBegin:
			inBlock = true
		case t == BlockEnd && inBlock:
			inBlock = false
		case !inBlock:
			kept = append(kept, line)
		}
	}
	out := strings.Join(kept, "")
	if block == "" {
		if out != conf {
			out = strings.TrimRight(out, "\n") + "\n"
		}
		return out
	}
	return strings.TrimRight(out, "\n") + "\n\n" + block
}

// poolIndex records, per kernel version, the pool file holding the
// initramfs last built for it.
type poolIndex struct {
	Initramfs map[string]string `json:"initramfs"`
}

func (t *Tool) readPoolIndex() poolIndex {
	idx := poolIndex{Initramfs: map[string]string{}}
	b, err := os.ReadFile(t.esp(filepath.Join(poolDir, poolIndexName)))
	if err == nil {
		_ = json.Unmarshal(b, &idx)
	}
	if idx.Initramfs == nil {
		idx.Initramfs = map[string]string{}
	}
	return idx
}

func (t *Tool) writePoolIndex(idx poolIndex) error {
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return fmt.Errorf("encode snapshot pool index: %w", err)
	}
	return writeAtomic(t.esp(filepath.Join(poolDir, poolIndexName)), append(b, '\n'))
}

// poolName is a pool file's name: kind, kernel version and the start of
// the content hash.
func poolName(kind, version, hash, ext string) string {
	return fmt.Sprintf("%s-%s-%s%s", kind, version, hash[:min(16, len(hash))], ext)
}

// poolAdd copies src into the pool as name unless it is already there,
// leaving reserve bytes free on the ESP. It returns the file's size.
func (t *Tool) poolAdd(src, name string) (int64, error) {
	dst := t.esp(filepath.Join(poolDir, name))
	if st, err := os.Stat(dst); err == nil {
		return st.Size(), nil
	}
	st, err := os.Stat(src)
	if err != nil {
		return 0, fmt.Errorf("copy to snapshot pool: %w", err)
	}
	free, err := t.freeSpace(t.esp(poolDir))
	if err != nil {
		return 0, err
	}
	if free-st.Size() < spaceReserve {
		return 0, fmt.Errorf("copy %s to snapshot pool: %w", src, errNoSpace)
	}
	if err := copyAtomic(src, dst); err != nil {
		return 0, err
	}
	return st.Size(), nil
}

var errNoSpace = errors.New("not enough free space on the ESP")

func statfsFree(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, fmt.Errorf("free space on %s: %w", path, err)
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func copyAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	_, cerr := io.Copy(out, in)
	serr := out.Sync()
	clerr := out.Close()
	if err := errors.Join(cerr, serr, clerr); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("copy %s to %s: %w", src, dst, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("copy %s to %s: %w", src, dst, err)
	}
	return nil
}

// syncSnapshots records the current initramfs in the pool, copies what
// the newest snapshots' entries need into it, and returns those entries
// with the set of pool files to keep. It deletes nothing.
func (t *Tool) syncSnapshots(cfg BootConfig) ([]SnapshotEntry, map[string]bool, error) {
	keep := map[string]bool{poolIndexName: true}
	if cfg.SnapshotEntries == 0 {
		return nil, keep, nil
	}
	if err := os.MkdirAll(t.esp(poolDir), 0o755); err != nil {
		return nil, nil, fmt.Errorf("create snapshot pool: %w", err)
	}
	idx := t.readPoolIndex()
	budget := int64(cfg.SnapshotBudgetMiB) << 20
	var used int64

	// The initramfs on the ESP now was built for the kernel on the ESP
	// now. Record it while it is here: after the next kernel update it
	// is gone, and snapshots of this system need it.
	if version, err := KernelVersion(t.esp(mainKernel)); err != nil {
		t.log.Warn("cannot tell the current kernel's version; its initramfs is not recorded for snapshots", "err", err)
	} else if h, err := t.hashFile(t.esp(mainInitramfs)); err != nil {
		t.log.Warn("cannot record the current initramfs for snapshots", "err", err)
	} else {
		name := poolName("initramfs", version, h, ".img")
		size, err := t.poolAdd(t.esp(mainInitramfs), name)
		if err != nil {
			t.log.Warn("cannot record the current initramfs for snapshots", "err", err)
		} else {
			idx.Initramfs[version] = name
			keep[name] = true
			used += size
		}
	}

	snaps, err := ListSnapshots(t.path(snapshotsDir))
	if err != nil {
		return nil, nil, err
	}
	var entries []SnapshotEntry
	for _, s := range snaps {
		if len(entries) == cfg.SnapshotEntries {
			break
		}
		root := t.path(filepath.Join(snapshotsDir, strconv.Itoa(s.Number), "snapshot"))
		version, vmlinuz, err := SnapshotKernel(root)
		if err != nil {
			t.log.Info("snapshot has no bootable kernel; no entry", "snapshot", s.Number, "err", err)
			continue
		}
		initramfs, ok := idx.Initramfs[version]
		if !ok {
			t.log.Info("no initramfs recorded for the snapshot's kernel; no entry", "snapshot", s.Number, "kernel", version)
			continue
		}
		ist, err := os.Stat(t.esp(filepath.Join(poolDir, initramfs)))
		if err != nil {
			t.log.Info("recorded initramfs is missing; no entry", "snapshot", s.Number, "file", initramfs)
			continue
		}
		h, err := t.hashFile(vmlinuz)
		if err != nil {
			return nil, nil, err
		}
		kernel := poolName("vmlinuz", version, h, "")
		var extra int64
		if !keep[initramfs] {
			extra += ist.Size()
		}
		if !keep[kernel] {
			kst, err := os.Stat(vmlinuz)
			if err != nil {
				return nil, nil, fmt.Errorf("snapshot %d kernel: %w", s.Number, err)
			}
			extra += kst.Size()
		}
		if used+extra > budget {
			t.log.Info("snapshot entries reached the ESP budget; older snapshots get none", "snapshot", s.Number, "budget_mib", cfg.SnapshotBudgetMiB)
			break
		}
		if _, err := t.poolAdd(vmlinuz, kernel); err != nil {
			t.log.Warn("cannot copy the snapshot's kernel to the ESP; no entry", "snapshot", s.Number, "err", err)
			break
		}
		keep[kernel], keep[initramfs] = true, true
		used += extra
		entries = append(entries, SnapshotEntry{
			Snapshot:      s,
			KernelVersion: version,
			Kernel:        filepath.Join(poolDir, kernel),
			Initramfs:     filepath.Join(poolDir, initramfs),
		})
	}

	for v, name := range idx.Initramfs {
		if !keep[name] {
			delete(idx.Initramfs, v)
		}
	}
	if err := t.writePoolIndex(idx); err != nil {
		return nil, nil, err
	}
	return entries, keep, nil
}

// prunePool deletes pool files not in keep.
func (t *Tool) prunePool(keep map[string]bool) error {
	dir := t.esp(poolDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list snapshot pool: %w", err)
	}
	var errs []error
	for _, e := range entries {
		if keep[e.Name()] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// countEntries is used by tests and messages: how many generated entries
// conf holds.
func countEntries(conf string) int {
	n := 0
	in := false
	sc := bufio.NewScanner(strings.NewReader(conf))
	for sc.Scan() {
		switch t := sc.Text(); {
		case t == BlockBegin:
			in = true
		case t == BlockEnd:
			in = false
		case in && strings.HasPrefix(t, "//"):
			n++
		}
	}
	return n
}

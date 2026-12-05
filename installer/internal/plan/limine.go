package plan

import (
	"fmt"
	"strings"
)

// Limine install locations on the ESP (mounted at /boot). Limine is
// installed twice: at EFI/limine, which the firmware boot entry names, and
// at the UEFI removable-media fallback path, so it boots even if the
// firmware forgets its NVRAM entry. Both copies read one limine.conf at the
// ESP root, which is on Limine's search path from either location (the
// directory of the executable is tried first, and holds no config).
// Both copies carry the enrolled hash of that config and are signed for
// Secure Boot by osmium-boot.
const (
	LimineEFISource = "/usr/share/limine/BOOTX64.EFI" // inside the target
	// LimineConfName is limine.conf's path relative to the ESP root.
	LimineConfName = "limine.conf"
	// LimineLoaderPath is the firmware boot entry's loader path.
	LimineLoaderPath = `\EFI\limine\BOOTX64.EFI`
	// BootEntryLabel is the firmware boot entry name.
	BootEntryLabel = "Osmium"
)

// LimineEFIPaths are where Limine is installed, relative to the ESP root.
var LimineEFIPaths = []string{"EFI/limine/BOOTX64.EFI", "EFI/BOOT/BOOTX64.EFI"}

// BootFile is a file Limine loads from the ESP. Hash, when set, is the
// BLAKE2B checksum Limine verifies; under Secure Boot with an enrolled
// config hash every file must have one. The installer renders the config
// without hashes and osmium-boot fills them in.
type BootFile struct {
	Path string // relative to the ESP root, e.g. vmlinuz-linux
	Hash string
}

func (f BootFile) limine() string {
	s := "boot():/" + strings.TrimPrefix(f.Path, "/")
	if f.Hash != "" {
		s += "#" + f.Hash
	}
	return s
}

// LimineEntry is one boot menu entry.
type LimineEntry struct {
	Title   string
	Kernel  BootFile
	Modules []BootFile
	Cmdline string
}

// LimineConfig is the whole limine.conf.
type LimineConfig struct {
	TimeoutSeconds int
	// Quiet hides Limine's menu and messages: the boot goes straight to
	// the Plymouth splash, and a key pressed during the timeout brings the
	// menu (with the snapshot entries) back.
	Quiet   bool
	Entries []LimineEntry
}

// DefaultLimineConfig returns the entry for the stock kernel. Arch's
// linux preset no longer builds a fallback initramfs, so there is one.
// The menu is hidden; two seconds is the window for a key that shows it.
func DefaultLimineConfig(cmdline string) LimineConfig {
	return LimineConfig{
		TimeoutSeconds: 2,
		Quiet:          true,
		Entries: []LimineEntry{{
			Title:   "Osmium",
			Kernel:  BootFile{Path: "vmlinuz-linux"},
			Modules: []BootFile{{Path: "initramfs-linux.img"}},
			Cmdline: cmdline,
		}},
	}
}

// Render produces limine.conf text.
func (c LimineConfig) Render() string {
	var b strings.Builder
	b.WriteString("# Written by the Osmium installer.\n")
	fmt.Fprintf(&b, "timeout: %d\n", c.TimeoutSeconds)
	if c.Quiet {
		b.WriteString("quiet: yes\n")
	}
	for _, e := range c.Entries {
		fmt.Fprintf(&b, "\n/%s\n", e.Title)
		b.WriteString("    protocol: linux\n")
		fmt.Fprintf(&b, "    path: %s\n", e.Kernel.limine())
		fmt.Fprintf(&b, "    cmdline: %s\n", e.Cmdline)
		for _, m := range e.Modules {
			fmt.Fprintf(&b, "    module_path: %s\n", m.limine())
		}
	}
	return b.String()
}

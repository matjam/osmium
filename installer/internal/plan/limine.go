package plan

import (
	"fmt"
	"strings"
)

// Limine install locations on the ESP. Limine is installed at the UEFI
// removable-media fallback path so it boots even if the firmware forgets
// its NVRAM entry, and Limine looks for limine.conf next to its EFI
// executable first.
const (
	LimineEFISource = "/usr/share/limine/BOOTX64.EFI" // inside the target
	LimineEFIDir    = "EFI/BOOT"
	LimineEFIName   = "BOOTX64.EFI"
	LimineConfName  = "limine.conf"
	// LimineLoaderPath is the loader path as efibootmgr wants it.
	LimineLoaderPath = `\EFI\BOOT\BOOTX64.EFI`
	// BootEntryLabel is the firmware boot entry name.
	BootEntryLabel = "Osmium"
)

// BootFile is a file Limine loads from the ESP. Hash, when set, is the
// BLAKE2B checksum Limine verifies once its config hash is enrolled for
// Secure Boot (milestone 2); empty means no check.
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
	Entries        []LimineEntry
}

// DefaultLimineConfig returns the entries for the stock kernel: the normal
// initramfs and the fallback one.
func DefaultLimineConfig(cmdline string) LimineConfig {
	kernel := BootFile{Path: "vmlinuz-linux"}
	return LimineConfig{
		TimeoutSeconds: 3,
		Entries: []LimineEntry{
			{Title: "Osmium", Kernel: kernel, Modules: []BootFile{{Path: "initramfs-linux.img"}}, Cmdline: cmdline},
			{Title: "Osmium (fallback initramfs)", Kernel: kernel, Modules: []BootFile{{Path: "initramfs-linux-fallback.img"}}, Cmdline: cmdline},
		},
	}
}

// Render produces limine.conf text.
func (c LimineConfig) Render() string {
	var b strings.Builder
	b.WriteString("# Written by the Osmium installer.\n")
	fmt.Fprintf(&b, "timeout: %d\n", c.TimeoutSeconds)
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

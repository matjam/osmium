// Package sysinfo reads a short description of the machine for the
// installer's system readout: CPU, memory, GPUs, TPM, firmware and network.
// Everything comes from /proc, /sys and the PCI ID database; nothing is
// executed and nothing needs root, so the demo mode can use it too.
package sysinfo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/matjam/osmium/installer/internal/boot"
)

// Info describes the machine. Fields the system would not reveal are left
// at their zero values; Errs says why.
type Info struct {
	CPU      CPU
	MemTotal uint64 // bytes
	GPUs     []string
	TPM2     bool
	Firmware boot.Firmware
	Links    []Link
	// Errs lists the sources that could not be read.
	Errs []error
}

// CPU is the processor model and its core and thread counts.
type CPU struct {
	Model   string
	Cores   int
	Threads int
}

// Link is a network interface.
type Link struct {
	Name  string
	Up    bool
	Addrs []string // CIDR notation
}

// Paths are where Read looks; tests point them at fixtures.
type Paths struct {
	CPUInfo  string
	MemInfo  string
	Stat     string
	PCIDevs  string // /sys/bus/pci/devices
	PCIIDs   []string
	TPM      string // /sys/class/tpm
	EFIVars  string
	NetClass string // /sys/class/net
}

// SystemPaths are the real locations.
var SystemPaths = Paths{
	CPUInfo:  "/proc/cpuinfo",
	MemInfo:  "/proc/meminfo",
	Stat:     "/proc/stat",
	PCIDevs:  "/sys/bus/pci/devices",
	PCIIDs:   []string{"/usr/share/hwdata/pci.ids", "/usr/share/misc/pci.ids"},
	TPM:      "/sys/class/tpm",
	EFIVars:  boot.EFIVarsDir,
	NetClass: "/sys/class/net",
}

// Read gathers Info from p. It does not fail: unreadable sources are
// recorded in Info.Errs and the rest is still returned.
func Read(ctx context.Context, p Paths) Info {
	var info Info
	note := func(err error) {
		if err != nil {
			info.Errs = append(info.Errs, err)
		}
	}
	if b, err := os.ReadFile(p.CPUInfo); err == nil {
		info.CPU = ParseCPUInfo(b)
	} else {
		note(fmt.Errorf("read cpuinfo: %w", err))
	}
	if b, err := os.ReadFile(p.MemInfo); err == nil {
		info.MemTotal = ParseMemTotal(b)
	} else {
		note(fmt.Errorf("read meminfo: %w", err))
	}
	gpus, err := readGPUs(p.PCIDevs, p.PCIIDs)
	note(err)
	info.GPUs = gpus
	info.TPM2 = hasTPM2(p.TPM)
	fw, err := boot.ReadFirmware(p.EFIVars)
	note(err)
	info.Firmware = fw
	links, err := readLinks(ctx, p.NetClass)
	note(err)
	info.Links = links
	return info
}

func hasTPM2(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		v, err := os.ReadFile(filepath.Join(dir, e.Name(), "tpm_version_major"))
		if err == nil && strings.TrimSpace(string(v)) == "2" {
			return true
		}
	}
	return false
}

// pciDev is a PCI display controller found in sysfs.
type pciDev struct{ vendor, device string }

func readGPUs(devDir string, idFiles []string) ([]string, error) {
	entries, err := os.ReadDir(devDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read PCI devices: %w", err)
	}
	var devs []pciDev
	for _, e := range entries {
		dir := filepath.Join(devDir, e.Name())
		class, err := os.ReadFile(filepath.Join(dir, "class"))
		// Base class 0x03 is a display controller.
		if err != nil || !strings.HasPrefix(strings.TrimSpace(string(class)), "0x03") {
			continue
		}
		v, _ := os.ReadFile(filepath.Join(dir, "vendor"))
		d, _ := os.ReadFile(filepath.Join(dir, "device"))
		devs = append(devs, pciDev{vendor: hexID(v), device: hexID(d)})
	}
	if len(devs) == 0 {
		return nil, nil
	}
	var db []byte
	for _, f := range idFiles {
		if db, err = os.ReadFile(f); err == nil {
			break
		}
	}
	names := make([]string, 0, len(devs))
	for _, d := range devs {
		names = append(names, PCIName(db, d.vendor, d.device))
	}
	return names, nil
}

// hexID turns sysfs's "0x10de\n" into "10de".
func hexID(b []byte) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(string(b)), "0x"))
}

func readLinks(ctx context.Context, classDir string) ([]Link, error) {
	entries, err := os.ReadDir(classDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read network interfaces: %w", err)
	}
	var links []Link
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		name := e.Name()
		// Only hardware interfaces: they have a device link. Bridges,
		// veths, tunnels and loopback do not.
		if _, err := os.Stat(filepath.Join(classDir, name, "device")); err != nil {
			continue
		}
		state, _ := os.ReadFile(filepath.Join(classDir, name, "operstate"))
		l := Link{Name: name, Up: strings.TrimSpace(string(state)) == "up"}
		if ifc, err := net.InterfaceByName(name); err == nil {
			addrs, _ := ifc.Addrs()
			for _, a := range addrs {
				if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
					l.Addrs = append(l.Addrs, a.String())
				}
			}
		}
		links = append(links, l)
	}
	// Connected links first, then by name.
	slices.SortStableFunc(links, func(a, b Link) int {
		if a.Up != b.Up {
			if a.Up {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return links, nil
}

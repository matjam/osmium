package sysinfo

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"
)

// ParseCPUInfo reads the model name and core and thread counts from
// /proc/cpuinfo. Cores are distinct (physical id, core id) pairs; where
// the kernel does not report those, cores equal threads.
func ParseCPUInfo(b []byte) CPU {
	var cpu CPU
	type coreKey struct{ pkg, core string }
	cores := map[coreKey]bool{}
	var pkg, core string
	flush := func() {
		if core != "" {
			cores[coreKey{pkg, core}] = true
		}
		pkg, core = "", ""
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			cpu.Threads++
		case "model name":
			if cpu.Model == "" {
				cpu.Model = cleanCPUModel(v)
			}
		case "physical id":
			pkg = v
		case "core id":
			core = v
		}
	}
	flush()
	cpu.Cores = len(cores)
	if cpu.Cores == 0 {
		cpu.Cores = cpu.Threads
	}
	return cpu
}

// cleanCPUModel drops the marketing noise vendors put in model names.
func cleanCPUModel(s string) string {
	for _, junk := range []string{"(R)", "(TM)", "(tm)"} {
		s = strings.ReplaceAll(s, junk, "")
	}
	if i := strings.Index(s, " @ "); i > 0 {
		s = s[:i]
	}
	f := strings.Fields(s)
	// Trailing "CPU", "Processor" and "12-Core" (the count is shown
	// separately).
	for len(f) > 1 {
		last := f[len(f)-1]
		if last != "CPU" && last != "Processor" && !strings.HasSuffix(last, "-Core") {
			break
		}
		f = f[:len(f)-1]
	}
	return strings.Join(f, " ")
}

// ParseMemTotal returns MemTotal from /proc/meminfo in bytes.
func ParseMemTotal(b []byte) uint64 {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && f[0] == "MemTotal:" {
			kb, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				return 0
			}
			return kb * 1024
		}
	}
	return 0
}

// shortVendors names the vendors whose pci.ids names are long.
var shortVendors = map[string]string{
	"10de": "NVIDIA",
	"1002": "AMD",
	"1022": "AMD",
	"8086": "Intel",
	"1af4": "Virtio",
	"1b36": "QEMU",
	"1234": "QEMU",
	"15ad": "VMware",
	"80ee": "VirtualBox",
	"1414": "Microsoft",
	"102b": "Matrox",
	"1a03": "ASPEED",
}

// PCIName names a PCI device from the pci.ids database db, shortened for
// the readout: "NVIDIA GeForce RTX 4090" rather than "NVIDIA Corporation
// AD102 [GeForce RTX 4090]". Unknown devices are named by their IDs.
func PCIName(db []byte, vendor, device string) string {
	vname, dname := lookupPCI(db, vendor, device)
	short := shortVendors[vendor]
	if short == "" && vname != "" {
		short = strings.TrimRight(strings.Fields(vname)[0], ",")
	}
	if dname == "" {
		if short == "" {
			short = "PCI " + vendor
		}
		return short + " device " + device
	}
	// "AD102 [GeForce RTX 4090]" -> "GeForce RTX 4090"
	if i, j := strings.LastIndex(dname, "["), strings.LastIndex(dname, "]"); i >= 0 && j > i+1 {
		dname = dname[i+1 : j]
	}
	if short == "" || strings.HasPrefix(strings.ToLower(dname), strings.ToLower(short)) {
		return dname
	}
	return short + " " + dname
}

// lookupPCI finds the vendor and device names in pci.ids. Vendor lines
// start at column 0, device lines with one tab, subsystems with two.
func lookupPCI(db []byte, vendor, device string) (vname, dname string) {
	inVendor := false
	for len(db) > 0 {
		var line []byte
		line, db, _ = bytes.Cut(db, []byte("\n"))
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		if line[0] == 'C' && len(line) > 1 && line[1] == ' ' {
			break // device classes follow; no more vendors
		}
		if line[0] != '\t' {
			if inVendor {
				break
			}
			id, name, ok := strings.Cut(string(line), "  ")
			if ok && strings.EqualFold(id, vendor) {
				inVendor, vname = true, strings.TrimSpace(name)
			}
			continue
		}
		if !inVendor || (len(line) > 1 && line[1] == '\t') {
			continue
		}
		id, name, ok := strings.Cut(string(line[1:]), "  ")
		if ok && strings.EqualFold(id, device) {
			return vname, strings.TrimSpace(name)
		}
	}
	return vname, ""
}

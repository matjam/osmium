package sysinfo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const pciIDs = `# comment
1002  Advanced Micro Devices, Inc. [AMD/ATI]
	13c0  Granite Ridge [Radeon Graphics]
1234  Technical Corp.
	1111  QEMU Virtual Video Controller
10de  NVIDIA Corporation
	2684  AD102 [GeForce RTX 4090]
		1043 889c  ROG Strix
	2685  AD102
1af4  Red Hat, Inc.
	1050  Virtio 1.0 GPU
abcd  Acme, Inc.
	0001  Frobnicator
C 00  Unclassified device
	00  Non-VGA unclassified device
`

func TestPCIName(t *testing.T) {
	db := []byte(pciIDs)
	tests := []struct {
		name, vendor, device, want string
	}{
		{"bracketed name", "10de", "2684", "NVIDIA GeForce RTX 4090"},
		{"plain name", "10de", "2685", "NVIDIA AD102"},
		{"AMD iGPU", "1002", "13c0", "AMD Radeon Graphics"},
		{"virtio", "1af4", "1050", "Virtio 1.0 GPU"},
		{"bochs", "1234", "1111", "QEMU Virtual Video Controller"},
		{"unknown vendor short name", "abcd", "0001", "Acme Frobnicator"},
		{"unknown device", "10de", "ffff", "NVIDIA device ffff"},
		{"unknown everything", "dead", "beef", "PCI dead device beef"},
		{"no database", "10de", "2684", "NVIDIA device 2684"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := db
			if tt.name == "no database" {
				d = nil
			}
			if got := PCIName(d, tt.vendor, tt.device); got != tt.want {
				t.Errorf("PCIName(%s:%s) = %q, want %q", tt.vendor, tt.device, got, tt.want)
			}
		})
	}
}

func TestParseCPUInfo(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want CPU
	}{
		{
			name: "SMT desktop",
			in: "processor\t: 0\nmodel name\t: AMD Ryzen 9 9900X3D 12-Core Processor\nphysical id\t: 0\ncore id\t\t: 0\n\n" +
				"processor\t: 1\nmodel name\t: AMD Ryzen 9 9900X3D 12-Core Processor\nphysical id\t: 0\ncore id\t\t: 1\n\n" +
				"processor\t: 2\nmodel name\t: AMD Ryzen 9 9900X3D 12-Core Processor\nphysical id\t: 0\ncore id\t\t: 0\n\n" +
				"processor\t: 3\nmodel name\t: AMD Ryzen 9 9900X3D 12-Core Processor\nphysical id\t: 0\ncore id\t\t: 1\n",
			want: CPU{Model: "AMD Ryzen 9 9900X3D", Cores: 2, Threads: 4},
		},
		{
			name: "Intel with frequency",
			in:   "processor\t: 0\nmodel name\t: Intel(R) Core(TM) i7-8650U CPU @ 1.90GHz\n",
			want: CPU{Model: "Intel Core i7-8650U", Cores: 1, Threads: 1},
		},
		{
			name: "QEMU without topology",
			in:   "processor\t: 0\nmodel name\t: QEMU Virtual CPU version 2.5+\n\nprocessor\t: 1\nmodel name\t: QEMU Virtual CPU version 2.5+\n",
			want: CPU{Model: "QEMU Virtual CPU version 2.5+", Cores: 2, Threads: 2},
		},
		{name: "empty", in: "", want: CPU{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseCPUInfo([]byte(tt.in)); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseMemTotal(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want uint64
	}{
		{"normal", "MemTotal:       32440908 kB\nMemFree:  1 kB\n", 32440908 * 1024},
		{"missing", "MemFree:  1 kB\n", 0},
		{"garbage", "MemTotal: lots kB\n", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseMemTotal([]byte(tt.in)); got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadFixture(t *testing.T) {
	root := t.TempDir()
	p := Paths{
		CPUInfo:  filepath.Join(root, "cpuinfo"),
		MemInfo:  filepath.Join(root, "meminfo"),
		PCIDevs:  filepath.Join(root, "pci"),
		PCIIDs:   []string{filepath.Join(root, "missing.ids"), filepath.Join(root, "pci.ids")},
		TPM:      filepath.Join(root, "tpm"),
		EFIVars:  filepath.Join(root, "efivars"),
		NetClass: filepath.Join(root, "net"),
	}
	write(t, p.CPUInfo, "processor : 0\nmodel name : Test CPU\n")
	write(t, p.MemInfo, "MemTotal: 1024 kB\n")
	write(t, p.PCIIDs[1], pciIDs)
	write(t, filepath.Join(p.PCIDevs, "0000:01:00.0", "class"), "0x030000\n")
	write(t, filepath.Join(p.PCIDevs, "0000:01:00.0", "vendor"), "0x10de\n")
	write(t, filepath.Join(p.PCIDevs, "0000:01:00.0", "device"), "0x2684\n")
	write(t, filepath.Join(p.PCIDevs, "0000:00:01.0", "class"), "0x060400\n")
	write(t, filepath.Join(p.TPM, "tpm0", "tpm_version_major"), "2\n")
	// SetupMode=1, SecureBoot=0, with efivarfs's four attribute bytes.
	write(t, filepath.Join(p.EFIVars, "SetupMode-8be4df61-93ca-11d2-aa0d-00e098032b8c"), "\x06\x00\x00\x00\x01")
	write(t, filepath.Join(p.EFIVars, "SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"), "\x06\x00\x00\x00\x00")
	// A hardware NIC (has a device link) and a bridge (does not).
	write(t, filepath.Join(p.NetClass, "zz9", "operstate"), "up\n")
	write(t, filepath.Join(p.NetClass, "zz9", "device", "x"), "")
	write(t, filepath.Join(p.NetClass, "br0", "operstate"), "up\n")

	info := Read(context.Background(), p)
	if len(info.Errs) != 0 {
		t.Errorf("errors: %v", info.Errs)
	}
	if info.CPU != (CPU{Model: "Test", Cores: 1, Threads: 1}) {
		t.Errorf("CPU = %+v", info.CPU)
	}
	if info.MemTotal != 1024*1024 {
		t.Errorf("MemTotal = %d", info.MemTotal)
	}
	if len(info.GPUs) != 1 || info.GPUs[0] != "NVIDIA GeForce RTX 4090" {
		t.Errorf("GPUs = %v", info.GPUs)
	}
	if !info.TPM2 {
		t.Error("TPM2 not found")
	}
	fw := info.Firmware
	if !fw.UEFI || !fw.SecureBootCapable || fw.SecureBoot || !fw.SetupMode {
		t.Errorf("firmware = %+v", fw)
	}
	if len(info.Links) != 1 || info.Links[0].Name != "zz9" || !info.Links[0].Up {
		t.Errorf("links = %+v", info.Links)
	}
}

func TestReadMissingEverything(t *testing.T) {
	root := t.TempDir()
	p := Paths{
		CPUInfo: filepath.Join(root, "none"), MemInfo: filepath.Join(root, "none"),
		PCIDevs: filepath.Join(root, "none"), TPM: filepath.Join(root, "none"),
		EFIVars: filepath.Join(root, "none"), NetClass: filepath.Join(root, "none"),
	}
	info := Read(context.Background(), p)
	if len(info.Errs) != 2 { // cpuinfo and meminfo; the rest are optional
		t.Errorf("errors = %v", info.Errs)
	}
	if info.Firmware.UEFI || info.TPM2 || len(info.GPUs) != 0 || len(info.Links) != 0 {
		t.Errorf("info = %+v", info)
	}
}

func TestLoad(t *testing.T) {
	busy, total := ParseStat([]byte("cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1 2 3 4 5\n"))
	if busy != 150 || total != 1000 {
		t.Errorf("ParseStat = %d, %d", busy, total)
	}
	if b, tot := ParseStat([]byte("intr 1 2 3\n")); b != 0 || tot != 0 {
		t.Errorf("no cpu line: %d, %d", b, tot)
	}
	prev := Load{CPUBusy: 100, CPUTotal: 1000}
	cur := Load{CPUBusy: 150, CPUTotal: 1200, MemTotal: 1000, MemAvail: 250}
	if f := cur.CPUFraction(prev); f != 0.25 {
		t.Errorf("CPUFraction = %v", f)
	}
	if f := prev.CPUFraction(cur); f != 0 {
		t.Errorf("backwards CPUFraction = %v", f)
	}
	if f := cur.MemFraction(); f != 0.75 {
		t.Errorf("MemFraction = %v", f)
	}
	root := t.TempDir()
	p := Paths{Stat: filepath.Join(root, "stat"), MemInfo: filepath.Join(root, "meminfo")}
	write(t, p.Stat, "cpu  1 1 1 1 1 0 0 0 0 0\n")
	write(t, p.MemInfo, "MemTotal: 4 kB\nMemAvailable: 1 kB\n")
	if l := ReadLoad(p); l != (Load{CPUBusy: 3, CPUTotal: 5, MemTotal: 4096, MemAvail: 1024}) {
		t.Errorf("ReadLoad = %+v", l)
	}
}

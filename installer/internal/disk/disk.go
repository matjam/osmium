// Package disk finds candidate install disks and decides whether a disk is
// safe to erase. Parsing is pure; reading the live system happens in
// system.go.
package disk

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Disk is a whole block device the installer could erase.
type Disk struct {
	Path      string // /dev/vda
	Name      string // vda
	MajMin    string // 254:0
	Size      uint64 // bytes
	Model     string
	Serial    string
	Transport string // nvme, sata, usb, virtio, ""
	Removable bool
	ReadOnly  bool
	Type      string // disk, loop, rom
	Children  []Part
}

// Part is a partition (or other child device) of a disk.
type Part struct {
	Path       string
	Name       string
	MajMin     string
	FSType     string
	Label      string
	Size       uint64
	Mountpoint []string
	Children   []Part // e.g. an opened LUKS mapping
}

// lsblk -J -b -O output, reduced to the fields we read.
type lsblkOutput struct {
	Blockdevices []lsblkDev `json:"blockdevices"`
}

type lsblkDev struct {
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	MajMin      string     `json:"maj:min"`
	Type        string     `json:"type"`
	Size        uint64     `json:"size"`
	Model       *string    `json:"model"`
	Serial      *string    `json:"serial"`
	Tran        *string    `json:"tran"`
	RM          bool       `json:"rm"`
	RO          bool       `json:"ro"`
	FSType      *string    `json:"fstype"`
	Label       *string    `json:"label"`
	Mountpoints []*string  `json:"mountpoints"`
	Children    []lsblkDev `json:"children"`
}

// LsblkArgs are the arguments ParseLsblk expects lsblk to be run with.
var LsblkArgs = []string{"--json", "--bytes", "--paths", "--output",
	"NAME,PATH,MAJ:MIN,TYPE,SIZE,MODEL,SERIAL,TRAN,RM,RO,FSTYPE,LABEL,MOUNTPOINTS"}

// ParseLsblk turns lsblk JSON into disks. Only TYPE=disk and TYPE=loop
// devices are returned; optical drives, zram and the like are skipped.
func ParseLsblk(data []byte) ([]Disk, error) {
	var out lsblkOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("parse lsblk output: %w", err)
	}
	var disks []Disk
	for _, d := range out.Blockdevices {
		if d.Type != "disk" && d.Type != "loop" {
			continue
		}
		if strings.HasPrefix(baseName(d.Name), "zram") {
			continue
		}
		disks = append(disks, Disk{
			Path:      d.Path,
			Name:      baseName(d.Name),
			MajMin:    d.MajMin,
			Size:      d.Size,
			Model:     strings.TrimSpace(deref(d.Model)),
			Serial:    strings.TrimSpace(deref(d.Serial)),
			Transport: deref(d.Tran),
			Removable: d.RM,
			ReadOnly:  d.RO,
			Type:      d.Type,
			Children:  convertParts(d.Children),
		})
	}
	return disks, nil
}

func convertParts(devs []lsblkDev) []Part {
	var parts []Part
	for _, c := range devs {
		var mps []string
		for _, m := range c.Mountpoints {
			if m != nil && *m != "" {
				mps = append(mps, *m)
			}
		}
		parts = append(parts, Part{
			Path:       c.Path,
			Name:       baseName(c.Name),
			MajMin:     c.MajMin,
			FSType:     deref(c.FSType),
			Label:      deref(c.Label),
			Size:       c.Size,
			Mountpoint: mps,
			Children:   convertParts(c.Children),
		})
	}
	return parts
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func baseName(n string) string {
	if i := strings.LastIndexByte(n, '/'); i >= 0 {
		return n[i+1:]
	}
	return n
}

// Describe is a one-line human description, e.g.
// "/dev/nvme0n1  Samsung SSD 990 PRO 2TB  1.8 TiB  nvme".
func (d Disk) Describe() string {
	parts := []string{d.Path}
	if d.Model != "" {
		parts = append(parts, d.Model)
	}
	parts = append(parts, HumanSize(d.Size))
	if d.Transport != "" {
		parts = append(parts, d.Transport)
	}
	return strings.Join(parts, "  ")
}

// Contents describes in words what is on the disk now, for the erase
// confirmation: one line per partition.
func (d Disk) Contents() []string {
	if len(d.Children) == 0 {
		return []string{"no partitions (the disk looks empty)"}
	}
	var lines []string
	for _, p := range d.Children {
		desc := fmt.Sprintf("%s  %s", p.Path, HumanSize(p.Size))
		switch {
		case p.FSType != "" && p.Label != "":
			desc += fmt.Sprintf("  %s \"%s\"", p.FSType, p.Label)
		case p.FSType != "":
			desc += "  " + p.FSType
		default:
			desc += "  unknown contents"
		}
		lines = append(lines, desc)
	}
	return lines
}

// HumanSize formats bytes in binary units with one decimal.
func HumanSize(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit && exp < 5; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

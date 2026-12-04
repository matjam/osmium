package disk

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// MinSize is the smallest disk Osmium installs to.
const MinSize = 16 << 30

// Safety errors, matchable with errors.Is.
var (
	ErrNotLive    = errors.New("not running from the Osmium live ISO")
	ErrNotLoop    = errors.New("outside the live ISO only loop devices may be used")
	ErrInUse      = errors.New("disk is in use")
	ErrReadOnly   = errors.New("disk is read-only")
	ErrTooSmall   = errors.New("disk is too small")
	ErrNotADisk   = errors.New("not a whole disk")
	ErrNoSuchDisk = errors.New("no such disk")
)

// Environment is what the safety gate knows about where it is running.
type Environment struct {
	// Live is true when booted from the Osmium live ISO.
	Live bool
	// IKnowWhatImDoing is the developer override flag.
	IKnowWhatImDoing bool
}

// Authorize decides whether the installer may touch any disk at all from
// this environment, and whether d in particular is allowed. On the live
// ISO any disk may be chosen. Elsewhere the override flag is needed and
// even then only loop devices are accepted, so a developer cannot erase a
// real disk of the machine they are working on.
func Authorize(env Environment, d Disk) error {
	if env.Live {
		return nil
	}
	if !env.IKnowWhatImDoing {
		return fmt.Errorf("%w: refusing to touch any disk (boot the Osmium ISO, or pass --i-know-what-im-doing with a loop device)", ErrNotLive)
	}
	if d.Type != "loop" {
		return fmt.Errorf("%w: %s is a %s", ErrNotLoop, d.Path, d.Type)
	}
	return nil
}

// Usage is what the system reports as in use, independent of lsblk.
type Usage struct {
	// MountedMajMin holds the maj:min of every mount, from
	// /proc/self/mountinfo. btrfs reports an anonymous 0:N device here,
	// so MountedSources is checked as well.
	MountedMajMin map[string]bool
	// MountedSources holds the source device path of every mount.
	MountedSources map[string]bool
	// Swaps holds device paths from /proc/swaps.
	Swaps map[string]bool
}

// CheckErasable returns nil if d can be erased: it is a writable whole
// disk, big enough, and nothing on it is mounted, used as swap, or held
// open by another device (an unlocked LUKS volume, LVM, RAID).
func CheckErasable(d Disk, u Usage) error {
	if d.Type != "disk" && d.Type != "loop" {
		return fmt.Errorf("%w: %s is a %s", ErrNotADisk, d.Path, d.Type)
	}
	if d.ReadOnly {
		return fmt.Errorf("%w: %s", ErrReadOnly, d.Path)
	}
	if d.Size < MinSize {
		return fmt.Errorf("%w: %s is %s, need at least %s", ErrTooSmall, d.Path, HumanSize(d.Size), HumanSize(MinSize))
	}
	if u.mounted(d.MajMin, d.Path) || u.Swaps[d.Path] {
		return fmt.Errorf("%w: %s itself is mounted or used as swap", ErrInUse, d.Path)
	}
	return checkParts(d.Children, u, 0)
}

func checkParts(parts []Part, u Usage, depth int) error {
	for _, p := range parts {
		if len(p.Mountpoint) > 0 {
			return fmt.Errorf("%w: %s is mounted at %s", ErrInUse, p.Path, strings.Join(p.Mountpoint, ", "))
		}
		if u.mounted(p.MajMin, p.Path) {
			return fmt.Errorf("%w: %s is mounted", ErrInUse, p.Path)
		}
		if u.Swaps[p.Path] {
			return fmt.Errorf("%w: %s is in use as swap", ErrInUse, p.Path)
		}
		if depth == 0 && len(p.Children) > 0 {
			return fmt.Errorf("%w: %s is held open by %s (close it first)", ErrInUse, p.Path, p.Children[0].Path)
		}
		if err := checkParts(p.Children, u, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (u Usage) mounted(majMin, path string) bool {
	return u.MountedMajMin[majMin] || u.MountedSources[path]
}

// ParseMountinfo returns the maj:min and the source of every mount in a
// /proc/self/mountinfo dump.
func ParseMountinfo(data []byte) (majMin, sources map[string]bool) {
	majMin, sources = map[string]bool{}, map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := sc.Text()
		f := strings.Fields(line)
		if len(f) > 2 {
			majMin[f[2]] = true
		}
		// Optional fields end at " - ", followed by fstype and source.
		if _, rest, ok := strings.Cut(line, " - "); ok {
			if g := strings.Fields(rest); len(g) > 1 {
				sources[g[1]] = true
			}
		}
	}
	return majMin, sources
}

// ParseSwaps returns the device paths in a /proc/swaps dump.
func ParseSwaps(data []byte) map[string]bool {
	out := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) > 0 {
			out[f[0]] = true
		}
	}
	return out
}

// Find returns the disk with the given path.
func Find(disks []Disk, path string) (Disk, error) {
	for _, d := range disks {
		if d.Path == path {
			return d, nil
		}
	}
	return Disk{}, fmt.Errorf("%w: %s", ErrNoSuchDisk, path)
}

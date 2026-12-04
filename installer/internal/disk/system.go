package disk

import (
	"context"
	"fmt"
	"os"
)

// LiveMarker is created by the Osmium ISO's airootfs.
const LiveMarker = "/etc/osmium-live"

// archisoBootMount exists only on a running archiso live system.
const archisoBootMount = "/run/archiso"

// OutputRunner runs a command and returns its stdout.
type OutputRunner interface {
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
}

// IsLive reports whether this is the Osmium live ISO: both the marker the
// ISO ships and the archiso runtime directory must be present.
func IsLive() bool {
	_, errMarker := os.Stat(LiveMarker)
	_, errArchiso := os.Stat(archisoBootMount)
	return errMarker == nil && errArchiso == nil
}

// List returns the disks lsblk reports.
func List(ctx context.Context, r OutputRunner) ([]Disk, error) {
	out, err := r.Output(ctx, "lsblk", LsblkArgs...)
	if err != nil {
		return nil, fmt.Errorf("list disks: %w", err)
	}
	return ParseLsblk(out)
}

// CurrentUsage reads mounts and swaps from /proc.
func CurrentUsage() (Usage, error) {
	mi, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return Usage{}, fmt.Errorf("read mountinfo: %w", err)
	}
	sw, err := os.ReadFile("/proc/swaps")
	if err != nil {
		return Usage{}, fmt.Errorf("read swaps: %w", err)
	}
	majMin, sources := ParseMountinfo(mi)
	return Usage{MountedMajMin: majMin, MountedSources: sources, Swaps: ParseSwaps(sw)}, nil
}

// Candidates returns every disk, each paired with the reason it cannot be
// used (nil if it can).
func Candidates(ctx context.Context, r OutputRunner, env Environment) ([]Candidate, error) {
	disks, err := List(ctx, r)
	if err != nil {
		return nil, err
	}
	usage, err := CurrentUsage()
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, d := range disks {
		// On the live ISO, loop devices are the live image itself.
		if env.Live && d.Type == "loop" {
			continue
		}
		c := Candidate{Disk: d, Problem: Authorize(env, d)}
		if c.Problem == nil {
			c.Problem = CheckErasable(d, usage)
		}
		out = append(out, c)
	}
	return out, nil
}

// Candidate is a disk and why it can't be erased, if it can't.
type Candidate struct {
	Disk    Disk
	Problem error
}

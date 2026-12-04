package sysinfo

import (
	"bufio"
	"bytes"
	"os"
	"strconv"
	"strings"
)

// Load is a sample of CPU time and memory use. CPU use over an interval
// is the difference between two samples.
type Load struct {
	CPUBusy, CPUTotal  uint64 // jiffies since boot
	MemTotal, MemAvail uint64 // bytes
}

// ReadLoad samples /proc/stat and /proc/meminfo. Unreadable values are 0.
func ReadLoad(p Paths) Load {
	var l Load
	if b, err := os.ReadFile(p.Stat); err == nil {
		l.CPUBusy, l.CPUTotal = ParseStat(b)
	}
	if b, err := os.ReadFile(p.MemInfo); err == nil {
		l.MemTotal = ParseMemTotal(b)
		l.MemAvail = parseMemField(b, "MemAvailable:")
	}
	return l
}

// CPUFraction is the share of CPU time spent busy between prev and l.
func (l Load) CPUFraction(prev Load) float64 {
	if l.CPUTotal <= prev.CPUTotal || l.CPUBusy < prev.CPUBusy {
		return 0
	}
	return float64(l.CPUBusy-prev.CPUBusy) / float64(l.CPUTotal-prev.CPUTotal)
}

// MemFraction is the share of memory in use.
func (l Load) MemFraction() float64 {
	if l.MemTotal == 0 || l.MemAvail > l.MemTotal {
		return 0
	}
	return float64(l.MemTotal-l.MemAvail) / float64(l.MemTotal)
}

// ParseStat reads the aggregate "cpu" line of /proc/stat: busy time and
// total time, in jiffies. Idle and iowait count as not busy.
func ParseStat(b []byte) (busy, total uint64) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		for i, s := range f[1:] {
			v, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return 0, 0
			}
			// Fields 8 and 9 (guest, guest_nice) are already in user/nice.
			if i >= 8 {
				break
			}
			total += v
			if i != 3 && i != 4 { // idle, iowait
				busy += v
			}
		}
		return busy, total
	}
	return 0, 0
}

func parseMemField(b []byte, name string) uint64 {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && f[0] == name {
			kb, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				return 0
			}
			return kb * 1024
		}
	}
	return 0
}

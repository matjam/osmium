package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/matjam/osmium/installer/internal/disk"
)

// readoutLine is one row of the system readout: a label (blank for a
// continuation) and a value with the style it is drawn in.
type readoutLine struct {
	label string
	value string
	style lipgloss.Style
}

// readoutLines describes the machine. It is rebuilt on every render; the
// values come from sysinfo and the disk candidates.
func (m model) readoutLines(valueW int) []readoutLine {
	t := m.theme
	if m.info == nil {
		return []readoutLine{{label: "SCAN", value: "probing hardware", style: t.Faint}}
	}
	in := m.info
	var out []readoutLine
	add := func(label, value string, s lipgloss.Style) {
		out = append(out, readoutLine{label, value, s})
	}
	multi := func(label string, values []string, s lipgloss.Style) {
		for i, v := range values {
			if i > 0 {
				label = ""
			}
			add(label, v, s)
		}
	}

	fw := in.Firmware
	switch {
	case !fw.UEFI:
		add("FW", "BIOS / unknown", t.Warn)
	default:
		add("FW", "UEFI", t.Primary)
	}
	switch {
	case !fw.UEFI:
	case !fw.SecureBootCapable:
		add("SECBT", "not supported", t.Faint)
	case fw.SetupMode:
		add("SECBT", "setup mode · enrol", t.Accent)
	case fw.SecureBoot:
		add("SECBT", "on", t.Primary)
	default:
		add("SECBT", "off · keys present", t.Text)
	}

	cpu := in.CPU
	if cpu.Model != "" {
		add("CPU", cpu.Model, t.Bright)
		add("", fmt.Sprintf("%dC / %dT", cpu.Cores, cpu.Threads), t.Text)
	}
	if in.MemTotal > 0 {
		add("MEM", disk.HumanSize(in.MemTotal), t.Text)
	}
	if len(in.GPUs) > 0 {
		multi("GPU", in.GPUs, t.Text)
	} else {
		add("GPU", "none detected", t.Faint)
	}
	if in.TPM2 {
		add("TPM", "2.0 · disk encryption", t.Primary)
	} else {
		add("TPM", "absent · no encryption", t.Warn)
	}

	var nets []string
	var netStyle = t.Text
	for i, l := range in.Links {
		if i == 3 {
			break
		}
		switch {
		case l.Up && len(l.Addrs) > 0:
			nets = append(nets, l.Name+" "+l.Addrs[0])
		case l.Up:
			nets = append(nets, l.Name+" no address")
		default:
			nets = append(nets, l.Name+" no link")
		}
	}
	if len(nets) == 0 {
		nets, netStyle = []string{"no interfaces"}, t.Warn
	} else if len(in.Links[0].Addrs) == 0 {
		netStyle = t.Warn
	}
	multi("NET", nets, netStyle)

	var disks []string
	for _, c := range m.cfg.Candidates {
		d := c.Disk
		s := strings.TrimPrefix(d.Path, "/dev/") + " " + shortSize(d.Size)
		if d.Transport != "" {
			s += " " + d.Transport
		}
		if c.Problem != nil {
			s += " locked"
		}
		disks = append(disks, s)
	}
	if len(disks) == 0 {
		disks = []string{"none found"}
	}
	multi("DISK", disks, t.Text)
	return out
}

// revealLength is how long the readout takes to type in.
func (m model) revealLength() time.Duration {
	n := 0
	for _, l := range m.readoutLines(40) {
		n += len([]rune(l.value))
	}
	return time.Duration(n) * revealPerChar
}

func (m model) renderReadout(w, h int) string {
	t := m.theme
	const labelW = 7
	valueW := w - 4 - labelW
	lines := m.readoutLines(valueW)

	budget := len(lines) * 1000 // everything shown
	if !m.cfg.NoAnim && m.info != nil {
		budget = int(m.now().Sub(m.infoAt) / revealPerChar)
	}
	var b strings.Builder
	for _, l := range lines {
		v := []rune(l.value)
		shown := min(len(v), max(budget, 0))
		budget -= len(v)
		val := l.style.Render(string(v[:shown]))
		if shown < len(v) && shown >= 0 && budget > -len(v) {
			// The typing head.
			val += t.Bright.Render(string(t.G.Rain[hash3(shown, m.anim.frame, 1)%uint32(len(t.G.Rain))]))
		}
		label := l.label
		if shown == 0 && len(v) > 0 && label != "" {
			label = ""
		}
		b.WriteString(t.kv(label, labelW, val) + "\n")
	}
	if room := h - 2 - len(lines); room >= 6 {
		b.WriteString("\n" + m.loadView(w-4))
	}
	return m.theme.frame(frameQuiet, "SYS.READOUT", "", w, h, b.String())
}

// shortSize is HumanSize without the space and "iB": 1.8T.
func shortSize(b uint64) string {
	s := disk.HumanSize(b)
	s = strings.Replace(s, "iB", "", 1)
	return strings.Replace(s, " ", "", 1)
}

// loadView shows CPU use as a sparkline over the last samples, memory use
// as a bar, and what the terminal can do.
func (m model) loadView(w int) string {
	t := m.theme
	var b strings.Builder
	b.WriteString(t.rule("LOAD", w) + "\n")
	spark := []rune("▁▂▃▄▅▆▇█")
	if t.VT {
		spark = []rune(" ░▒▓█")
	}
	pct := func(f float64) string { return fmt.Sprintf(" %3d%%", int(f*100+0.5)) }
	gw := max(w-4-5, 4)
	var line strings.Builder
	n := min(m.load.n, gw)
	line.WriteString(strings.Repeat(" ", gw-n))
	for i := range n {
		f := m.load.cpu[(m.load.next-n+i+len(m.load.cpu))%len(m.load.cpu)]
		line.WriteRune(spark[min(int(f*float64(len(spark)-1)+0.5), len(spark)-1)])
	}
	b.WriteString(t.Label.Render("CPU ") + t.Primary.Render(line.String()) + t.Bright.Render(pct(m.load.last)) + "\n")
	mem := m.load.mem
	filled := int(mem * float64(gw-2))
	bar := t.Dim.Render(t.G.BarL) + t.Accent.Render(strings.Repeat(t.G.Fill, filled)) +
		t.Faint.Render(strings.Repeat(t.G.Empty, gw-2-filled)) + t.Dim.Render(t.G.BarR)
	b.WriteString(t.Label.Render("MEM ") + bar + t.Bright.Render(pct(mem)) + "\n\n")
	b.WriteString(t.rule("TERM", w) + "\n")
	b.WriteString(t.Faint.Render(m.termDesc()))
	return b.String()
}

func (m model) termDesc() string {
	mode := "truecolor"
	switch {
	case m.theme.ANSI:
		mode = "16 colours"
	case m.profile == colorprofile.ANSI256:
		mode = "256 colours"
	}
	where := "terminal"
	switch {
	case m.vt:
		where = "linux console"
	case os.Getenv("OSMIUM_CONSOLE") == "kmscon":
		where = "kmscon"
	}
	return mode + " · " + where
}

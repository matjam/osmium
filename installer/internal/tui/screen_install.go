package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/lucasb-eyer/go-colorful"
)

// The installer reports each step as it starts. The progress screen lists
// the steps it expects so the whole road is visible; reported steps are
// matched to the plan by prefix, planned steps that are passed over are
// dropped, and unexpected ones are inserted where they happen.

// plannedSteps are prefixes of the install package's step messages.
func plannedSteps(encrypt bool) []string {
	s := []string{"Erasing", "Partitioning"}
	if encrypt {
		s = append(s, "Encrypting the root partition", "Generating the recovery key")
	}
	s = append(s, "Creating file systems", "Creating btrfs subvolumes", "Mounting the new system",
		"Preparing initramfs configuration", "Installing packages", "Configuring the system",
		"Adding the Osmium package repository", "Enabling services", "Installing the Limine boot loader",
		"Signing the boot loader for Secure Boot")
	if encrypt {
		s = append(s, "Sealing the disk key to the TPM")
	}
	return append(s, "Taking the first snapshot", "Adding the snapshot to the boot menu", "Unmounting")
}

// packagesStep is the long one; its progress comes from pacman's output.
const packagesStep = "Installing packages"

type runStep struct {
	name    string
	started time.Time
	ended   time.Time
	planned bool // not yet reported
}

type installRun struct {
	steps   []runStep
	cur     int // index of the running step, -1 before the first
	started time.Time
	ended   time.Time
	failed  bool
}

func newInstallRun(encrypt bool, now time.Time) *installRun {
	r := &installRun{cur: -1, started: now}
	for _, p := range plannedSteps(encrypt) {
		r.steps = append(r.steps, runStep{name: p, planned: true})
	}
	return r
}

// step records that the installer started step s.
func (r *installRun) step(s string, now time.Time) {
	if r.cur >= 0 {
		r.steps[r.cur].ended = now
	}
	match := -1
	for i := r.cur + 1; i < len(r.steps); i++ {
		if r.steps[i].planned && strings.HasPrefix(s, r.steps[i].name) {
			match = i
			break
		}
	}
	if match < 0 {
		// Unexpected: insert after the current step.
		match = r.cur + 1
		r.steps = append(r.steps[:match], append([]runStep{{name: s}}, r.steps[match:]...)...)
	} else {
		// Planned steps passed over did not happen.
		r.steps = append(r.steps[:r.cur+1], r.steps[match:]...)
		match = r.cur + 1
	}
	r.steps[match] = runStep{name: s, started: now}
	r.cur = match
}

func (r *installRun) finish(err error, now time.Time) {
	r.ended = now
	if r.cur >= 0 {
		r.steps[r.cur].ended = now
	}
	if err != nil {
		r.failed = true
		return
	}
	// Anything still planned did not apply.
	r.steps = r.steps[:r.cur+1]
}

// fraction estimates overall progress: the package step weighs as much as
// all the others together, and moves with pacman's package count.
func (r *installRun) fraction(pkgDone, pkgTotal int) float64 {
	if r.ended.After(r.started) && !r.failed {
		return 1
	}
	n := len(r.steps)
	if n == 0 || r.cur < 0 {
		return 0
	}
	weight := func(i int) float64 {
		if strings.HasPrefix(r.steps[i].name, packagesStep) {
			return float64(n - 1)
		}
		return 1
	}
	var total, done float64
	for i := range r.steps {
		total += weight(i)
		if i < r.cur {
			done += weight(i)
		}
	}
	if strings.HasPrefix(r.steps[r.cur].name, packagesStep) && pkgTotal > 0 {
		done += weight(r.cur) * float64(pkgDone) / float64(pkgTotal)
	}
	return done / total
}

func (m model) viewInstalling(w, h int) string {
	t := m.theme
	r := m.run
	if r == nil {
		return ""
	}
	inner := w - 4
	pkgDone, pkgTotal := 0, 0
	if m.cfg.Log != nil {
		pkgDone, pkgTotal = m.cfg.Log.Packages()
	}

	var b strings.Builder
	b.WriteString(t.kv("TARGET", 8, t.Bright.Render(m.answers.Disk)) + t.Dim.Render("  "+t.G.Arrow+"  ") +
		t.kv("NODE ", 5, t.Bright.Render(m.answers.Hostname)) + "\n\n")

	// The step list, scrolled to keep the running step in view.
	listH := max(len(r.steps), 1)
	stepRows := min(listH, max(h/2-6, 4))
	first := min(max(r.cur-stepRows/2, 0), max(len(r.steps)-stepRows, 0))
	now := m.now()
	for i := first; i < min(first+stepRows, len(r.steps)); i++ {
		s := r.steps[i]
		s.name = strings.TrimSuffix(s.name, " (this takes a while)")
		var status, name, dur string
		switch {
		case i < r.cur || (i == r.cur && !r.ended.IsZero() && !r.failed):
			status, name = t.OK.Render("[ OK ]"), t.Text.Render(s.name)
			dur = t.Faint.Render(fmtDur(s.ended.Sub(s.started)))
		case i == r.cur && r.failed:
			status, name = t.Danger.Render("[FAIL]"), t.Warn.Render(s.name)
		case i == r.cur:
			status = t.Dim.Render("[ ") + t.Accent.Render(m.dots()) + t.Dim.Render(" ]")
			name = t.Bright.Render(s.name)
			dur = t.Primary.Render(fmtDur(now.Sub(s.started)))
			if strings.HasPrefix(s.name, packagesStep) && pkgTotal > 0 {
				dur = t.Accent.Render(fmt.Sprintf("%d/%d pkg  ", pkgDone, pkgTotal)) + dur
			}
		default:
			status, name = t.Faint.Render("[    ]"), t.Faint.Render(s.name)
		}
		left := status + " " + name
		gap := inner - lipgloss.Width(left) - lipgloss.Width(dur)
		b.WriteString(left + strings.Repeat(" ", max(gap, 1)) + dur + "\n")
	}
	b.WriteString("\n" + m.progressBar(r.fraction(pkgDone, pkgTotal), inner) + "\n")

	top := b.String()
	topH := strings.Count(top, "\n") + 2
	elapsed := now.Sub(r.started)
	if !r.ended.IsZero() {
		elapsed = r.ended.Sub(r.started)
	}
	tag := "T+" + fmtClock(elapsed)
	upper := m.panel(frameNormal, "DEPLOYMENT", tag, w, topH, top)
	logH := h - topH
	if logH < 4 {
		return upper
	}
	return upper + "\n" + m.logPanel(w, logH)
}

// dots animates the running step's status.
func (m model) dots() string {
	if m.cfg.NoAnim {
		return ".."
	}
	frames := []string{"..", ". ", "..", " ."}
	return frames[(m.anim.frame/2)%len(frames)]
}

// progressBar draws ▕█████▓▒░·······▏  47% with a glint running along
// the filled part.
func (m model) progressBar(f float64, w int) string {
	t := m.theme
	pct := fmt.Sprintf(" %3d%%", int(f*100+0.5))
	barW := max(w-len(pct)-2, 10)
	filled := int(f * float64(barW))
	var b strings.Builder
	b.WriteString(t.Dim.Render(t.G.BarL))
	glint := -1
	if !m.cfg.NoAnim && filled > 4 {
		glint = (m.anim.frame * 2) % (filled + 12)
	}
	for i := range filled {
		st := lipgloss.NewStyle().Foreground(m.barColor(float64(i) / float64(barW)))
		if i == glint || i == glint-1 {
			st = t.Bright
		}
		b.WriteString(st.Render(t.G.Fill))
	}
	trail := []rune(t.G.Partial)
	rest := barW - filled
	for i := range min(len(trail), rest) {
		b.WriteString(t.Accent.Render(string(trail[i])))
	}
	if rest > len(trail) {
		b.WriteString(t.Faint.Render(strings.Repeat(t.G.Empty, rest-len(trail))))
	}
	b.WriteString(t.Dim.Render(t.G.BarR))
	b.WriteString(t.Bright.Render(pct))
	return b.String()
}

// barColor shades the bar from the dim colour to the primary one (in 16
// colours, just primary).
func (m model) barColor(x float64) color.Color {
	t := m.theme
	if t.ANSI {
		return t.C.Primary
	}
	a, ok1 := colorful.MakeColor(t.C.Dim)
	b, ok2 := colorful.MakeColor(t.C.Primary)
	if !ok1 || !ok2 {
		return t.C.Primary
	}
	return a.BlendLab(b, min(0.3+x, 1)).Clamped()
}

// logPanel shows the tail of the install log.
func (m model) logPanel(w, h int) string {
	t := m.theme
	rows := h - 2
	var b strings.Builder
	if m.cfg.Log == nil {
		b.WriteString(t.Faint.Render("(no log attached)"))
	} else {
		for _, l := range m.cfg.Log.Tail(rows) {
			text, kind := prettyLog(l.Text)
			st := t.Faint
			switch kind {
			case "step":
				st = t.Primary
			case "run":
				st = t.Dim
			case "error":
				st = t.Warn
			}
			prefix := t.Faint.Render(fmt.Sprintf("%04X %s ", l.Seq&0xFFFF, l.At.Format("15:04:05.000"))) + t.Dim.Render(t.G.V+" ")
			b.WriteString(prefix + st.Render(text) + "\n")
		}
	}
	tag := "/var/log/osmium-install.log"
	if m.cfg.Demo {
		tag = "demo · memory only"
	}
	return t.frame(frameQuiet, "SYSLOG", tag, w, h, b.String())
}

func fmtDur(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%5.1fs", d.Seconds())
	}
	return fmt.Sprintf("%2dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

func fmtClock(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

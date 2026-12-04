package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// frameStyle selects a frame's look.
type frameStyle int

const (
	frameNormal frameStyle = iota
	frameDanger            // double lines in the danger colour
	frameQuiet             // dim corners, for secondary panels
)

// frame draws a w×h box with a "[ TITLE ]" label in its top edge and an
// optional tag in its bottom edge. Body lines are clipped and padded to
// the inner width; the body is clipped or padded to the inner height.
func (t *Theme) frame(fs frameStyle, title, tag string, w, h int, body string) string {
	if w < 8 || h < 3 {
		return ""
	}
	g := t.G
	h1, v1, tl, tr, bl, br := g.H, g.V, g.CornerTL, g.CornerTR, g.CornerBL, g.CornerBR
	line, corner, label := t.Dim, t.Primary, t.Title
	switch fs {
	case frameDanger:
		h1, v1, tl, tr, bl, br = g.DH, g.DV, g.DTL, g.DTR, g.DBL, g.DBR
		line, corner, label = t.Danger, t.Danger, t.Warn
	case frameQuiet:
		corner, label = t.Dim, t.Label
	}
	inner := w - 2

	var b strings.Builder
	// Top edge: ┌─[ TITLE ]────┐
	top := corner.Render(tl) + line.Render(h1)
	used := 1
	if title != "" {
		lbl := line.Render("[ ") + label.Render(title) + line.Render(" ]")
		top += lbl
		used += lipgloss.Width(lbl)
	}
	top += line.Render(strings.Repeat(h1, max(inner-used, 0))) + corner.Render(tr)
	b.WriteString(top + "\n")

	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	for i := range h - 2 {
		s := ""
		if i < len(lines) {
			s = lines[i]
		}
		b.WriteString(line.Render(v1) + " " + t.fit(s, inner-2) + " " + line.Render(v1) + "\n")
	}

	// Bottom edge: └──── tag ─┘
	bot := corner.Render(bl)
	if tag != "" {
		tg := " " + tag + " "
		bot += line.Render(strings.Repeat(h1, max(inner-lipgloss.Width(tg)-1, 0))) + t.Faint.Render(tg) + line.Render(h1)
	} else {
		bot += line.Render(strings.Repeat(h1, inner))
	}
	b.WriteString(bot + corner.Render(br))
	return b.String()
}

// fit clips s to w cells and pads it with spaces to exactly w.
func (t *Theme) fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, t.G.Ellipsis)
	}
	if pad := w - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// padLines makes every line of s exactly w cells wide and s exactly h
// lines tall.
func (t *Theme) padLines(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	out := make([]string, h)
	for i := range h {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out[i] = t.fit(l, w)
	}
	return strings.Join(out, "\n")
}

// rule is a horizontal separator with an optional label: ── LABEL ─────
func (t *Theme) rule(label string, w int) string {
	if label == "" {
		return t.Dim.Render(strings.Repeat(t.G.H, w))
	}
	l := t.Dim.Render(t.G.H+t.G.H+" ") + t.Label.Render(label) + " "
	return l + t.Dim.Render(strings.Repeat(t.G.H, max(w-lipgloss.Width(l), 0)))
}

// kv renders a label column and a value.
func (t *Theme) kv(label string, width int, value string) string {
	return t.Label.Render(t.fit(label, width)) + value
}

// para word-wraps text to w cells, styling each line.
func (t *Theme) para(st lipgloss.Style, text string, w int) []string {
	var out []string
	for _, l := range strings.Split(ansi.Wordwrap(text, max(w, 10), ""), "\n") {
		out = append(out, st.Render(l))
	}
	return out
}

// wrapKV is kv with the value word-wrapped under itself.
func wrapKV(t *Theme, label string, lw int, value string, st lipgloss.Style, w int) []string {
	lines := t.para(st, value, w-lw)
	for i := range lines {
		if i == 0 {
			lines[i] = t.kv(label, lw, lines[i])
		} else {
			lines[i] = strings.Repeat(" ", lw) + lines[i]
		}
	}
	return lines
}

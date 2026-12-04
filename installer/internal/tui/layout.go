package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Minimum terminal size for the full layout.
const (
	minWidth   = 60
	minHeight  = 18
	readoutMin = 100 // narrower terminals hide the system readout
)

// dims splits the screen: the main panel, the readout beside it (0 when
// hidden) and the height they share.
func (m model) dims() (mainW, readW, bodyH int) {
	bodyH = m.height - 3 // header, breadcrumbs, footer
	if m.width >= readoutMin {
		readW = min(44, max(36, m.width/3))
	}
	mainW = m.width
	if readW > 0 {
		mainW -= readW + 1
	}
	return mainW, readW, bodyH
}

// layoutLists sizes the lists to the panel they are drawn in.
func (m *model) layoutLists() {
	mainW, _, bodyH := m.dims()
	w := max(mainW-4, 10)
	h := max(bodyH-2, 3)
	// The disk list is only as tall as its items, so the partition map
	// sits right under it.
	m.disks.SetSize(w, min(max(h-4-diskMapLines, 3), 3*len(m.disks.Items())+1))
	m.zones.SetSize(w, max(h-4, 3))
	m.keymaps.SetSize(w, max(h-4, 3))
}

func (m model) render() string {
	if m.width < minWidth || m.height < minHeight {
		return m.theme.Warn.Render("OSMIUM") + "\n" +
			m.theme.Text.Render("Make the terminal at least 80x24 to install.")
	}
	if m.intro.active {
		return m.renderIntro()
	}
	mainW, readW, bodyH := m.dims()
	main := m.renderStage(mainW, bodyH)
	body := m.theme.padLines(main, mainW, bodyH)
	if readW > 0 {
		body = lipgloss.JoinHorizontal(lipgloss.Top, body, " ", m.renderReadout(readW, bodyH))
	}
	return m.header() + "\n" + m.crumbs() + "\n" + body + "\n" + m.footer()
}

func (m model) renderStage(w, h int) string {
	switch m.stage {
	case stageDisk:
		return m.viewDisk(w, h)
	case stageHostname:
		return m.viewHostname(w, h)
	case stageTimezone:
		return m.viewPick(w, h, "TIME ZONE", &m.zones, m.zoneDetail())
	case stageKeymap:
		return m.viewPick(w, h, "KEYMAP", &m.keymaps, m.keymapDetail())
	case stageAccount:
		return m.viewAccount(w, h)
	case stageConfirm:
		return m.viewConfirm(w, h)
	case stageInstalling:
		return m.viewInstalling(w, h)
	case stageDone:
		return m.viewDone(w, h)
	case stageFailed:
		return m.viewFailed(w, h)
	}
	return ""
}

// panel frames a screen; its title decodes for a moment after the screen
// appears.
func (m model) panel(fs frameStyle, title, tag string, w, h int, body string) string {
	return m.theme.frame(fs, m.decode(title, m.stageAt, 0), tag, w, h, body)
}

func (m model) header() string {
	t := m.theme
	left := t.Reverse.Render(" OSMIUM ") + " " + t.Primary.Render("INSTALL.SYS") +
		t.Dim.Render(" "+t.G.Sep+" ") + t.Faint.Render(versionOr(m.cfg.Version))
	clock := ""
	if !m.clock.IsZero() {
		clock = t.Bright.Render(m.clock.Format("15:04:05")) + " " + t.Faint.Render(m.clock.Format("MST"))
	}
	node := t.Dim.Render("NODE ") + t.Text.Render(nodeName(m.answers.Hostname)) + " "
	// Drop detail from the right until it fits.
	candidates := []string{node + clock, clock}
	if m.cfg.Demo {
		candidates = []string{
			t.Warn.Render("[ DEMO · NOTHING IS WRITTEN ]") + " " + node + clock,
			t.Warn.Render("[ DEMO ]") + " " + node + clock,
			t.Warn.Render("[ DEMO ]") + " " + clock,
		}
	}
	for _, right := range candidates {
		if gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 2; gap >= 3 {
			return left + " " + t.Dim.Render(strings.Repeat(t.G.H, gap)) + " " + right
		}
	}
	return t.fit(left, m.width)
}

func versionOr(v string) string {
	if v == "" {
		return "dev"
	}
	return v
}

func nodeName(h string) string {
	if h == "" {
		return "unassigned"
	}
	return h
}

// The screens in order, as the breadcrumbs name them.
var crumbNames = []string{"TARGET", "IDENT", "ZONE", "KEYMAP", "ACCOUNT", "COMMIT", "DEPLOY", "KEY"}

func (m model) crumbs() string {
	t := m.theme
	cur := int(m.stage)
	if m.stage == stageFailed {
		cur = int(stageInstalling)
	}
	var parts []string
	for i, name := range crumbNames {
		label := "0" + string(rune('1'+i)) + " " + name
		switch {
		case i == cur && m.stage == stageFailed:
			parts = append(parts, t.Danger.Render("["+label+"]"))
		case i == cur:
			parts = append(parts, t.Reverse.Render(" "+label+" "))
		case i < cur:
			parts = append(parts, t.Primary.Render(" "+label+" "))
		default:
			parts = append(parts, t.Faint.Render(" "+label+" "))
		}
	}
	s := " " + strings.Join(parts, t.Dim.Render(t.G.H))
	if lipgloss.Width(s) > m.width {
		// Narrow: only the current step.
		last := len(crumbNames) - 1
		s = " " + t.Reverse.Render(" 0"+string(rune('1'+min(cur, last)))+" "+crumbNames[min(cur, last)]+" ")
	}
	return s
}

type hint struct{ key, desc string }

func (m model) hints() []hint {
	switch m.stage {
	case stageDisk:
		return []hint{{"↑↓", "select"}, {"enter", "target"}, {"ctrl+c", "abort"}}
	case stageHostname:
		return []hint{{"type", "name"}, {"enter", "accept"}, {"esc", "back"}, {"ctrl+c", "abort"}}
	case stageTimezone, stageKeymap:
		l := m.zones
		if m.stage == stageKeymap {
			l = m.keymaps
		}
		if l.SettingFilter() {
			return []hint{{"type", "filter"}, {"enter", "apply"}, {"esc", "clear"}}
		}
		return []hint{{"↑↓", "select"}, {"/", "search"}, {"enter", "accept"}, {"esc", "back"}}
	case stageAccount:
		return []hint{{"tab", "next field"}, {"enter", "accept"}, {"esc", "back"}, {"ctrl+c", "abort"}}
	case stageConfirm:
		return []hint{{"erase", "type to arm"}, {"enter", "commit"}, {"esc", "back"}, {"ctrl+c", "abort"}}
	case stageInstalling:
		return []hint{{"", "do not power off"}}
	case stageDone:
		return []hint{{"enter", "reboot"}, {"q", "shell"}}
	case stageFailed:
		return []hint{{"q", "shell"}, {"enter", "shell"}}
	}
	return nil
}

func (m model) footer() string {
	t := m.theme
	var parts []string
	for _, h := range m.hints() {
		if h.key == "" {
			parts = append(parts, t.Warn.Render(h.desc))
			continue
		}
		parts = append(parts, t.Key.Render(h.key)+" "+t.KeyHint.Render(h.desc))
	}
	left := " " + strings.Join(parts, t.Faint.Render("  "+t.G.Bullet+"  "))
	key := "F2"
	if m.vt {
		key = "ctrl+t"
	}
	right := t.Key.Render(key) + " " + t.KeyHint.Render("palette ") +
		t.Accent.Render(strings.ToUpper(t.Palette.Name)) + " "
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return t.fit(left, m.width)
	}
	return left + strings.Repeat(" ", gap) + right
}

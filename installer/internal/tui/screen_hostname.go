package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/matjam/osmium/installer/internal/answers"
)

func (m model) updateHostname(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch {
	case isKey(msg, "esc"):
		m.enterStage(stageDisk)
		m.problem = ""
		return m, m.kick()
	case isKey(msg, "enter"):
		h := m.hostnameValue()
		if !answers.ValidHostname(h) {
			m.problem = "Use lowercase letters, digits and hyphens (not at the start or end), at most 63."
			return m, nil
		}
		m.answers.Hostname = h
		m.problem = ""
		m.enterStage(stageTimezone)
		return m, m.kick()
	}
	var cmd tea.Cmd
	m.hostname, cmd = m.hostname.Update(msg)
	if _, ok := msg.(tea.KeyPressMsg); ok {
		m.problem = ""
	}
	return m, cmd
}

// hostnameValue is the typed name, or the placeholder if nothing is typed.
func (m model) hostnameValue() string {
	h := strings.TrimSpace(m.hostname.Value())
	if h == "" {
		h = m.hostname.Placeholder
	}
	return h
}

func (m model) viewHostname(w, h int) string {
	t := m.theme
	var b strings.Builder
	b.WriteString(t.Text.Render("Name this machine on the network.") + "\n\n")
	state := t.OK.Render("[ VALID ]")
	if !answers.ValidHostname(m.hostnameValue()) {
		state = t.Warn.Render("[ INVALID ]")
	}
	b.WriteString(t.Label.Render("HOSTNAME ") + t.Accent.Render(t.G.Arrow+" ") + m.hostname.View() + "\n")
	b.WriteString(t.Dim.Render(strings.Repeat(t.G.H, min(w-8, 48))) + " " + state + "\n\n")
	for _, rule := range []string{
		"lowercase letters a-z, digits 0-9 and hyphens",
		"1 to 63 characters, no hyphen at either end",
		"empty means " + m.hostname.Placeholder,
	} {
		b.WriteString(t.Dim.Render(" "+t.G.Bullet+" ") + t.Faint.Render(rule) + "\n")
	}
	if m.problem != "" {
		b.WriteString("\n" + t.Danger.Render("!! ") + t.Warn.Render(m.problem))
	}
	return m.panel(frameNormal, "NODE IDENT", "02", w, h, b.String())
}

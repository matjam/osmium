package tui

import (
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

// updatePick has a pointer receiver: l and set refer to the caller's model.
func (m *model) updatePick(msg tea.Msg, l *list.Model, set func(string), next stage) (tea.Model, tea.Cmd) {
	if !l.SettingFilter() {
		switch {
		case isKey(msg, "esc") && l.FilterState() == list.Unfiltered:
			m.enterStage(m.stage - 1)
			if m.stage == stageHostname {
				return *m, tea.Batch(m.hostname.Focus(), m.kick())
			}
			return *m, m.kick()
		case isKey(msg, "enter"):
			if it, ok := l.SelectedItem().(item); ok {
				set(it.value)
				m.enterStage(next)
				if next == stageConfirm {
					m.confirm.SetValue("")
					return *m, tea.Batch(m.confirm.Focus(), m.kick())
				}
			}
			return *m, m.kick()
		}
	}
	var cmd tea.Cmd
	*l, cmd = l.Update(msg)
	return *m, cmd
}

func (m model) viewPick(w, h int, title string, l *list.Model, detail string) string {
	var b strings.Builder
	b.WriteString(detail + "\n\n")
	b.WriteString(l.View())
	tag := ""
	if n := len(l.VisibleItems()); l.FilterState() != list.Unfiltered {
		tag = strings.ToUpper(l.FilterValue()) + " · " + strconv.Itoa(n) + " MATCH"
	} else {
		tag = strconv.Itoa(len(l.Items())) + " ENTRIES"
	}
	return m.panel(frameNormal, title, tag, w, h, b.String())
}

// zoneDetail shows the time in the highlighted zone.
func (m model) zoneDetail() string {
	t := m.theme
	it, ok := m.zones.SelectedItem().(item)
	if !ok {
		return t.Text.Render("Where is this machine?")
	}
	line := t.Text.Render("Where is this machine? ") + t.Dim.Render("Local time in ") + t.Primary.Render(it.value) + t.Dim.Render(": ")
	loc, err := time.LoadLocation(it.value)
	if err != nil || m.clock.IsZero() {
		return line + t.Faint.Render("--:--")
	}
	now := m.clock.In(loc)
	return line + t.Bright.Render(now.Format("15:04")) + " " + t.Faint.Render(now.Format("MST"))
}

func (m model) keymapDetail() string {
	t := m.theme
	return t.Text.Render("Keyboard layout for the installed system's console.")
}

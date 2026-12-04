package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// confirmWord must be typed to start the install.
const confirmWord = "erase"

func (m model) updateConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch {
	case isKey(msg, "esc"):
		m.confirm.Blur()
		return m, m.enterAccount()
	case isKey(msg, "enter"):
		if strings.TrimSpace(strings.ToLower(m.confirm.Value())) != confirmWord {
			m.problem = "Type the word erase to continue, or press Esc to go back."
			return m, nil
		}
		m.answers.ConfirmErase = m.answers.Disk
		m.problem = ""
		m.enterStage(stageInstalling)
		m.run = newInstallRun(m.cfg.Encrypt, m.now())
		m.progress = make(chan string, 16)
		return m, tea.Batch(startInstall(m.ctx, m.cfg.Install, m.answers, m.progress), waitProgress(m.progress), m.kick())
	}
	var cmd tea.Cmd
	m.confirm, cmd = m.confirm.Update(msg)
	if _, ok := msg.(tea.KeyPressMsg); ok {
		m.problem = ""
	}
	return m, cmd
}

// viewConfirm always shows the disk, the warning and the typed
// confirmation; on a short screen it drops spacing, then the serial, then
// lists fewer partitions (saying how many more there are).
func (m model) viewConfirm(w, h int) string {
	t := m.theme
	inner := w - 4
	d := m.chosen
	const lw = 10

	warn := "EVERYTHING ON THIS DISK WILL BE ERASED"
	pad := max((inner-len(warn)-4)/2, 0)
	head := []string{strings.Repeat(" ", pad) + t.Danger.Render("▲ ") + t.Bright.Render(warn) + t.Danger.Render(" ▲")}
	target := wrapKV(t, "TARGET", lw, d.Describe(), t.Bright, inner)
	serial := []string{t.kv("SERIAL", lw, t.Text.Render(d.Serial))}
	if d.Serial == "" {
		serial = nil
	}
	contents := d.Contents()
	destroyed := t.para(t.Danger, "All of it will be permanently destroyed. It cannot be recovered.", inner)

	var settings []string
	if inner >= 72 {
		settings = []string{t.Label.Render("HOSTNAME ") + t.Bright.Render(m.answers.Hostname) +
			t.Label.Render("   TIMEZONE ") + t.Bright.Render(m.answers.Timezone) +
			t.Label.Render("   KEYMAP ") + t.Bright.Render(m.answers.Keymap)}
	} else {
		settings = []string{
			t.kv("HOSTNAME", lw, t.Bright.Render(m.answers.Hostname)),
			t.kv("TIMEZONE", lw, t.Bright.Render(m.answers.Timezone)),
			t.kv("KEYMAP", lw, t.Bright.Render(m.answers.Keymap)),
		}
	}
	// The account: its name, never the password.
	user := t.Bright.Render(m.answers.UserName)
	if m.answers.RealName != "" {
		user += t.Text.Render(" (" + m.answers.RealName + ")")
	}
	user += t.Faint.Render(" · administrator · encrypted home")
	if inner >= 72 {
		settings = append(settings, t.fit(t.Label.Render("USER ")+user, inner))
	} else {
		settings = append(settings, t.fit(t.kv("USER", lw, user), inner))
	}
	var crypt []string
	if m.cfg.Encrypt {
		crypt = wrapKV(t, "CRYPT", lw, "A TPM2 chip was found: the system disk will be encrypted and unlocked "+
			"automatically at boot. You will be shown a recovery key once; write it down.", t.Primary, inner)
	} else {
		crypt = wrapKV(t, "CRYPT", lw, "No TPM2 chip was found: the system disk will NOT be encrypted. "+
			"Your home directory is still encrypted with your login password.", t.Warn, inner)
	}

	foot := []string{t.Warn.Render("Type erase to continue: ") + m.confirm.View()}
	if strings.TrimSpace(strings.ToLower(m.confirm.Value())) == confirmWord {
		foot = append(foot, t.Danger.Render("ARMED "+t.G.Arrow+" press enter to erase "+d.Path))
	} else {
		foot = append(foot, t.Faint.Render("Esc to go back, Ctrl+C to quit without changing anything"))
	}
	if m.problem != "" {
		foot = append(foot, t.Danger.Render("!! ")+t.Warn.Render(m.problem))
	}

	avail := h - 2
	fixed := len(head) + len(target) + 1 + len(destroyed) + 1 + len(settings) + len(crypt) + len(foot)
	room := avail - fixed // for blanks, serial and partition lines
	blanks := min(max(room-len(serial)-len(contents), 0), 5)
	if room < len(serial)+len(contents) {
		serial = nil
	}
	shown := len(contents)
	if over := len(contents) - (room - blanks - len(serial)); over > 0 {
		shown = max(len(contents)-over-1, 1)
	}
	gap := func() []string {
		if blanks > 0 {
			blanks--
			return []string{""}
		}
		return nil
	}

	var lines []string
	lines = append(lines, head...)
	lines = append(lines, gap()...)
	lines = append(lines, target...)
	lines = append(lines, serial...)
	lines = append(lines, t.kv("HOLDS", lw, ""))
	for _, c := range contents[:shown] {
		lines = append(lines, "  "+t.Warn.Render(t.G.Bullet)+" "+t.Text.Render(c))
	}
	if shown < len(contents) {
		lines = append(lines, "  "+t.Warn.Render(fmt.Sprintf("%s and %d more partitions", t.G.Ellipsis, len(contents)-shown)))
	}
	lines = append(lines, gap()...)
	lines = append(lines, destroyed...)
	lines = append(lines, gap()...)
	lines = append(lines, t.rule("OSMIUM WILL BE INSTALLED WITH", inner))
	lines = append(lines, settings...)
	lines = append(lines, crypt...)
	lines = append(lines, gap()...)
	lines = append(lines, foot...)
	if len(lines) > avail {
		// Too short for everything: the typed confirmation stays.
		lines = append(lines[:max(avail-len(foot), 0)], foot...)
	}
	return m.panel(frameDanger, "! IRREVERSIBLE OPERATION !", "06", w, h, strings.Join(lines, "\n"))
}

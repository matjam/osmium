package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/matjam/osmium/installer/internal/install"
)

// The done screen puts legibility first: the recovery key is large,
// high-contrast and grouped for copying by hand.

func (m model) viewDone(w, h int) string {
	t := m.theme
	inner := w - 4
	var b strings.Builder
	b.WriteString(t.OK.Render("[ OK ] ") + t.Bright.Render("Osmium is installed.") + "\n\n")
	para := func(st lipgloss.Style, text string) {
		b.WriteString(strings.Join(t.para(st, text, inner), "\n") + "\n")
	}
	if m.result.Encrypted {
		para(t.Warn, "Write down this recovery key now. It is shown only once.")
		b.WriteString("\n" + m.recoveryKey(inner) + "\n")
		para(t.Text, "You need it only if the computer stops unlocking its disk by itself "+
			"(for example after a firmware or Secure Boot change).")
		b.WriteString("\n")
	}
	for _, l := range strings.Split(install.SecureBootSummary(m.result.SecureBoot), "\n") {
		para(t.Text, l)
	}
	b.WriteString("\n")
	acct := t.Text
	if m.result.Account.Error != "" {
		acct = t.Warn
	}
	para(acct, strings.ReplaceAll(install.AccountSummary(m.result.Account), "\n", " "))
	b.WriteString("\n")
	para(t.Text, "Remove the installation media.")
	b.WriteString("\n")
	b.WriteString(t.Key.Render("Enter") + t.KeyHint.Render(" to reboot, ") + t.Key.Render("q") + t.KeyHint.Render(" to exit to a shell"))
	title := "DEPLOYMENT COMPLETE"
	if m.result.Encrypted {
		title = "RECOVERY KEY"
	}
	return m.panel(frameNormal, title, "08", w, h, b.String())
}

// recoveryKey lays the key out in numbered groups, each split in half,
// then repeats it on one line exactly as it must be typed.
func (m model) recoveryKey(w int) string {
	t := m.theme
	key := m.result.RecoveryKey
	groups := strings.Split(key, "-")
	cell := 16 // "1  abcd efgh" plus gap
	perRow := max(min(4, (w-4)/cell), 1)
	var b strings.Builder
	for i, g := range groups {
		if i%perRow == 0 {
			b.WriteString("    ")
		}
		half := g
		if len(g) == 8 {
			half = g[:4] + " " + g[4:]
		}
		b.WriteString(t.Dim.Render(fmt.Sprintf("%d ", i+1)) + t.Bright.Render(half))
		if pad := cell - 2 - len(half); i%perRow != perRow-1 && i != len(groups)-1 {
			b.WriteString(strings.Repeat(" ", max(pad, 2)))
		}
		if i%perRow == perRow-1 || i == len(groups)-1 {
			b.WriteString("\n\n")
		}
	}
	// Wrap only between groups.
	line := ansi.Wordwrap(key, w-4, "-")
	b.WriteString(t.Dim.Render("  as typed:") + "\n")
	for _, l := range strings.Split(line, "\n") {
		b.WriteString("    " + t.Bright.Render(l) + "\n")
	}
	return b.String()
}

func (m model) viewFailed(w, h int) string {
	t := m.theme
	inner := w - 4
	var b strings.Builder
	b.WriteString(t.Danger.Render("[FAIL] ") + t.Bright.Render("The installation failed.") + "\n\n")
	msg := fmt.Sprint(m.err)
	for _, l := range strings.Split(ansi.Wordwrap(msg, inner-2, " "), "\n") {
		b.WriteString(t.Warn.Render(l) + "\n")
	}
	b.WriteString("\n" + t.Text.Render("The full log is in /var/log/osmium-install.log.") + "\n\n")
	b.WriteString(t.Key.Render("q") + t.KeyHint.Render(" to exit to a shell"))
	top := b.String()
	topH := min(strings.Count(top, "\n")+3, h)
	upper := m.panel(frameDanger, "DEPLOYMENT FAILED", "", w, topH, top)
	if h-topH < 4 {
		return upper
	}
	return upper + "\n" + m.logPanel(w, h-topH)
}

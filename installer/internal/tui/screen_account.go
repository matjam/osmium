package tui

import (
	"errors"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/secret"
)

// The account screen asks for the user's login name, an optional real
// name and the password, twice. The installer creates the account as an
// encrypted systemd-homed home, so the password also unlocks the home.

// Account fields, in focus order.
const (
	fieldUser = iota
	fieldReal
	fieldPass
	fieldPass2
	fieldCount
)

// accountForm holds the account screen's inputs.
type accountForm struct {
	inputs [fieldCount]textinput.Model
	focus  int
	// bad is the field the last problem is about, or -1.
	bad int
}

func newAccountForm() accountForm {
	var f accountForm
	limits := [fieldCount]int{answers.MaxUserNameLen, 128, 256, 256}
	for i := range f.inputs {
		in := textinput.New()
		in.Prompt = ""
		in.CharLimit = limits[i]
		if i >= fieldPass {
			in.EchoMode = textinput.EchoPassword
		}
		f.inputs[i] = in
	}
	f.bad = -1
	return f
}

// focusField moves the cursor to field i.
func (f *accountForm) focusField(i int) tea.Cmd {
	f.focus = (i + fieldCount) % fieldCount
	var cmd tea.Cmd
	for j := range f.inputs {
		if j == f.focus {
			cmd = f.inputs[j].Focus()
		} else {
			f.inputs[j].Blur()
		}
	}
	return cmd
}

// clearPasswords empties both password fields. The text input keeps its
// own copy of what was typed, which Go gives no way to wipe; dropping it
// leaves it to the garbage collector.
func (f *accountForm) clearPasswords() {
	f.inputs[fieldPass].SetValue("")
	f.inputs[fieldPass2].SetValue("")
}

func (f accountForm) value(i int) string { return f.inputs[i].Value() }

// check validates the form. It returns the field at fault and a message
// for the person typing; the message never includes the password.
func (f accountForm) check() (int, string) {
	if err := answers.ValidUserName(f.value(fieldUser)); err != nil {
		switch {
		case f.value(fieldUser) == "":
			return fieldUser, "Type a user name."
		case errors.Is(err, answers.ErrReserved):
			return fieldUser, "That name belongs to the system; choose another."
		default:
			return fieldUser, "Use lowercase letters, digits, - and _ (starting with a letter), at most 32."
		}
	}
	if err := answers.ValidRealName(f.value(fieldReal)); err != nil {
		return fieldReal, "The real name can't contain colons or control characters, or start or end with a space."
	}
	pw, pw2 := f.value(fieldPass), f.value(fieldPass2)
	switch {
	case pw == "":
		return fieldPass, "Type a password."
	case answers.ValidPassword(secret.Secret(pw)) != nil:
		return fieldPass, "The password can't contain control characters."
	case pw2 == "":
		return fieldPass2, "Type the password again to confirm it."
	case pw != pw2:
		return fieldPass2, "The passwords don't match. Type them again."
	}
	return -1, ""
}

// enterAccount shows the account screen. Passwords are always typed
// afresh: one that was accepted earlier is wiped.
func (m *model) enterAccount() tea.Cmd {
	m.enterStage(stageAccount)
	m.answers.Password.Wipe()
	m.answers.Password = nil
	m.account.clearPasswords()
	m.account.bad = -1
	m.problem = ""
	focus := fieldUser
	if m.account.value(fieldUser) != "" {
		focus = fieldPass
	}
	return tea.Batch(m.account.focusField(focus), m.kick())
}

func (m model) updateAccount(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := &m.account
	switch {
	case isKey(msg, "esc"):
		m.account.clearPasswords()
		m.problem = ""
		m.enterStage(stageKeymap)
		return m, m.kick()
	case isKey(msg, "tab", "down"):
		return m, f.focusField(f.focus + 1)
	case isKey(msg, "shift+tab", "up"):
		return m, f.focusField(f.focus - 1)
	case isKey(msg, "enter"):
		// Enter accepts the field: a problem in it (or before it) is
		// shown; otherwise the cursor moves on, and on the last field
		// the account is accepted.
		bad, problem := f.check()
		if bad < 0 || bad > f.focus {
			if f.focus < fieldPass2 {
				return m, f.focusField(f.focus + 1)
			}
		}
		if bad >= 0 {
			m.problem, f.bad = problem, bad
			if bad == fieldPass2 && f.value(fieldPass2) != "" {
				// A mismatch: both are typed again.
				f.clearPasswords()
				bad = fieldPass
			}
			return m, f.focusField(bad)
		}
		m.answers.UserName = f.value(fieldUser)
		m.answers.RealName = f.value(fieldReal)
		m.answers.Password = secret.Secret(f.value(fieldPass))
		f.clearPasswords()
		m.problem, f.bad = "", -1
		m.enterStage(stageConfirm)
		m.confirm.SetValue("")
		return m, tea.Batch(m.confirm.Focus(), m.kick())
	}
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(msg)
	if _, ok := msg.(tea.KeyPressMsg); ok {
		m.problem, f.bad = "", -1
	}
	return m, cmd
}

func (m model) viewAccount(w, h int) string {
	t := m.theme
	f := m.account
	inner := w - 4
	const lw = 9
	var b strings.Builder
	for _, l := range t.para(t.Text, "Your account. Your home directory is encrypted with this password; "+
		"there is no way into it without the password.", inner) {
		b.WriteString(l + "\n")
	}
	b.WriteString("\n")

	labels := [fieldCount]string{"USER", "NAME", "PASSWORD", "CONFIRM"}
	state := [fieldCount]string{}
	if v := f.value(fieldUser); v != "" {
		if answers.ValidUserName(v) == nil {
			state[fieldUser] = t.OK.Render("[ VALID ]")
		} else {
			state[fieldUser] = t.Warn.Render("[ INVALID ]")
		}
	}
	if f.value(fieldReal) == "" {
		state[fieldReal] = t.Faint.Render("optional")
	}
	if pw, pw2 := f.value(fieldPass), f.value(fieldPass2); pw2 != "" {
		if pw == pw2 {
			state[fieldPass2] = t.OK.Render("[ MATCH ]")
		} else {
			state[fieldPass2] = t.Warn.Render("[ MISMATCH ]")
		}
	}
	field := max(min(inner-lw-2-14, 40), 8)
	for i, in := range f.inputs {
		label := t.Label.Render(t.fit(labels[i], lw))
		arrow := t.Dim.Render(t.G.Arrow + " ")
		switch {
		case i == f.bad:
			label, arrow = t.Danger.Render(t.fit(labels[i], lw)), t.Danger.Render(t.G.Arrow+" ")
		case i == f.focus:
			label, arrow = t.Accent.Render(t.fit(labels[i], lw)), t.Accent.Render(t.G.Arrow+" ")
		}
		in.SetWidth(field - 1) // the cursor takes a cell
		line := label + arrow + t.fit(in.View(), field)
		if state[i] != "" {
			line += " " + state[i]
		}
		b.WriteString(line + "\n")
		if i == fieldReal {
			b.WriteString("\n")
		}
	}
	b.WriteString(t.Dim.Render(strings.Repeat(t.G.H, min(inner, 60))) + "\n")
	for _, rule := range []string{
		"user name: lowercase letters, digits, - and _, starting with a letter",
		"real name: optional, shown at login",
		"the account is an administrator (sudo)",
	} {
		b.WriteString(t.Dim.Render(" "+t.G.Bullet+" ") + t.fit(t.Faint.Render(rule), inner-3) + "\n")
	}
	if m.problem != "" {
		for i, l := range t.para(t.Warn, m.problem, inner-3) {
			lead := "   "
			if i == 0 {
				lead = t.Danger.Render("!! ")
			}
			b.WriteString("\n" + lead + l)
		}
	}
	return m.panel(frameNormal, "OPERATOR ACCOUNT", "05", w, h, b.String())
}

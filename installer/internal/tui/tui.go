// Package tui is the interactive installer: it asks for the disk, hostname,
// timezone and keymap, confirms the erase in words, runs the install and
// shows the recovery key once.
package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/disk"
	"github.com/matjam/osmium/installer/internal/install"
)

// InstallFunc performs the install, reporting each step through progress.
type InstallFunc func(ctx context.Context, a answers.Answers, progress func(string)) (install.Result, error)

// Config is what the TUI needs from the rest of the installer.
type Config struct {
	Candidates []disk.Candidate
	Timezones  []string
	Keymaps    []string
	// Encrypt says whether a TPM2 was found, so the confirmation can say
	// what will happen to the disk.
	Encrypt bool
	Install InstallFunc
}

// Outcome is how the session ended.
type Outcome struct {
	// Installed is true after a successful install.
	Installed bool
	// Reboot is true if the user asked to reboot afterwards.
	Reboot bool
	Err    error
}

// ErrCancelled is returned when the user quits before installing.
var ErrCancelled = errors.New("installation cancelled")

// Run shows the installer until the user finishes or quits.
func Run(ctx context.Context, cfg Config) (Outcome, error) {
	m := newModel(ctx, cfg)
	final, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	if err != nil {
		return Outcome{}, fmt.Errorf("run TUI: %w", err)
	}
	return final.(model).outcome, nil
}

type stage int

const (
	stageDisk stage = iota
	stageHostname
	stageTimezone
	stageKeymap
	stageConfirm
	stageInstalling
	stageDone
	stageFailed
)

type model struct {
	ctx     context.Context
	cfg     Config
	stage   stage
	answers answers.Answers
	chosen  disk.Disk

	disks    list.Model
	zones    list.Model
	keymaps  list.Model
	hostname textinput.Model
	confirm  textinput.Model
	spin     spinner.Model

	problem  string   // inline error on the current screen
	steps    []string // install progress so far
	progress chan string
	result   install.Result
	err      error
	outcome  Outcome
	width    int
	height   int
}

type item struct{ title, desc, value string }

func (i item) Title() string       { return i.title }
func (i item) Description() string { return i.desc }
func (i item) FilterValue() string { return i.title }

func newList(title string, items []list.Item, showDesc bool) list.Model {
	d := list.NewDefaultDelegate()
	d.ShowDescription = showDesc
	if !showDesc {
		d.SetSpacing(0)
	}
	l := list.New(items, d, 80, 20)
	l.Title = title
	l.SetShowHelp(true)
	// Ctrl+C is the one way out; q is too easy to hit by accident.
	l.DisableQuitKeybindings()
	return l
}

func newModel(ctx context.Context, cfg Config) model {
	var diskItems []list.Item
	for _, c := range cfg.Candidates {
		desc := "erase this disk and install Osmium"
		if c.Problem != nil {
			desc = "cannot use: " + c.Problem.Error()
		}
		diskItems = append(diskItems, item{title: c.Disk.Describe(), desc: desc, value: c.Disk.Path})
	}
	disks := newList("Install Osmium on which disk? (Ctrl+C quits)", diskItems, true)
	disks.SetFilteringEnabled(false)
	if i := slices.IndexFunc(cfg.Candidates, func(c disk.Candidate) bool { return c.Problem == nil }); i >= 0 {
		disks.Select(i)
	}

	toItems := func(vals []string) []list.Item {
		out := make([]list.Item, len(vals))
		for i, v := range vals {
			out[i] = item{title: v, value: v}
		}
		return out
	}
	zones := newList("Timezone (type / to search)", toItems(cfg.Timezones), false)
	if i := slices.Index(cfg.Timezones, "UTC"); i >= 0 {
		zones.Select(i)
	}
	keymaps := newList("Console keymap (type / to search)", toItems(cfg.Keymaps), false)
	if i := slices.Index(cfg.Keymaps, "us"); i >= 0 {
		keymaps.Select(i)
	}

	host := textinput.New()
	host.Placeholder = "osmium"
	host.CharLimit = 63
	host.Prompt = "Hostname: "

	conf := textinput.New()
	conf.Prompt = "Type erase to continue: "
	conf.CharLimit = 16

	sp := spinner.New()
	sp.Spinner = spinner.Line

	return model{
		ctx: ctx, cfg: cfg, disks: disks, zones: zones, keymaps: keymaps,
		hostname: host, confirm: conf, spin: sp, width: 80, height: 24,
	}
}

func (m model) Init() tea.Cmd { return nil }

type progressMsg string

type doneMsg struct {
	res install.Result
	err error
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		h := max(msg.Height-4, 5)
		m.disks.SetSize(msg.Width, h)
		m.zones.SetSize(msg.Width, h)
		m.keymaps.SetSize(msg.Width, h)
		return m, nil
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" && m.stage != stageInstalling {
			m.outcome.Err = ErrCancelled
			return m, tea.Quit
		}
	case progressMsg:
		m.steps = append(m.steps, string(msg))
		return m, waitProgress(m.progress)
	case doneMsg:
		m.result, m.err = msg.res, msg.err
		if msg.err != nil {
			m.stage = stageFailed
			m.outcome.Err = msg.err
		} else {
			m.stage = stageDone
			m.outcome.Installed = true
		}
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	}

	switch m.stage {
	case stageDisk:
		return m.updateDisk(msg)
	case stageHostname:
		return m.updateHostname(msg)
	case stageTimezone:
		return m.updatePick(msg, &m.zones, func(v string) { m.answers.Timezone = v }, stageKeymap)
	case stageKeymap:
		return m.updatePick(msg, &m.keymaps, func(v string) { m.answers.Keymap = v }, stageConfirm)
	case stageConfirm:
		return m.updateConfirm(msg)
	case stageDone, stageFailed:
		if k, ok := msg.(tea.KeyPressMsg); ok {
			switch k.String() {
			case "enter":
				m.outcome.Reboot = m.stage == stageDone
				return m, tea.Quit
			case "q", "esc":
				return m, tea.Quit
			}
		}
	}
	return m, nil
}

func isKey(msg tea.Msg, keys ...string) bool {
	k, ok := msg.(tea.KeyPressMsg)
	return ok && slices.Contains(keys, k.String())
}

func (m model) updateDisk(msg tea.Msg) (tea.Model, tea.Cmd) {
	if isKey(msg, "enter") {
		i := m.disks.Index()
		if i < 0 || i >= len(m.cfg.Candidates) {
			return m, nil
		}
		c := m.cfg.Candidates[i]
		if c.Problem != nil {
			m.problem = fmt.Sprintf("%s cannot be used: %v", c.Disk.Path, c.Problem)
			return m, nil
		}
		m.chosen = c.Disk
		m.answers.Disk = c.Disk.Path
		m.problem = ""
		m.stage = stageHostname
		return m, m.hostname.Focus()
	}
	var cmd tea.Cmd
	m.disks, cmd = m.disks.Update(msg)
	return m, cmd
}

func (m model) updateHostname(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch {
	case isKey(msg, "esc"):
		m.stage = stageDisk
		m.problem = ""
		return m, nil
	case isKey(msg, "enter"):
		h := strings.TrimSpace(m.hostname.Value())
		if h == "" {
			h = m.hostname.Placeholder
		}
		if !answers.ValidHostname(h) {
			m.problem = "Use lowercase letters, digits and hyphens (not at the start or end), at most 63."
			return m, nil
		}
		m.answers.Hostname = h
		m.problem = ""
		m.stage = stageTimezone
		return m, nil
	}
	var cmd tea.Cmd
	m.hostname, cmd = m.hostname.Update(msg)
	return m, cmd
}

// updatePick has a pointer receiver: l and set refer to the caller's model.
func (m *model) updatePick(msg tea.Msg, l *list.Model, set func(string), next stage) (tea.Model, tea.Cmd) {
	if !l.SettingFilter() {
		switch {
		case isKey(msg, "esc") && l.FilterState() == list.Unfiltered:
			m.stage--
			if m.stage == stageHostname {
				return *m, m.hostname.Focus()
			}
			return *m, nil
		case isKey(msg, "enter"):
			if it, ok := l.SelectedItem().(item); ok {
				set(it.value)
				m.stage = next
				if next == stageConfirm {
					m.confirm.SetValue("")
					return *m, m.confirm.Focus()
				}
			}
			return *m, nil
		}
	}
	var cmd tea.Cmd
	*l, cmd = l.Update(msg)
	return *m, cmd
}

func (m model) updateConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch {
	case isKey(msg, "esc"):
		m.stage = stageKeymap
		m.problem = ""
		return m, nil
	case isKey(msg, "enter"):
		if strings.TrimSpace(strings.ToLower(m.confirm.Value())) != "erase" {
			m.problem = "Type the word erase to continue, or press Esc to go back."
			return m, nil
		}
		m.answers.ConfirmErase = m.answers.Disk
		m.problem = ""
		m.stage = stageInstalling
		m.progress = make(chan string, 16)
		return m, tea.Batch(m.spin.Tick, startInstall(m.ctx, m.cfg.Install, m.answers, m.progress), waitProgress(m.progress))
	}
	var cmd tea.Cmd
	m.confirm, cmd = m.confirm.Update(msg)
	return m, cmd
}

func startInstall(ctx context.Context, fn InstallFunc, a answers.Answers, ch chan string) tea.Cmd {
	return func() tea.Msg {
		res, err := fn(ctx, a, func(s string) { ch <- s })
		close(ch)
		return doneMsg{res: res, err: err}
	}
}

func waitProgress(ch chan string) tea.Cmd {
	return func() tea.Msg {
		s, ok := <-ch
		if !ok {
			return nil
		}
		return progressMsg(s)
	}
}

var (
	titleStyle = lipgloss.NewStyle().Bold(true)
	warnStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	keyStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("3"))
	dimStyle   = lipgloss.NewStyle().Faint(true)
)

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m model) render() string {
	var b strings.Builder
	switch m.stage {
	case stageDisk:
		b.WriteString(m.disks.View())
	case stageHostname:
		b.WriteString(titleStyle.Render("Name this computer") + "\n\n")
		b.WriteString(m.hostname.View() + "\n\n")
		b.WriteString(dimStyle.Render("Enter to continue, Esc to go back"))
	case stageTimezone:
		b.WriteString(m.zones.View())
	case stageKeymap:
		b.WriteString(m.keymaps.View())
	case stageConfirm:
		b.WriteString(m.renderConfirm())
	case stageInstalling:
		b.WriteString(titleStyle.Render("Installing Osmium on "+m.answers.Disk) + "\n\n")
		for i, s := range m.steps {
			if i == len(m.steps)-1 {
				b.WriteString(m.spin.View() + " " + s + "\n")
			} else {
				b.WriteString(okStyle.Render("✓") + " " + s + "\n")
			}
		}
	case stageDone:
		b.WriteString(m.renderDone())
	case stageFailed:
		b.WriteString(warnStyle.Render("The installation failed.") + "\n\n")
		fmt.Fprintf(&b, "%v\n\n", m.err)
		b.WriteString("The full log is in /var/log/osmium-install.log.\n\n")
		b.WriteString(dimStyle.Render("Press q to exit to a shell."))
	}
	if m.problem != "" {
		b.WriteString("\n\n" + warnStyle.Render(m.problem))
	}
	return b.String()
}

func (m model) renderConfirm() string {
	var b strings.Builder
	b.WriteString(warnStyle.Render("Everything on this disk will be erased:") + "\n\n")
	fmt.Fprintf(&b, "  %s\n\n", m.chosen.Describe())
	b.WriteString("It currently holds:\n")
	for _, line := range m.chosen.Contents() {
		fmt.Fprintf(&b, "  • %s\n", line)
	}
	b.WriteString("\nAll of it will be permanently destroyed. It cannot be recovered.\n\n")
	b.WriteString("Osmium will be installed with:\n")
	fmt.Fprintf(&b, "  hostname  %s\n  timezone  %s\n  keymap    %s\n\n", m.answers.Hostname, m.answers.Timezone, m.answers.Keymap)
	if m.cfg.Encrypt {
		b.WriteString("A TPM2 chip was found: the system disk will be encrypted and unlocked\n")
		b.WriteString("automatically at boot. You will be shown a recovery key once; write it down.\n\n")
	} else {
		b.WriteString("No TPM2 chip was found: the system disk will NOT be encrypted.\n")
		b.WriteString("Your home directory is still encrypted with your login password.\n\n")
	}
	b.WriteString(m.confirm.View() + "\n\n")
	b.WriteString(dimStyle.Render("Esc to go back, Ctrl+C to quit without changing anything"))
	return b.String()
}

func (m model) renderDone() string {
	var b strings.Builder
	b.WriteString(okStyle.Render("Osmium is installed.") + "\n\n")
	if m.result.Encrypted {
		b.WriteString(warnStyle.Render("Write down this recovery key now. It is shown only once.") + "\n\n")
		b.WriteString("  " + keyStyle.Render(m.result.RecoveryKey) + "\n\n")
		b.WriteString("You need it only if the computer stops unlocking its disk by itself\n")
		b.WriteString("(for example after a firmware or Secure Boot change).\n\n")
	}
	b.WriteString(install.SecureBootSummary(m.result.SecureBoot) + "\n\n")
	b.WriteString("Remove the installation media. At first boot you will be asked to create\n")
	b.WriteString("your user; your home directory is encrypted with that password.\n\n")
	b.WriteString(dimStyle.Render("Enter to reboot, q to exit to a shell"))
	return b.String()
}

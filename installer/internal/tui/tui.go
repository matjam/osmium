// Package tui is the interactive installer: it asks for the disk, hostname,
// timezone and keymap, confirms the erase in words, runs the install and
// shows the recovery key once.
//
// The screens live in screen_*.go; theme.go, frame.go, layout.go and
// readout.go draw the chrome around them; intro.go and anim.go animate.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/disk"
	"github.com/matjam/osmium/installer/internal/install"
	"github.com/matjam/osmium/installer/internal/sysinfo"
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

	// Version is shown in the header.
	Version string
	// Log, if set, receives the install log; the progress screen shows
	// its tail.
	Log *LogFeed
	// SysInfo reads the system readout. Nil means the real system.
	SysInfo func(context.Context) sysinfo.Info
	// Load samples CPU and memory use for the readout. Nil means the
	// real system.
	Load func() sysinfo.Load
	// NoAnim turns animations off.
	NoAnim bool
	// Palette names the starting palette ("grid" if empty or unknown).
	Palette string
	// PaletteFile, if set, remembers the chosen palette across restarts
	// of the installer in this boot.
	PaletteFile string
	// Demo marks the session as a demonstration in the header.
	Demo bool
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
	vt := os.Getenv("TERM") == "linux"
	profile := colorprofile.Detect(os.Stdout, os.Environ())
	if cfg.PaletteFile != "" {
		if b, err := os.ReadFile(cfg.PaletteFile); err == nil {
			cfg.Palette = strings.TrimSpace(string(b))
		}
	}
	m := newModel(ctx, cfg)
	m.vt = vt
	m.applyTheme(profile)
	// The Linux console redraws slowly; skip the intro there.
	if vt {
		m.intro.active = false
	}
	final, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	if fm, ok := final.(model); ok {
		fm.answers.Password.Wipe()
	}
	if vt {
		fmt.Print(VTResetSeq)
	}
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
	stageAccount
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
	account  accountForm

	problem  string // inline error on the current screen
	progress chan string
	run      *installRun
	result   install.Result
	err      error
	outcome  Outcome
	width    int
	height   int

	// Presentation.
	theme   *Theme // shared with the list delegates; replaced in place
	palette int
	profile colorprofile.Profile
	vt      bool
	now     func() time.Time
	clock   time.Time
	info    *sysinfo.Info
	infoAt  time.Time // when the readout started typing in
	load    loadHistory
	intro   intro
	anim    anim
	stageAt time.Time // when the current screen appeared
}

func newModel(ctx context.Context, cfg Config) model {
	theme := NewTheme(paletteIndex(cfg.Palette), colorprofile.TrueColor, false)

	var diskItems []list.Item
	for _, c := range cfg.Candidates {
		it := item{title: c.Disk.Path + "  " + c.Disk.Model, value: c.Disk.Path}
		if c.Disk.Model == "" {
			it.title = c.Disk.Path
		}
		it.desc = diskSummary(c.Disk)
		if c.Problem != nil {
			it.desc, it.blocked = "cannot use: "+c.Problem.Error(), true
		}
		diskItems = append(diskItems, it)
	}
	disks := newList(theme, diskItems, true)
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
	zones := newList(theme, toItems(cfg.Timezones), false)
	if i := slices.Index(cfg.Timezones, "UTC"); i >= 0 {
		zones.Select(i)
	}
	keymaps := newList(theme, toItems(cfg.Keymaps), false)
	if i := slices.Index(cfg.Keymaps, "us"); i >= 0 {
		keymaps.Select(i)
	}
	for _, l := range []*list.Model{&zones, &keymaps} {
		l.SetShowTitle(true)
		l.Title = "/ to search"
	}

	host := textinput.New()
	host.Placeholder = "osmium"
	host.CharLimit = 63
	host.Prompt = ""

	conf := textinput.New()
	conf.Prompt = ""
	conf.CharLimit = 16

	m := model{
		ctx: ctx, cfg: cfg, disks: disks, zones: zones, keymaps: keymaps,
		hostname: host, confirm: conf, account: newAccountForm(), width: 80, height: 24,
		theme: theme, palette: paletteIndex(cfg.Palette), profile: colorprofile.TrueColor,
		now: time.Now,
	}
	m.intro.active = !cfg.NoAnim
	m.restyle()
	return m
}

// diskSummary is the second line of a disk in the list.
func diskSummary(d disk.Disk) string {
	parts := []string{disk.HumanSize(d.Size)}
	if d.Transport != "" {
		parts = append(parts, d.Transport)
	}
	switch n := len(d.Children); n {
	case 0:
		parts = append(parts, "empty")
	case 1:
		parts = append(parts, "1 partition")
	default:
		parts = append(parts, fmt.Sprintf("%d partitions", n))
	}
	if d.Removable {
		parts = append(parts, "removable")
	}
	return strings.Join(parts, " · ")
}

// applyTheme rebuilds the theme for the current palette and profile.
func (m *model) applyTheme(p colorprofile.Profile) {
	m.profile = p
	*m.theme = *NewTheme(m.palette, p, m.vt)
	m.restyle()
}

// restyle pushes the theme into the bubbles components.
func (m *model) restyle() {
	t := m.theme
	for _, l := range []*list.Model{&m.disks, &m.zones, &m.keymaps} {
		styleList(l, t)
		l.Styles.Title = t.Faint
	}
	inputs := []*textinput.Model{&m.hostname, &m.confirm}
	for i := range m.account.inputs {
		inputs = append(inputs, &m.account.inputs[i])
		m.account.inputs[i].EchoCharacter = []rune(t.G.Mask)[0]
	}
	for _, in := range inputs {
		s := in.Styles()
		s.Focused.Text, s.Blurred.Text = t.Bright, t.Text
		s.Focused.Placeholder, s.Blurred.Placeholder = t.Faint, t.Faint
		s.Cursor.Color = t.C.Accent
		in.SetStyles(s)
	}
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.readInfo(), clockTick(), m.sampleLoad()}
	if m.vt {
		cmds = append(cmds, tea.Raw(m.theme.VTPaletteSeq()))
	}
	if m.intro.active {
		cmds = append(cmds, func() tea.Msg { return introStartMsg{} })
	}
	return tea.Batch(cmds...)
}

type progressMsg string

type doneMsg struct {
	res install.Result
	err error
}

type infoMsg sysinfo.Info

type loadMsg sysinfo.Load

func (m model) sampleLoad() tea.Cmd {
	read := m.cfg.Load
	if read == nil {
		read = func() sysinfo.Load { return sysinfo.ReadLoad(sysinfo.SystemPaths) }
	}
	return func() tea.Msg { return loadMsg(read()) }
}

// loadHistory keeps the recent CPU use for the readout's sparkline.
type loadHistory struct {
	cpu       [48]float64
	next, n   int
	last, mem float64
	prev      sysinfo.Load
	have      bool
}

func (h *loadHistory) add(l sysinfo.Load) {
	h.mem = l.MemFraction()
	if h.have {
		h.last = l.CPUFraction(h.prev)
		h.cpu[h.next] = h.last
		h.next = (h.next + 1) % len(h.cpu)
		h.n = min(h.n+1, len(h.cpu))
	}
	h.prev, h.have = l, true
}

func (m model) readInfo() tea.Cmd {
	read := m.cfg.SysInfo
	if read == nil {
		read = func(ctx context.Context) sysinfo.Info { return sysinfo.Read(ctx, sysinfo.SystemPaths) }
	}
	ctx := m.ctx
	return func() tea.Msg { return infoMsg(read(ctx)) }
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layoutLists()
		return m, nil
	case tea.ColorProfileMsg:
		m.applyTheme(msg.Profile)
		return m, nil
	case clockMsg:
		m.clock = time.Time(msg)
		return m, tea.Batch(clockTick(), m.sampleLoad())
	case loadMsg:
		m.load.add(sysinfo.Load(msg))
		return m, nil
	case infoMsg:
		info := sysinfo.Info(msg)
		m.info = &info
		m.infoAt = m.now()
		return m, m.kick()
	case introStartMsg:
		m.intro.start = m.now()
		return m, m.kick()
	case tickMsg:
		return m.onTick()
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" && m.stage != stageInstalling {
			m.outcome.Err = ErrCancelled
			return m, tea.Quit
		}
		if m.intro.active {
			// Any key skips the intro and is not passed on.
			m.intro.active = false
			m.enterStage(m.stage)
			return m, m.kick()
		}
		// F2, or Ctrl+T where F2 does not arrive (the Linux console
		// sends F2 in a form the input reader does not know).
		if k := msg.String(); k == "f2" || k == "ctrl+t" {
			return m.switchPalette()
		}
	case progressMsg:
		m.run.step(string(msg), m.now())
		return m, tea.Batch(waitProgress(m.progress), m.kick())
	case doneMsg:
		m.result, m.err = msg.res, msg.err
		m.run.finish(msg.err, m.now())
		// The install is over; the password is not needed again.
		m.answers.Password.Wipe()
		if msg.err != nil {
			m.stage = stageFailed
			m.outcome.Err = msg.err
		} else {
			m.stage = stageDone
			m.outcome.Installed = true
		}
		m.enterStage(m.stage)
		return m, m.kick()
	}
	if m.intro.active {
		return m, nil
	}

	switch m.stage {
	case stageDisk:
		return m.updateDisk(msg)
	case stageHostname:
		return m.updateHostname(msg)
	case stageTimezone:
		return m.updatePick(msg, &m.zones, func(v string) { m.answers.Timezone = v }, stageKeymap)
	case stageKeymap:
		return m.updatePick(msg, &m.keymaps, func(v string) { m.answers.Keymap = v }, stageAccount)
	case stageAccount:
		return m.updateAccount(msg)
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

// switchPalette moves to the next palette and remembers it.
func (m model) switchPalette() (tea.Model, tea.Cmd) {
	m.palette = (m.palette + 1) % len(Palettes)
	m.applyTheme(m.profile)
	if m.cfg.PaletteFile != "" {
		_ = os.WriteFile(m.cfg.PaletteFile, []byte(m.theme.Palette.Name+"\n"), 0o644)
	}
	m.stageAt = m.now() // re-run the title decode as a flourish
	var cmds []tea.Cmd
	if m.vt {
		// The framebuffer console does not repaint cells already drawn
		// when its palette changes, so clear and redraw everything.
		cmds = append(cmds, tea.Sequence(tea.Raw(m.theme.VTPaletteSeq()), tea.ClearScreen))
	}
	cmds = append(cmds, m.kick())
	return m, tea.Batch(cmds...)
}

// enterStage records when a screen appeared, for its title animation.
func (m *model) enterStage(s stage) {
	m.stage = s
	m.stageAt = m.now()
}

func isKey(msg tea.Msg, keys ...string) bool {
	k, ok := msg.(tea.KeyPressMsg)
	return ok && slices.Contains(keys, k.String())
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

func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "OSMIUM // INSTALLER"
	if !m.theme.ANSI {
		v.BackgroundColor = m.theme.C.Bg
	}
	return v
}

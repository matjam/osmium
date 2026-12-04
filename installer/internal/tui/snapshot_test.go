package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/boot"
	"github.com/matjam/osmium/installer/internal/demo"
	"github.com/matjam/osmium/installer/internal/install"
	"github.com/matjam/osmium/installer/internal/sysinfo"
)

// Snapshots of every screen, for looking at the design without a
// terminal. Set OSMIUM_SNAPSHOTS to a directory to write them: .ans files
// hold the frame with colour (cat them in a terminal), .txt without.
// Without the variable the frames are still rendered and checked for
// size, so every screen is exercised at every size and palette.

// consoleFontGlyphs are the non-ASCII characters of the Terminus "i" console
// font (ter-i16b) the ISO loads on the Linux console.
const consoleFontGlyphs = " ¡¢£¥§ª«¬°±²µ¶·º»¼½¿ÄÅÆÇÉÑÖÜßàáâäåæçèéêëìíîïñòóôö÷ùúûüÿƒΓΘΣΦΩαβδεμπστφ•‼ⁿ₧Ω←↑→↓↔↕↨∅∈∊∑∙√∞∟∩≈≡≤≥⌂⌐⌠⌡─│┌┐└┘├┤┬┴┼═║╒╓╔╕╖╗╘╙╚╛╜╝╞╟╠╡╢╣╤╥╦╧╨╩╪╫╬▀▄█▌▐░▒▓■▬▲▶►▼◀◄◆○◘◙☺☻☼♀♂♠♣♥♦♪♫♬"

var snapshotInfo = sysinfo.Info{
	CPU:      sysinfo.CPU{Model: "AMD Ryzen 9 9900X3D", Cores: 12, Threads: 24},
	MemTotal: 32 << 30,
	GPUs:     []string{"NVIDIA GeForce RTX 4090", "AMD Radeon Graphics"},
	TPM2:     true,
	Firmware: boot.Firmware{UEFI: true, SecureBootCapable: true, SetupMode: true},
	Links: []sysinfo.Link{
		{Name: "enp15s0", Up: true, Addrs: []string{"192.168.1.42/24"}},
		{Name: "wlan0"},
	},
}

type snapshotter struct {
	t       *testing.T
	dir     string
	now     time.Time
	profile colorprofile.Profile
	vt      bool
	palette int
	w, h    int
	prefix  string
}

func (s *snapshotter) model(cfg Config) model {
	cfg.Candidates = demo.Candidates()
	cfg.Timezones = []string{"America/Los_Angeles", "Europe/Berlin", "Europe/London", "UTC"}
	cfg.Keymaps = demo.Keymaps
	cfg.Encrypt = true
	cfg.Version = "r1c6ac0d"
	cfg.Demo = true
	m := newModel(context.Background(), cfg)
	m.vt = s.vt
	m.palette = s.palette
	m.applyTheme(s.profile)
	m.now = func() time.Time { return s.now }
	m.clock = s.now
	info := snapshotInfo
	m.info = &info
	m.infoAt = s.now.Add(-time.Minute)
	m.stageAt = s.now.Add(-time.Minute)
	nm, _ := m.Update(tea.WindowSizeMsg{Width: s.w, Height: s.h})
	return nm.(model)
}

func (s *snapshotter) shot(name string, m model) {
	s.t.Helper()
	m.stageAt = s.now.Add(-time.Minute) // titles fully decoded
	for i := range 40 {
		m.load.add(sysinfo.Load{CPUBusy: uint64(i*i*7%97 + i*100), CPUTotal: uint64(i * 200), MemTotal: 100, MemAvail: 64})
	}
	frame := m.render()
	lines := strings.Split(frame, "\n")
	if len(lines) > s.h {
		s.t.Errorf("%s%s: %d lines, terminal has %d", s.prefix, name, len(lines), s.h)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > s.w {
			s.t.Errorf("%s%s: line %d is %d wide, terminal is %d: %q", s.prefix, name, i, w, s.w, ansi.Strip(l))
		}
	}
	if s.vt {
		for _, r := range ansi.Strip(frame) {
			if r >= 0x80 && !strings.ContainsRune(consoleFontGlyphs, r) {
				s.t.Errorf("%s%s: %q (U+%04X) is not in the console font", s.prefix, name, r, r)
				break
			}
		}
	}
	if s.dir == "" {
		return
	}
	var buf bytes.Buffer
	cw := &colorprofile.Writer{Forward: &buf, Profile: s.profile}
	io.WriteString(cw, frame)
	base := filepath.Join(s.dir, s.prefix+name)
	if err := os.WriteFile(base+".ans", buf.Bytes(), 0o644); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(base+".txt", []byte(ansi.Strip(frame)), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func keys(m model, msgs ...tea.Msg) model {
	var tm tea.Model = m
	for _, msg := range msgs {
		var cmd tea.Cmd
		tm, cmd = tm.Update(msg)
		tm = runCmds(tm, cmd, 3)
	}
	return tm.(model)
}

// runCmds feeds the results of quick commands (list filtering) back into
// the model; timers and the install are left alone.
func runCmds(m tea.Model, cmd tea.Cmd, depth int) tea.Model {
	if cmd == nil || depth == 0 {
		return m
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(20 * time.Millisecond):
		return m
	}
	switch msg := msg.(type) {
	case nil, tickMsg, clockMsg, loadMsg, infoMsg:
	case tea.BatchMsg:
		for _, c := range msg {
			m = runCmds(m, c, depth)
		}
	default:
		var next tea.Cmd
		m, next = m.Update(msg)
		m = runCmds(m, next, depth-1)
	}
	return m
}

func typed(m model, s string) model {
	for _, r := range s {
		m = keys(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m
}

// cancelAfter cancels when the log has shown n packages being installed.
type cancelAfter struct {
	w      io.Writer
	n      int
	cancel func()
	mu     sync.Mutex
}

func (c *cancelAfter) Write(p []byte) (int, error) {
	c.mu.Lock()
	c.n -= strings.Count(string(p), "\ninstalling ") + boolInt(strings.HasPrefix(string(p), "installing "))
	if c.n <= 0 {
		c.cancel()
	}
	c.mu.Unlock()
	return c.w.Write(p)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestSnapshots(t *testing.T) {
	dir := os.Getenv("OSMIUM_SNAPSHOTS")
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 12, 4, 20, 43, 27, 0, time.UTC)
	variants := []struct {
		name    string
		profile colorprofile.Profile
		vt      bool
	}{
		{"true", colorprofile.TrueColor, false},
		{"vt16", colorprofile.ANSI, true},
	}
	sizes := [][2]int{{140, 45}, {100, 30}, {80, 24}}
	for pi, p := range Palettes {
		for _, v := range variants {
			for _, sz := range sizes {
				s := &snapshotter{t: t, dir: dir, now: t0, profile: v.profile, vt: v.vt, palette: pi,
					w: sz[0], h: sz[1], prefix: fmt.Sprintf("%s-%s-%dx%d-", p.Name, v.name, sz[0], sz[1])}
				snapshotScreens(t, s)
			}
		}
	}
}

func snapshotScreens(t *testing.T, s *snapshotter) {
	cfg := Config{}
	m := s.model(cfg)

	// Intro frames.
	m.intro = intro{active: true, start: s.now}
	for _, ms := range []int{400, 1100, 1800, 2500} {
		mm := m
		mm.now = func() time.Time { return s.now.Add(time.Duration(ms) * time.Millisecond) }
		s.shot(fmt.Sprintf("00-intro-%04d", ms), mm)
	}
	m.intro.active = false

	s.shot("01-disk", m)
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyEnter})
	s.shot("01-disk-blocked", m)
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyUp}, tea.KeyPressMsg{Code: tea.KeyUp}, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typed(m, "kraken")
	s.shot("02-hostname", m)
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	s.shot("03-timezone", m)
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = keys(m, tea.KeyPressMsg{Code: '/', Text: "/"})
	m = typed(m, "de")
	s.shot("04-keymap-filter", m)
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.stage != stageAccount {
		t.Fatalf("%sstage %v after the keymap, want account", s.prefix, m.stage)
	}
	s.shot("05-account-empty", m)
	m = typed(m, "ada")
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = typed(m, "Ada Lovelace")
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = typed(m, "correct horse")
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = typed(m, "correct house")
	s.shot("05-account-typed", m)
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	s.shot("05-account-mismatch", m)
	m = typed(m, "correct horse")
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyTab})
	m = typed(m, "correct horse")
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.stage != stageConfirm {
		t.Fatalf("%sstage %v after the account, want confirm (problem %q)", s.prefix, m.stage, m.problem)
	}
	m = typed(m, "erase")
	s.shot("06-confirm", m)

	// Mid-install: run the demo install until 60 packages are in.
	feed := NewLogFeed()
	feed.now = func() time.Time { return s.now }
	ctx, cancel := context.WithCancel(context.Background())
	sim := &demo.Installer{Log: &cancelAfter{w: feed, n: 60, cancel: cancel}, Encrypt: true, Speed: 1e6}
	m.cfg.Log = feed
	m.run = newInstallRun(true, s.now.Add(-3*time.Minute))
	m.answers = answers.Answers{Disk: "/dev/nvme0n1", Hostname: "kraken", Timezone: "UTC", Keymap: "us"}
	i := 0
	_, _ = sim.Install(ctx, m.answers, func(step string) {
		i++
		m.run.step(step, s.now.Add(-3*time.Minute+time.Duration(i)*7*time.Second))
	})
	m.enterStage(stageInstalling)
	m.stageAt = s.now.Add(-time.Minute)
	m.anim.frame = 17
	s.shot("07-installing", m)

	done := m
	done.result = install.Result{Encrypted: true, RecoveryKey: "fdjkebhe-rdtfgjkl-cbdevlnr-tuvhijkl-bdcefghj-klnrtuvc-ijklnrtu-vcbdefgh",
		SecureBoot: install.SecureBootResult{Capable: true, Enrolled: true}, Account: install.AccountResult{UserName: "ada"}}
	done.run.finish(nil, s.now)
	done.enterStage(stageDone)
	done.stageAt = s.now.Add(-time.Minute)
	s.shot("08-done", done)
	fallback := done
	fallback.result.Encrypted = false
	fallback.result.Account = install.AccountResult{Error: "homectl create: exit status 1: Failed to create user home"}
	s.shot("08-done-account-failed", fallback)

	failed := m
	failed.err = demo.ErrDemoFailure
	failed.enterStage(stageFailed)
	failed.stageAt = s.now.Add(-time.Minute)
	s.shot("09-failed", failed)
}

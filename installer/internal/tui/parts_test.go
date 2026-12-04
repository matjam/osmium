package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

func TestPaletteSwitch(t *testing.T) {
	file := filepath.Join(t.TempDir(), "palette")
	cfg := testConfig(nil)
	cfg.PaletteFile = file
	var m tea.Model = newModel(context.Background(), cfg)
	theme := m.(model).theme
	if theme.Palette.Name != "grid" {
		t.Fatalf("default palette %q", theme.Palette.Name)
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	if got := m.(model).theme.Palette.Name; got != "phosphor" {
		t.Errorf("after F2: %q", got)
	}
	// The lists share the theme, so they are restyled too.
	if m.(model).theme != theme || theme.Palette.Name != "phosphor" {
		t.Error("theme replaced instead of updated in place")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "phosphor\n" {
		t.Errorf("palette file = %q, %v", b, err)
	}
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	if got := m.(model).theme.Palette.Name; got != "grid" {
		t.Errorf("F2 does not wrap around: %q", got)
	}
	// The palette survives a colour-profile change.
	m, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	m, _ = m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI})
	if th := m.(model).theme; th.Palette.Name != "phosphor" || !th.ANSI || th.C != Palettes[1].ANSI {
		t.Errorf("after profile change: %s ANSI=%v", th.Palette.Name, th.ANSI)
	}
}

func TestPaletteFromConfig(t *testing.T) {
	tests := []struct{ name, want string }{
		{"", "grid"}, {"grid", "grid"}, {"phosphor", "phosphor"}, {"nonsense", "grid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(nil)
			cfg.Palette = tt.name
			if got := newModel(context.Background(), cfg).theme.Palette.Name; got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestThemeVariants(t *testing.T) {
	for i, p := range Palettes {
		tc := NewTheme(i, colorprofile.TrueColor, false)
		if tc.ANSI || tc.C != p.True || tc.G.Spin[0] != richGlyphs.Spin[0] {
			t.Errorf("%s truecolor theme wrong", p.Name)
		}
		vt := NewTheme(i, colorprofile.TrueColor, true)
		if !vt.ANSI || vt.C != vtColors || vt.G.Ellipsis != basicGlyphs.Ellipsis {
			t.Errorf("%s console theme wrong", p.Name)
		}
		seq := vt.VTPaletteSeq()
		if strings.Count(seq, "\x1b]P") != 16 || !strings.Contains(seq, "\x1b]PF"+p.VTRGB[7]) {
			t.Errorf("%s console palette sequence %q", p.Name, seq)
		}
	}
}

func animModel(t *testing.T) (model, *time.Time) {
	t.Helper()
	cfg := testConfig(nil)
	cfg.NoAnim = false
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := newModel(context.Background(), cfg)
	m.now = func() time.Time { return now }
	return m, &now
}

func TestIntroSkippedByAnyKey(t *testing.T) {
	m, _ := animModel(t)
	if !m.intro.active {
		t.Fatal("intro not active")
	}
	before := m.disks.Index()
	var tm tea.Model = m
	tm, _ = tm.Update(introStartMsg{})
	tm, _ = tm.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	got := tm.(model)
	if got.intro.active {
		t.Error("key did not skip the intro")
	}
	if got.disks.Index() != before || got.stage != stageDisk {
		t.Error("the skipping key was passed on to the disk list")
	}
}

func TestAnimationsStopWhenIdle(t *testing.T) {
	m, now := animModel(t)
	var tm tea.Model = m
	tm, cmd := tm.Update(introStartMsg{})
	if cmd == nil || !tm.(model).anim.ticking {
		t.Fatal("intro did not start ticking")
	}
	// A second kick while ticking must not start a second chain.
	mm := tm.(model)
	if mm.kick() != nil {
		t.Error("second tick chain started")
	}
	*now = now.Add(introLength + time.Second)
	tm, cmd = tm.Update(tickMsg{})
	if tm.(model).intro.active {
		t.Error("intro still active after its length")
	}
	// The screen title is decoding: still ticking.
	if cmd == nil {
		t.Fatal("ticking stopped during the title decode")
	}
	*now = now.Add(time.Minute)
	tm, cmd = tm.Update(tickMsg{})
	if cmd != nil || tm.(model).anim.ticking {
		t.Error("still ticking with nothing moving")
	}
}

func TestNoAnim(t *testing.T) {
	m := newModel(context.Background(), testConfig(nil)) // NoAnim
	if m.intro.active || m.needsAnim() {
		t.Error("animation with NoAnim")
	}
	if got := m.decode("TARGET DISK", m.now(), 0); got != "TARGET DISK" {
		t.Errorf("decode with NoAnim = %q", got)
	}
}

func TestLogFeed(t *testing.T) {
	f := NewLogFeed()
	f.Write([]byte("first\nsec"))
	f.Write([]byte("ond\r\x1b[1;31mred\x1b[0m\n\n   \nPackages (3) a b c\ninstalling a...\ninstalling b...\npartial"))
	var got []string
	for _, l := range f.Tail(10) {
		got = append(got, l.Text)
	}
	want := []string{"first", "second", "red", "Packages (3) a b c", "installing a...", "installing b..."}
	if !slices.Equal(got, want) {
		t.Errorf("lines = %q, want %q", got, want)
	}
	if done, total := f.Packages(); done != 2 || total != 3 {
		t.Errorf("packages = %d/%d", done, total)
	}
	if tail := f.Tail(2); tail[0].Text != "installing a..." || tail[1].Seq != 5 {
		t.Errorf("tail = %+v", tail)
	}
	// The ring keeps the newest lines.
	for i := range feedLines + 10 {
		f.Write([]byte("x" + strings.Repeat("y", i%3) + "\n"))
	}
	if f.Total() != 6+feedLines+10 || len(f.Tail(1000)) != feedLines {
		t.Errorf("total %d, tail %d", f.Total(), len(f.Tail(1000)))
	}
	last := f.Tail(1)[0]
	if last.Seq != f.Total()-1 {
		t.Errorf("last seq %d, total %d", last.Seq, f.Total())
	}
}

func TestSanitize(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"csi", "\x1b[2J\x1b[Hhello", "hello"},
		{"osc", "\x1b]0;title\x07text", "text"},
		{"controls", "a\x00b\x08c\x7fd", "abcd"},
		{"tab", "a\tb", "a b"},
		{"utf8", "→ ok", "→ ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitize(tt.in); got != tt.want {
				t.Errorf("sanitize(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestPrettyLog(t *testing.T) {
	tests := []struct{ name, in, text, kind string }{
		{"step", `time=2026-12-04T20:43:17.391Z level=INFO msg=step step="Erasing /dev/vda"`, "» Erasing /dev/vda", "step"},
		{"run", `time=2026-12-04T20:43:17.391Z level=INFO msg=run cmd="wipefs --all /dev/vda"`, "$ wipefs --all /dev/vda", "run"},
		{"error", `time=x level=ERROR msg="command failed" cmd="pacstrap" code=1`, "command failed cmd=pacstrap code=1", "error"},
		{"other", `time=x level=INFO msg=plan disk=/dev/vda`, "plan disk=/dev/vda", ""},
		{"output", "installing bash...", "installing bash...", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, kind := prettyLog(tt.in)
			if text != tt.text || kind != tt.kind {
				t.Errorf("got %q, %q; want %q, %q", text, kind, tt.text, tt.kind)
			}
		})
	}
}

func TestInstallRunSteps(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r := newInstallRun(true, t0)
	planned := len(r.steps)
	r.step("Erasing /dev/vda", t0)
	r.step("Partitioning /dev/vda", t0.Add(time.Second))
	// Encryption steps are passed over (as if no TPM after all).
	r.step("Creating file systems", t0.Add(2*time.Second))
	if r.steps[r.cur].name != "Creating file systems" || r.cur != 2 {
		t.Errorf("cur %d %q", r.cur, r.steps[r.cur].name)
	}
	if len(r.steps) != planned-2 {
		t.Errorf("skipped steps kept: %d steps", len(r.steps))
	}
	if r.steps[1].ended != t0.Add(2*time.Second) {
		t.Error("previous step not ended")
	}
	// An unexpected step is inserted after the current one.
	r.step("Something new", t0.Add(3*time.Second))
	if r.cur != 3 || r.steps[3].name != "Something new" || r.steps[4].name != "Creating btrfs subvolumes" {
		t.Errorf("insert: cur %d, steps %v", r.cur, names(r.steps))
	}
	r.step("Creating btrfs subvolumes", t0.Add(4*time.Second))
	r.step("Mounting the new system", t0.Add(5*time.Second))
	r.step("Preparing initramfs configuration", t0.Add(6*time.Second))
	r.step("Installing packages (this takes a while)", t0.Add(7*time.Second))
	f0 := r.fraction(0, 100)
	f1 := r.fraction(50, 100)
	if !(f0 > 0 && f1 > f0 && f1 < 1) {
		t.Errorf("fractions %v, %v", f0, f1)
	}
	r.finish(nil, t0.Add(time.Minute))
	if r.fraction(0, 0) != 1 || len(r.steps) != r.cur+1 {
		t.Errorf("finish: fraction %v, %d steps", r.fraction(0, 0), len(r.steps))
	}
}

func names(s []runStep) []string {
	var out []string
	for _, x := range s {
		out = append(out, x.name)
	}
	return out
}

func TestWordmarkRowsAligned(t *testing.T) {
	for i, row := range wordmark {
		if n, want := len([]rune(row)), len([]rune(wordmark[0])); n != want {
			t.Errorf("row %d has %d cells, want %d", i, n, want)
		}
	}
}

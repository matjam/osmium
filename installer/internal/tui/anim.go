package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Animations run on one tea.Tick chain that keeps going only while
// something is moving: the intro, the readout typing in, a title
// decoding, or an install in progress. When everything is still, no
// ticks are scheduled and the program sleeps until a key or the clock.

const (
	frameRate     = 50 * time.Millisecond  // intro
	idleFrameRate = 100 * time.Millisecond // everything else
	noAnimRate    = 250 * time.Millisecond // log polling with --no-anim
	decodeTime    = 450 * time.Millisecond
	revealPerChar = 9 * time.Millisecond
)

type tickMsg time.Time

type clockMsg time.Time

type introStartMsg struct{}

type anim struct {
	ticking bool
	frame   int
}

func clockTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return clockMsg(t) })
}

// kick starts the tick chain if something needs it and it is not running.
func (m *model) kick() tea.Cmd {
	if m.anim.ticking || !m.needsAnim() {
		return nil
	}
	m.anim.ticking = true
	return m.nextTick()
}

func (m *model) nextTick() tea.Cmd {
	d := idleFrameRate
	switch {
	case m.intro.active:
		d = frameRate
	case m.cfg.NoAnim:
		d = noAnimRate
	}
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m model) onTick() (tea.Model, tea.Cmd) {
	m.anim.frame++
	if m.intro.active && m.now().Sub(m.intro.start) >= introLength {
		m.intro.active = false
		m.enterStage(m.stage)
	}
	if !m.needsAnim() {
		m.anim.ticking = false
		return m, nil
	}
	return m, m.nextTick()
}

// needsAnim reports whether anything on screen is moving.
func (m model) needsAnim() bool {
	if m.stage == stageInstalling {
		return true // spinner, progress and log polling
	}
	if m.cfg.NoAnim {
		return false
	}
	now := m.now()
	switch {
	case m.intro.active:
		return true
	case m.info != nil && now.Sub(m.infoAt) < m.revealLength():
		return true
	case now.Sub(m.stageAt) < decodeTime:
		return true
	}
	return false
}

// decode shows s as scrambled glyphs that resolve left to right, starting
// delay after since and finishing decodeTime later.
func (m model) decode(s string, since time.Time, delay time.Duration) string {
	if m.cfg.NoAnim || since.IsZero() {
		return s
	}
	el := m.now().Sub(since) - delay
	if el >= decodeTime {
		return s
	}
	r := []rune(s)
	solved := 0
	if el > 0 {
		solved = int(float64(len(r)) * float64(el) / float64(decodeTime))
	}
	g := m.theme.G.Rain
	for i := solved; i < len(r); i++ {
		if r[i] != ' ' {
			r[i] = g[hash3(i, m.anim.frame, len(r))%uint32(len(g))]
		}
	}
	return string(r)
}

// hash3 is a small integer hash for deterministic noise.
func hash3(a, b, c int) uint32 {
	h := uint32(a)*0x9E3779B1 ^ uint32(b)*0x85EBCA77 ^ uint32(c)*0xC2B2AE3D
	h ^= h >> 15
	h *= 0x2C1B3C6D
	h ^= h >> 12
	return h
}

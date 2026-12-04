package tui

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// The intro: columns of glyphs fall, the OSMIUM wordmark locks in out of
// them, a scanline sweeps it with a short glitch, and a subtitle types in.
// Any key skips it.

const introLength = 2800 * time.Millisecond

type intro struct {
	active bool
	start  time.Time
}

// wordmark is Osmium's block-letter logo.
var wordmark = []string{
	"▄█████▄ ▄██████ ██▄    ▄██ ██████ ██   ██ ██▄    ▄██",
	"██   ██ ██      ███▄  ▄███   ██   ██   ██ ███▄  ▄███",
	"██   ██ ▀█████▄ ██ ▀██▀ ██   ██   ██   ██ ██ ▀██▀ ██",
	"██   ██      ██ ██      ██   ██   ██   ██ ██      ██",
	"▀█████▀ ██████▀ ██      ██ ██████ ▀█████▀ ██      ██",
}

const introSubtitle = "PERSONAL ARCH LINUX DESKTOP  //  SYSTEM INSTALLER"

// cell classes, each drawn with one style.
const (
	cNone = iota
	cFaint
	cDim
	cPrimary
	cBright
	cAccent
	cMark
	cText
)

func (m model) renderIntro() string {
	w, h := m.width, m.height
	e := m.now().Sub(m.intro.start).Seconds()
	if m.intro.start.IsZero() {
		e = 0
	}
	runes := make([][]rune, h)
	class := make([][]uint8, h)
	for y := range h {
		runes[y] = []rune(strings.Repeat(" ", w))
		class[y] = make([]uint8, w)
	}
	g := m.theme.G.Rain
	glyph := func(a, b, c int) rune { return g[hash3(a, b, c)%uint32(len(g))] }
	tick := int(e * 14)

	// Rain, thinning out after 1.9s.
	density := 100.0
	if e > 1.9 {
		density = max(0, 100*(1-(e-1.9)/0.5))
	}
	for x := range w {
		hc := hash3(x, 7, 13)
		if hc%5 == 0 {
			continue // some columns stay empty
		}
		speed := 16 + float64(hc%26)
		delay := float64(hc>>8%700) / 1000
		trail := 5 + int(hc>>16%12)
		for k := range 2 {
			head := int((e-delay)*speed) - k*(h+trail+8)
			for d := range trail {
				y := head - d
				if y < 0 || y >= h {
					continue
				}
				if float64(hash3(x, y, 99)%100) >= density {
					continue
				}
				runes[y][x] = glyph(x, y, tick+x)
				switch {
				case d == 0:
					class[y][x] = cBright
				case d < 3:
					class[y][x] = cPrimary
				case d < trail*2/3:
					class[y][x] = cDim
				default:
					class[y][x] = cFaint
				}
			}
		}
	}

	// The wordmark locks in cell by cell, left to right with noise.
	mark := make([][]rune, len(wordmark))
	ww := 0
	for i, l := range wordmark {
		mark[i] = []rune(l)
		ww = max(ww, len(mark[i]))
	}
	wh := len(mark)
	wx, wy := (w-ww)/2, max((h-wh)/2-2, 0)
	scanY := -100
	if e > 1.6 && e < 2.3 {
		scanY = wy - 1 + int((e-1.6)/0.7*float64(wh+2))
	}
	for my, row := range mark {
		shift := 0
		if d := my + wy - scanY; d >= -1 && d <= 1 && hash3(my, tick, 5)%3 == 0 {
			shift = int(hash3(my, tick, 9)%5) - 2 // glitch
		}
		for mx, r := range row {
			x, y := wx+mx+shift, wy+my
			if x < 0 || x >= w || y >= h || r == ' ' {
				continue
			}
			lock := 0.6 + float64(hash3(mx, my, 3)%1000)/1000*0.8 + float64(mx)/float64(ww)*0.3
			switch {
			case e < lock-0.35:
				// still rain
			case e < lock:
				runes[y][x], class[y][x] = glyph(mx, my, tick), cDim
			case e-lock < 0.12 || y == scanY:
				runes[y][x], class[y][x] = r, cBright
			default:
				runes[y][x], class[y][x] = r, cMark
			}
		}
	}
	// The scanline itself, across the wordmark's width.
	if scanY >= 0 && scanY < h {
		for x := max(wx-4, 0); x < min(wx+ww+4, w); x++ {
			if class[scanY][x] != cMark && class[scanY][x] != cBright {
				runes[scanY][x], class[scanY][x] = []rune(m.theme.G.H)[0], cPrimary
			}
		}
	}
	// Clear a band under the wordmark and type the subtitle into it.
	if e > 1.9 {
		sub := []rune(introSubtitle)
		n := min(len(sub), int((e-1.9)/0.012))
		sy := wy + wh + 1
		sx := (w - len(sub)) / 2
		for _, y := range []int{sy, sy + 2} {
			if y < h {
				for x := range w {
					runes[y][x], class[y][x] = ' ', cNone
				}
			}
		}
		if sy < h {
			for i := range n {
				if x := sx + i; x >= 0 && x < w {
					runes[sy][x], class[sy][x] = sub[i], cAccent
				}
			}
		}
		if e > 2.35 && sy+2 < h {
			ready := []rune("[ SYSTEM READY ]")
			rx := (w - len(ready)) / 2
			for i, r := range ready {
				if x := rx + i; x >= 0 && x < w {
					runes[sy+2][x], class[sy+2][x] = r, cText
				}
			}
		}
	}

	styles := m.introStyles()
	var b strings.Builder
	for y := range h {
		start := 0
		for x := 1; x <= w; x++ {
			if x < w && class[y][x] == class[y][start] {
				continue
			}
			run := string(runes[y][start:x])
			if c := class[y][start]; c == cNone {
				b.WriteString(run)
			} else {
				b.WriteString(styles[c].Render(run))
			}
			start = x
		}
		if y < h-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (m model) introStyles() [8]lipgloss.Style {
	t := m.theme
	return [8]lipgloss.Style{
		cNone: lipgloss.NewStyle(), cFaint: t.Faint, cDim: t.Dim, cPrimary: t.Primary,
		cBright: t.Bright, cAccent: t.Accent, cMark: t.Title, cText: t.Bright,
	}
}

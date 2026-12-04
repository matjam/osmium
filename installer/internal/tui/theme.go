package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// Palette is a named colour scheme with a truecolor version and a
// 16-colour version for the Linux console and other basic terminals.
type Palette struct {
	Name  string
	True  Colors
	ANSI  Colors
	VTRGB [16]string // the Linux console palette to load in ANSI mode
}

// Colors are the roles the interface paints with.
type Colors struct {
	Bg      color.Color // nil: leave the terminal's background alone
	Text    color.Color // body text
	Dim     color.Color // frame lines, secondary text
	Faint   color.Color // log readout
	Primary color.Color // titles, labels, selection
	Bright  color.Color // highlights
	Accent  color.Color // contrast colour (orange on grid, lime on phosphor)
	Warn    color.Color // caution
	Danger  color.Color // destructive actions, failures
	OK      color.Color // success
}

func hex(s string) color.Color { return lipgloss.Color(s) }
func ansiC(n int) color.Color  { return lipgloss.Color(fmt.Sprint(n)) }

// Palettes in the order F2 cycles through them. The first is the default.
var Palettes = []Palette{
	{
		Name: "grid",
		True: Colors{
			Bg: hex("#03070c"), Text: hex("#9fd6e6"), Dim: hex("#1f6f86"), Faint: hex("#3d6874"),
			Primary: hex("#2de2ff"), Bright: hex("#effcff"), Accent: hex("#ff9a1f"),
			Warn: hex("#ffb627"), Danger: hex("#ff3b30"), OK: hex("#2de2ff"),
		},
		ANSI: Colors{
			Text: ansiC(7), Dim: ansiC(6), Faint: ansiC(8), Primary: ansiC(14), Bright: ansiC(15),
			Accent: ansiC(3), Warn: ansiC(11), Danger: ansiC(9), OK: ansiC(14),
		},
		// Black, red, green, orange, blue, magenta, teal, grey; bright set.
		VTRGB: [16]string{
			"03070c", "c8281e", "1f9d55", "e87a10", "1d4e89", "8a3ffc", "1688a6", "9fd6e6",
			"2f4f5a", "ff4b3e", "4be08a", "ffc43d", "4c8dff", "c38bff", "5ff0ff", "f2fdff",
		},
	},
	{
		Name: "phosphor",
		True: Colors{
			Bg: hex("#020703"), Text: hex("#7fe08f"), Dim: hex("#1b7a32"), Faint: hex("#2f6b3b"),
			Primary: hex("#39ff6a"), Bright: hex("#e6ffe9"), Accent: hex("#c6ff3d"),
			Warn: hex("#ffd23d"), Danger: hex("#ff4040"), OK: hex("#39ff6a"),
		},
		ANSI: Colors{
			Text: ansiC(2), Dim: ansiC(2), Faint: ansiC(8), Primary: ansiC(10), Bright: ansiC(15),
			Accent: ansiC(11), Warn: ansiC(11), Danger: ansiC(9), OK: ansiC(10),
		},
		VTRGB: [16]string{
			"020703", "c02a2a", "1f9e3f", "a8a21f", "1f5e3a", "5a8a3a", "2f9a6a", "8fe09c",
			"1f4a2a", "ff4a4a", "4dff7a", "ffd84a", "5acf8a", "a8ff8a", "8affc0", "eaffee",
		},
	},
}

// paletteIndex returns the index of the named palette, or 0.
func paletteIndex(name string) int {
	return max(slices.IndexFunc(Palettes, func(p Palette) bool { return p.Name == name }), 0)
}

// Glyphs are the characters the interface draws with. The Linux console's
// fonts have 256 or 512 glyphs, so it gets a smaller set.
type Glyphs struct {
	Rain                       []rune
	Selected, Bullet, Arrow    string
	Fill, Partial, Empty       string
	BarL, BarR                 string
	Spin                       []string
	CornerTL, CornerTR         string
	CornerBL, CornerBR         string
	H, V                       string
	DH, DV, DTL, DTR, DBL, DBR string
	Block                      string
	Ellipsis                   string
	Sep                        string
}

var richGlyphs = Glyphs{
	Rain:     []rune("0123456789ABCDEF" + "ΛΞΣΦΨΩλξπψωδθ" + "ЖЗИЛФЦШЩЪЫЯ" + "∆∇∑∏√∞≈≠≡⊕⊗" + "<>/\\|=+*:"),
	Selected: "▶", Bullet: "▪", Arrow: "▸",
	Fill: "█", Partial: "▓▒░", Empty: "·",
	BarL: "▕", BarR: "▏",
	Spin:     []string{"◐", "◓", "◑", "◒"},
	CornerTL: "┌", CornerTR: "┐", CornerBL: "└", CornerBR: "┘", H: "─", V: "│",
	DH: "═", DV: "║", DTL: "╔", DTR: "╗", DBL: "╚", DBR: "╝",
	Block: "█", Sep: "╱", Ellipsis: "…",
}

// basicGlyphs fit the Terminus "i" (IBM PC) console font: box drawing,
// shade blocks, a little Greek.
var basicGlyphs = Glyphs{
	Rain:     []rune("0123456789ABCDEF" + "ΓΘΣΦΩαβδεμπστφ" + "≡±÷√∞≈∩" + "<>/\\|=+*:"),
	Selected: "►", Bullet: "■", Arrow: "►",
	Fill: "█", Partial: "▓▒░", Empty: "·",
	BarL: "[", BarR: "]",
	Spin:     []string{"|", "/", "-", "\\"},
	CornerTL: "┌", CornerTR: "┐", CornerBL: "└", CornerBR: "┘", H: "─", V: "│",
	DH: "═", DV: "║", DTL: "╔", DTR: "╗", DBL: "╚", DBR: "╝",
	Block: "█", Sep: "/", Ellipsis: "~",
}

// Theme is a palette resolved for the terminal: the colours to use and the
// styles built from them.
type Theme struct {
	Palette Palette
	C       Colors
	G       Glyphs
	ANSI    bool // 16-colour mode
	VT      bool // Linux console

	Text, Dim, Faint, Primary, Bright, Accent, Warn, Danger, OK lipgloss.Style
	Title, Label, Key, KeyHint, Selected, Reverse               lipgloss.Style
}

// NewTheme builds the theme for palette index i on a terminal with the given
// colour profile. vt is true on the Linux console.
func NewTheme(i int, profile colorprofile.Profile, vt bool) *Theme {
	p := Palettes[i%len(Palettes)]
	t := &Theme{Palette: p, VT: vt, ANSI: profile <= colorprofile.ANSI || vt}
	t.C = p.True
	if t.ANSI {
		t.C = p.ANSI
	}
	t.G = richGlyphs
	if vt {
		t.G = basicGlyphs
	}
	s := lipgloss.NewStyle
	c := t.C
	t.Text = s().Foreground(c.Text)
	t.Dim = s().Foreground(c.Dim)
	t.Faint = s().Foreground(c.Faint)
	t.Primary = s().Foreground(c.Primary)
	t.Bright = s().Foreground(c.Bright).Bold(true)
	t.Accent = s().Foreground(c.Accent)
	t.Warn = s().Foreground(c.Warn).Bold(true)
	t.Danger = s().Foreground(c.Danger).Bold(true)
	t.OK = s().Foreground(c.OK).Bold(true)
	t.Title = s().Foreground(c.Primary).Bold(true)
	t.Label = s().Foreground(c.Accent).Bold(true)
	t.Key = s().Foreground(c.Bright).Bold(true)
	t.KeyHint = s().Foreground(c.Dim)
	t.Selected = s().Foreground(c.Bright).Bold(true)
	t.Reverse = s().Foreground(lipgloss.Color("0")).Background(c.Primary).Bold(true)
	if !t.ANSI && c.Bg != nil {
		t.Reverse = t.Reverse.Foreground(c.Bg)
	}
	return t
}

// VTPaletteSeq is the escape sequence that loads the palette's colours into
// the Linux console (OSC P nRRGGBB per colour).
func (t *Theme) VTPaletteSeq() string {
	var b strings.Builder
	for i, rgb := range t.Palette.VTRGB {
		fmt.Fprintf(&b, "\x1b]P%X%s", i, rgb)
	}
	return b.String()
}

// VTResetSeq restores the Linux console's default palette.
const VTResetSeq = "\x1b]R"

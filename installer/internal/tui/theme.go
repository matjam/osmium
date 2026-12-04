package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

// Palette is a named colour scheme with a truecolor version, a 16-colour
// version for basic terminals, and the eight colours it loads into the
// Linux console's palette.
type Palette struct {
	Name string
	True Colors
	ANSI Colors
	// VTRGB is loaded into the Linux console as colours 0-7 (and again as
	// 8-15), in the roles vtColors gives them. The console only offers
	// eight background colours, and selects 8-15 through the bold
	// attribute, so the interface sticks to 0-7 there.
	VTRGB [8]string
}

// vtColors are the roles of the eight Linux console colours: 0 background,
// 1 danger, 2 faint, 3 accent, 4 dim, 5 text, 6 primary, 7 bright.
var vtColors = Colors{
	Text: ansiC(5), Dim: ansiC(4), Faint: ansiC(2), Primary: ansiC(6), Bright: ansiC(7),
	Accent: ansiC(3), Warn: ansiC(3), Danger: ansiC(1), OK: ansiC(6),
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
		VTRGB: [8]string{"03070c", "ff3b30", "3d6874", "ff9a1f", "1f6f86", "9fd6e6", "2de2ff", "effcff"},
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
		VTRGB: [8]string{"020703", "ff4040", "2f6b3b", "c6ff3d", "1b7a32", "7fe08f", "39ff6a", "e6ffe9"},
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
	Mask                       string // shown for each character of a password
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
	Selected: "▶", Bullet: "▪", Arrow: "▸", Mask: "•",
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
	Selected: "►", Bullet: "■", Arrow: "►", Mask: "*",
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
	switch {
	case vt:
		t.C = vtColors
	case t.ANSI:
		t.C = p.ANSI
	default:
		t.C = p.True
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
	if vt {
		// The Linux console shows bold as the bright version of the
		// colour, which would turn orange into yellow; the palette
		// already picks bright colours where it wants them.
		for _, st := range []*lipgloss.Style{&t.Text, &t.Dim, &t.Faint, &t.Primary, &t.Bright, &t.Accent,
			&t.Warn, &t.Danger, &t.OK, &t.Title, &t.Label, &t.Key, &t.KeyHint, &t.Selected, &t.Reverse} {
			*st = st.Bold(false)
		}
	}
	return t
}

// VTPaletteSeq is the escape sequence that loads the palette's colours into
// the Linux console (OSC P nRRGGBB per colour).
func (t *Theme) VTPaletteSeq() string {
	var b strings.Builder
	for i := range 16 {
		fmt.Fprintf(&b, "\x1b]P%X%s", i, t.Palette.VTRGB[i%8])
	}
	return b.String()
}

// VTResetSeq restores the Linux console's default palette.
const VTResetSeq = "\x1b]R"

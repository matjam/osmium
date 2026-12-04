package tui

import (
	"fmt"
	"io"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type item struct {
	title, desc, value string
	blocked            bool // a disk that cannot be used
}

func (i item) Title() string       { return i.title }
func (i item) Description() string { return i.desc }
func (i item) FilterValue() string { return i.title }

// delegate draws list items in the theme. It holds the theme by pointer,
// so a palette switch restyles lists without rebuilding them.
type delegate struct {
	theme    *Theme
	showDesc bool
}

func (d delegate) Height() int {
	if d.showDesc {
		return 2
	}
	return 1
}

func (d delegate) Spacing() int {
	if d.showDesc {
		return 1
	}
	return 0
}

func (d delegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (d delegate) Render(w io.Writer, m list.Model, index int, li list.Item) {
	it, ok := li.(item)
	if !ok {
		return
	}
	t := d.theme
	width := m.Width()
	selected := index == m.Index()
	marker := "  "
	title := t.Text.Render(it.title)
	switch {
	case selected && it.blocked:
		marker = t.Danger.Render(t.G.Selected) + " "
		title = t.Warn.Render(it.title)
	case selected:
		marker = t.Accent.Render(t.G.Selected) + " "
		title = t.Selected.Render(it.title)
	case it.blocked:
		title = t.Faint.Render(it.title)
	}
	if m.FilterState() == list.Filtering && !selected {
		title = t.Faint.Render(it.title)
	}
	line := marker + title
	if !d.showDesc {
		fmt.Fprint(w, ansi.Truncate(line, width, t.G.Ellipsis))
		return
	}
	desc := it.desc
	switch {
	case it.blocked:
		desc = t.Danger.Render("x ") + t.Warn.Render(desc)
	case selected:
		desc = t.Accent.Render(t.G.Arrow+" ") + t.Primary.Render(desc)
	default:
		desc = t.Dim.Render("  " + desc)
	}
	fmt.Fprint(w, ansi.Truncate(line, width, t.G.Ellipsis)+"\n"+ansi.Truncate("    "+desc, width, t.G.Ellipsis))
}

// newList makes a themed list without its own title, help or quit keys:
// the screen around it supplies those.
func newList(t *Theme, items []list.Item, showDesc bool) list.Model {
	l := list.New(items, delegate{theme: t, showDesc: showDesc}, 60, 10)
	l.SetShowTitle(false)
	l.SetShowHelp(false)
	l.SetShowStatusBar(false)
	// Ctrl+C is the one way out; q is too easy to hit by accident.
	l.DisableQuitKeybindings()
	styleList(&l, t)
	return l
}

// styleList applies the theme to the list's own chrome (filter prompt,
// pagination).
func styleList(l *list.Model, t *Theme) {
	s := list.DefaultStyles(true)
	s.TitleBar = s.TitleBar.Padding(0)
	s.PaginationStyle = s.PaginationStyle.PaddingLeft(2).Foreground(t.C.Dim)
	s.ActivePaginationDot = t.Primary.SetString(t.G.Bullet)
	s.InactivePaginationDot = t.Faint.SetString(t.G.Bullet)
	s.NoItems = t.Faint.PaddingLeft(2)
	s.DefaultFilterCharacterMatch = t.Accent.Underline(true)
	s.Filter.Focused.Prompt = t.Label
	s.Filter.Blurred.Prompt = t.Dim
	s.Filter.Focused.Text = t.Bright
	s.Filter.Blurred.Text = t.Text
	s.Filter.Cursor.Color = t.C.Accent
	l.Styles = s
	l.FilterInput.Prompt = "SEARCH " + t.G.Arrow + " "
	l.FilterInput.SetStyles(s.Filter)
}

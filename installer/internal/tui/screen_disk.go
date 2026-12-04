package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/matjam/osmium/installer/internal/disk"
)

// diskMapLines is the height reserved under the disk list for the
// selected disk's partition map.
const diskMapLines = 7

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
		m.enterStage(stageHostname)
		return m, tea.Batch(m.hostname.Focus(), m.kick())
	}
	var cmd tea.Cmd
	m.disks, cmd = m.disks.Update(msg)
	if isKey(msg, "up", "down", "k", "j", "pgup", "pgdown", "home", "end") {
		m.problem = ""
	}
	return m, cmd
}

func (m model) viewDisk(w, h int) string {
	t := m.theme
	inner := w - 4
	var b strings.Builder
	b.WriteString(t.Text.Render("Select the drive that receives Osmium. ") + t.Warn.Render("It will be erased.") + "\n\n")
	b.WriteString(strings.TrimRight(m.disks.View(), "\n") + "\n\n")
	if i := m.disks.Index(); i >= 0 && i < len(m.cfg.Candidates) {
		b.WriteString(m.partitionMap(m.cfg.Candidates[i].Disk, inner))
	}
	if m.problem != "" {
		b.WriteString("\n" + t.Danger.Render("!! ") + t.Warn.Render(m.problem))
	}
	tag := fmt.Sprintf("%d DEVICES", len(m.cfg.Candidates))
	return m.panel(frameNormal, "TARGET DISK", tag, w, h, b.String())
}

// partitionMap draws the disk's partitions as a bar proportional to their
// sizes, with a legend.
func (m model) partitionMap(d disk.Disk, w int) string {
	t := m.theme
	var b strings.Builder
	b.WriteString(t.rule("PARTITION MAP "+strings.TrimPrefix(d.Path, "/dev/"), w) + "\n")
	barW := max(w-2, 10)
	shades := []string{t.G.Fill, "▓", "▒", "░"}
	colors := []lipgloss.Style{t.Primary, t.Accent, t.Text, t.Dim}
	if len(d.Children) == 0 || d.Size == 0 {
		b.WriteString(t.Dim.Render(t.G.BarL+strings.Repeat(t.G.Empty, barW)+t.G.BarR) + "\n")
		b.WriteString(t.Faint.Render("  unpartitioned · " + disk.HumanSize(d.Size)))
		return b.String()
	}
	var bar strings.Builder
	usedCells := 0
	for i, p := range d.Children {
		n := max(int(float64(p.Size)/float64(d.Size)*float64(barW)+0.5), 1)
		n = min(n, barW-usedCells)
		usedCells += n
		bar.WriteString(colors[i%len(colors)].Render(strings.Repeat(shades[i%len(shades)], n)))
	}
	if free := barW - usedCells; free > 0 {
		bar.WriteString(t.Faint.Render(strings.Repeat(t.G.Empty, free)))
	}
	b.WriteString(t.Dim.Render(t.G.BarL) + bar.String() + t.Dim.Render(t.G.BarR) + "\n")
	lines := d.Contents()
	for i, l := range lines {
		if i == diskMapLines-3 && len(lines) > diskMapLines-2 {
			b.WriteString(t.Faint.Render(fmt.Sprintf("  %s %d more", t.G.Ellipsis, len(lines)-i)))
			break
		}
		b.WriteString(" " + colors[i%len(colors)].Render(shades[i%len(shades)]) + " " + t.Text.Render(l) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

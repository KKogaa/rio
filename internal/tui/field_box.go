package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type boxState int

const (
	boxIdle boxState = iota
	boxFocused
	boxInsert
)

type fieldBox struct {
	title   string
	changed bool
	state   boxState
	body    string
}

func (s Styles) boxStyle(state boxState) lipgloss.Style {
	switch state {
	case boxFocused:
		return s.FieldFocus
	case boxInsert:
		return s.FieldInsert
	default:
		return s.FieldIdle
	}
}

// renderFieldBox draws the top edge by hand because lipgloss has no border titles.
func renderFieldBox(b fieldBox, width int, styles Styles) string {
	style := styles.boxStyle(b.state)
	color := style.GetForeground()
	edge := lipgloss.NewStyle().Foreground(color)

	marker := ""
	if b.changed {
		marker = " " + styles.FieldChanged.Render("●")
	}
	// "╭─ " before the title, " " after it and "╮" at the end.
	room := width - 5 - lipgloss.Width(marker)
	title := style.Render(ansi.Truncate(b.title, max(room, 1), "…")) + marker
	fill := max(width-5-lipgloss.Width(title), 0)
	top := edge.Render("╭─ ") + title + edge.Render(" "+strings.Repeat("─", fill)+"╮")

	rest := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder(), false, true, true, true).
		BorderForeground(color).
		Padding(0, 1).
		Width(width - 2).
		Render(b.body)
	return top + "\n" + rest
}

// windowBoxes returns the lines of the contiguous boxes around focus that fit in height.
func windowBoxes(boxes []string, focus, height int, styles Styles) []string {
	heights := make([]int, len(boxes))
	total := 0
	for i, box := range boxes {
		heights[i] = lipgloss.Height(box)
		total += heights[i]
	}
	if total <= height {
		return strings.Split(strings.Join(boxes, "\n"), "\n")
	}

	// Two lines are reserved for the "more" indicators.
	first, last := fitRange(heights, focus, height-2)
	var lines []string
	if first > 0 {
		lines = append(lines, styles.Muted.Render(fmt.Sprintf("▲ %d more", first)))
	}
	lines = append(lines, strings.Split(strings.Join(boxes[first:last+1], "\n"), "\n")...)
	if below := len(boxes) - 1 - last; below > 0 {
		lines = append(lines, styles.Muted.Render(fmt.Sprintf("▼ %d more", below)))
	}
	return lines
}

// fitRange grows a range from focus downwards, then upwards, while it fits.
func fitRange(heights []int, focus, height int) (first, last int) {
	first, last = focus, focus
	used := heights[focus]
	for i := focus + 1; i < len(heights) && used+heights[i] <= height; i++ {
		used += heights[i]
		last = i
	}
	for i := focus - 1; i >= 0 && used+heights[i] <= height; i-- {
		used += heights[i]
		first = i
	}
	return first, last
}

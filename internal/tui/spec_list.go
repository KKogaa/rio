package tui

import (
	"fmt"
	"strings"

	"github.com/KKogaa/rio/internal/core"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type SpecList struct {
	specs    []core.Spec
	selected int
	offset   int
	width    int
	height   int
	dir      string
	loadErr  error
}

func NewSpecList(dir string) SpecList {
	return SpecList{
		specs: []core.Spec{},
		dir:   dir,
	}
}

func (l *SpecList) SetSize(width, height int) {
	l.width = width
	l.height = height
	l.clampViewport()
}

func (l *SpecList) SetSpecs(specs []core.Spec, selectName string) {
	prevKey := ""
	if current, ok := l.Selected(); ok {
		prevKey = specKey(current)
	}

	if specs == nil {
		specs = []core.Spec{}
	}
	l.specs = specs
	l.loadErr = nil

	if len(l.specs) == 0 {
		l.selected = 0
		l.offset = 0
		return
	}

	if selectName != "" {
		if idx := l.findByName(selectName); idx >= 0 {
			l.selected = idx
			l.clampViewport()
			return
		}
	}

	if prevKey != "" {
		if idx := l.findByKey(prevKey); idx >= 0 {
			l.selected = idx
			l.clampViewport()
			return
		}
	}

	if l.selected >= len(l.specs) {
		l.selected = len(l.specs) - 1
	}
	if l.selected < 0 {
		l.selected = 0
	}
	l.clampViewport()
}

func (l *SpecList) SetError(err error) {
	l.loadErr = err
	l.specs = []core.Spec{}
	l.selected = 0
	l.offset = 0
}

func (l SpecList) Len() int {
	return len(l.specs)
}

func (l SpecList) SelectedIndex() int {
	return l.selected
}

func (l SpecList) Selected() (core.Spec, bool) {
	if len(l.specs) == 0 || l.selected < 0 || l.selected >= len(l.specs) {
		return core.Spec{}, false
	}
	return l.specs[l.selected], true
}

func (l *SpecList) MoveUp() bool {
	if l.selected <= 0 {
		return false
	}
	l.selected--
	l.clampViewport()
	return true
}

func (l *SpecList) MoveDown() bool {
	if l.selected >= len(l.specs)-1 {
		return false
	}
	l.selected++
	l.clampViewport()
	return true
}

func (l *SpecList) PageUp() bool {
	if l.selected <= 0 {
		return false
	}
	step := max(l.visibleRows(), 1)
	l.selected = max(l.selected-step, 0)
	l.clampViewport()
	return true
}

func (l *SpecList) PageDown() bool {
	if len(l.specs) == 0 || l.selected >= len(l.specs)-1 {
		return false
	}
	step := max(l.visibleRows(), 1)
	l.selected = min(l.selected+step, len(l.specs)-1)
	l.clampViewport()
	return true
}

func (l SpecList) View(focused bool, styles Styles) string {
	innerWidth := max(l.width-4, 1)
	innerHeight := max(l.height-3, 1)

	title := fmt.Sprintf("1 Specs (%d)", len(l.specs))
	titleStyle := styles.PaneTitle
	borderStyle := styles.Pane
	if focused {
		title = "▸ " + title
		titleStyle = styles.PaneTitleFocus
		borderStyle = styles.PaneFocused
	}

	header := ansi.Truncate(titleStyle.Render(title), innerWidth, "…")
	body := l.renderBody(innerWidth, innerHeight, styles)
	content := header + "\n" + body

	return borderStyle.
		Width(max(l.width-2, 1)).
		Height(max(l.height-2, 1)).
		Render(content)
}

func (l SpecList) renderBody(innerWidth, innerHeight int, styles Styles) string {
	if l.loadErr != nil {
		return FormatError(l.loadErr, innerWidth, styles)
	}
	if len(l.specs) == 0 {
		msg := fmt.Sprintf("No rio specs found in %s.\nPress R to reload.", l.dir)
		return styles.EmptyState.Render(wrapBlock(msg, innerWidth))
	}

	end := min(l.offset+innerHeight, len(l.specs))
	lines := make([]string, 0, end-l.offset)
	for i := l.offset; i < end; i++ {
		lines = append(lines, l.renderRow(i, innerWidth, styles))
	}
	return strings.Join(lines, "\n")
}

func (l SpecList) renderRow(idx, innerWidth int, styles Styles) string {
	spec := l.specs[idx]
	method := strings.ToUpper(strings.TrimSpace(spec.Request.Method))
	if len(method) > 4 {
		method = method[:4]
	}
	name := spec.SpecName
	if name == "" {
		name = spec.Filename
	}

	if idx == l.selected {
		raw := fmt.Sprintf("▸ %-4s %s", method, name)
		truncated := ansi.Truncate(raw, innerWidth, "…")
		return styles.SelectedItem.Width(innerWidth).Render(truncated)
	}

	prefix := "  " + styles.MethodStyle(spec.Request.Method).Render(fmt.Sprintf("%-4s", method)) + " "
	availName := max(innerWidth-7, 1)
	truncatedName := ansi.Truncate(name, availName, "…")
	return lipgloss.JoinHorizontal(lipgloss.Top, prefix, styles.NormalItem.Render(truncatedName))
}

func (l SpecList) visibleRows() int {
	return max(l.height-3, 1)
}

func (l *SpecList) clampViewport() {
	rows := l.visibleRows()
	if l.selected < l.offset {
		l.offset = l.selected
	}
	if l.selected >= l.offset+rows {
		l.offset = l.selected - rows + 1
	}
	maxOffset := max(len(l.specs)-rows, 0)
	if l.offset > maxOffset {
		l.offset = maxOffset
	}
	if l.offset < 0 {
		l.offset = 0
	}
}

func (l SpecList) findByName(name string) int {
	for i, s := range l.specs {
		if s.SpecName == name || s.Filename == name {
			return i
		}
	}
	return -1
}

func (l SpecList) findByKey(key string) int {
	for i, s := range l.specs {
		if specKey(s) == key {
			return i
		}
	}
	return -1
}

func specKey(s core.Spec) string {
	if s.Filename != "" {
		return s.Filename
	}
	return s.SpecName
}

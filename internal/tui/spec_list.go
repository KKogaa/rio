package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type listRow struct {
	isHeader bool
	isCase   bool
	docLabel string
	caseName string
	opIndex  int
}

type SpecList struct {
	items          []OperationEntry
	rows           []listRow
	opToRow        []int
	selected       int
	offset         int
	width          int
	height         int
	dir            string
	loadErr        error
	activeExamples map[string]string
}

func NewSpecList(dir string) SpecList {
	return SpecList{
		items:          []OperationEntry{},
		rows:           []listRow{},
		opToRow:        []int{},
		dir:            dir,
		activeExamples: map[string]string{},
	}
}

func (l *SpecList) SetActiveExamples(selected map[string]string) {
	if selected == nil {
		l.activeExamples = map[string]string{}
		return
	}
	l.activeExamples = selected
}

func (l SpecList) Items() []OperationEntry {
	out := make([]OperationEntry, len(l.items))
	copy(out, l.items)
	return out
}

func (l *SpecList) SetSize(width, height int) {
	l.width = width
	l.height = height
	l.clampViewport()
}

func (l *SpecList) SetDocuments(docs []DocumentGroup, selectName string) {
	prevKey := ""
	if current, ok := l.Selected(); ok {
		prevKey = current.Key()
	}

	l.items, l.rows, l.opToRow = flattenDocuments(docs)
	l.loadErr = nil

	if len(l.items) == 0 {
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

	if l.selected >= len(l.items) {
		l.selected = len(l.items) - 1
	}
	if l.selected < 0 {
		l.selected = 0
	}
	l.clampViewport()
}

func (l *SpecList) SetError(err error) {
	l.loadErr = err
	l.items = []OperationEntry{}
	l.rows = []listRow{}
	l.opToRow = []int{}
	l.selected = 0
	l.offset = 0
}

func (l SpecList) Len() int {
	return len(l.items)
}

func (l SpecList) SelectedIndex() int {
	return l.selected
}

func (l SpecList) Selected() (OperationEntry, bool) {
	if len(l.items) == 0 || l.selected < 0 || l.selected >= len(l.items) {
		return OperationEntry{}, false
	}
	return l.items[l.selected], true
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
	if l.selected >= len(l.items)-1 {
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
	if len(l.items) == 0 || l.selected >= len(l.items)-1 {
		return false
	}
	step := max(l.visibleRows(), 1)
	l.selected = min(l.selected+step, len(l.items)-1)
	l.clampViewport()
	return true
}

func (l SpecList) View(focused bool, styles Styles) string {
	innerWidth := max(l.width-4, 1)
	innerHeight := max(l.height-3, 1)

	title := fmt.Sprintf("1 Operations (%d)", len(l.items))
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
		errBlock := FormatError(l.loadErr, innerWidth, styles)
		hint := renderEmptyHint(l.dir, innerWidth, styles)
		return errBlock + "\n\n" + hint
	}
	if len(l.items) == 0 {
		return renderEmptyHint(l.dir, innerWidth, styles)
	}

	end := min(l.offset+innerHeight, len(l.rows))
	lines := make([]string, 0, end-l.offset)
	for i := l.offset; i < end; i++ {
		lines = append(lines, l.renderRow(l.rows[i], innerWidth, styles))
	}
	return strings.Join(lines, "\n")
}

func (l SpecList) renderRow(row listRow, innerWidth int, styles Styles) string {
	if row.isHeader {
		return ansi.Truncate(styles.SectionLabel.Render(row.docLabel), innerWidth, "…")
	}
	if row.isCase {
		return l.renderCaseRow(row, innerWidth, styles)
	}

	entry := l.items[row.opIndex]
	method := strings.ToUpper(strings.TrimSpace(entry.Operation.Method))
	label := entry.Label()
	summaryText := entry.Operation.Path
	if label != "" {
		summaryText += " " + label
	}

	if row.opIndex == l.selected {
		raw := fmt.Sprintf("▸ %-4s %s", method, summaryText)
		truncated := ansi.Truncate(raw, innerWidth, "…")
		return styles.SelectedItem.Width(innerWidth).Render(truncated)
	}

	methodBadge := fmt.Sprintf("%-4s", method)
	prefix := "  " + styles.MethodStyle(method).Render(methodBadge) + " "
	prefixWidth := 2 + len(methodBadge) + 1
	avail := max(innerWidth-prefixWidth, 1)

	if label == "" {
		truncatedPath := ansi.Truncate(entry.Operation.Path, avail, "…")
		return lipgloss.JoinHorizontal(lipgloss.Top, prefix, styles.NormalItem.Render(truncatedPath))
	}

	pathRendered := styles.NormalItem.Render(entry.Operation.Path)
	labelRendered := styles.Muted.Render(" " + label)
	combined := ansi.Truncate(pathRendered+labelRendered, avail, "…")
	return lipgloss.JoinHorizontal(lipgloss.Top, prefix, combined)
}

func (l SpecList) renderCaseRow(row listRow, innerWidth int, styles Styles) string {
	entry := l.items[row.opIndex]
	isActive := row.opIndex == l.selected && l.activeExampleFor(entry) == row.caseName
	if isActive {
		raw := "    ▸ " + row.caseName
		return styles.KeyLabel.Render(ansi.Truncate(raw, innerWidth, "…"))
	}
	raw := "    • " + row.caseName
	return styles.Muted.Render(ansi.Truncate(raw, innerWidth, "…"))
}

func (l SpecList) activeExampleFor(entry OperationEntry) string {
	examples := entry.Operation.Examples
	if len(examples) == 0 {
		return ""
	}
	if chosen, ok := l.activeExamples[entry.Key()]; ok {
		for _, ex := range examples {
			if ex == chosen {
				return chosen
			}
		}
	}
	return examples[0]
}

func (l SpecList) visibleRows() int {
	return max(l.height-3, 1)
}

func (l *SpecList) clampViewport() {
	if len(l.items) == 0 || len(l.opToRow) == 0 {
		l.offset = 0
		return
	}

	rows := l.visibleRows()
	selectedRow := l.opToRow[l.selected]
	lastSelectedRow := selectedRow + len(l.items[l.selected].Operation.Examples)

	if lastSelectedRow >= l.offset+rows {
		l.offset = lastSelectedRow - rows + 1
	}
	if selectedRow < l.offset {
		l.offset = selectedRow
	}
	if selectedRow > 0 && l.rows[selectedRow-1].isHeader && selectedRow-1 < l.offset {
		l.offset = selectedRow - 1
	}

	maxOffset := max(len(l.rows)-rows, 0)
	if l.offset > maxOffset {
		l.offset = maxOffset
	}
	if l.offset < 0 {
		l.offset = 0
	}
}

func (l SpecList) findByName(name string) int {
	for i, item := range l.items {
		if matchesOperationSelector(item, name) {
			return i
		}
	}
	return -1
}

func (l *SpecList) SelectByKey(key string) bool {
	idx := l.findByKey(key)
	if idx < 0 {
		return false
	}
	l.selected = idx
	l.clampViewport()
	return true
}

func (l SpecList) findByKey(key string) int {
	for i, item := range l.items {
		if item.Key() == key {
			return i
		}
	}
	return -1
}

func matchesOperationSelector(item OperationEntry, selector string) bool {
	return item.Operation.OperationID == selector ||
		item.Operation.DisplayName() == selector ||
		item.Key() == selector ||
		item.DocLabel == selector
}

func flattenDocuments(docs []DocumentGroup) ([]OperationEntry, []listRow, []int) {
	items := make([]OperationEntry, 0)
	rows := make([]listRow, 0)
	opToRow := make([]int, 0)
	for _, doc := range docs {
		if len(doc.Operations) == 0 {
			continue
		}
		rows = append(rows, listRow{isHeader: true, docLabel: doc.Label})
		appendDocumentOperations(doc, &items, &rows, &opToRow)
	}
	return items, rows, opToRow
}

func appendDocumentOperations(doc DocumentGroup, items *[]OperationEntry, rows *[]listRow, opToRow *[]int) {
	for _, op := range doc.Operations {
		opIdx := len(*items)
		*items = append(*items, OperationEntry{
			DocLabel:  doc.Label,
			DocPath:   doc.Path,
			Owned:     doc.Owned,
			Operation: op,
		})
		*opToRow = append(*opToRow, len(*rows))
		*rows = append(*rows, listRow{opIndex: opIdx})
		appendOperationCases(opIdx, op.Examples, rows)
	}
}

func appendOperationCases(opIdx int, examples []string, rows *[]listRow) {
	for _, ex := range examples {
		*rows = append(*rows, listRow{
			isCase:   true,
			caseName: ex,
			opIndex:  opIdx,
		})
	}
}

func renderEmptyHint(dir string, width int, styles Styles) string {
	msg := fmt.Sprintf(
		"No OpenAPI documents found in %s.\n\nAdd a document with:\n  rio create\n  rio convert\n\nPress R to reload.",
		dir,
	)
	return styles.EmptyState.Render(wrapBlock(msg, width))
}

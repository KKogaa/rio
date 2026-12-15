package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/KKogaa/rio/internal/workflow"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type findKind int

const (
	findDoc findKind = iota
	findOp
	findCase
	findWorkflow
	findAction
)

func (k findKind) label() string {
	switch k {
	case findDoc:
		return "doc"
	case findOp:
		return "op"
	case findCase:
		return "case"
	case findWorkflow:
		return "flow"
	default:
		return "act"
	}
}

type findItem struct {
	kind         findKind
	label        string
	method       string
	detail       string
	haystack     string
	opKey        string
	caseName     string
	docPath      string
	workflowName string
	action       string
	pathLen      int
}

type findMatch struct {
	item      int
	score     int
	positions []int
}

type finder struct {
	input   textinput.Model
	items   []findItem
	matches []findMatch
	cursor  int
	offset  int
}

type finderAction struct {
	label  string
	action string
}

func finderActions() []finderAction {
	return []finderAction{
		{"detect contracts (c)", "contracts"},
		{"new operation (n)", "new"},
		{"edit request body (b)", "body"},
		{"reload documents (R)", "reload"},
		{"set server URL (s)", "server"},
		{"open agent (a)", "agent"},
		{"agent windows (A)", "agents"},
		{"switch environment (E)", "env"},
		{"workflows (W)", "workflows"},
		{"add to workflow (w)", "addstep"},
	}
}

func buildFindItems(docs []DocumentGroup, workflows []workflow.Summary) []findItem {
	var items []findItem
	for _, doc := range docs {
		if len(doc.Operations) == 0 {
			continue
		}
		items = append(items, docItem(doc))
		items = append(items, operationItems(doc)...)
	}
	for _, w := range workflows {
		items = append(items, workflowFindItem(w))
	}
	for _, a := range finderActions() {
		items = append(items, findItem{kind: findAction, label: a.label, haystack: a.label, action: a.action})
	}
	return items
}

func workflowFindItem(w workflow.Summary) findItem {
	detail := w.Description
	if detail == "" && w.Error == "" {
		detail = fmt.Sprintf("%d steps", w.Steps)
		if w.Steps == 1 {
			detail = "1 step"
		}
	}
	if w.Error != "" {
		detail = "invalid"
	}
	return findItem{
		kind:         findWorkflow,
		label:        w.Name,
		detail:       detail,
		haystack:     strings.Join([]string{"workflow", "flow", w.Name, w.Description}, " "),
		workflowName: w.Name,
	}
}

func docItem(doc DocumentGroup) findItem {
	return findItem{
		kind: findDoc, label: doc.Label, detail: doc.Path,
		haystack: doc.Label, docPath: doc.Path,
		opKey: OperationEntry{DocLabel: doc.Label, Operation: doc.Operations[0]}.Key(),
	}
}

func operationItems(doc DocumentGroup) []findItem {
	var items []findItem
	for _, op := range doc.Operations {
		entry := OperationEntry{DocLabel: doc.Label, DocPath: doc.Path, Operation: op}
		method := strings.ToUpper(op.Method)
		items = append(items, findItem{
			kind: findOp, method: method, label: op.Path,
			detail:   strings.TrimSpace(op.OperationID + " " + op.Summary),
			haystack: strings.Join([]string{method, op.Path, op.OperationID, op.Summary, doc.Label}, " "),
			opKey:    entry.Key(), docPath: doc.Path, pathLen: len([]rune(op.Path)),
		})
		items = append(items, caseItems(entry, method)...)
	}
	return items
}

func caseItems(entry OperationEntry, method string) []findItem {
	op := entry.Operation
	items := make([]findItem, 0, len(op.Examples))
	for _, ex := range op.Examples {
		items = append(items, findItem{
			kind: findCase, method: method, label: op.Path + " · " + ex,
			detail:   entry.DocLabel,
			haystack: strings.Join([]string{method, op.Path, op.OperationID, op.Summary, entry.DocLabel, "case", ex}, " "),
			opKey:    entry.Key(), caseName: ex, docPath: entry.DocPath, pathLen: len([]rune(op.Path)),
		})
	}
	return items
}

func newFinder(docs []DocumentGroup, workflows []workflow.Summary) *finder {
	in := textinput.New()
	in.Prompt = "/ "
	in.Placeholder = "find operations, cases, workflows, actions"
	in.CharLimit = 200
	in.Focus()
	f := &finder{input: in, items: buildFindItems(docs, workflows)}
	f.refilter()
	return f
}

func (f *finder) refilter() {
	query := f.input.Value()
	f.matches = f.matches[:0]
	for i, it := range f.items {
		if strings.TrimSpace(query) == "" {
			f.matches = append(f.matches, findMatch{item: i})
			continue
		}
		score, pos, ok := fuzzyMatch(query, it.haystack)
		if ok {
			f.matches = append(f.matches, findMatch{item: i, score: score, positions: pos})
		}
	}
	if strings.TrimSpace(query) != "" {
		sort.SliceStable(f.matches, func(a, b int) bool { return f.matches[a].score > f.matches[b].score })
	}
	f.cursor, f.offset = 0, 0
}

func (f *finder) move(delta int) {
	if len(f.matches) == 0 {
		return
	}
	f.cursor = min(max(f.cursor+delta, 0), len(f.matches)-1)
}

func (f *finder) current() (findItem, bool) {
	if f.cursor < 0 || f.cursor >= len(f.matches) {
		return findItem{}, false
	}
	return f.items[f.matches[f.cursor].item], true
}

func (m Model) FinderOpen() bool {
	return m.finder != nil
}

func (m Model) openFinder() (tea.Model, tea.Cmd) {
	m.finder = newFinder(m.documents, m.workflows.summaries)
	return m, textinput.Blink
}

func (m Model) handleFinderKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.finder
	switch msg.Type {
	case tea.KeyCtrlC:
		m.cancelActiveRun()
		return m, m.quit()
	case tea.KeyEsc:
		m.finder = nil
		return m, nil
	case tea.KeyEnter:
		item, ok := f.current()
		if !ok {
			return m, nil
		}
		m.finder = nil
		return m.jumpTo(item)
	case tea.KeyUp, tea.KeyCtrlP:
		f.move(-1)
		return m, nil
	case tea.KeyDown, tea.KeyCtrlN:
		f.move(1)
		return m, nil
	case tea.KeyPgUp:
		f.move(-m.finderRows())
		return m, nil
	case tea.KeyPgDown:
		f.move(m.finderRows())
		return m, nil
	}
	before := f.input.Value()
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	if f.input.Value() != before {
		f.refilter()
	}
	return m, cmd
}

func (m Model) jumpTo(item findItem) (tea.Model, tea.Cmd) {
	if item.kind == findAction {
		return m.runFinderAction(item.action)
	}
	if item.kind == findWorkflow {
		return m.openWorkflowByName(item.workflowName)
	}
	if !m.specList.SelectByKey(item.opKey) {
		return m, nil
	}
	m.focus = PaneSpecs
	if item.kind == findCase {
		m.selectedExamples[item.opKey] = item.caseName
	}
	m.syncSelectedContent(true)
	return m, nil
}

func (m Model) runFinderAction(action string) (tea.Model, tea.Cmd) {
	switch action {
	case "contracts":
		m.openContractsView()
		return m, nil
	case "new":
		return m.openNewOpEditor()
	case "body":
		return m.openRequestEditor(true)
	case "reload":
		m.loadingSpecs = true
		return m, m.ReloadSpecsCmd("")
	case "server":
		return m.openServerPromptKey()
	case "agent":
		return m, m.agentHandoffCmd()
	case "agents":
		return m.openAgentList()
	case "env":
		return m.openEnvView()
	case "workflows":
		return m.openWorkflowsView()
	case "addstep":
		return m.openAddToWorkflow()
	}
	return m, nil
}

func (m Model) finderRows() int {
	return max(m.layout.Height-m.layout.HeaderHeight-6, 3)
}

func (m Model) finderView() string {
	f := m.finder
	width := max(m.layout.Width-4, 20)
	rows := m.finderRows()
	if f.cursor < f.offset {
		f.offset = f.cursor
	}
	if f.cursor >= f.offset+rows {
		f.offset = f.cursor - rows + 1
	}

	counter := m.styles.Muted.Render(fmt.Sprintf("%d/%d", len(f.matches), len(f.items)))
	var b strings.Builder
	b.WriteString(f.input.View() + "  " + counter + "\n\n")
	if len(m.documents) == 0 {
		b.WriteString(m.styles.EmptyState.Render("No operations loaded · esc, then n to create one") + "\n")
	}
	switch {
	case len(f.matches) == 0:
		b.WriteString(m.styles.EmptyState.Render(fmt.Sprintf("No matches for %q · esc close", f.input.Value())))
	default:
		end := min(f.offset+rows, len(f.matches))
		for i := f.offset; i < end; i++ {
			b.WriteString(m.finderRow(f.matches[i], i == f.cursor, width))
			if i < end-1 {
				b.WriteString("\n")
			}
		}
	}
	box := m.styles.PaneFocused.
		Width(max(m.layout.Width-2, 20)).
		Height(max(m.layout.Height-m.layout.HeaderHeight-3, 6)).
		Render(b.String())
	help := m.styles.HelpBar.Render(ansi.Truncate("type to filter · ↑↓ move · enter jump · esc close", m.layout.Width, "…"))
	return lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(), box, help)
}

func (m Model) finderRow(match findMatch, selected bool, width int) string {
	it := m.finder.items[match.item]
	prefix := fmt.Sprintf("%-4s ", it.kind.label())
	if it.method != "" {
		prefix += fmt.Sprintf("%-6s ", it.method)
	}
	label := it.label
	if it.kind != findAction && it.kind != findDoc && it.kind != findWorkflow {
		label = highlightLabel(it, match.positions, m.styles)
	}
	detail := ""
	if it.detail != "" && (width >= 80 || it.kind == findOp) {
		detail = "  " + m.styles.Muted.Render(it.detail)
	}
	line := ansi.Truncate(prefix+label+detail, width, "…")
	if selected {
		return m.styles.SelectedItem.Render(ansi.Strip(line))
	}
	return line
}

func highlightLabel(it findItem, positions []int, styles Styles) string {
	if it.kind == findAction || len(positions) == 0 {
		return it.label
	}
	label := []rune(it.label)
	offset := len([]rune(it.method)) + 1
	var b strings.Builder
	set := map[int]bool{}
	for _, p := range positions {
		if p >= offset && p-offset < it.pathLen {
			set[p-offset] = true
		}
	}
	for i, r := range label {
		if set[i] {
			b.WriteString(styles.KeyLabel.Render(string(r)))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

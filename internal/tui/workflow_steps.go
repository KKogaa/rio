package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/workflow"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type wfStepMode int

const (
	wfStepBrowse wfStepMode = iota
	wfStepEditing
	wfStepConfirmDelete
)

const maxStepErrorLines = 4

func (m Model) handleWorkflowStepsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.workflows.stepMode {
	case wfStepEditing:
		return m.handleStepEditorKey(msg)
	case wfStepConfirmDelete:
		return m.handleStepDeleteKey(msg)
	default:
		return m.handleStepListKey(msg)
	}
}

func (m Model) handleStepListKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wf := &m.workflows
	wf.err = ""
	switch msg.String() {
	case "esc":
		wf.level = wfLevelList
	case "up", "k":
		wf.stepIdx = max(wf.stepIdx-1, 0)
	case "down", "j":
		wf.stepIdx = max(min(wf.stepIdx+1, len(wf.current.Steps)-1), 0)
	case "K":
		return m.moveStep(-1)
	case "J":
		return m.moveStep(1)
	case "e":
		return m.openStepEditor()
	case "d":
		if len(wf.current.Steps) > 0 {
			wf.stepMode = wfStepConfirmDelete
		}
	case "r":
		return m.startWorkflowRun(wf.current, wfLevelSteps)
	case "o":
		return m.openWorkflowInEditor(wf.current.Name, wf.current.Path)
	}
	return m, nil
}

// saveWorkflow writes synchronously so that quick successive edits reach the
// file in the order they were made.
func (m Model) saveWorkflow(w workflow.Workflow) error {
	dir, err := workflow.ResolveDir(m.cfg.WorkflowsDir, "")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	_, err = workflow.Save(ctx, dir, w)
	return err
}

// replaceSteps saves the current workflow with other steps and keeps the old
// one when the save is refused.
func (m Model) replaceSteps(steps []workflow.Step, cursor int) (tea.Model, tea.Cmd) {
	next := m.workflows.current
	next.Steps = steps
	if err := m.saveWorkflow(next); err != nil {
		m.workflows.err = err.Error()
		return m, nil
	}
	m.workflows.current = next
	m.workflows.stepIdx = cursor
	m.workflows.stepMode = wfStepBrowse
	return m, m.loadWorkflowsCmd(next.Name)
}

func (m Model) moveStep(delta int) (tea.Model, tea.Cmd) {
	from := m.workflows.stepIdx
	to := from + delta
	if to < 0 || to >= len(m.workflows.current.Steps) {
		return m, nil
	}
	steps := slices.Clone(m.workflows.current.Steps)
	steps[from], steps[to] = steps[to], steps[from]
	return m.replaceSteps(steps, to)
}

func (m Model) handleStepDeleteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.workflows.stepMode = wfStepBrowse
	if msg.String() != "y" {
		return m, nil
	}
	idx := m.workflows.stepIdx
	steps := slices.Delete(slices.Clone(m.workflows.current.Steps), idx, idx+1)
	return m.replaceSteps(steps, max(min(idx, len(steps)-1), 0))
}

func (m Model) openStepEditor() (tea.Model, tea.Cmd) {
	wf := &m.workflows
	if wf.stepIdx >= len(wf.current.Steps) {
		return m, nil
	}
	text, err := workflow.EncodeStep(wf.current.Steps[wf.stepIdx])
	if err != nil {
		wf.err = err.Error()
		return m, nil
	}
	input := textarea.New()
	input.Prompt = ""
	input.ShowLineNumbers = false
	input.CharLimit = 0
	input.MaxHeight = 0
	input.SetValue(text)
	// The textarea rewrites some control characters, which a save would keep.
	if input.Value() != text {
		wf.err = "this step has characters the text box would change: press o to edit the file"
		return m, nil
	}
	wf.stepInput = input
	wf.stepMode = wfStepEditing
	m.sizeStepEditor()
	return m, wf.stepInput.Focus()
}

func (m *Model) sizeStepEditor() {
	if m.workflows.stepMode != wfStepEditing {
		return
	}
	m.workflows.stepInput.SetWidth(max(m.layout.Width-6, 20))
	m.workflows.stepInput.SetHeight(max(m.layout.Height-m.layout.HeaderHeight-7-maxStepErrorLines, 3))
}

func (m Model) handleStepEditorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wf := &m.workflows
	switch msg.String() {
	case "esc":
		wf.stepMode, wf.err = wfStepBrowse, ""
		return m, nil
	case "ctrl+s":
		return m.saveStep()
	}
	var cmd tea.Cmd
	wf.stepInput, cmd = wf.stepInput.Update(msg)
	wf.err = ""
	return m, cmd
}

func (m Model) saveStep() (tea.Model, tea.Cmd) {
	step, err := workflow.ParseStep([]byte(m.workflows.stepInput.Value()))
	if err != nil {
		m.workflows.err = err.Error()
		return m, nil
	}
	steps := slices.Clone(m.workflows.current.Steps)
	steps[m.workflows.stepIdx] = step
	return m.replaceSteps(steps, m.workflows.stepIdx)
}

// openAddToWorkflow asks which workflow gets the selected operation as a step.
func (m Model) openAddToWorkflow() (tea.Model, tea.Cmd) {
	entry, ok := m.specList.Selected()
	if !ok {
		m.setStatus("select an operation to add to a workflow", true)
		return m, nil
	}
	summaries, err := m.listWorkflows()
	if err != nil {
		m.setStatus("could not list workflows: "+err.Error(), true)
		return m, nil
	}
	step := m.stepFor(entry)
	m.activeView = viewWorkflows
	m.workflows.summaries = summaries
	m.workflows.clampCursor()
	m.workflows.level = wfLevelList
	m.workflows.listMode = wfModePick
	m.workflows.adding = &step
	m.workflows.pickCursor = 0
	m.workflows.err = ""
	return m, nil
}

func (m Model) listWorkflows() ([]workflow.Summary, error) {
	dir, err := workflow.ResolveDir(m.cfg.WorkflowsDir, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	return workflow.List(ctx, dir)
}

// stepFor is the step that sends the operation and case shown on the workbench.
func (m Model) stepFor(entry OperationEntry) workflow.Step {
	selector := operationSelector(entry)
	step := workflow.Step{
		Name:      selector,
		Project:   shortenHome(storeProject(m.specsDir)),
		Operation: selector,
		Case:      m.activeExample(entry),
	}
	if m.documentsWith(selector) > 1 {
		step.Document = entry.DocLabel
	}
	return step
}

func operationSelector(entry OperationEntry) string {
	if entry.Operation.OperationID != "" {
		return entry.Operation.OperationID
	}
	return strings.ToUpper(entry.Operation.Method) + " " + entry.Operation.Path
}

func (m Model) documentsWith(selector string) int {
	count := 0
	for _, doc := range m.documents {
		if slices.ContainsFunc(doc.Operations, func(op openapi.Operation) bool {
			return operationSelector(OperationEntry{Operation: op}) == selector
		}) {
			count++
		}
	}
	return count
}

func uniqueStepName(steps []workflow.Step, base string) string {
	taken := make(map[string]bool, len(steps))
	for _, s := range steps {
		taken[s.Name] = true
	}
	name := base
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	return name
}

func (m Model) handleWorkflowPickKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wf := &m.workflows
	wf.err = ""
	switch msg.String() {
	case "esc", "q":
		wf.adding, wf.listMode = nil, wfModeBrowse
		m.activeView = viewWorkbench
	case "up", "k":
		wf.pickCursor = max(wf.pickCursor-1, 0)
	case "down", "j":
		wf.pickCursor = min(wf.pickCursor+1, len(wf.summaries))
	case "enter":
		if wf.pickCursor == len(wf.summaries) {
			return m.startWorkflowNaming()
		}
		return m.addStepTo(wf.summaries[wf.pickCursor].Name)
	}
	return m, nil
}

func (m Model) addStepTo(name string) (tea.Model, tea.Cmd) {
	dir, err := workflow.ResolveDir(m.cfg.WorkflowsDir, "")
	if err != nil {
		m.workflows.err = err.Error()
		return m, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	w, err := workflow.Load(ctx, dir, name)
	if err != nil {
		m.workflows.err = err.Error()
		return m, nil
	}
	return m.finishAdd(w)
}

// finishAdd appends the pending step, saves and returns to the workbench so the
// next operation can be picked.
func (m Model) finishAdd(w workflow.Workflow) (tea.Model, tea.Cmd) {
	if m.workflows.adding == nil {
		return m, nil
	}
	step := *m.workflows.adding
	step.Name = uniqueStepName(w.Steps, step.Name)
	w.Steps = append(w.Steps, step)
	if err := m.saveWorkflow(w); err != nil {
		m.workflows.err = err.Error()
		return m, nil
	}
	m.workflows.adding, m.workflows.listMode = nil, wfModeBrowse
	m.activeView = viewWorkbench
	m.setStatus(fmt.Sprintf("added %s to %s · W to view", step.Name, w.Name), false)
	return m, m.loadWorkflowsCmd(w.Name)
}

func (m Model) writeWorkflowPickRows(b *strings.Builder, width, room int) {
	wf := m.workflows
	rows := make([]string, 0, len(wf.summaries)+1)
	for _, s := range wf.summaries {
		rows = append(rows, m.workflowListRow(s))
	}
	rows = append(rows, "new…")
	visible := min(max(room, 1), len(rows))
	first := max(wf.pickCursor-visible+1, 0)
	for i := first; i < min(first+visible, len(rows)); i++ {
		line := ansi.Truncate(rows[i], width, "…")
		if i == wf.pickCursor {
			line = m.styles.SelectedItem.Render(line)
		}
		b.WriteString(line + "\n")
	}
}

func (m Model) writeStepError(b *strings.Builder, width int) {
	if m.workflows.err == "" {
		return
	}
	lines := strings.Split(ansi.Wrap("! "+m.workflows.err, width, ""), "\n")
	for _, line := range lines[:min(len(lines), maxStepErrorLines)] {
		b.WriteString("\n" + m.styles.ErrorBody.Render(line))
	}
}

func (m Model) renderStepEditor(width int) string {
	wf := m.workflows
	var b strings.Builder
	title := fmt.Sprintf("Step %d of %s", wf.stepIdx+1, wf.current.Name)
	b.WriteString(m.styles.PaneTitleFocus.Render(ansi.Truncate(title, width, "…")) + "\n\n")
	b.WriteString(wf.stepInput.View())
	m.writeStepError(&b, width)
	return b.String()
}

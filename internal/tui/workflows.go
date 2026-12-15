package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/workflow"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type wfLevel int

const (
	wfLevelList wfLevel = iota
	wfLevelSteps
	wfLevelRun
)

type wfListMode int

const (
	wfModeBrowse wfListMode = iota
	wfModeNaming
	wfModeConfirmDelete
	wfModePick
)

type workflowState struct {
	summaries []workflow.Summary
	lastRuns  map[string]workflow.RunResult
	level     wfLevel
	listMode  wfListMode
	cursor    int
	nameInput textinput.Model
	current   workflow.Workflow
	stepIdx   int
	stepMode  wfStepMode
	stepInput textarea.Model
	// adding is the step waiting for a workflow to be picked or named.
	adding     *workflow.Step
	pickCursor int
	run        *workflowRunState
	nextRunID  uint64
	err        string
	returnTo   wfLevel
}

func newWorkflowState() workflowState {
	return workflowState{
		lastRuns: map[string]workflow.RunResult{},
	}
}

func (s *workflowState) selectedSummary() (workflow.Summary, bool) {
	if s.cursor < 0 || s.cursor >= len(s.summaries) {
		return workflow.Summary{}, false
	}
	return s.summaries[s.cursor], true
}

func (s *workflowState) selectByName(name string) {
	if name == "" {
		s.clampCursor()
		return
	}
	if idx := slices.IndexFunc(s.summaries, func(item workflow.Summary) bool { return item.Name == name }); idx >= 0 {
		s.cursor = idx
		return
	}
	s.clampCursor()
}

func (s *workflowState) clampCursor() {
	if len(s.summaries) == 0 {
		s.cursor = 0
		return
	}
	s.cursor = min(max(s.cursor, 0), len(s.summaries)-1)
}

func (s *workflowState) busy() bool {
	return s.run != nil && s.run.running
}

func (m Model) loadWorkflowsCmd(selectName string) tea.Cmd {
	cfgDir, timeout := m.cfg.WorkflowsDir, m.timeout
	return func() tea.Msg {
		dir, err := workflow.ResolveDir(cfgDir, "")
		if err != nil {
			return workflowsLoadedMsg{SelectName: selectName, Err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		summaries, err := workflow.List(ctx, dir)
		return workflowsLoadedMsg{Summaries: summaries, SelectName: selectName, Err: err}
	}
}

func (m Model) loadWorkflowCmd(name string, target wfOpenTarget) tea.Cmd {
	cfgDir, timeout := m.cfg.WorkflowsDir, m.timeout
	return func() tea.Msg {
		dir, err := workflow.ResolveDir(cfgDir, "")
		if err != nil {
			return workflowLoadedMsg{Target: target, Err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		w, err := workflow.Load(ctx, dir, name)
		return workflowLoadedMsg{Workflow: w, Target: target, Err: err}
	}
}

func (m Model) openWorkflowsView() (tea.Model, tea.Cmd) {
	m.activeView = viewWorkflows
	m.workflows.level = wfLevelList
	m.workflows.listMode = wfModeBrowse
	m.workflows.adding = nil
	m.workflows.err = ""
	return m, m.loadWorkflowsCmd("")
}

func (m Model) openWorkflowByName(name string) (tea.Model, tea.Cmd) {
	m.activeView = viewWorkflows
	m.workflows.level = wfLevelList
	m.workflows.listMode = wfModeBrowse
	m.workflows.adding = nil
	m.workflows.err = ""
	return m, tea.Batch(m.loadWorkflowsCmd(name), m.loadWorkflowCmd(name, wfOpenSteps))
}

func (m Model) handleWorkflowMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case workflowsLoadedMsg:
		return m.handleWorkflowsLoaded(msg)
	case workflowLoadedMsg:
		return m.handleWorkflowLoaded(msg)
	case workflowSavedMsg:
		return m.handleWorkflowSaved(msg)
	case workflowDeletedMsg:
		return m.handleWorkflowDeleted(msg)
	case workflowEditedMsg:
		return m.handleWorkflowEdited(msg)
	case workflowStepMsg:
		return m.handleWorkflowStep(msg)
	case workflowDoneMsg:
		return m.handleWorkflowDone(msg)
	}
	return m, nil
}

func (m Model) handleWorkflowsLoaded(msg workflowsLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.workflows.err = msg.Err.Error()
		return m, nil
	}
	m.workflows.summaries = msg.Summaries
	m.workflows.selectByName(msg.SelectName)
	return m, nil
}

func (m Model) handleWorkflowLoaded(msg workflowLoadedMsg) (tea.Model, tea.Cmd) {
	if m.activeView != viewWorkflows {
		return m, nil
	}
	if msg.Err != nil {
		// Leave the steps of a file that no longer loads: saving them would overwrite it.
		m.workflows.level = wfLevelList
		m.workflows.err = msg.Err.Error()
		return m, nil
	}
	m.workflows.err = ""
	m.workflows.current = msg.Workflow
	m.workflows.stepIdx = 0
	m.workflows.stepMode = wfStepBrowse
	if msg.Target == wfOpenRun {
		return m.startWorkflowRun(msg.Workflow, wfLevelList)
	}
	m.workflows.level = wfLevelSteps
	return m, nil
}

func (m Model) handleWorkflowSaved(msg workflowSavedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.workflows.err = msg.Err.Error()
		return m, nil
	}
	m.workflows.err = ""
	m.workflows.listMode = wfModeBrowse
	return m, m.loadWorkflowsCmd(msg.Name)
}

func (m Model) handleWorkflowDeleted(msg workflowDeletedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.workflows.err = msg.Err.Error()
		return m, nil
	}
	delete(m.workflows.lastRuns, msg.Name)
	m.workflows.err = ""
	return m, m.loadWorkflowsCmd("")
}

func (m Model) handleWorkflowEdited(msg workflowEditedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.workflows.err = "external editor: " + msg.Err.Error()
	} else {
		m.workflows.err = ""
	}
	cmds := []tea.Cmd{m.loadWorkflowsCmd(msg.Name)}
	if m.workflows.level == wfLevelSteps && m.workflows.current.Name == msg.Name {
		cmds = append(cmds, m.loadWorkflowCmd(msg.Name, wfOpenSteps))
	}
	return m, tea.Batch(cmds...)
}

func (m Model) handleWorkflowKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		m.cancelWorkflowRun()
		m.cancelActiveRun()
		return m, m.quit()
	}
	switch m.workflows.level {
	case wfLevelSteps:
		return m.handleWorkflowStepsKey(msg)
	case wfLevelRun:
		return m.handleWorkflowRunKey(msg)
	default:
		return m.handleWorkflowListLevelKey(msg)
	}
}

func (m Model) handleWorkflowListLevelKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.workflows.listMode {
	case wfModeNaming:
		return m.handleWorkflowNameKey(msg)
	case wfModeConfirmDelete:
		return m.handleWorkflowDeleteKey(msg)
	case wfModePick:
		return m.handleWorkflowPickKey(msg)
	default:
		return m.handleWorkflowListKey(msg)
	}
}

func (m Model) handleWorkflowListKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wf := &m.workflows
	wf.err = ""
	switch msg.String() {
	case "esc", "q", "W":
		m.activeView = viewWorkbench
	case "up", "k":
		wf.cursor = max(wf.cursor-1, 0)
	case "down", "j":
		if len(wf.summaries) > 0 {
			wf.cursor = min(wf.cursor+1, len(wf.summaries)-1)
		}
	case "enter":
		return m.openSelectedWorkflow(wfOpenSteps)
	case "r":
		return m.openSelectedWorkflow(wfOpenRun)
	case "n":
		return m.startWorkflowNaming()
	case "d":
		if _, ok := wf.selectedSummary(); ok {
			wf.listMode = wfModeConfirmDelete
		}
	case "o":
		if sel, ok := wf.selectedSummary(); ok {
			return m.openWorkflowInEditor(sel.Name, sel.Path)
		}
	}
	return m, nil
}

func (m Model) startWorkflowNaming() (tea.Model, tea.Cmd) {
	wf := &m.workflows
	wf.listMode = wfModeNaming
	wf.nameInput = newSingleInput("e.g. user-lifecycle", "")
	wf.nameInput.Width = max(m.layout.Width-10, 20)
	return m, wf.nameInput.Focus()
}

func (m Model) openSelectedWorkflow(target wfOpenTarget) (tea.Model, tea.Cmd) {
	sel, ok := m.workflows.selectedSummary()
	if !ok {
		return m, nil
	}
	if sel.Error != "" {
		m.workflows.err = sel.Error
		return m, nil
	}
	return m, m.loadWorkflowCmd(sel.Name, target)
}

func (m Model) handleWorkflowNameKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wf := &m.workflows
	switch msg.Type {
	case tea.KeyEsc:
		wf.listMode, wf.err = wfModeBrowse, ""
		if wf.adding != nil {
			wf.listMode = wfModePick
		}
		return m, nil
	case tea.KeyEnter:
		return m.createWorkflowScaffold(strings.TrimSpace(wf.nameInput.Value()))
	}
	var cmd tea.Cmd
	wf.nameInput, cmd = wf.nameInput.Update(msg)
	wf.err = ""
	return m, cmd
}

func (m Model) createWorkflowScaffold(name string) (tea.Model, tea.Cmd) {
	if name == "" {
		m.workflows.err = "name is required"
		return m, nil
	}
	if slices.ContainsFunc(m.workflows.summaries, func(s workflow.Summary) bool { return s.Name == name }) {
		m.workflows.err = fmt.Sprintf("%q already exists", name)
		return m, nil
	}
	if m.workflows.adding != nil {
		return m.finishAdd(workflow.Workflow{Name: name})
	}
	project := shortenHome(storeProject(m.specsDir))
	opSelector, caseName := m.selectedOpForWorkflow()
	w := workflow.Scaffold(name, project, opSelector, caseName)
	if err := w.Validate(); err != nil {
		m.workflows.err = err.Error()
		return m, nil
	}
	cfgDir, timeout := m.cfg.WorkflowsDir, m.timeout
	return m, func() tea.Msg {
		dir, err := workflow.ResolveDir(cfgDir, "")
		if err != nil {
			return workflowSavedMsg{Name: name, Err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_, err = workflow.Save(ctx, dir, w)
		return workflowSavedMsg{Name: name, Err: err}
	}
}

func (m Model) selectedOpForWorkflow() (string, string) {
	entry, ok := m.specList.Selected()
	if !ok {
		return "", ""
	}
	return operationSelector(entry), m.activeExample(entry)
}

func shortenHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	prefix := home + string(os.PathSeparator)
	if strings.HasPrefix(path, prefix) {
		return "~" + path[len(home):]
	}
	return path
}

func (m Model) handleWorkflowDeleteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	wf := &m.workflows
	wf.listMode = wfModeBrowse
	sel, ok := wf.selectedSummary()
	if !ok || msg.String() != "y" {
		return m, nil
	}
	cfgDir, timeout := m.cfg.WorkflowsDir, m.timeout
	name := sel.Name
	return m, func() tea.Msg {
		dir, err := workflow.ResolveDir(cfgDir, "")
		if err != nil {
			return workflowDeletedMsg{Name: name, Err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err = workflow.Delete(ctx, dir, name)
		return workflowDeletedMsg{Name: name, Err: err}
	}
}

func (m Model) openWorkflowInEditor(name, path string) (tea.Model, tea.Cmd) {
	if path == "" {
		return m, nil
	}
	args := slices.Concat(m.externalEditor.command(), []string{path})
	cmd := exec.Command(args[0], args[1:]...)
	return m, m.externalEditor.ExecProcess(cmd, func(err error) tea.Msg {
		return workflowEditedMsg{Name: name, Err: err}
	})
}

func (m Model) updateWorkflowInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.workflows.level == wfLevelSteps && m.workflows.stepMode == wfStepEditing {
		var cmd tea.Cmd
		m.workflows.stepInput, cmd = m.workflows.stepInput.Update(msg)
		return m, cmd
	}
	if m.workflows.level == wfLevelList && m.workflows.listMode == wfModeNaming {
		var cmd tea.Cmd
		m.workflows.nameInput, cmd = m.workflows.nameInput.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) workflowsScreen() string {
	width := max(m.layout.Width-6, 10)
	height := max(m.layout.Height-m.layout.HeaderHeight-3, 6)

	var body string
	switch m.workflows.level {
	case wfLevelSteps:
		body = m.renderWorkflowSteps(width, height-2)
	case wfLevelRun:
		body = m.renderWorkflowRun(width, height-2)
	default:
		body = m.renderWorkflowList(width, height-2)
	}

	box := m.styles.PaneFocused.
		Width(max(m.layout.Width-2, 20)).
		Height(height).
		Render(body)
	help := m.styles.HelpBar.Render(m.help.ShortHelpView(m.workflowHelp().ShortHelp()))
	return lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(), box, help)
}

func (m Model) renderWorkflowList(width, height int) string {
	wf := m.workflows
	var b strings.Builder
	title := "Workflows"
	if wf.adding != nil {
		title = ansi.Truncate("Add "+wf.adding.Operation+" to workflow", width, "…")
	}
	b.WriteString(m.styles.PaneTitleFocus.Render(title) + "\n\n")
	switch wf.listMode {
	case wfModePick:
		m.writeWorkflowPickRows(&b, width, max(height-3, 1))
	case wfModeNaming:
		b.WriteString("New workflow name\n")
		b.WriteString(wf.nameInput.View())
	default:
		m.writeWorkflowListRows(&b, width, max(height-3, 1))
	}
	if wf.listMode == wfModeConfirmDelete {
		if sel, ok := wf.selectedSummary(); ok {
			b.WriteString("\n" + m.styles.ErrorTitle.Render("delete "+sel.Name+"? y/n"))
		}
	}
	if wf.err != "" {
		b.WriteString("\n" + m.styles.ErrorBody.Render("! "+ansi.Truncate(wf.err, width-2, "…")))
	}
	return b.String()
}

func (m Model) writeWorkflowListRows(b *strings.Builder, width, room int) {
	wf := m.workflows
	if len(wf.summaries) == 0 {
		b.WriteString(m.styles.EmptyState.Render("No workflows · n to create one"))
		return
	}
	visible := min(max(room-2, 1), len(wf.summaries))
	first := max(wf.cursor-visible+1, 0)
	for i := first; i < min(first+visible, len(wf.summaries)); i++ {
		line := ansi.Truncate(m.workflowListRow(wf.summaries[i]), width, "…")
		if i == wf.cursor {
			line = m.styles.SelectedItem.Render(line)
		}
		b.WriteString(line + "\n")
	}
	m.writeSelectedSummaryDetail(b, width)
}

func (m Model) writeSelectedSummaryDetail(b *strings.Builder, width int) {
	sel, ok := m.workflows.selectedSummary()
	if !ok {
		return
	}
	if sel.Error != "" {
		b.WriteString("\n" + m.styles.ErrorBody.Render("! "+ansi.Truncate(sel.Error, width-2, "…")))
		return
	}
	if sel.Description != "" {
		b.WriteString("\n" + m.styles.Muted.Render(ansi.Truncate(sel.Description, width, "…")))
	}
}

func (m Model) workflowListRow(s workflow.Summary) string {
	if s.Error != "" {
		return fmt.Sprintf("%s  ✗ invalid", s.Name)
	}
	steps := fmt.Sprintf("%d steps", s.Steps)
	if s.Steps == 1 {
		steps = "1 step"
	}
	badge := "–"
	if res, ok := m.workflows.lastRuns[s.Name]; ok {
		if res.Status == workflow.StatusPassed {
			badge = "✓"
		} else {
			badge = "✗"
		}
	}
	return fmt.Sprintf("%s  %s  %s", s.Name, steps, badge)
}

func (m Model) renderWorkflowSteps(width, height int) string {
	wf := m.workflows
	if wf.stepMode == wfStepEditing {
		return m.renderStepEditor(width)
	}
	var b strings.Builder
	b.WriteString(m.styles.PaneTitleFocus.Render("Workflow: " + wf.current.Name))
	if wf.current.Description != "" {
		b.WriteString("  " + m.styles.Muted.Render(ansi.Truncate(wf.current.Description, max(width-len(wf.current.Name)-14, 10), "…")))
	}
	b.WriteString("\n\n")
	visible := min(max(height-3, 1), len(wf.current.Steps))
	first := max(wf.stepIdx-visible+1, 0)
	for i := first; i < min(first+visible, len(wf.current.Steps)); i++ {
		line := ansi.Truncate(formatWorkflowStepRow(i, wf.current.Steps[i]), width, "…")
		if i == wf.stepIdx {
			line = m.styles.SelectedItem.Render(line)
		}
		b.WriteString(line + "\n")
	}
	if wf.stepMode == wfStepConfirmDelete && wf.stepIdx < len(wf.current.Steps) {
		b.WriteString("\n" + m.styles.ErrorTitle.Render("delete step "+wf.current.Steps[wf.stepIdx].Name+"? y/n"))
	}
	m.writeStepError(&b, width)
	return b.String()
}

func formatWorkflowStepRow(index int, step workflow.Step) string {
	project := filepath.Base(step.Project)
	parts := []string{fmt.Sprintf("%d  %s", index+1, step.Name), project, step.Operation}
	if len(step.Extract) > 0 {
		keys := make([]string, 0, len(step.Extract))
		for k := range step.Extract {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		parts = append(parts, "→ "+strings.Join(keys, ", "))
	}
	return strings.Join(parts, "  ")
}

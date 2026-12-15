package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/workflow"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type workflowRunState struct {
	runID     uint64
	workflow  workflow.Workflow
	steps     []workflow.StepResult
	result    *workflow.RunResult
	running   bool
	cancelled bool
	cursor    int
	cancel    context.CancelFunc
}

func (m *Model) cancelWorkflowRun() {
	if m.workflows.run == nil || m.workflows.run.cancel == nil {
		return
	}
	m.workflows.run.cancel()
	m.workflows.run.cancel = nil
	m.workflows.run.cancelled = true
}

func (m Model) startWorkflowRun(w workflow.Workflow, returnTo wfLevel) (tea.Model, tea.Cmd) {
	m.cancelWorkflowRun()
	m.workflows.nextRunID++
	runID := m.workflows.nextRunID

	steps := make([]workflow.StepResult, len(w.Steps))
	for i, s := range w.Steps {
		steps[i] = workflow.StepResult{
			Index:     i + 1,
			Name:      s.Name,
			Project:   s.Project,
			Operation: s.Operation,
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.workflows.level = wfLevelRun
	m.workflows.returnTo = returnTo
	m.workflows.err = ""
	m.workflows.run = &workflowRunState{
		runID:    runID,
		workflow: w,
		steps:    steps,
		running:  true,
		cancel:   cancel,
	}

	events := make(chan workflow.StepResult, len(w.Steps)*2+4)
	runner := workflow.Runner{
		Store:        m.store,
		Timeout:      m.timeout,
		MinSecretLen: m.cfg.MinScrubbedSecretLen,
		OnStep: func(step workflow.StepResult) {
			select {
			case events <- step:
			default:
			}
		},
	}

	runCmd := func() tea.Msg {
		defer cancel()
		defer close(events)
		res := runner.Run(ctx, w, workflow.RunOptions{})
		return workflowDoneMsg{RunID: runID, Result: res}
	}

	return m, tea.Batch(m.spinner.Tick, runCmd, waitWorkflowStep(runID, events))
}

func waitWorkflowStep(runID uint64, events <-chan workflow.StepResult) tea.Cmd {
	return func() tea.Msg {
		step, ok := <-events
		if !ok {
			return nil
		}
		return workflowStepMsg{RunID: runID, Step: step, events: events}
	}
}

func (m Model) handleWorkflowStep(msg workflowStepMsg) (tea.Model, tea.Cmd) {
	run := m.workflows.run
	if run == nil || run.runID != msg.RunID || !run.running {
		return m, nil
	}
	if idx := msg.Step.Index - 1; idx >= 0 && idx < len(run.steps) {
		run.steps[idx] = msg.Step
	}
	return m, waitWorkflowStep(msg.RunID, msg.events)
}

func (m Model) handleWorkflowDone(msg workflowDoneMsg) (tea.Model, tea.Cmd) {
	run := m.workflows.run
	if run == nil || run.runID != msg.RunID {
		return m, nil
	}
	res := msg.Result
	run.running = false
	run.cancel = nil
	run.result = &res
	run.steps = res.Steps
	if len(run.steps) > 0 {
		run.cursor = min(run.cursor, len(run.steps)-1)
	}
	m.workflows.lastRuns[res.Workflow] = res
	return m, nil
}

func (m Model) handleWorkflowRunKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	run := m.workflows.run
	if run == nil {
		m.workflows.level = m.workflows.returnTo
		return m, nil
	}
	switch msg.String() {
	case "esc":
		if run.running {
			m.cancelWorkflowRun()
			return m, nil
		}
		m.workflows.level = m.workflows.returnTo
		m.workflows.err = ""
	case "up", "k":
		run.cursor = max(run.cursor-1, 0)
	case "down", "j":
		if len(run.steps) > 0 {
			run.cursor = min(run.cursor+1, len(run.steps)-1)
		}
	case "r":
		if !run.running {
			return m.startWorkflowRun(run.workflow, m.workflows.returnTo)
		}
	}
	return m, nil
}

func (m Model) renderWorkflowRun(width, height int) string {
	run := m.workflows.run
	if run == nil {
		return m.styles.EmptyState.Render("No workflow run active.")
	}
	var b strings.Builder
	b.WriteString(m.renderRunTitle(run, width) + "\n\n")

	listRoom := min(max(height/2, 2), len(run.steps))
	m.writeRunSteps(&b, run, width, listRoom)

	detailRoom := max(height-listRoom-3, 1)
	if run.cursor >= 0 && run.cursor < len(run.steps) {
		b.WriteString("\n")
		m.writeRunStepDetail(&b, run.steps[run.cursor], width, detailRoom)
	}
	return b.String()
}

func (m Model) renderRunTitle(run *workflowRunState, width int) string {
	title := m.styles.PaneTitleFocus.Render("Run: " + run.workflow.Name)
	var badge string
	switch {
	case run.running && run.cancelled:
		badge = m.styles.Muted.Render("cancelling…")
	case run.running:
		badge = m.styles.Muted.Render(m.spinner.View() + " running…")
	case run.cancelled:
		badge = m.styles.Muted.Render("– cancelled")
	case run.result != nil && run.result.Status == workflow.StatusPassed:
		badge = m.styles.StatusOK.Render(fmt.Sprintf("✓ passed (%dms)", run.result.DurationMS))
	case run.result != nil:
		badge = m.styles.ErrorTitle.Render(fmt.Sprintf("✗ failed (%dms)", run.result.DurationMS))
	}
	return ansi.Truncate(title+"  "+badge, width, "…")
}

func (m Model) writeRunSteps(b *strings.Builder, run *workflowRunState, width, visible int) {
	first := max(run.cursor-visible+1, 0)
	for i := first; i < min(first+visible, len(run.steps)); i++ {
		line := ansi.Truncate(m.formatRunStepRow(run.steps[i], i == run.cursor), width, "…")
		if i == run.cursor {
			line = m.styles.SelectedItem.Render(ansi.Strip(line))
		}
		b.WriteString(line + "\n")
	}
}

func (m Model) formatRunStepRow(step workflow.StepResult, selected bool) string {
	icon := m.stepStatusIcon(step.Status, selected)
	parts := []string{icon, fmt.Sprintf("%d  %s", step.Index, step.Name), step.Operation}
	if step.DurationMS > 0 || step.Status == workflow.StatusPassed || step.Status == workflow.StatusFailed {
		parts = append(parts, fmt.Sprintf("%dms", step.DurationMS))
	}
	return strings.Join(parts, "  ")
}

func (m Model) stepStatusIcon(status workflow.Status, plain bool) string {
	switch status {
	case workflow.StatusRunning:
		return "…"
	case workflow.StatusPassed:
		if plain {
			return "✓"
		}
		return m.styles.StatusOK.Render("✓")
	case workflow.StatusFailed:
		if plain {
			return "✗"
		}
		return m.styles.ErrorTitle.Render("✗")
	default:
		if plain {
			return "–"
		}
		return m.styles.Muted.Render("–")
	}
}

func (m Model) writeRunStepDetail(b *strings.Builder, step workflow.StepResult, width, room int) {
	lines := m.stepDetailLines(step, width)
	for i := 0; i < min(len(lines), room); i++ {
		b.WriteString(lines[i] + "\n")
	}
}

func (m Model) stepDetailLines(step workflow.StepResult, width int) []string {
	var lines []string
	if step.Request != nil {
		lines = append(lines, m.styles.SectionLabel.Render(ansi.Truncate(step.Request.Method+" "+step.Request.URL, width, "…")))
	}
	if step.Response != nil {
		lines = append(lines, ansi.Truncate(fmt.Sprintf("status: %d %s", step.Response.StatusCode, step.Response.Status), width, "…"))
	} else if !step.Sent && step.Status == workflow.StatusFailed {
		lines = append(lines, m.styles.Muted.Render("not sent"))
	}
	lines = append(lines, m.checkDetailLines(step.Checks, width)...)
	lines = append(lines, m.extractedDetailLines(step.Extracted, width)...)
	if step.Error != "" {
		lines = append(lines, m.styles.ErrorBody.Render("! "+ansi.Truncate(step.Error, max(width-2, 1), "…")))
	}
	if len(lines) == 0 {
		lines = append(lines, m.styles.Muted.Render(stepStatusDetail(step.Status)))
	}
	return lines
}

func (m Model) checkDetailLines(checks []workflow.CheckResult, width int) []string {
	lines := make([]string, 0, len(checks))
	for _, c := range checks {
		if c.Passed {
			lines = append(lines, m.styles.StatusOK.Render("✓ ")+ansi.Truncate(c.Check, max(width-2, 1), "…"))
			continue
		}
		text := c.Check
		if c.Message != "" {
			text += ": " + c.Message
		}
		lines = append(lines, m.styles.ErrorTitle.Render("✗ ")+ansi.Truncate(text, max(width-2, 1), "…"))
	}
	return lines
}

func (m Model) extractedDetailLines(extracted map[string]string, width int) []string {
	if len(extracted) == 0 {
		return nil
	}
	keys := make([]string, 0, len(extracted))
	for k := range extracted {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, ansi.Truncate(k+" = "+extracted[k], width, "…"))
	}
	return lines
}

func stepStatusDetail(status workflow.Status) string {
	switch status {
	case workflow.StatusRunning:
		return "running…"
	case workflow.StatusSkipped:
		return "skipped"
	default:
		return "pending"
	}
}

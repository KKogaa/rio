package tui

import (
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

type bindingSet struct {
	short []key.Binding
	full  [][]key.Binding
}

func (b bindingSet) ShortHelp() []key.Binding  { return b.short }
func (b bindingSet) FullHelp() [][]key.Binding { return b.full }

func (m Model) caseKey(msg tea.KeyMsg, b key.Binding) bool {
	if !key.Matches(msg, b) {
		return false
	}
	if m.focus != PaneResponse {
		return true
	}
	s := msg.String()
	return s == "[" || s == "]"
}

func (m Model) workbenchHelp() bindingSet {
	k := m.keys
	full := [][]key.Binding{
		{k.Find, k.Move, k.Pages, k.NextPane, k.FocusPanes},
		{k.Send, k.Edit, k.Server, k.CaseNav, k.Cancel},
		{k.Agent, k.Agents, k.EditBody, k.Workflows, k.AddToWorkflow},
		{k.NewOp, k.Env, k.Contracts, k.Reload, k.Help, k.Quit},
	}
	if m.focus == PaneSpecs {
		return bindingSet{short: []key.Binding{k.Find, k.Send, k.Move, k.CaseNav, k.Edit, k.Agent, k.AddToWorkflow, k.Help}, full: full}
	}
	return bindingSet{short: []key.Binding{k.Find, k.Scroll, k.Pages, k.CaseNav, k.NextPane, k.Send, k.Help}, full: full}
}

func helpBinding(keys, desc string) key.Binding {
	return key.NewBinding(key.WithKeys(keys), key.WithHelp(keys, desc))
}

func (m Model) workflowHelp() bindingSet {
	switch m.workflows.level {
	case wfLevelSteps:
		return workflowStepsHelp(m.workflows.stepMode)
	case wfLevelRun:
		return workflowRunHelp(m.workflows.busy())
	default:
		return workflowListHelp(m.workflows.listMode)
	}
}

func workflowListHelp(mode wfListMode) bindingSet {
	switch mode {
	case wfModeNaming:
		return bindingSet{short: []key.Binding{
			helpBinding("enter", "create"),
			helpBinding("esc", "cancel"),
		}}
	case wfModeConfirmDelete:
		return bindingSet{short: []key.Binding{
			helpBinding("y", "delete"),
			helpBinding("n", "cancel"),
		}}
	case wfModePick:
		return bindingSet{short: []key.Binding{
			helpBinding("↑↓", "move"),
			helpBinding("enter", "add"),
			helpBinding("esc", "cancel"),
		}}
	default:
		return bindingSet{short: []key.Binding{
			helpBinding("↑↓", "move"),
			helpBinding("enter", "steps"),
			helpBinding("r", "run"),
			helpBinding("n", "new"),
			helpBinding("o", "editor"),
			helpBinding("d", "delete"),
			helpBinding("esc", "close"),
		}}
	}
}

func workflowStepsHelp(mode wfStepMode) bindingSet {
	switch mode {
	case wfStepEditing:
		return bindingSet{short: []key.Binding{
			helpBinding("ctrl+s", "save"),
			helpBinding("esc", "discard"),
		}}
	case wfStepConfirmDelete:
		return bindingSet{short: []key.Binding{
			helpBinding("y", "delete"),
			helpBinding("n", "cancel"),
		}}
	default:
		return bindingSet{short: []key.Binding{
			helpBinding("↑↓", "move"),
			helpBinding("e", "edit"),
			helpBinding("K/J", "reorder"),
			helpBinding("d", "delete"),
			helpBinding("r", "run"),
			helpBinding("o", "editor"),
			helpBinding("esc", "back"),
		}}
	}
}

func workflowRunHelp(running bool) bindingSet {
	if running {
		return bindingSet{short: []key.Binding{
			helpBinding("↑↓", "select"),
			helpBinding("esc", "cancel"),
		}}
	}
	return bindingSet{short: []key.Binding{
		helpBinding("↑↓", "select"),
		helpBinding("r", "rerun"),
		helpBinding("esc", "back"),
	}}
}

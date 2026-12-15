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
		{k.Agent, k.Agents, k.EditBody},
		{k.NewOp, k.Env, k.Contracts, k.Reload, k.Help, k.Quit},
	}
	if m.focus == PaneSpecs {
		return bindingSet{short: []key.Binding{k.Find, k.Send, k.Move, k.CaseNav, k.Edit, k.Agent, k.Help}, full: full}
	}
	return bindingSet{short: []key.Binding{k.Find, k.Scroll, k.Pages, k.CaseNav, k.NextPane, k.Send, k.Help}, full: full}
}

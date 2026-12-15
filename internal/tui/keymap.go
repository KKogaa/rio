package tui

import "github.com/charmbracelet/bubbles/key"

type KeyMap struct {
	Up            key.Binding
	Down          key.Binding
	PageUp        key.Binding
	PageDown      key.Binding
	Send          key.Binding
	Edit          key.Binding
	EditBody      key.Binding
	Server        key.Binding
	NewOp         key.Binding
	Agent         key.Binding
	Agents        key.Binding
	PrevExample   key.Binding
	NextExample   key.Binding
	NextPane      key.Binding
	PrevPane      key.Binding
	FocusSpecs    key.Binding
	FocusRequest  key.Binding
	FocusResponse key.Binding
	Cancel        key.Binding
	Contracts     key.Binding
	Reload        key.Binding
	Help          key.Binding
	Quit          key.Binding
}

func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up: key.NewBinding(
			key.WithKeys("up", "k"),
			key.WithHelp("↑/k", "up"),
		),
		Down: key.NewBinding(
			key.WithKeys("down", "j"),
			key.WithHelp("↓/j", "down"),
		),
		PageUp: key.NewBinding(
			key.WithKeys("pgup", "ctrl+u"),
			key.WithHelp("pgup", "page up"),
		),
		PageDown: key.NewBinding(
			key.WithKeys("pgdown", "ctrl+d"),
			key.WithHelp("pgdn", "page down"),
		),
		Send: key.NewBinding(
			key.WithKeys("enter", "r"),
			key.WithHelp("enter/r", "send"),
		),
		Edit: key.NewBinding(
			key.WithKeys("e"),
			key.WithHelp("e", "edit"),
		),
		EditBody: key.NewBinding(
			key.WithKeys("b"),
			key.WithHelp("b", "edit body"),
		),
		Server: key.NewBinding(
			key.WithKeys("s"),
			key.WithHelp("s", "server"),
		),
		NewOp: key.NewBinding(
			key.WithKeys("n"),
			key.WithHelp("n", "new"),
		),
		Agent: key.NewBinding(
			key.WithKeys("a"),
			key.WithHelp("a", "open agent"),
		),
		Agents: key.NewBinding(
			key.WithKeys("A"),
			key.WithHelp("A", "agent windows"),
		),
		PrevExample: key.NewBinding(
			key.WithKeys("["),
			key.WithHelp("[", "prev example"),
		),
		NextExample: key.NewBinding(
			key.WithKeys("]"),
			key.WithHelp("]", "next example"),
		),
		NextPane: key.NewBinding(
			key.WithKeys("tab"),
			key.WithHelp("tab", "next pane"),
		),
		PrevPane: key.NewBinding(
			key.WithKeys("shift+tab"),
			key.WithHelp("shift+tab", "prev pane"),
		),
		FocusSpecs: key.NewBinding(
			key.WithKeys("1"),
			key.WithHelp("1", "operations"),
		),
		FocusRequest: key.NewBinding(
			key.WithKeys("2"),
			key.WithHelp("2", "request"),
		),
		FocusResponse: key.NewBinding(
			key.WithKeys("3"),
			key.WithHelp("3", "response"),
		),
		Cancel: key.NewBinding(
			key.WithKeys("esc"),
			key.WithHelp("esc", "cancel"),
		),
		Contracts: key.NewBinding(
			key.WithKeys("c"),
			key.WithHelp("c", "contracts"),
		),
		Reload: key.NewBinding(
			key.WithKeys("R"),
			key.WithHelp("R", "reload"),
		),
		Help: key.NewBinding(
			key.WithKeys("?"),
			key.WithHelp("?", "help"),
		),
		Quit: key.NewBinding(
			key.WithKeys("q", "ctrl+c"),
			key.WithHelp("q", "quit"),
		),
	}
}

func (k KeyMap) ShortHelp() []key.Binding {
	return []key.Binding{
		k.Up, k.Down, k.Send, k.Edit, k.Server, k.NewOp, k.Agent, k.Agents, k.Contracts, k.NextExample, k.NextPane, k.Help, k.Quit,
	}
}

func (k KeyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.Up, k.Down, k.PageUp, k.PageDown},
		{k.Send, k.Edit, k.EditBody, k.Server, k.NewOp, k.Contracts, k.Cancel},
		{k.Agent, k.Agents, k.PrevExample, k.NextExample, k.Reload, k.NextPane},
		{k.PrevPane, k.FocusSpecs, k.FocusRequest, k.FocusResponse, k.Help, k.Quit},
	}
}

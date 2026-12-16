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
	Input         key.Binding
	Live          key.Binding
	Env           key.Binding
	Workflows     key.Binding
	AddToWorkflow key.Binding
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
	Find          key.Binding
	CaseNav       key.Binding
	FocusPanes    key.Binding
	Move          key.Binding
	Scroll        key.Binding
	Pages         key.Binding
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
			key.WithHelp("enter", "send"),
		),
		Edit: key.NewBinding(
			key.WithKeys("e"),
			key.WithHelp("e", "edit request"),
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
			key.WithHelp("A", "agents"),
		),
		Input: key.NewBinding(
			key.WithKeys("i"),
			key.WithHelp("i", "agent input"),
		),
		Live: key.NewBinding(
			key.WithKeys("G", "end"),
			key.WithHelp("G", "live output"),
		),
		Env: key.NewBinding(
			key.WithKeys("E"),
			key.WithHelp("E", "environments"),
		),
		Workflows: key.NewBinding(
			key.WithKeys("W"),
			key.WithHelp("W", "workflows"),
		),
		AddToWorkflow: key.NewBinding(
			key.WithKeys("w"),
			key.WithHelp("w", "add step"),
		),
		PrevExample: key.NewBinding(
			key.WithKeys("left", "h", "["),
			key.WithHelp("←", "prev case"),
		),
		NextExample: key.NewBinding(
			key.WithKeys("right", "l", "]"),
			key.WithHelp("→", "next case"),
		),
		Find: key.NewBinding(
			key.WithKeys("/"),
			key.WithHelp("/", "find"),
		),
		CaseNav: key.NewBinding(
			key.WithKeys("left", "right"),
			key.WithHelp("←→", "case"),
		),
		FocusPanes: key.NewBinding(
			key.WithKeys("1", "2", "3"),
			key.WithHelp("1/2/3", "focus pane"),
		),
		Move: key.NewBinding(
			key.WithKeys("up", "down"),
			key.WithHelp("↑↓", "move"),
		),
		Scroll: key.NewBinding(
			key.WithKeys("up", "down"),
			key.WithHelp("↑↓", "scroll"),
		),
		Pages: key.NewBinding(
			key.WithKeys("pgup", "pgdown"),
			key.WithHelp("pgup/pgdn", "page"),
		),
		NextPane: key.NewBinding(
			key.WithKeys("tab"),
			key.WithHelp("tab", "pane"),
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
			key.WithHelp("c", "detect contracts"),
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

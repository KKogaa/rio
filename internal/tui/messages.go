package tui

import "github.com/KKogaa/rio/internal/core"

type ReloadSpecsMsg struct {
	SelectSpecName string
}

type SpecsLoadedMsg struct {
	Documents      []DocumentGroup
	Err            error
	SelectSpecName string
}

type RequestCompletedMsg struct {
	RunID    uint64
	SpecKey  string
	Response core.Response
	Err      error
}

type RequestCancelledMsg struct {
	RunID   uint64
	SpecKey string
}

type AgentHandoffResultMsg struct {
	Mode        HandoffMode
	Harness     string
	ContextFile string
	Err         error
}

type agentHandoffReadyMsg struct {
	Harness     string
	Binary      string
	Args        []string
	Dir         string
	ContextFile string
	SelectedKey string
}

type AgentHandoffExitedMsg struct {
	Harness     string
	SelectedKey string
	Err         error
}

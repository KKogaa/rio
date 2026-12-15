package tui

import (
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/workflow"
)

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
	Session     AgentSession
	Err         error
}

type workflowsLoadedMsg struct {
	Summaries  []workflow.Summary
	SelectName string
	Err        error
}

type wfOpenTarget int

const (
	wfOpenSteps wfOpenTarget = iota
	wfOpenRun
)

type workflowLoadedMsg struct {
	Workflow workflow.Workflow
	Target   wfOpenTarget
	Err      error
}

type workflowSavedMsg struct {
	Name string
	Err  error
}

type workflowDeletedMsg struct {
	Name string
	Err  error
}

type workflowEditedMsg struct {
	Name string
	Err  error
}

type workflowStepMsg struct {
	RunID  uint64
	Step   workflow.StepResult
	events <-chan workflow.StepResult
}

type workflowDoneMsg struct {
	RunID  uint64
	Result workflow.RunResult
}

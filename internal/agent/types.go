package agent

import (
	"context"
	"time"
)

type HarnessConfig struct {
	Name    string        `json:"name"`
	Command string        `json:"command"`
	Args    []string      `json:"args,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
	MCPArgs []string      `json:"mcp_args,omitempty"`

	StreamFormat StreamFormat `json:"stream_format,omitempty"`
	StreamArgs   []string     `json:"stream_args,omitempty"`
	ResumeArgs   []string     `json:"resume_args,omitempty"`

	InteractiveArgs []string `json:"interactive_args,omitempty"`
}

type RunResult struct {
	Output    string        `json:"output"`
	Stderr    string        `json:"stderr,omitempty"`
	ExitCode  int           `json:"exit_code"`
	Duration  time.Duration `json:"duration"`
	SessionID string        `json:"session_id,omitempty"`
}

type Runner interface {
	Run(ctx context.Context, prompt string) (RunResult, error)
}

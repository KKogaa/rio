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
}

type RunResult struct {
	Output   string        `json:"output"`
	Stderr   string        `json:"stderr,omitempty"`
	ExitCode int           `json:"exit_code"`
	Duration time.Duration `json:"duration"`
}

type Runner interface {
	Run(ctx context.Context, prompt string) (RunResult, error)
}

package agent

import (
	"errors"
	"fmt"
	"strings"
)

type ErrorKind string

const (
	ErrKindUnknownHarness  ErrorKind = "unknown_harness"
	ErrKindInvalidConfig   ErrorKind = "invalid_config"
	ErrKindBinaryNotFound  ErrorKind = "binary_not_found"
	ErrKindExecutionFailed ErrorKind = "execution_failed"
	ErrKindTimeout         ErrorKind = "timeout"
	ErrKindCanceled        ErrorKind = "canceled"

	ErrKindSessionsUnsupported ErrorKind = "sessions_unsupported"
	ErrKindNoInteractive       ErrorKind = "no_interactive_command"
)

var ErrSessionsUnsupported = errors.New("sessions not supported")

const maxStderrSnippetLen = 512

type AgentError struct {
	Kind     ErrorKind `json:"kind"`
	Harness  string    `json:"harness,omitempty"`
	Binary   string    `json:"binary,omitempty"`
	ExitCode int       `json:"exit_code,omitempty"`
	Stderr   string    `json:"stderr,omitempty"`
	Message  string    `json:"message"`
	Err      error     `json:"-"`
}

func (e *AgentError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("agent error (%s)", e.Kind)
}

func (e *AgentError) Unwrap() error {
	return e.Err
}

func truncateStderr(stderr string, maxLen int) string {
	trimmed := strings.TrimSpace(stderr)
	if maxLen <= 0 || len(trimmed) <= maxLen {
		return trimmed
	}
	return trimmed[:maxLen] + "..."
}

package agent

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/KKogaa/rio/internal/config"
)

const defaultCheckTimeout = 5 * time.Second

type HarnessStatus struct {
	Name      string        `json:"name"`
	Command   string        `json:"command"`
	Args      []string      `json:"args,omitempty"`
	Timeout   time.Duration `json:"timeout,omitempty"`
	Available bool          `json:"available"`
	Path      string        `json:"path,omitempty"`
	Active    bool          `json:"active"`
	BuiltIn   bool          `json:"built_in"`
}

type CheckResult struct {
	Harness   string `json:"harness"`
	Command   string `json:"command"`
	Path      string `json:"path,omitempty"`
	Available bool   `json:"available"`
	OK        bool   `json:"ok"`
	Version   string `json:"version,omitempty"`
}

type CheckOptions struct {
	LookPath LookPathFunc
	ExecFunc ExecFunc
	Timeout  time.Duration
}

func ListStatuses(cfg config.Config, lookPath LookPathFunc) []HarnessStatus {
	if lookPath == nil {
		lookPath = exec.LookPath
	}

	activeName := ActiveHarnessName(cfg)
	harnesses := ResolveHarnesses(cfg)
	statuses := make([]HarnessStatus, 0, len(harnesses))

	for _, h := range harnesses {
		status := HarnessStatus{
			Name:    h.Name,
			Command: h.Command,
			Args:    h.Args,
			Timeout: h.Timeout,
			Active:  h.Name == activeName,
			BuiltIn: IsBuiltin(h.Name),
		}
		if h.Command != "" {
			if path, err := lookPath(h.Command); err == nil {
				status.Available = true
				status.Path = path
			}
		}
		statuses = append(statuses, status)
	}
	return statuses
}

func CheckHarness(ctx context.Context, cfg config.Config, name string, opts CheckOptions) (CheckResult, error) {
	if err := ctx.Err(); err != nil {
		return CheckResult{}, &AgentError{
			Kind:    ErrKindCanceled,
			Harness: name,
			Message: fmt.Sprintf("agent check canceled: %v", err),
			Err:     err,
		}
	}

	h, err := ResolveHarness(cfg, name)
	if err != nil {
		return CheckResult{}, err
	}

	command := strings.TrimSpace(h.Command)
	if command == "" {
		return CheckResult{Harness: h.Name}, &AgentError{
			Kind:    ErrKindInvalidConfig,
			Harness: h.Name,
			Message: fmt.Sprintf("harness %q has an empty command", h.Name),
		}
	}

	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	execFunc := opts.ExecFunc
	if execFunc == nil {
		execFunc = defaultExec
	}

	binaryPath, err := lookPath(command)
	if err != nil {
		return CheckResult{
			Harness:   h.Name,
			Command:   command,
			Available: false,
			OK:        false,
		}, &AgentError{
			Kind:    ErrKindBinaryNotFound,
			Harness: h.Name,
			Binary:  command,
			Message: fmt.Sprintf("agent harness %q binary %q not found on PATH", h.Name, command),
			Err:     err,
		}
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultCheckTimeout
	}
	if h.Timeout > 0 && h.Timeout < timeout {
		timeout = h.Timeout
	}

	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	out, execErr := execFunc(checkCtx, CommandSpec{
		Binary: binaryPath,
		Args:   []string{"--version"},
	})
	if execErr != nil {
		return CheckResult{
			Harness:   h.Name,
			Command:   command,
			Path:      binaryPath,
			Available: true,
			OK:        false,
		}, classifyExecError(checkCtx, h, command, out, execErr)
	}

	return CheckResult{
		Harness:   h.Name,
		Command:   command,
		Path:      binaryPath,
		Available: true,
		OK:        true,
		Version:   firstLine(out.Stdout),
	}, nil
}

func firstLine(s string) string {
	trimmed := strings.TrimSpace(s)
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		return strings.TrimSpace(trimmed[:idx])
	}
	return trimmed
}

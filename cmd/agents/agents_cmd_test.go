package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/config"
)

func TestAgentsListJSONDefaultConfig(t *testing.T) {
	cmd := NewAgentsCmdWithDeps(Deps{
		LoadConfig: func(string) (config.Config, error) {
			return config.DefaultConfig(), nil
		},
		LookPath: func(file string) (string, error) {
			if file == "claude" || file == "agy" {
				return "/usr/local/bin/" + file, nil
			}
			return "", exec.ErrNotFound
		},
	})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"list", "--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute list --json: %v", err)
	}

	var payload ListPayload
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal list json %q: %v", out.String(), err)
	}

	if payload.Active != "claude" {
		t.Errorf("Active = %q, want claude", payload.Active)
	}
	if len(payload.Harnesses) != 5 {
		t.Fatalf("got %d harnesses, want 5", len(payload.Harnesses))
	}

	byName := make(map[string]agent.HarnessStatus, len(payload.Harnesses))
	for _, h := range payload.Harnesses {
		byName[h.Name] = h
	}

	for _, name := range []string{"claude", "copilot", "opencode", "codex", "agy"} {
		if _, ok := byName[name]; !ok {
			t.Errorf("missing built-in harness %q", name)
		}
	}
	if !byName["claude"].Active || !byName["claude"].Available {
		t.Errorf("expected claude active and available, got %+v", byName["claude"])
	}
	if byName["copilot"].Active || byName["copilot"].Available {
		t.Errorf("expected copilot inactive and unavailable, got %+v", byName["copilot"])
	}
	if !byName["agy"].Available || byName["agy"].Active {
		t.Errorf("expected agy available and inactive, got %+v", byName["agy"])
	}
}

func TestAgentsListTextOutput(t *testing.T) {
	cmd := NewAgentsCmdWithDeps(Deps{
		LoadConfig: func(string) (config.Config, error) {
			return config.DefaultConfig(), nil
		},
		LookPath: func(file string) (string, error) {
			if file == "claude" {
				return "/usr/bin/claude", nil
			}
			return "", exec.ErrNotFound
		},
	})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"list"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute list: %v", err)
	}

	text := out.String()
	if !strings.Contains(text, "* claude") || !strings.Contains(text, "available") {
		t.Errorf("expected active available claude in text output, got:\n%s", text)
	}
	if !strings.Contains(text, "opencode") || !strings.Contains(text, "missing") {
		t.Errorf("expected missing opencode in text output, got:\n%s", text)
	}
}

func TestAgentsCheckJSONSuccess(t *testing.T) {
	cmd := NewAgentsCmdWithDeps(Deps{
		LoadConfig: func(string) (config.Config, error) {
			return config.DefaultConfig(), nil
		},
		LookPath: func(file string) (string, error) {
			return "/usr/bin/" + file, nil
		},
		ExecFunc: func(ctx context.Context, spec agent.CommandSpec) (agent.CommandOutput, error) {
			return agent.CommandOutput{
				Stdout:   "claude 1.0.0\n",
				ExitCode: 0,
			}, nil
		},
	})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"check", "--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute check --json: %v", err)
	}

	var res agent.CheckResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal check json: %v", err)
	}
	if !res.OK || !res.Available || res.Harness != "claude" || res.Version != "claude 1.0.0" {
		t.Errorf("unexpected check result: %+v", res)
	}
}

func TestAgentsCheckJSONMissingBinary(t *testing.T) {
	cmd := NewAgentsCmdWithDeps(Deps{
		LoadConfig: func(string) (config.Config, error) {
			return config.DefaultConfig(), nil
		},
		LookPath: func(file string) (string, error) {
			return "", exec.ErrNotFound
		},
	})

	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"check", "copilot", "--json"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for missing binary, got nil")
	}

	var envelope jsonErrorEnvelope
	if jsonErr := json.Unmarshal([]byte(err.Error()), &envelope); jsonErr != nil {
		t.Fatalf("expected structured JSON error, got %q: %v", err.Error(), jsonErr)
	}
	if envelope.Error.Kind != agent.ErrKindBinaryNotFound {
		t.Errorf("Kind = %q, want %q", envelope.Error.Kind, agent.ErrKindBinaryNotFound)
	}
	if envelope.Error.Binary != "copilot" {
		t.Errorf("Binary = %q, want copilot", envelope.Error.Binary)
	}
}

func TestAgentsCheckJSONNonZeroExit(t *testing.T) {
	cmd := NewAgentsCmdWithDeps(Deps{
		LoadConfig: func(string) (config.Config, error) {
			return config.DefaultConfig(), nil
		},
		LookPath: func(file string) (string, error) {
			return "/usr/bin/" + file, nil
		},
		ExecFunc: func(ctx context.Context, spec agent.CommandSpec) (agent.CommandOutput, error) {
			return agent.CommandOutput{
				Stderr:   "auth expired: please login",
				ExitCode: 42,
			}, errors.New("exit status 42")
		},
	})

	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"check", "--json"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for non-zero exit, got nil")
	}

	var envelope jsonErrorEnvelope
	if jsonErr := json.Unmarshal([]byte(err.Error()), &envelope); jsonErr != nil {
		t.Fatalf("expected structured JSON error, got %q: %v", err.Error(), jsonErr)
	}
	if envelope.Error.Kind != agent.ErrKindExecutionFailed {
		t.Errorf("Kind = %q, want %q", envelope.Error.Kind, agent.ErrKindExecutionFailed)
	}
	if envelope.Error.ExitCode != 42 {
		t.Errorf("ExitCode = %d, want 42", envelope.Error.ExitCode)
	}
	if !strings.Contains(envelope.Error.Stderr, "auth expired") {
		t.Errorf("Stderr = %q, want auth expired", envelope.Error.Stderr)
	}
}

func TestAgentsListWithCustomConfigFlag(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	raw := `{
		"default_harness": "custom",
		"harnesses": {
			"custom": {
				"command": "my-custom-agent",
				"args": ["--prompt", "{{prompt}}"]
			}
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cmd := NewAgentsCmdWithDeps(Deps{
		LookPath: func(file string) (string, error) {
			if file == "my-custom-agent" {
				return "/opt/bin/my-custom-agent", nil
			}
			return "", exec.ErrNotFound
		},
	})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"list", "--json", "--config", cfgPath})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute list --config: %v", err)
	}

	var payload ListPayload
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.Active != "custom" {
		t.Errorf("Active = %q, want custom", payload.Active)
	}
	if len(payload.Harnesses) != 6 {
		t.Fatalf("got %d harnesses, want 6", len(payload.Harnesses))
	}
	last := payload.Harnesses[5]
	if last.Name != "custom" || !last.Active || !last.Available || last.BuiltIn {
		t.Errorf("unexpected custom harness status: %+v", last)
	}
}

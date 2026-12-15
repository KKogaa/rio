package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/config"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("RIO_AGENT_HELPER") != "1" {
		return
	}

	args := helperArgs(os.Args)
	if len(args) == 0 {
		os.Exit(0)
	}

	mode := args[0]
	rest := args[1:]

	switch mode {
	case "echo-json":
		stdinData, err := io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "read stdin: %v\n", err)
			os.Exit(2)
		}
		cwd, _ := os.Getwd()
		payload := map[string]any{
			"args":  rest,
			"stdin": string(stdinData),
			"cwd":   cwd,
		}
		_ = json.NewEncoder(os.Stdout).Encode(payload)
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stderr, "simulated failure: invalid flag or auth token")
		fmt.Fprintln(os.Stdout, "partial output")
		os.Exit(7)
	case "sleep":
		time.Sleep(5 * time.Second)
		os.Exit(0)
	case "replay", "replay-gated":
		helperReplay(mode == "replay-gated")
		os.Exit(0)
	case "argv":
		_ = json.NewEncoder(os.Stdout).Encode(os.Args[len(os.Args)-len(rest):])
		helperReplay(false)
		os.Exit(0)
	case "stream-sleep":
		fmt.Fprintln(os.Stdout, "started")
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "version":
		fmt.Fprintln(os.Stdout, "fake-agent 1.2.3\nbuild abc123")
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode: %s\n", mode)
		os.Exit(3)
	}
}

func helperArgs(osArgs []string) []string {
	idx := slices.Index(osArgs, "--")
	if idx < 0 || idx+1 >= len(osArgs) {
		return nil
	}
	return osArgs[idx+1:]
}

func helperExecFunc(t *testing.T, mode string) ExecFunc {
	t.Helper()
	return func(ctx context.Context, spec CommandSpec) (CommandOutput, error) {
		args := append([]string{"-test.run=TestHelperProcess", "--", mode}, spec.Args...)
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		cmd.Env = append(os.Environ(), "RIO_AGENT_HELPER=1")
		if spec.Dir != "" {
			cmd.Dir = spec.Dir
		}
		if spec.UseStdin {
			cmd.Stdin = strings.NewReader(spec.Stdin)
		} else {
			cmd.Stdin = nil
		}

		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		start := time.Now()
		err := cmd.Run()
		duration := time.Since(start)

		exitCode := 0
		if err != nil {
			exitCode = -1
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				exitCode = exitErr.ExitCode()
			}
		}

		return CommandOutput{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: exitCode,
			Duration: duration,
		}, err
	}
}

func helperReplay(gated bool) {
	data, err := os.ReadFile(os.Getenv("RIO_AGENT_FIXTURE"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "fixture: %v\n", err)
		os.Exit(2)
	}
	lines := strings.SplitAfter(string(data), "\n")
	for i, line := range lines {
		if gated && i == 2 {
			gate := os.Getenv("RIO_AGENT_GATE")
			for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(gate); err == nil {
					break
				}
			}
		}
		fmt.Fprint(os.Stdout, line)
	}
}

func TestBuiltinPresetsAndResolveHarnesses(t *testing.T) {
	cfg := config.DefaultConfig()
	presets := BuiltinPresets()
	wantNames := []string{"claude", "copilot", "opencode", "codex", "agy"}
	if len(presets) != len(wantNames) {
		t.Fatalf("got %d presets, want %d", len(presets), len(wantNames))
	}
	for i, want := range wantNames {
		if presets[i].Name != want {
			t.Errorf("preset[%d].Name = %q, want %q", i, presets[i].Name, want)
		}
	}

	cfg.DefaultHarness = "opencode"
	cfg.Harnesses["claude"] = config.HarnessEntry{
		Command: "/opt/bin/claude-custom",
		Args:    []string{"-p", "{{prompt}}", "--cwd", "{{workdir}}"},
		Timeout: 45 * time.Second,
	}
	cfg.Harnesses["my-local"] = config.HarnessEntry{
		Command: "local-llm",
		Args:    []string{"--stdin"},
		Timeout: 10 * time.Second,
	}

	resolved := ResolveHarnesses(cfg)
	if len(resolved) != 6 {
		t.Fatalf("got %d resolved harnesses, want 6", len(resolved))
	}
	if resolved[0].Command != "/opt/bin/claude-custom" || resolved[0].Timeout != 45*time.Second {
		t.Errorf("expected claude override, got %+v", resolved[0])
	}
	if resolved[5].Name != "my-local" || resolved[5].Command != "local-llm" {
		t.Errorf("expected custom harness last, got %+v", resolved[5])
	}

	active, err := ResolveHarness(cfg, "")
	if err != nil {
		t.Fatalf("ResolveHarness active: %v", err)
	}
	if active.Name != "opencode" {
		t.Errorf("active harness = %q, want opencode", active.Name)
	}

	_, err = ResolveHarness(cfg, "nonexistent")
	var agentErr *AgentError
	if !errors.As(err, &agentErr) {
		t.Fatalf("expected *AgentError, got %T: %v", err, err)
	}
	if agentErr.Kind != ErrKindUnknownHarness {
		t.Errorf("err.Kind = %q, want %q", agentErr.Kind, ErrKindUnknownHarness)
	}
}

func TestRenderCommandTemplateAndSinglePass(t *testing.T) {
	tests := []struct {
		name         string
		cfg          HarnessConfig
		prompt       string
		workdir      string
		wantArgs     []string
		wantUseStdin bool
		wantStdin    string
		wantErrKind  ErrorKind
	}{
		{
			name: "prompt and workdir placeholders",
			cfg: HarnessConfig{
				Name:    "custom",
				Command: "my-agent",
				Args:    []string{"--dir={{workdir}}", "-p", "{{prompt}}"},
			},
			prompt:       "inspect routes",
			workdir:      "/tmp/project",
			wantArgs:     []string{"--dir=/tmp/project", "-p", "inspect routes"},
			wantUseStdin: false,
		},
		{
			name: "single pass prevents re-expanding workdir inside prompt",
			cfg: HarnessConfig{
				Name:    "custom",
				Command: "my-agent",
				Args:    []string{"-p", "{{prompt}}", "--cwd", "{{workdir}}"},
			},
			prompt:       "literal {{workdir}} token",
			workdir:      "/tmp/project",
			wantArgs:     []string{"-p", "literal {{workdir}} token", "--cwd", "/tmp/project"},
			wantUseStdin: false,
		},
		{
			name: "stdin delivery when prompt placeholder absent",
			cfg: HarnessConfig{
				Name:    "stdin-agent",
				Command: "my-agent",
				Args:    []string{"--cwd", "{{workdir}}"},
			},
			prompt:       "generate specs",
			workdir:      "/tmp/project",
			wantArgs:     []string{"--cwd", "/tmp/project"},
			wantUseStdin: true,
			wantStdin:    "generate specs",
		},
		{
			name: "empty command rejected",
			cfg: HarnessConfig{
				Name:    "broken",
				Command: "   ",
			},
			wantErrKind: ErrKindInvalidConfig,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RenderCommand(tc.cfg, tc.prompt, tc.workdir)
			if tc.wantErrKind != "" {
				var agentErr *AgentError
				if !errors.As(err, &agentErr) || agentErr.Kind != tc.wantErrKind {
					t.Fatalf("got err %v, want kind %q", err, tc.wantErrKind)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(got.Args, tc.wantArgs) {
				t.Errorf("Args = %q, want %q", got.Args, tc.wantArgs)
			}
			if got.UseStdin != tc.wantUseStdin || got.Stdin != tc.wantStdin {
				t.Errorf("Stdin = (%v, %q), want (%v, %q)", got.UseStdin, got.Stdin, tc.wantUseStdin, tc.wantStdin)
			}
		})
	}
}

func TestExecRunnerArgPassingAndShellMetacharacters(t *testing.T) {
	workDir := t.TempDir()
	harness := HarnessConfig{
		Name:    "custom",
		Command: "fake-agent",
		Args:    []string{"--dir", "{{workdir}}", "-p", "{{prompt}}"},
	}

	runner := NewExecRunner(harness, RunnerOptions{
		WorkDir: workDir,
		LookPath: func(file string) (string, error) {
			return "/usr/local/bin/" + file, nil
		},
		ExecFunc: helperExecFunc(t, "echo-json"),
	})

	trickyPrompt := "hello \"double\" 'single' `uname -a` $(whoami) ; rm -rf / | cat\nline 2 with $HOME & > /tmp/pwn"
	res, err := runner.Run(context.Background(), trickyPrompt)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", res.ExitCode)
	}

	var decoded struct {
		Args  []string `json:"args"`
		Stdin string   `json:"stdin"`
		Cwd   string   `json:"cwd"`
	}
	if err := json.Unmarshal([]byte(res.Output), &decoded); err != nil {
		t.Fatalf("unmarshal helper output %q: %v", res.Output, err)
	}

	wantArgs := []string{"--dir", workDir, "-p", trickyPrompt}
	if !slices.Equal(decoded.Args, wantArgs) {
		t.Errorf("subprocess received args %#v, want %#v", decoded.Args, wantArgs)
	}
	if decoded.Stdin != "" {
		t.Errorf("expected closed/empty stdin when using {{prompt}}, got %q", decoded.Stdin)
	}
	resolvedWorkDir, _ := filepath.EvalSymlinks(workDir)
	resolvedCwd, _ := filepath.EvalSymlinks(decoded.Cwd)
	if resolvedCwd != resolvedWorkDir {
		t.Errorf("subprocess cwd = %q, want %q", resolvedCwd, resolvedWorkDir)
	}
}

func TestExecRunnerStdinDelivery(t *testing.T) {
	harness := HarnessConfig{
		Name:    "stdin-agent",
		Command: "fake-agent",
		Args:    []string{"--mode", "stdin"},
	}

	runner := NewExecRunner(harness, RunnerOptions{
		LookPath: func(file string) (string, error) { return "/bin/" + file, nil },
		ExecFunc: helperExecFunc(t, "echo-json"),
	})

	prompt := "multi-line\n\"quoted\" $(not-executed) prompt"
	res, err := runner.Run(context.Background(), prompt)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	var decoded struct {
		Args  []string `json:"args"`
		Stdin string   `json:"stdin"`
	}
	if err := json.Unmarshal([]byte(res.Output), &decoded); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if decoded.Stdin != prompt {
		t.Errorf("stdin = %q, want %q", decoded.Stdin, prompt)
	}
	if !slices.Equal(decoded.Args, []string{"--mode", "stdin"}) {
		t.Errorf("args = %q, want [--mode stdin]", decoded.Args)
	}
}

func TestExecRunnerMissingBinaryAndNonZeroExit(t *testing.T) {
	t.Run("missing binary", func(t *testing.T) {
		runner := NewExecRunner(HarnessConfig{
			Name:    "claude",
			Command: "definitely-not-on-path-rio-test",
			Args:    []string{"-p", "{{prompt}}"},
		}, RunnerOptions{
			LookPath: func(file string) (string, error) {
				return "", exec.ErrNotFound
			},
		})

		_, err := runner.Run(context.Background(), "hello")
		var agentErr *AgentError
		if !errors.As(err, &agentErr) {
			t.Fatalf("expected *AgentError, got %T: %v", err, err)
		}
		if agentErr.Kind != ErrKindBinaryNotFound {
			t.Errorf("Kind = %q, want %q", agentErr.Kind, ErrKindBinaryNotFound)
		}
		if agentErr.Binary != "definitely-not-on-path-rio-test" {
			t.Errorf("Binary = %q, want definitely-not-on-path-rio-test", agentErr.Binary)
		}
	})

	t.Run("non-zero exit captures exit code and stderr snippet", func(t *testing.T) {
		runner := NewExecRunner(HarnessConfig{
			Name:    "claude",
			Command: "fake-agent",
			Args:    []string{"-p", "{{prompt}}"},
		}, RunnerOptions{
			LookPath: func(file string) (string, error) { return "/bin/" + file, nil },
			ExecFunc: helperExecFunc(t, "fail"),
		})

		res, err := runner.Run(context.Background(), "hello")
		if res.ExitCode != 7 {
			t.Errorf("res.ExitCode = %d, want 7", res.ExitCode)
		}
		if !strings.Contains(res.Output, "partial output") {
			t.Errorf("res.Output = %q, want partial output", res.Output)
		}

		var agentErr *AgentError
		if !errors.As(err, &agentErr) {
			t.Fatalf("expected *AgentError, got %T: %v", err, err)
		}
		if agentErr.Kind != ErrKindExecutionFailed {
			t.Errorf("Kind = %q, want %q", agentErr.Kind, ErrKindExecutionFailed)
		}
		if agentErr.ExitCode != 7 {
			t.Errorf("ExitCode = %d, want 7", agentErr.ExitCode)
		}
		if !strings.Contains(agentErr.Stderr, "simulated failure") {
			t.Errorf("Stderr = %q, want simulated failure", agentErr.Stderr)
		}
	})
}

func TestExecRunnerTimeoutAndCancellation(t *testing.T) {
	t.Run("harness timeout", func(t *testing.T) {
		runner := NewExecRunner(HarnessConfig{
			Name:    "slow",
			Command: "fake-agent",
			Args:    []string{"-p", "{{prompt}}"},
			Timeout: 100 * time.Millisecond,
		}, RunnerOptions{
			LookPath: func(file string) (string, error) { return "/bin/" + file, nil },
			ExecFunc: helperExecFunc(t, "sleep"),
		})

		_, err := runner.Run(context.Background(), "hello")
		var agentErr *AgentError
		if !errors.As(err, &agentErr) {
			t.Fatalf("expected *AgentError, got %T: %v", err, err)
		}
		if agentErr.Kind != ErrKindTimeout {
			t.Errorf("Kind = %q, want %q", agentErr.Kind, ErrKindTimeout)
		}
	})

	t.Run("context cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()

		runner := NewExecRunner(HarnessConfig{
			Name:    "slow",
			Command: "fake-agent",
			Args:    []string{"-p", "{{prompt}}"},
		}, RunnerOptions{
			LookPath: func(file string) (string, error) { return "/bin/" + file, nil },
			ExecFunc: helperExecFunc(t, "sleep"),
		})

		_, err := runner.Run(ctx, "hello")
		var agentErr *AgentError
		if !errors.As(err, &agentErr) {
			t.Fatalf("expected *AgentError, got %T: %v", err, err)
		}
		if agentErr.Kind != ErrKindCanceled {
			t.Errorf("Kind = %q, want %q", agentErr.Kind, ErrKindCanceled)
		}
	})
}

func TestListStatusesAndCheckHarness(t *testing.T) {
	cfg := config.DefaultConfig()
	lookPath := func(file string) (string, error) {
		if file == "claude" || file == "opencode" {
			return "/usr/bin/" + file, nil
		}
		return "", exec.ErrNotFound
	}

	statuses := ListStatuses(cfg, lookPath)
	if len(statuses) != 5 {
		t.Fatalf("got %d statuses, want 5", len(statuses))
	}

	var claudeStatus, copilotStatus HarnessStatus
	for _, s := range statuses {
		if s.Name == "claude" {
			claudeStatus = s
		}
		if s.Name == "copilot" {
			copilotStatus = s
		}
	}
	if !claudeStatus.Available || !claudeStatus.Active || claudeStatus.Path != "/usr/bin/claude" {
		t.Errorf("unexpected claude status: %+v", claudeStatus)
	}
	if copilotStatus.Available || copilotStatus.Active {
		t.Errorf("unexpected copilot status: %+v", copilotStatus)
	}

	okRes, err := CheckHarness(context.Background(), cfg, "claude", CheckOptions{
		LookPath: lookPath,
		ExecFunc: helperExecFunc(t, "version"),
	})
	if err != nil {
		t.Fatalf("CheckHarness claude failed: %v", err)
	}
	if !okRes.OK || !okRes.Available || okRes.Version != "fake-agent 1.2.3" {
		t.Errorf("unexpected check result: %+v", okRes)
	}

	_, err = CheckHarness(context.Background(), cfg, "copilot", CheckOptions{
		LookPath: lookPath,
		ExecFunc: helperExecFunc(t, "version"),
	})
	var missingErr *AgentError
	if !errors.As(err, &missingErr) || missingErr.Kind != ErrKindBinaryNotFound {
		t.Fatalf("expected binary_not_found error, got %v", err)
	}

	_, err = CheckHarness(context.Background(), cfg, "claude", CheckOptions{
		LookPath: lookPath,
		ExecFunc: helperExecFunc(t, "fail"),
	})
	var failErr *AgentError
	if !errors.As(err, &failErr) || failErr.Kind != ErrKindExecutionFailed || failErr.ExitCode != 7 {
		t.Fatalf("expected execution_failed with exit 7, got %v", err)
	}
}

func TestDefaultExecSubprocessPath(t *testing.T) {
	t.Setenv("RIO_AGENT_HELPER", "1")
	workDir := t.TempDir()

	runner := NewExecRunner(HarnessConfig{
		Name:    "real-exec",
		Command: os.Args[0],
		Args:    []string{"-test.run=TestHelperProcess", "--", "echo-json", "{{workdir}}", "{{prompt}}"},
	}, RunnerOptions{
		WorkDir: workDir,
	})

	prompt := "hello 'world' \"quoted\" $(id) `uname`\nsecond line"
	res, err := runner.Run(context.Background(), prompt)
	if err != nil {
		t.Fatalf("defaultExec Run failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", res.ExitCode)
	}

	var decoded struct {
		Args  []string `json:"args"`
		Stdin string   `json:"stdin"`
	}
	if err := json.Unmarshal([]byte(res.Output), &decoded); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if !slices.Equal(decoded.Args, []string{workDir, prompt}) {
		t.Errorf("args = %#v, want [%q, %q]", decoded.Args, workDir, prompt)
	}
	if decoded.Stdin != "" {
		t.Errorf("expected closed stdin, got %q", decoded.Stdin)
	}
}


func TestInteractiveArgsPresetsOverridesAndRender(t *testing.T) {
	want := map[string][]string{
		"claude":   {"{{prompt}}"},
		"copilot":  {"-i", "{{prompt}}"},
		"opencode": {"--prompt", "{{prompt}}"},
		"codex":    {"{{prompt}}"},
		"agy":      {"-i", "{{prompt}}"},
	}
	for _, p := range BuiltinPresets() {
		if !slices.Equal(p.InteractiveArgs, want[p.Name]) {
			t.Errorf("%s InteractiveArgs = %v, want %v", p.Name, p.InteractiveArgs, want[p.Name])
		}
	}

	cfg := config.DefaultConfig()
	cfg.Harnesses["claude"] = config.HarnessEntry{InteractiveArgs: []string{"--ctx", "{{context_file}}"}}
	cfg.Harnesses["codex"] = config.HarnessEntry{InteractiveArgs: []string{}}
	cfg.Harnesses["custom"] = config.HarnessEntry{Command: "x"}
	got := map[string]HarnessConfig{}
	for _, h := range ResolveHarnesses(cfg) {
		got[h.Name] = h
	}
	if !slices.Equal(got["claude"].InteractiveArgs, []string{"--ctx", "{{context_file}}"}) {
		t.Errorf("claude override = %v", got["claude"].InteractiveArgs)
	}
	if len(got["codex"].InteractiveArgs) != 0 {
		t.Errorf("codex should be disabled by empty override, got %v", got["codex"].InteractiveArgs)
	}
	if !slices.Equal(got["opencode"].InteractiveArgs, want["opencode"]) {
		t.Errorf("opencode default lost: %v", got["opencode"].InteractiveArgs)
	}
	if len(got["custom"].InteractiveArgs) != 0 {
		t.Errorf("custom harness should have no interactive args")
	}

	rendered, err := RenderInteractiveCommand(HarnessConfig{
		Name: "h", Command: "bin",
		InteractiveArgs: []string{"--p={{prompt}}", "{{context_file}}", "{{workdir}}"},
	}, "do it", "/ctx.md", "/wd")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if rendered.Binary != "bin" || rendered.UseStdin || rendered.Stdin != "" {
		t.Errorf("unexpected rendered %+v", rendered)
	}
	if !slices.Equal(rendered.Args, []string{"--p=do it", "/ctx.md", "/wd"}) {
		t.Errorf("args = %v", rendered.Args)
	}

	cases := map[string]struct {
		cfg  HarnessConfig
		kind ErrorKind
	}{
		"no interactive": {HarnessConfig{Name: "h", Command: "bin"}, ErrKindNoInteractive},
		"empty command":  {HarnessConfig{Name: "h", InteractiveArgs: []string{"x"}}, ErrKindInvalidConfig},
	}
	for name, c := range cases {
		_, err := RenderInteractiveCommand(c.cfg, "p", "f", "w")
		var ae *AgentError
		if !errors.As(err, &ae) || ae.Kind != c.kind {
			t.Errorf("%s: err = %v, want kind %s", name, err, c.kind)
		}
	}
}

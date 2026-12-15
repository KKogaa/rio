package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type LookPathFunc func(file string) (string, error)

type CommandSpec struct {
	Binary   string
	Args     []string
	Dir      string
	Stdin    string
	UseStdin bool
}

type CommandOutput struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
}

type ExecFunc func(ctx context.Context, spec CommandSpec) (CommandOutput, error)

type RunnerOptions struct {
	WorkDir  string
	LookPath LookPathFunc
	ExecFunc ExecFunc
	OnEvent  func(Event)
}

type ExecRunner struct {
	harness  HarnessConfig
	workDir  string
	lookPath LookPathFunc
	execFunc ExecFunc
	onEvent  func(Event)

	lineSource lineSource
}

var _ Runner = (*ExecRunner)(nil)

func NewExecRunner(harness HarnessConfig, opts RunnerOptions) *ExecRunner {
	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	execFunc := opts.ExecFunc
	source := lineSource(streamExec)
	if execFunc == nil {
		execFunc = defaultExec
	} else {
		source = replaySource(execFunc)
	}
	return &ExecRunner{
		harness:  cloneHarnessConfig(harness),
		workDir:  opts.WorkDir,
		lookPath: lookPath,
		execFunc: execFunc,
		onEvent:  opts.OnEvent,

		lineSource: source,
	}
}

func (r *ExecRunner) Harness() HarnessConfig {
	return cloneHarnessConfig(r.harness)
}

func (r *ExecRunner) Run(ctx context.Context, prompt string) (RunResult, error) {
	return r.RunInDir(ctx, prompt, r.workDir)
}

func (r *ExecRunner) RunInDir(ctx context.Context, prompt, workdir string) (RunResult, error) {
	if workdir == "" {
		if cwd, err := os.Getwd(); err == nil {
			workdir = cwd
		}
	}

	if r.onEvent != nil {
		return r.runStreaming(ctx, prompt, workdir)
	}

	rendered, err := RenderCommand(r.harness, prompt, workdir)
	if err != nil {
		return RunResult{ExitCode: -1}, err
	}

	binaryPath, err := r.lookPath(rendered.Binary)
	if err != nil {
		return RunResult{ExitCode: -1}, r.binaryNotFound(rendered.Binary, err)
	}

	runCtx := ctx
	var cancel context.CancelFunc
	if r.harness.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, r.harness.Timeout)
		defer cancel()
	}

	out, execErr := r.execFunc(runCtx, CommandSpec{
		Binary:   binaryPath,
		Args:     rendered.Args,
		Dir:      workdir,
		Stdin:    rendered.Stdin,
		UseStdin: rendered.UseStdin,
	})

	result := RunResult{
		Output:   out.Stdout,
		Stderr:   out.Stderr,
		ExitCode: out.ExitCode,
		Duration: out.Duration,
	}
	if execErr != nil {
		return result, classifyExecError(runCtx, r.harness, rendered.Binary, out, execErr)
	}
	return result, nil
}

func (r *ExecRunner) runStreaming(ctx context.Context, prompt, workdir string) (RunResult, error) {
	s, err := r.start(ctx, r.streamArgv(), templateVars{Prompt: prompt, Workdir: workdir})
	if err != nil {
		return RunResult{ExitCode: -1}, err
	}
	for ev := range s.Events() {
		r.onEvent(ev)
	}
	return s.Wait()
}

func defaultExec(ctx context.Context, spec CommandSpec) (CommandOutput, error) {
	cmd := exec.CommandContext(ctx, spec.Binary, spec.Args...)
	if spec.Dir != "" {
		cmd.Dir = spec.Dir
	}
	if spec.UseStdin {
		cmd.Stdin = strings.NewReader(spec.Stdin)
	} else {
		cmd.Stdin = nil
	}

	var stdout, stderr bytes.Buffer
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

func classifyExecError(ctx context.Context, harness HarnessConfig, binary string, out CommandOutput, err error) *AgentError {
	snippet := truncateStderr(out.Stderr, maxStderrSnippetLen)

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		msg := fmt.Sprintf("agent harness %q (%s) timed out", harness.Name, binary)
		if snippet != "" {
			msg = fmt.Sprintf("%s: %s", msg, snippet)
		}
		return &AgentError{
			Kind:     ErrKindTimeout,
			Harness:  harness.Name,
			Binary:   binary,
			ExitCode: out.ExitCode,
			Stderr:   snippet,
			Message:  msg,
			Err:      ctx.Err(),
		}
	}

	if errors.Is(ctx.Err(), context.Canceled) {
		msg := fmt.Sprintf("agent harness %q (%s) canceled", harness.Name, binary)
		if snippet != "" {
			msg = fmt.Sprintf("%s: %s", msg, snippet)
		}
		return &AgentError{
			Kind:     ErrKindCanceled,
			Harness:  harness.Name,
			Binary:   binary,
			ExitCode: out.ExitCode,
			Stderr:   snippet,
			Message:  msg,
			Err:      ctx.Err(),
		}
	}

	msg := fmt.Sprintf("agent harness %q (%s) exited with status %d", harness.Name, binary, out.ExitCode)
	if snippet != "" {
		msg = fmt.Sprintf("%s: %s", msg, snippet)
	}
	return &AgentError{
		Kind:     ErrKindExecutionFailed,
		Harness:  harness.Name,
		Binary:   binary,
		ExitCode: out.ExitCode,
		Stderr:   snippet,
		Message:  msg,
		Err:      err,
	}
}

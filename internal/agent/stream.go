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

const streamWaitDelay = 2 * time.Second

type StreamRunner interface {
	Runner
	Stream(ctx context.Context, prompt string) (*Stream, error)
	Resume(ctx context.Context, sessionID, prompt string) (*Stream, error)
}

var _ StreamRunner = (*ExecRunner)(nil)

// Stream delivers events as the harness emits them. A consumer that stops
// reading must cancel the context; the stream then drops undelivered events.
type Stream struct {
	events chan Event
	done   chan struct{}
	result RunResult
	err    error
}

func (s *Stream) Events() <-chan Event { return s.events }

func (s *Stream) Wait() (RunResult, error) {
	for range s.events {
	}
	<-s.done
	return s.result, s.err
}

type lineSource func(ctx context.Context, spec CommandSpec, onLine func([]byte)) (CommandOutput, error)

func (r *ExecRunner) Stream(ctx context.Context, prompt string) (*Stream, error) {
	return r.start(ctx, r.streamArgv(), templateVars{Prompt: prompt, Workdir: resolveWorkdir(r.workDir)})
}

func (r *ExecRunner) Resume(ctx context.Context, sessionID, prompt string) (*Stream, error) {
	if len(r.harness.ResumeArgs) == 0 {
		return nil, &AgentError{
			Kind:    ErrKindSessionsUnsupported,
			Harness: r.harness.Name,
			Message: fmt.Sprintf("sessions not supported by %s", r.harness.Name),
			Err:     ErrSessionsUnsupported,
		}
	}
	if strings.TrimSpace(sessionID) == "" {
		return nil, &AgentError{
			Kind:    ErrKindInvalidConfig,
			Harness: r.harness.Name,
			Message: "session id is required",
		}
	}
	return r.start(ctx, r.harness.ResumeArgs, templateVars{
		Prompt:  prompt,
		Workdir: resolveWorkdir(r.workDir),
		Session: sessionID,
	})
}

func (r *ExecRunner) streamArgv() []string {
	if len(r.harness.StreamArgs) > 0 {
		return r.harness.StreamArgs
	}
	return r.harness.Args
}

func resolveWorkdir(workdir string) string {
	if workdir != "" {
		return workdir
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

func (r *ExecRunner) start(ctx context.Context, argv []string, vars templateVars) (*Stream, error) {
	adapter, ok := newAdapter(r.harness.StreamFormat)
	if !ok {
		return nil, &AgentError{
			Kind:    ErrKindInvalidConfig,
			Harness: r.harness.Name,
			Message: fmt.Sprintf("harness %q has unknown stream format %q", r.harness.Name, r.harness.StreamFormat),
		}
	}
	rendered, err := renderArgs(r.harness, argv, vars)
	if err != nil {
		return nil, err
	}
	binaryPath, err := r.lookPath(rendered.Binary)
	if err != nil {
		return nil, r.binaryNotFound(rendered.Binary, err)
	}

	s := &Stream{events: make(chan Event, 64), done: make(chan struct{})}
	spec := CommandSpec{
		Binary:   binaryPath,
		Args:     rendered.Args,
		Dir:      vars.Workdir,
		Stdin:    rendered.Stdin,
		UseStdin: rendered.UseStdin,
	}
	go s.run(ctx, r, spec, rendered.Binary, adapter)
	return s, nil
}

func (r *ExecRunner) binaryNotFound(binary string, err error) *AgentError {
	return &AgentError{
		Kind:    ErrKindBinaryNotFound,
		Harness: r.harness.Name,
		Binary:  binary,
		Message: fmt.Sprintf("agent harness %q binary %q not found on PATH", r.harness.Name, binary),
		Err:     err,
	}
}

func (s *Stream) run(ctx context.Context, r *ExecRunner, spec CommandSpec, binary string, adapter streamAdapter) {
	defer close(s.done)
	defer close(s.events)

	runCtx := ctx
	if r.harness.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, r.harness.Timeout)
		defer cancel()
	}

	var adapterErr *Event
	onLine := func(line []byte) {
		for _, ev := range adapter.ParseLine(line) {
			if ev.Kind == EventError {
				adapterErr = &ev
				continue
			}
			s.send(runCtx, ev)
		}
	}

	out, execErr := r.lineSource(runCtx, spec, onLine)
	output, session := adapter.Result(out.Stdout)
	s.result = RunResult{
		Output:    output,
		Stderr:    out.Stderr,
		ExitCode:  out.ExitCode,
		Duration:  out.Duration,
		SessionID: session,
	}
	if execErr != nil {
		aerr := classifyExecError(runCtx, r.harness, binary, out, execErr)
		s.err = aerr
		text := aerr.Error()
		if adapterErr != nil && adapterErr.Text != "" {
			text = text + ": " + adapterErr.Text
		}
		s.send(ctx, Event{Kind: EventError, Text: text, SessionID: session})
		return
	}
	s.send(ctx, Event{Kind: EventFinal, Text: output, SessionID: session})
}

func (s *Stream) send(ctx context.Context, ev Event) {
	select {
	case s.events <- ev:
		return
	default:
	}
	select {
	case s.events <- ev:
	case <-ctx.Done():
	}
}

func replaySource(exec ExecFunc) lineSource {
	return func(ctx context.Context, spec CommandSpec, onLine func([]byte)) (CommandOutput, error) {
		out, err := exec(ctx, spec)
		for _, line := range strings.Split(out.Stdout, "\n") {
			onLine([]byte(strings.TrimSuffix(line, "\r")))
		}
		return out, err
	}
}

type lineWriter struct {
	raw     bytes.Buffer
	partial []byte
	onLine  func([]byte)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.raw.Write(p)
	parts := bytes.Split(append(w.partial, p...), []byte("\n"))
	last := len(parts) - 1
	for _, line := range parts[:last] {
		w.onLine(bytes.TrimSuffix(line, []byte("\r")))
	}
	w.partial = append([]byte(nil), parts[last]...)
	return len(p), nil
}

func (w *lineWriter) flush() {
	if len(w.partial) > 0 {
		w.onLine(bytes.TrimSuffix(w.partial, []byte("\r")))
		w.partial = nil
	}
}

func streamExec(ctx context.Context, spec CommandSpec, onLine func([]byte)) (CommandOutput, error) {
	cmd := exec.CommandContext(ctx, spec.Binary, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.WaitDelay = streamWaitDelay
	if spec.UseStdin {
		cmd.Stdin = strings.NewReader(spec.Stdin)
	}

	stdout := &lineWriter{onLine: onLine}
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	stdout.flush()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}

	exitCode := 0
	if err != nil {
		exitCode = -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	return CommandOutput{
		Stdout:   stdout.raw.String(),
		Stderr:   stderr.String(),
		ExitCode: exitCode,
		Duration: time.Since(start),
	}, err
}

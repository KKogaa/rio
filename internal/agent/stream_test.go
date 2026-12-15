package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/config"
)

func helperHarness(t *testing.T, format StreamFormat, fixture string, mode string) HarnessConfig {
	t.Helper()
	t.Setenv("RIO_AGENT_HELPER", "1")
	t.Setenv("RIO_AGENT_FIXTURE", filepath.Join("testdata", fixture))
	return HarnessConfig{
		Name:         "fake",
		Command:      os.Args[0],
		Args:         []string{"-test.run=TestHelperProcess", "--", "plain"},
		StreamFormat: format,
		StreamArgs:   []string{"-test.run=TestHelperProcess", "--", mode, "{{prompt}}"},
		ResumeArgs:   []string{"-test.run=TestHelperProcess", "--", "argv", "resume", "{{session}}", "{{prompt}}"},
	}
}

func collect(t *testing.T, s *Stream) []Event {
	t.Helper()
	var events []Event
	for ev := range s.Events() {
		events = append(events, ev)
	}
	return events
}

func TestAdapterEventSequences(t *testing.T) {
	tests := []struct {
		name    string
		format  StreamFormat
		fixture string
		want    []Event
		output  string
		session string
	}{
		{
			name: "claude", format: StreamFormatClaude, fixture: "claude.jsonl",
			want: []Event{
				{Kind: EventText, Text: "Looking around"},
				{Kind: EventToolCall, Tool: "Bash", Input: `{"command":"ls"}`},
				{Kind: EventText, Text: "not json at all"},
				{Kind: EventToolResult, Tool: "Bash", Text: "a.go\nb.go"},
				{Kind: EventToolResult, Text: "boom", IsError: true},
				{Kind: EventFinal, Text: `{"ok":true}`, SessionID: "sess-claude"},
			},
			output: `{"ok":true}`, session: "sess-claude",
		},
		{
			name: "codex", format: StreamFormatCodex, fixture: "codex.jsonl",
			want: []Event{
				{Kind: EventToolCall, Tool: "command", Input: "ls"},
				{Kind: EventToolResult, Tool: "command", Text: "a.go\n"},
				{Kind: EventToolCall, Tool: "command", Input: "false"},
				{Kind: EventToolResult, Tool: "command", IsError: true},
				{Kind: EventToolResult, Tool: "file_change", Text: "x.go"},
				{Kind: EventText, Text: "{broken"},
				{Kind: EventText, Text: `{"ok":true}`},
				{Kind: EventFinal, Text: `{"ok":true}`, SessionID: "thread-codex"},
			},
			output: `{"ok":true}`, session: "thread-codex",
		},
		{
			name: "opencode", format: StreamFormatOpenCode, fixture: "opencode.jsonl",
			want: []Event{
				{Kind: EventToolCall, Tool: "bash", Input: `{"command":"ls"}`},
				{Kind: EventToolResult, Tool: "bash", Text: "a.go"},
				{Kind: EventToolCall, Tool: "read", Input: `{"path":"z"}`},
				{Kind: EventToolResult, Tool: "read", Text: "missing", IsError: true},
				{Kind: EventText, Text: "[1,2]"},
				{Kind: EventText, Text: `{"ok":`},
				{Kind: EventText, Text: "true}"},
				{Kind: EventFinal, Text: `{"ok":true}`, SessionID: "ses-open"},
			},
			output: `{"ok":true}`, session: "ses-open",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewExecRunner(helperHarness(t, tt.format, tt.fixture, "replay"), RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }})
			s, err := r.Stream(context.Background(), "go")
			if err != nil {
				t.Fatal(err)
			}
			got := collect(t, s)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("events:\n got %+v\nwant %+v", got, tt.want)
			}
			res, err := s.Wait()
			if err != nil || res.Output != tt.output || res.SessionID != tt.session {
				t.Fatalf("result = %+v, %v", res, err)
			}
		})
	}
}

func TestStreamDeliversEventsBeforeProcessExits(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	t.Setenv("RIO_AGENT_GATE", gate)
	r := NewExecRunner(helperHarness(t, StreamFormatClaude, "claude.jsonl", "replay-gated"), RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }})
	s, err := r.Stream(context.Background(), "go")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-s.Events():
		if ev.Kind != EventText {
			t.Fatalf("first event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event before the gate opened")
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestStreamFinalMatchesRun(t *testing.T) {
	for format, fixture := range map[StreamFormat]string{StreamFormatClaude: "claude.jsonl", StreamFormatCodex: "codex.jsonl", StreamFormatOpenCode: "opencode.jsonl"} {
		t.Run(string(format), func(t *testing.T) {
			h := helperHarness(t, format, fixture, "replay")
			h.Args = h.StreamArgs
			plain := NewExecRunner(HarnessConfig{Name: "fake", Command: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "echo-final"}}, RunnerOptions{
				LookPath: func(s string) (string, error) { return s, nil },
				ExecFunc: func(context.Context, CommandSpec) (CommandOutput, error) {
					return CommandOutput{Stdout: "{\"ok\":true}\n"}, nil
				},
			})
			want, err := plain.Run(context.Background(), "go")
			if err != nil {
				t.Fatal(err)
			}
			r := NewExecRunner(h, RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }})
			s, err := r.Stream(context.Background(), "go")
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Wait()
			if err != nil || strings.TrimSpace(got.Output) != strings.TrimSpace(want.Output) {
				t.Fatalf("stream output %q (%v), run output %q", got.Output, err, want.Output)
			}
		})
	}
}

func TestLinesFallbackOneTextEventPerLine(t *testing.T) {
	h := helperHarness(t, "", "claude.jsonl", "replay")
	r := NewExecRunner(h, RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }})
	s, err := r.Stream(context.Background(), "go")
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, s)
	data, _ := os.ReadFile("testdata/claude.jsonl")
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(events) != len(lines)+1 {
		t.Fatalf("got %d events for %d lines", len(events), len(lines))
	}
	last := events[len(events)-1]
	if last.Kind != EventFinal || last.Text != string(data) {
		t.Fatalf("final = %+v", last)
	}
	if events[0].Kind != EventText || events[0].Text != lines[0] {
		t.Fatalf("first = %+v", events[0])
	}
}

func TestResumeRendersSession(t *testing.T) {
	r := NewExecRunner(helperHarness(t, "", "claude.jsonl", "replay"), RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }})
	s, err := r.Resume(context.Background(), "sess-123", "hi")
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, s)
	if len(events) == 0 || !strings.Contains(events[0].Text, `"resume","sess-123","hi"`) {
		t.Fatalf("argv event = %+v", events)
	}
}

func TestResumeUnsupportedAndInvalid(t *testing.T) {
	started := false
	opts := RunnerOptions{
		LookPath: func(s string) (string, error) { return s, nil },
		ExecFunc: func(context.Context, CommandSpec) (CommandOutput, error) { started = true; return CommandOutput{}, nil },
	}
	copilot, err := ResolveHarness(config.DefaultConfig(), "copilot")
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewExecRunner(copilot, opts).Resume(context.Background(), "s", "p")
	var aerr *AgentError
	if !errors.Is(err, ErrSessionsUnsupported) || !errors.As(err, &aerr) || aerr.Kind != ErrKindSessionsUnsupported || err.Error() != "sessions not supported by copilot" {
		t.Fatalf("err = %v", err)
	}
	claude, _ := ResolveHarness(config.DefaultConfig(), "claude")
	if _, err := NewExecRunner(claude, opts).Resume(context.Background(), " ", "p"); err == nil || !strings.Contains(err.Error(), "session id is required") {
		t.Fatalf("err = %v", err)
	}
	if started {
		t.Fatal("process started")
	}
}

func TestStreamCancelAndTimeout(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		r := NewExecRunner(helperHarness(t, "", "claude.jsonl", "stream-sleep"), RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }})
		ctx, cancel := context.WithCancel(context.Background())
		s, err := r.Stream(ctx, "go")
		if err != nil {
			t.Fatal(err)
		}
		<-s.Events()
		start := time.Now()
		cancel()
		rest := collect(t, s)
		_, err = s.Wait()
		var aerr *AgentError
		if !errors.As(err, &aerr) || aerr.Kind != ErrKindCanceled {
			t.Fatalf("err = %v", err)
		}
		if last := rest[len(rest)-1]; last.Kind != EventError || time.Since(start) > 10*time.Second {
			t.Fatalf("last = %+v after %v", last, time.Since(start))
		}
	})
	t.Run("timeout", func(t *testing.T) {
		h := helperHarness(t, "", "claude.jsonl", "stream-sleep")
		h.Timeout = 200 * time.Millisecond
		s, err := NewExecRunner(h, RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }}).Stream(context.Background(), "go")
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Wait()
		var aerr *AgentError
		if !errors.As(err, &aerr) || aerr.Kind != ErrKindTimeout {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestStreamFailureEmitsAdapterError(t *testing.T) {
	h := helperHarness(t, StreamFormatClaude, "claude-error.jsonl", "replay")
	r := NewExecRunner(h, RunnerOptions{
		LookPath: func(s string) (string, error) { return s, nil },
		ExecFunc: func(context.Context, CommandSpec) (CommandOutput, error) {
			data, _ := os.ReadFile("testdata/claude-error.jsonl")
			return CommandOutput{Stdout: string(data), ExitCode: 1}, errors.New("exit status 1")
		},
	})
	s, err := r.Stream(context.Background(), "go")
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, s)
	last := events[len(events)-1]
	if len(events) != 1 || last.Kind != EventError || !strings.Contains(last.Text, "bad auth") {
		t.Fatalf("events = %+v", events)
	}
	if res, err := s.Wait(); err == nil || res.SessionID != "sess-err" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestRunWithOnEventForwardsEvents(t *testing.T) {
	h := helperHarness(t, StreamFormatClaude, "claude.jsonl", "replay")
	var got []Event
	r := NewExecRunner(h, RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }, OnEvent: func(e Event) { got = append(got, e) }})
	res, err := r.Run(context.Background(), "go")
	if err != nil || res.Output != `{"ok":true}` || len(got) != 6 || got[len(got)-1].Kind != EventFinal {
		t.Fatalf("res=%+v err=%v events=%d", res, err, len(got))
	}
}

func TestUnknownStreamFormat(t *testing.T) {
	h := HarnessConfig{Name: "x", Command: "x", Args: []string{"{{prompt}}"}, StreamFormat: "weird"}
	_, err := NewExecRunner(h, RunnerOptions{LookPath: func(s string) (string, error) { return s, nil }}).Stream(context.Background(), "p")
	var aerr *AgentError
	if !errors.As(err, &aerr) || aerr.Kind != ErrKindInvalidConfig {
		t.Fatalf("err = %v", err)
	}
}

func TestAdaptersSurviveMalformedLines(t *testing.T) {
	lines := []string{"{", "[]", "null", "\x00\xff\xfe", `{"type":42}`, `{"type":"assistant","message":"x"}`, `{"type":"user","message":{"content":"x"}}`, `{"type":"item.completed","item":[]}`, `{"type":"text","part":5}`, `{"type":"tool_use","part":{"state":3}}`, ""}
	for _, format := range []StreamFormat{StreamFormatClaude, StreamFormatCodex, StreamFormatOpenCode, StreamFormatLines} {
		a, _ := newAdapter(format)
		for _, line := range lines {
			a.ParseLine([]byte(line))
		}
		a.Result("raw")
	}
	a, _ := newAdapter(StreamFormatClaude)
	if ev := a.ParseLine([]byte("[]")); len(ev) != 1 || ev[0].Kind != EventText {
		t.Fatalf("non-object = %+v", ev)
	}
}

func TestStreamClosesWhenConsumerStopsReading(t *testing.T) {
	h := helperHarness(t, "", "claude.jsonl", "replay")
	r := NewExecRunner(h, RunnerOptions{
		LookPath: func(s string) (string, error) { return s, nil },
		ExecFunc: func(context.Context, CommandSpec) (CommandOutput, error) {
			return CommandOutput{Stdout: strings.Repeat("line\n", 500)}, nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	s, err := r.Stream(ctx, "go")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream goroutine blocked on an unread channel after cancel")
	}
}

func TestEventSummaryStripsControlCharacters(t *testing.T) {
	ev := Event{Kind: EventText, Text: "a\x1b[31mred\x07\x00b"}
	got := ev.Summary(0)
	if strings.ContainsAny(got, "\x1b\x07\x00") {
		t.Fatalf("summary kept control characters: %q", got)
	}
	if got != "a [31mred b" {
		t.Fatalf("summary = %q", got)
	}
}

func TestEventSummary(t *testing.T) {
	tests := []struct {
		ev   Event
		max  int
		want string
	}{
		{Event{Kind: EventText, Text: "\n  hello   world\nsecond"}, 0, "hello world"},
		{Event{Kind: EventToolCall, Tool: "Bash", Input: "ls"}, 0, "tool Bash: ls"},
		{Event{Kind: EventToolResult, Tool: "Bash"}, 0, "tool Bash done"},
		{Event{Kind: EventToolResult, Tool: "Bash", IsError: true, Text: "nope"}, 0, "tool Bash failed: nope"},
		{Event{Kind: EventFinal}, 0, "done"},
		{Event{Kind: EventFinal, SessionID: "s1"}, 0, "done (session s1)"},
		{Event{Kind: EventError, Text: "bad"}, 0, "error: bad"},
		{Event{Kind: EventText, Text: "abcdefghij"}, 5, "abcd…"},
	}
	for _, tt := range tests {
		if got := tt.ev.Summary(tt.max); got != tt.want {
			t.Errorf("Summary(%+v) = %q, want %q", tt.ev, got, tt.want)
		}
	}
}

func TestApplyHarnessEntryStreamSettings(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Harnesses["claude"] = config.HarnessEntry{Command: "my-claude"}
	h, _ := ResolveHarness(cfg, "claude")
	if h.StreamFormat != "" || h.StreamArgs != nil || h.ResumeArgs != nil {
		t.Fatalf("custom command kept stream settings: %+v", h)
	}
	cfg.Harnesses["claude"] = config.HarnessEntry{StreamFormat: "lines"}
	h, _ = ResolveHarness(cfg, "claude")
	if h.StreamFormat != StreamFormatLines || h.ResumeArgs == nil || h.Command != "claude" {
		t.Fatalf("stream_format override lost preset: %+v", h)
	}
	cfg.Harnesses["claude"] = config.HarnessEntry{Args: []string{"x"}, ResumeArgs: []string{"r", "{{session}}"}}
	h, _ = ResolveHarness(cfg, "claude")
	if h.StreamFormat != StreamFormatClaude && h.StreamFormat != "" || len(h.ResumeArgs) != 2 {
		t.Fatalf("explicit resume dropped: %+v", h)
	}
}

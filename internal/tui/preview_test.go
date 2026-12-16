package tui_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/config"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const paneOutput = "  indented first\n\x1b[32mgreen agent line\x1b[0m\n\n"

func previewEnv(t *testing.T, mutate func(*config.Config)) (*handoffEnv, tea.Cmd) {
	t.Helper()
	e := newHandoffEnv(t, envOpts{mutate: func(c *config.Config) {
		c.AgentPreviewInterval = time.Millisecond
		c.AgentPreviewInputInterval = time.Millisecond
		if mutate != nil {
			mutate(c)
		}
	}})
	e.key("j")
	e.fake.env["TMUX"] = "x"
	e.fake.subOut = map[string]string{"capture-pane": paneOutput}
	return e, e.handoff()
}

// deliver runs cmd and feeds its messages back, returning the follow-up commands.
func (e *handoffEnv) deliver(cmd tea.Cmd) []tea.Cmd {
	e.t.Helper()
	var next []tea.Cmd
	for _, msg := range runBatchCmds(cmd) {
		if c := e.feed(msg); c != nil {
			next = append(next, c)
		}
	}
	return next
}

// flush delivers key sends until the queue is empty.
func (e *handoffEnv) flush(cmd tea.Cmd) {
	e.t.Helper()
	for cmd != nil {
		msgs := runBatchCmds(cmd)
		cmd = nil
		for _, msg := range msgs {
			cmd = e.feed(msg)
		}
	}
}

func (e *handoffEnv) sent() []string {
	var out []string
	for _, call := range e.fake.calls("send-keys") {
		out = append(out, strings.Join(call[1:], " "))
	}
	return out
}

func TestPreviewPollsAgentWindowAfterHandoff(t *testing.T) {
	e, capture := previewEnv(t, nil)

	tick := e.deliver(capture)
	calls := e.fake.calls("capture-pane")
	if len(calls) != 1 {
		t.Fatalf("capture calls = %v", e.fake.tmuxCalls)
	}
	if got := strings.Join(calls[0], " "); got != "capture-pane -p -e -S -32 -t @7" {
		t.Errorf("capture args = %q", got)
	}
	view := e.model.View()
	for _, want := range []string{"Operations", "Agent rio-claude-listThings", "  indented first", "\x1b[32mgreen agent line"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "3 Response") || strings.Contains(view, "2 Request") {
		t.Errorf("preview should replace request and response:\n%s", view)
	}

	if len(tick) != 1 {
		t.Fatalf("expected one scheduled poll, got %d", len(tick))
	}
	e.deliver(e.deliver(tick[0])[0])
	if n := len(e.fake.calls("capture-pane")); n != 2 {
		t.Errorf("captures after tick = %d", n)
	}
}

func TestPreviewPollsFasterInInputMode(t *testing.T) {
	e, _ := previewEnv(t, func(c *config.Config) { c.AgentPreviewInterval = time.Hour })

	fast := e.key("i")
	tick := e.deliver(fast)
	if len(tick) != 1 {
		t.Fatalf("follow-ups = %d", len(tick))
	}
	start := time.Now()
	runBatchCmds(tick[0])
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("input mode waited %v", waited)
	}
}

func TestPreviewInputForwardsKeys(t *testing.T) {
	tests := []struct {
		name string
		key  tea.KeyMsg
		want string
	}{
		{"text", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}, "-t @7 -l -- q"},
		{"dash", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("-")}, "-t @7 -l -- -"},
		{"semicolon", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(";")}, `-t @7 -l -- \;`},
		{"space", tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}, "-t @7 -l --  "},
		{"enter", tea.KeyMsg{Type: tea.KeyEnter}, "-t @7 Enter"},
		{"backspace", tea.KeyMsg{Type: tea.KeyBackspace}, "-t @7 BSpace"},
		{"tab", tea.KeyMsg{Type: tea.KeyTab}, "-t @7 Tab"},
		{"shift tab", tea.KeyMsg{Type: tea.KeyShiftTab}, "-t @7 BTab"},
		{"up", tea.KeyMsg{Type: tea.KeyUp}, "-t @7 Up"},
		{"down", tea.KeyMsg{Type: tea.KeyDown}, "-t @7 Down"},
		{"left", tea.KeyMsg{Type: tea.KeyLeft}, "-t @7 Left"},
		{"ctrl right", tea.KeyMsg{Type: tea.KeyCtrlRight}, "-t @7 C-Right"},
		{"page up", tea.KeyMsg{Type: tea.KeyPgUp}, "-t @7 PageUp"},
		{"delete", tea.KeyMsg{Type: tea.KeyDelete}, "-t @7 DC"},
		{"ctrl+c", tea.KeyMsg{Type: tea.KeyCtrlC}, "-t @7 C-c"},
		{"ctrl+at", tea.KeyMsg{Type: tea.KeyCtrlAt}, "-t @7 C-Space"},
		{"alt rune", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b"), Alt: true}, "-t @7 M-b"},
		{"alt enter", tea.KeyMsg{Type: tea.KeyEnter, Alt: true}, "-t @7 M-Enter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := previewEnv(t, nil)
			e.key("i")

			e.flush(e.feed(tt.key))

			if got := e.sent(); !reflect.DeepEqual(got, []string{tt.want}) {
				t.Errorf("sent %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPreviewInputKeepsOrderWhileASendIsRunning(t *testing.T) {
	e, _ := previewEnv(t, nil)
	e.key("i")

	first := e.key("a")
	for _, k := range []string{"b", "c"} {
		if cmd := e.key(k); len(e.fake.calls("send-keys")) != 0 || cmd != nil {
			t.Fatalf("%q must wait for the running send", k)
		}
	}
	e.feed(tea.KeyMsg{Type: tea.KeyEnter})
	e.flush(first)

	want := []string{"-t @7 -l -- a", "-t @7 -l -- bc", "-t @7 Enter"}
	if got := e.sent(); !reflect.DeepEqual(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

func TestPreviewInputPastesLargeTextThroughAFile(t *testing.T) {
	e, _ := previewEnv(t, nil)
	e.key("i")
	text := strings.Repeat("line\n", 5000)
	var loaded string
	e.fake.onTmux = func(args []string) {
		if args[0] == "load-buffer" {
			data, err := os.ReadFile(args[len(args)-1])
			if err != nil {
				t.Error(err)
			}
			loaded = string(data)
		}
	}

	e.flush(e.feed(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true}))

	load, paste := e.fake.calls("load-buffer"), e.fake.calls("paste-buffer")
	if loaded != text || len(load) != 1 || len(paste) != 1 {
		t.Fatalf("tmux calls = %q, loaded %d bytes", e.fake.tmuxCalls, len(loaded))
	}
	want := "paste-buffer -p -d -b " + load[0][2] + " -t @7"
	if got := strings.Join(paste[0], " "); got != want {
		t.Errorf("paste args = %q, want %q", got, want)
	}
	if _, err := os.Stat(load[0][3]); !os.IsNotExist(err) {
		t.Errorf("paste file should be removed: %v", err)
	}
}

func TestPreviewInputModeEnterAndExit(t *testing.T) {
	e, _ := previewEnv(t, nil)

	e.key("i")
	view := e.model.View()
	if !strings.Contains(view, "[INPUT]") || !strings.Contains(e.model.StatusMessage(), "-- INPUT --") {
		t.Errorf("input mode not shown: %q\n%s", e.model.StatusMessage(), view)
	}
	e.key("esc")
	if strings.Contains(e.model.View(), "[INPUT]") || e.model.StatusMessage() != "" || len(e.sent()) != 0 {
		t.Errorf("esc should leave without sending: %v", e.sent())
	}

	e.key("3")
	e.feed(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(e.model.View(), "[INPUT]") {
		t.Error("enter on the focused preview should enter input mode")
	}
}

func TestPreviewConfiguredExitKeyForwardsEscape(t *testing.T) {
	e, _ := previewEnv(t, func(c *config.Config) { c.AgentInputExitKey = "ctrl+q" })
	e.key("i")

	e.flush(e.key("esc"))
	e.feed(tea.KeyMsg{Type: tea.KeyCtrlQ})

	if got := e.sent(); !reflect.DeepEqual(got, []string{"-t @7 Escape"}) {
		t.Errorf("sent %q", got)
	}
	if strings.Contains(e.model.View(), "[INPUT]") {
		t.Error("ctrl+q should leave input mode")
	}
}

func TestPreviewEscClosesAndRestoresPanes(t *testing.T) {
	e, _ := previewEnv(t, nil)

	e.key("esc")

	if view := e.model.View(); !strings.Contains(view, "3 Response") || strings.Contains(view, "Agent rio-") {
		t.Errorf("preview should close:\n%s", view)
	}
}

func TestPreviewDeadWindowShowsSessionEnded(t *testing.T) {
	e, capture := previewEnv(t, nil)
	e.fake.subErr = map[string]error{"capture-pane": errors.New("can't find window: @7")}

	if next := e.deliver(capture); len(next) != 0 {
		t.Fatal("a dead window must not be polled again")
	}
	if view := e.model.View(); !strings.Contains(view, "Session ended") {
		t.Errorf("view:\n%s", view)
	}
	if !e.model.AgentSessions()[0].Exited {
		t.Error("session should be marked exited")
	}
	if e.key("i"); strings.Contains(e.model.View(), "[INPUT]") {
		t.Error("an ended session takes no input")
	}
}

func TestPreviewFailedSendKeepsInputMode(t *testing.T) {
	e, _ := previewEnv(t, nil)
	e.key("i")
	e.fake.subErr = map[string]error{"send-keys": errors.New("boom")}

	e.flush(e.key("x"))

	if got := e.model.StatusMessage(); got != "could not send keys: boom · esc leaves" {
		t.Errorf("status = %q", got)
	}
	if e.model.AgentSessions()[0].Exited || !strings.Contains(e.model.View(), "[INPUT]") {
		t.Errorf("a failed send must not end the session:\n%s", e.model.View())
	}
}

func TestPreviewTypingIntoADeadWindowRunsNoCommands(t *testing.T) {
	e, _ := previewEnv(t, nil)
	e.fake.subErr = map[string]error{"capture-pane": errors.New("can't find window: @7")}
	e.deliver(e.key("i"))

	if cmd := e.key("q"); cmd != nil || len(e.sent()) != 0 {
		t.Errorf("keys after the window closed must be dropped, sent %q", e.sent())
	}
	e.key("esc")
	if got := e.model.StatusMessage(); got != "" || !strings.Contains(e.model.View(), "Session ended") {
		t.Errorf("status = %q\n%s", got, e.model.View())
	}
}

func TestPreviewClosesWhenARequestIsSent(t *testing.T) {
	e, _ := previewEnv(t, nil)

	e.key("r")

	if view := e.model.View(); !strings.Contains(view, "3 Response") {
		t.Errorf("the response pane should be back:\n%s", view)
	}
}

func TestPreviewFollowsAgentsListCursor(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.key("j")
	startAgents(e, 2)
	e.fake.subOut = map[string]string{"list-windows": "@10\n@11", "capture-pane": "agent output"}

	e.deliver(e.key("A"))
	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyDown}))

	captures := e.fake.calls("capture-pane")
	if len(captures) < 2 || captures[len(captures)-1][len(captures[0])-1] != "@11" {
		t.Fatalf("captures = %v", captures)
	}
	if view := e.model.View(); !strings.Contains(view, "agent output") || !strings.Contains(view, "i input") {
		t.Errorf("view:\n%s", view)
	}
	e.key("i")
	e.flush(e.key("y"))
	if got := e.sent(); !reflect.DeepEqual(got, []string{"-t @11 -l -- y"}) {
		t.Errorf("sent %q", got)
	}
}

func TestPreviewFitsSmallTerminals(t *testing.T) {
	for _, size := range []struct{ width, height int }{{80, 24}, {120, 32}} {
		e, capture := previewEnv(t, nil)
		e.fake.subOut["capture-pane"] = strings.Repeat(strings.Repeat("x", 200)+"\n", 60)
		e.feed(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		e.deliver(capture)

		assertFits(t, e.model.View(), size.width, size.height)
		e.deliver(e.key("A"))
		assertFits(t, e.model.View(), size.width, size.height)
	}
}

func assertFits(t *testing.T, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		t.Errorf("%dx%d: %d lines:\n%s", width, height, len(lines), view)
	}
	for _, line := range lines {
		if got := lipgloss.Width(line); got > width {
			t.Errorf("%dx%d: line is %d wide: %q", width, height, got, line)
		}
	}
}

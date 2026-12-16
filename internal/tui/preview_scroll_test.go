package tui_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func (e *handoffEnv) tmux(sub string) []string {
	var out []string
	for _, call := range e.fake.calls(sub) {
		out = append(out, strings.Join(call[1:], " "))
	}
	return out
}

func numberedLines(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "line-%03d\n", i)
	}
	return b.String()
}

// scrollEnv has a focused preview showing the last of 100 lines.
func scrollEnv(t *testing.T) (*handoffEnv, []tea.Cmd) {
	t.Helper()
	e, capture := previewEnv(t, nil)
	e.fake.subOut["capture-pane"] = numberedLines(1, 100)
	tick := e.deliver(capture)
	e.key("3")
	return e, tick
}

func TestPreviewResizesAgentWindowToThePreviewArea(t *testing.T) {
	e, capture := previewEnv(t, nil)
	e.deliver(capture)

	e.deliver(e.feed(tea.WindowSizeMsg{Width: 80, Height: 24}))
	e.deliver(e.feed(tea.WindowSizeMsg{Width: 80, Height: 24}))

	want := []string{"-t @7 -x 86 -y 26", "-t @7 -x 76 -y 13"}
	if got := e.tmux("resize-window"); !reflect.DeepEqual(got, want) {
		t.Errorf("resizes = %q, want %q", got, want)
	}
	if got := e.tmux("set-option"); len(got) != 2 || got[0] != "-w -t @7 window-size manual" {
		t.Errorf("set-option = %q", got)
	}
}

func TestPreviewResizeCatchesUpAfterARunningOne(t *testing.T) {
	e, capture := previewEnv(t, nil)

	if cmd := e.feed(tea.WindowSizeMsg{Width: 80, Height: 24}); cmd != nil {
		t.Fatal("a second resize must wait for the running one")
	}
	for _, next := range e.deliver(capture) {
		e.deliver(next)
	}

	got := e.tmux("resize-window")
	if len(got) != 2 || got[1] != "-t @7 -x 76 -y 13" {
		t.Errorf("resizes = %q", got)
	}
}

func TestPreviewScrollsThroughHistoryWithoutFollowingNewOutput(t *testing.T) {
	e, tick := scrollEnv(t)

	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyPgUp}))

	captures := e.tmux("capture-pane")
	if got := captures[len(captures)-1]; got != "-p -e -S - -t @7" {
		t.Errorf("history capture args = %q", got)
	}
	view := e.model.View()
	if !strings.Contains(view, "[scrolled ↑26 · G live]") || !strings.Contains(view, "line-050") || strings.Contains(view, "line-100") {
		t.Fatalf("one page up:\n%s", view)
	}

	e.fake.subOut["capture-pane"] = numberedLines(1, 130)
	e.deliver(e.deliver(tick[0])[0])
	if after := e.model.View(); after != view {
		t.Errorf("new output moved the view:\n%s", after)
	}

	e.key("k")
	if !strings.Contains(e.model.View(), "↑27") {
		t.Errorf("one line up:\n%s", e.model.View())
	}

	e.key("G")
	if live := e.model.View(); strings.Contains(live, "[scrolled") || !strings.Contains(live, "line-130") {
		t.Errorf("G should return to live:\n%s", live)
	}
}

func TestPreviewScrollStopsAtTheOldestLineAndPagesBackToLive(t *testing.T) {
	e, _ := scrollEnv(t)

	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyPgUp}))
	for range 10 {
		e.feed(tea.KeyMsg{Type: tea.KeyPgUp})
	}
	if view := e.model.View(); !strings.Contains(view, "↑73 ") || !strings.Contains(view, "line-001") {
		t.Errorf("should stop at the top:\n%s", view)
	}
	for range 3 {
		e.feed(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	if view := e.model.View(); strings.Contains(view, "[scrolled") || !strings.Contains(view, "line-100") {
		t.Errorf("should be live:\n%s", view)
	}
}

func TestPreviewWithoutHistoryStaysLive(t *testing.T) {
	e, _ := previewEnv(t, nil)
	e.key("3")

	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyPgUp}))

	if view := e.model.View(); strings.Contains(view, "[scrolled") {
		t.Errorf("view:\n%s", view)
	}
}

func TestPreviewInputModeReturnsToLive(t *testing.T) {
	e, _ := scrollEnv(t)
	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyPgUp}))

	e.key("i")

	if view := e.model.View(); strings.Contains(view, "[scrolled") || !strings.Contains(view, "line-100") {
		t.Errorf("view:\n%s", view)
	}
}

func TestAgentsListPreviewScrolls(t *testing.T) {
	e, capture := previewEnv(t, nil)
	e.fake.subOut = map[string]string{"list-windows": "@7", "capture-pane": numberedLines(1, 100)}
	e.deliver(capture)
	e.deliver(e.key("A"))

	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyPgUp}))

	if view := e.model.View(); !strings.Contains(view, "[scrolled") {
		t.Errorf("view:\n%s", view)
	}
	e.feed(tea.KeyMsg{Type: tea.KeyEnd})
	if view := e.model.View(); strings.Contains(view, "[scrolled") {
		t.Errorf("end should return to live:\n%s", view)
	}
}

func TestPreviewShowsTheCursorInInputMode(t *testing.T) {
	e, _ := previewEnv(t, nil)
	e.fake.subOut["capture-pane"] = "first\nprompt>"
	e.fake.subOut["display-message"] = "2 1 0 1"

	e.deliver(e.key("i"))

	if view := e.model.View(); !strings.Contains(view, "pr\x1b[7mo\x1b[27m") {
		t.Errorf("cursor missing:\n%q", view)
	}
	e.key("esc")
	if view := e.model.View(); strings.Contains(view, "\x1b[7mo") {
		t.Error("the cursor belongs to input mode")
	}
}

func TestJumpReleasesTheWindowSizeUntilTheUserIsBack(t *testing.T) {
	e, capture := previewEnv(t, nil)
	e.fake.subOut["list-windows"] = "@7"
	e.deliver(capture)
	e.deliver(e.key("A"))

	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyEnter}))

	options := e.tmux("set-option")
	if got := options[len(options)-1]; got != "-w -u -t @7 window-size" {
		t.Errorf("last set-option = %q", got)
	}
	resizes := len(e.tmux("resize-window"))
	e.deliver(e.feed(tea.FocusMsg{}))
	if got := len(e.tmux("resize-window")); got != resizes+1 {
		t.Errorf("resizes after coming back = %d, want %d", got, resizes+1)
	}
}

func TestCleanupReleasesResizedWindows(t *testing.T) {
	e, capture := previewEnv(t, nil)
	e.deliver(capture)
	e.fake.subErr = map[string]error{"set-option": errors.New("can't find window")}

	e.model.Cleanup()
	e.model.Cleanup()

	options := e.tmux("set-option")
	want := []string{"-w -t @7 window-size manual", "-w -u -t @7 window-size"}
	if !reflect.DeepEqual(options, want) {
		t.Errorf("set-option = %q, want %q", options, want)
	}
}

func TestJumpInSessionModeKeepsTheWindowReleased(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.key("j")
	e.fake.subOut = map[string]string{"list-windows": "@7"}
	e.deliver(e.handoff())
	e.deliver(e.key("A"))
	resizes := len(e.tmux("resize-window"))

	e.deliver(e.feed(tea.KeyMsg{Type: tea.KeyEnter}))

	if got := len(e.tmux("resize-window")); got != resizes {
		t.Errorf("the released window was resized again: %q", e.tmux("resize-window"))
	}
}

func TestPreviewReportsAFailedResizeAndRetries(t *testing.T) {
	e, capture := previewEnv(t, nil)
	e.fake.subErr = map[string]error{"resize-window": errors.New("boom")}

	e.deliver(capture)

	if got := e.model.StatusMessage(); got != "could not resize the agent window: boom" {
		t.Errorf("status = %q", got)
	}
	if n := len(e.tmux("resize-window")); n != 1 {
		t.Fatalf("resizes without a user action = %d", n)
	}
	e.fake.subErr = nil
	e.deliver(e.key("3"))
	if n := len(e.tmux("resize-window")); n != 2 {
		t.Errorf("resizes after a key = %d", n)
	}
}

func TestPreviewFailedOrEmptyHistoryStaysLive(t *testing.T) {
	for name, fail := range map[string]bool{"failed": true, "empty": false} {
		t.Run(name, func(t *testing.T) {
			e, _ := scrollEnv(t)
			cmd := e.feed(tea.KeyMsg{Type: tea.KeyPgUp})
			e.fake.subOut["capture-pane"] = ""
			if fail {
				e.fake.subErr = map[string]error{"capture-pane": errors.New("boom")}
			}

			e.deliver(cmd)

			if view := e.model.View(); strings.Contains(view, "[scrolled") || !strings.Contains(view, "line-100") {
				t.Errorf("view:\n%s", view)
			}
			if got := e.model.StatusMessage(); fail != (got == "could not read history: boom") {
				t.Errorf("status = %q", got)
			}
		})
	}
}

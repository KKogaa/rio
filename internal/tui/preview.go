package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// agentPreview is the live view of one agent window. pinned is the session shown in
// the workbench, watched the one being polled; gen discards polls of older targets.
type agentPreview struct {
	pinned  string
	watched string
	content string
	input   bool
	fast    bool
	gen     uint64
}

type previewTickMsg struct{ gen uint64 }

type previewCapturedMsg struct {
	gen     uint64
	window  string
	content string
	err     error
}

func (m Model) sessionIndex(window string) int {
	for i, s := range m.agents {
		if s.WindowID == window {
			return i
		}
	}
	return -1
}

// pinnedSession is the session the workbench preview shows, if the preview is open.
func (m Model) pinnedSession() (AgentSession, bool) {
	i := m.sessionIndex(m.preview.pinned)
	if i < 0 {
		return AgentSession{}, false
	}
	return m.agents[i], true
}

func (m Model) listedSession() (AgentSession, bool) {
	if m.agentList == nil || m.agentList.cursor >= len(m.agents) {
		return AgentSession{}, false
	}
	return m.agents[m.agentList.cursor], true
}

func (m Model) workbenchVisible() bool {
	return m.activeView == viewWorkbench && m.serverPrompt == nil && m.envView == nil && m.finder == nil && m.editor == nil
}

func (m Model) shownSession() (AgentSession, bool) {
	if m.agentList != nil {
		return m.listedSession()
	}
	if m.workbenchVisible() {
		return m.pinnedSession()
	}
	return AgentSession{}, false
}

// syncPreview points polling at whatever is on screen after any update.
func (m Model) syncPreview(cmd tea.Cmd) (Model, tea.Cmd) {
	target := ""
	if s, ok := m.shownSession(); ok && !s.Exited && !m.quitting {
		target = s.WindowID
	}
	p := m.preview
	if target == p.watched && p.input == p.fast {
		return m, cmd
	}
	if target != p.watched {
		m.preview.content = ""
	}
	m.preview.watched = target
	m.preview.fast = m.preview.input
	m.preview.gen++
	if target == "" {
		return m, cmd
	}
	return m, tea.Batch(cmd, m.captureCmd())
}

func (m Model) captureCmd() tea.Cmd {
	run := m.handoffDeps.RunTmux
	gen, window := m.preview.gen, m.preview.watched
	history := "-" + strconv.Itoa(m.layout.Height)
	return func() tea.Msg {
		out, err := run(context.Background(), []string{"capture-pane", "-p", "-e", "-S", history, "-t", window})
		return previewCapturedMsg{gen: gen, window: window, content: out, err: err}
	}
}

func (m Model) handlePreviewTick(msg previewTickMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.preview.gen || m.preview.watched == "" {
		return m, nil
	}
	return m, m.captureCmd()
}

func (m Model) handlePreviewCaptured(msg previewCapturedMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.preview.gen {
		return m, nil
	}
	if msg.err != nil {
		return m.endSession(msg.window), nil
	}
	m.preview.content = msg.content
	interval := m.cfg.AgentPreviewInterval
	if m.preview.input {
		interval = m.cfg.AgentPreviewInputInterval
	}
	gen := msg.gen
	return m, tea.Tick(interval, func(time.Time) tea.Msg { return previewTickMsg{gen: gen} })
}

func (m Model) endSession(window string) Model {
	i := m.sessionIndex(window)
	if i < 0 {
		return m
	}
	agents := append([]AgentSession(nil), m.agents...)
	agents[i].Exited = true
	m.agents = agents
	if m.preview.input && m.preview.watched == window {
		m.setStatus(fmt.Sprintf("session ended · %s returns to rio", m.cfg.AgentInputExitKey), true)
	}
	return m
}

func (m Model) enterInput() Model {
	s, ok := m.shownSession()
	if !ok {
		return m
	}
	if s.Exited {
		m.setStatus("session ended", true)
		return m
	}
	m.preview.input = true
	m.setStatus(fmt.Sprintf("-- INPUT -- keys go to %s · %s leaves", s.Name, m.cfg.AgentInputExitKey), false)
	return m
}

func (m Model) leaveInput() Model {
	m.preview.input = false
	m.clearStatus()
	return m
}

func (m Model) closePreview() Model {
	m.preview.pinned = ""
	return m
}

// openPreview shows the session in the workbench, in place of the request and response panes.
func (m Model) openPreview(window string) Model {
	if m.preview.input {
		return m
	}
	m.preview.pinned = window
	if m.focus == PaneRequest {
		m.focus = PaneResponse
	}
	return m
}

// skipHiddenPane keeps focus off the request pane while the preview covers it.
func (m Model) skipHiddenPane(next FocusPane, step func(FocusPane) FocusPane) FocusPane {
	if _, open := m.pinnedSession(); !open || next != PaneRequest {
		return next
	}
	return step(next)
}

// outputHeight counts the lines up to the last one with visible text.
func outputHeight(lines []string) int {
	for i, line := range slices.Backward(lines) {
		if strings.TrimSpace(ansi.Strip(line)) != "" {
			return i + 1
		}
	}
	return 0
}

func previewLines(content string, width, height int) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\t", "    "), "\n")
	end := outputHeight(lines)
	lines = lines[max(end-height, 0):end]
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "") + ansi.ResetStyle
	}
	return lines
}

// previewView renders the session inside a box of the given outer size.
func (m Model) previewView(s AgentSession, width, height int, focused bool) string {
	inner, rows := max(width-4, 1), max(height-3, 1)
	title := "Agent " + s.Name
	titleStyle, border := m.styles.PaneTitle, m.styles.Pane
	if focused {
		title, titleStyle, border = "▸ "+title, m.styles.PaneTitleFocus, m.styles.PaneFocused
	}

	var badge string
	var body []string
	switch {
	case s.Exited:
		badge = "[session ended]"
		body = []string{m.styles.Muted.Render(ansi.Truncate("Session ended: the agent window is closed.", inner, "…"))}
	case m.preview.watched != s.WindowID || m.preview.content == "":
		body = []string{m.styles.Muted.Render("Waiting for output...")}
	default:
		body = previewLines(m.preview.content, inner, rows)
	}
	if m.preview.input && !s.Exited {
		badge = "[INPUT]"
	}
	if badge != "" {
		title = badge + " " + title
	}

	header := ansi.Truncate(titleStyle.Render(title), inner, "…")
	return border.
		Width(max(width-2, 1)).
		Height(max(height-2, 1)).
		Render(header + "\n" + strings.Join(body, "\n"))
}

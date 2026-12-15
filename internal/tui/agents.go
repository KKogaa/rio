package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	agentsFooter        = "↑↓ move · enter jump · x forget · esc close"
	agentsNoTargetWidth = 60
	agentsNoAgeWidth    = 80
)

type AgentSession struct {
	WindowID    string
	Name        string
	Harness     string
	Target      string
	TmuxSession string
	StartedAt   time.Time
	Exited      bool
}

type agentList struct {
	cursor int
}

type agentWindowsMsg struct {
	IDs []string
	Err error
}

type agentJumpMsg struct {
	Name string
	Err  error
}

func (m Model) AgentSessions() []AgentSession {
	return append([]AgentSession(nil), m.agents...)
}

func handoffSuccessStatus(msg AgentHandoffResultMsg) string {
	if msg.Mode == HandoffModeSession {
		return fmt.Sprintf("Started %s in tmux session %s · run: tmux attach -t %s", msg.Harness, agentTmuxSession, agentTmuxSession)
	}
	return fmt.Sprintf("Opened %s in tmux window %s · A agents", msg.Harness, msg.Session.Name)
}

func (m Model) handleAgentHandoffResult(msg AgentHandoffResultMsg) (tea.Model, tea.Cmd) {
	text, isErr := handoffStatus(msg)
	m.setStatus(text, isErr)
	if msg.Err == nil {
		m.agents = append(m.agents, msg.Session)
	}
	return m, nil
}

func (m Model) agentWindowsCmd() tea.Cmd {
	deps := m.handoffDeps
	return func() tea.Msg {
		out, err := deps.RunTmux(context.Background(), []string{"list-windows", "-a", "-F", "#{window_id}"})
		if err != nil {
			return agentWindowsMsg{Err: err}
		}
		return agentWindowsMsg{IDs: strings.Fields(out)}
	}
}

func (m Model) handleAgentWindows(msg agentWindowsMsg) (tea.Model, tea.Cmd) {
	alive := make(map[string]bool, len(msg.IDs))
	for _, id := range msg.IDs {
		alive[id] = true
	}
	agents := append([]AgentSession(nil), m.agents...)
	for i := range agents {
		agents[i].Exited = msg.Err != nil || !alive[agents[i].WindowID]
	}
	m.agents = agents
	return m, nil
}

func (m Model) handleFocus() (tea.Model, tea.Cmd) {
	if len(m.agents) == 0 {
		return m, nil
	}
	selected := ""
	if entry, ok := m.specList.Selected(); ok {
		selected = entry.Key()
	}
	m.loadingSpecs = true
	return m, tea.Batch(m.ReloadSpecsCmd(selected), m.agentWindowsCmd())
}

func (m Model) openAgentList() (tea.Model, tea.Cmd) {
	m.agentList = &agentList{}
	if len(m.agents) == 0 {
		return m, nil
	}
	return m, m.agentWindowsCmd()
}

func (m Model) handleAgentsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	list := *m.agentList
	switch {
	case key.Matches(msg, m.keys.Cancel), msg.String() == "q":
		m.agentList = nil
		return m, nil
	case key.Matches(msg, m.keys.Up):
		list.cursor = max(list.cursor-1, 0)
	case key.Matches(msg, m.keys.Down):
		list.cursor = min(list.cursor+1, max(len(m.agents)-1, 0))
	case msg.String() == "enter":
		return m.jumpToAgent()
	case msg.String() == "x":
		return m.forgetAgent(), nil
	}
	m.agentList = &list
	return m, nil
}

func (m Model) forgetAgent() Model {
	list := *m.agentList
	if list.cursor >= len(m.agents) {
		return m
	}
	agents := append([]AgentSession(nil), m.agents[:list.cursor]...)
	m.agents = append(agents, m.agents[list.cursor+1:]...)
	list.cursor = min(list.cursor, max(len(m.agents)-1, 0))
	m.agentList = &list
	return m
}

func (m Model) jumpToAgent() (tea.Model, tea.Cmd) {
	if m.agentList.cursor >= len(m.agents) {
		return m, nil
	}
	session := m.agents[m.agentList.cursor]
	if session.Exited {
		m.setStatus("window closed", true)
		return m, nil
	}
	if session.TmuxSession != "" {
		m.setStatus("run: tmux attach -t "+session.TmuxSession, false)
	}
	deps := m.handoffDeps
	return m, func() tea.Msg {
		_, err := deps.RunTmux(context.Background(), []string{"select-window", "-t", session.WindowID})
		return agentJumpMsg{Name: session.Name, Err: err}
	}
}

func (m Model) handleAgentJump(msg agentJumpMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.setStatus(fmt.Sprintf("Could not jump to %s: %v", msg.Name, msg.Err), true)
	}
	return m, nil
}

func (m Model) agentsView() string {
	var b strings.Builder
	b.WriteString(m.styles.PaneTitleFocus.Render("Agent windows"))
	b.WriteString("\n\n")
	if len(m.agents) == 0 {
		b.WriteString(m.styles.Muted.Render("No agent windows yet. Select an operation and press a."))
	}
	width := max(m.layout.Width-6, 10)
	for i, session := range m.agents {
		row := ansi.Truncate(agentRow(session, m.layout.Width), width, "…")
		if i == m.agentList.cursor {
			row = m.styles.KeyLabel.Render(row)
		}
		b.WriteString(row + "\n")
	}
	box := m.styles.PaneFocused.
		Width(max(m.layout.Width-2, 20)).
		Height(max(m.layout.Height-m.layout.HeaderHeight-3, 6)).
		Render(b.String())
	help := m.styles.HelpBar.Render(agentsFooter)
	return lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(), box, help)
}

func agentRow(s AgentSession, width int) string {
	state := "running"
	if s.Exited {
		state = "exited "
	}
	parts := []string{state, s.Name}
	if width >= agentsNoTargetWidth {
		parts = append(parts, s.Target)
	}
	if width >= agentsNoAgeWidth {
		parts = append(parts, agentAge(s.StartedAt))
	}
	return strings.Join(parts, "  ")
}

func agentAge(started time.Time) string {
	d := time.Since(started)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}

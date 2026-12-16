package tui

import (
	"context"
	"fmt"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// paneSize is the number of columns and rows an agent window gets in the preview.
type paneSize struct {
	window     string
	cols, rows int
}

// windowResizer keeps one resize in flight so tmux applies them in order. held
// stops resizing until the user acts in rio again.
type windowResizer struct {
	applied paneSize
	busy    bool
	held    bool
}

type windowResizedMsg struct{ err error }

// previewContent is the area inside a preview box of the given outer size.
func previewContent(width, height int) (cols, rows int) {
	return max(width-4, 1), max(height-3, 1)
}

func (m Model) workbenchPreviewBox() (width, height int) {
	if m.layout.Mode == LayoutSideBySide {
		return m.layout.Request.Width + m.layout.Response.Width, m.layout.Response.Height
	}
	return m.layout.Response.Width, m.layout.Request.Height + m.layout.Response.Height
}

// listPreviewBox also returns the session list drawn above the preview.
func (m Model) listPreviewBox() (list string, width, height int) {
	width = max(m.layout.Width, 20)
	height = max(m.layout.Height-m.layout.HeaderHeight-1, 6)
	if m.statusMsg != "" {
		height--
	}
	list = m.agentListBox(width, 0)
	return list, width, height - lipgloss.Height(list)
}

func (m Model) shownPaneSize() (paneSize, bool) {
	s, ok := m.shownSession()
	if !ok || s.Exited || m.quitting || m.layout.Width == 0 || m.layout.Mode == LayoutTooSmall {
		return paneSize{}, false
	}
	width, height := m.workbenchPreviewBox()
	if m.agentList != nil {
		_, width, height = m.listPreviewBox()
	}
	cols, rows := previewContent(width, height)
	return paneSize{window: s.WindowID, cols: cols, rows: rows}, true
}

// fitWindow resizes the shown agent window when the preview area no longer matches it.
func (m Model) fitWindow() (Model, tea.Cmd) {
	size, ok := m.shownPaneSize()
	if !ok || m.resizer.busy || m.resizer.held || size == m.resizer.applied {
		return m, nil
	}
	m.resizer = windowResizer{applied: size, busy: true}
	m.resizedWindows.Add(size.window)
	return m, resizeWindowCmd(m.handoffDeps, size)
}

// refitOnUserAction takes a window back after a jump, or retries a failed resize.
func (m Model) refitOnUserAction(msg tea.Msg) Model {
	if !m.resizer.held {
		return m
	}
	switch msg.(type) {
	case tea.KeyMsg, tea.FocusMsg, tea.WindowSizeMsg:
		m.resizer.held = false
		m.resizer.applied = paneSize{}
	}
	return m
}

func (m Model) handleWindowResized(msg windowResizedMsg) (tea.Model, tea.Cmd) {
	m.resizer.busy = false
	if msg.err != nil {
		m.resizer.held = true
		m.setStatus(fmt.Sprintf("could not resize the agent window: %v", msg.err), true)
	}
	return m, nil
}

// resizeWindowCmd only touches the options of the agent window.
func resizeWindowCmd(deps HandoffDeps, size paneSize) tea.Cmd {
	return func() tea.Msg {
		return windowResizedMsg{err: resizeWindow(context.Background(), deps, size)}
	}
}

func resizeWindow(ctx context.Context, deps HandoffDeps, size paneSize) error {
	if _, err := deps.RunTmux(ctx, []string{"set-option", "-w", "-t", size.window, "window-size", "manual"}); err != nil {
		return err
	}
	_, err := deps.RunTmux(ctx, []string{"resize-window", "-t", size.window, "-x", strconv.Itoa(size.cols), "-y", strconv.Itoa(size.rows)})
	return err
}

// releaseWindow lets the window follow the tmux client viewing it again.
func releaseWindow(ctx context.Context, deps HandoffDeps, window string) error {
	if _, err := deps.RunTmux(ctx, []string{"set-option", "-w", "-u", "-t", window, "window-size"}); err != nil {
		return fmt.Errorf("release window size: %w", err)
	}
	return nil
}

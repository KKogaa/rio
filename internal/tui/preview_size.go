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

// windowResizer keeps one resize in flight so tmux applies them in order.
type windowResizer struct {
	applied  paneSize
	busy     bool
	released bool
}

type windowResizedMsg struct{}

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
	if !ok || m.resizer.busy || size == m.resizer.applied {
		return m, nil
	}
	m.resizer = windowResizer{applied: size, busy: true}
	m.resizedWindows.Add(size.window)
	return m, resizeWindowCmd(m.handoffDeps, size)
}

// refitAfterJump takes the window back once the user is in rio again.
func (m Model) refitAfterJump(msg tea.Msg) Model {
	if !m.resizer.released {
		return m
	}
	switch msg.(type) {
	case tea.KeyMsg, tea.FocusMsg, tea.WindowSizeMsg:
		m.resizer.released = false
		m.resizer.applied = paneSize{}
	}
	return m
}

// resizeWindowCmd only touches the options of the agent window. A failure means
// the window is gone, which the next capture reports.
func resizeWindowCmd(deps HandoffDeps, size paneSize) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		if _, err := deps.RunTmux(ctx, []string{"set-option", "-w", "-t", size.window, "window-size", "manual"}); err != nil {
			return windowResizedMsg{}
		}
		_, _ = deps.RunTmux(ctx, []string{"resize-window", "-t", size.window, "-x", strconv.Itoa(size.cols), "-y", strconv.Itoa(size.rows)})
		return windowResizedMsg{}
	}
}

// releaseWindow lets the window follow the tmux client viewing it again.
func releaseWindow(ctx context.Context, deps HandoffDeps, window string) error {
	if _, err := deps.RunTmux(ctx, []string{"set-option", "-w", "-u", "-t", window, "window-size"}); err != nil {
		return fmt.Errorf("release window size: %w", err)
	}
	return nil
}

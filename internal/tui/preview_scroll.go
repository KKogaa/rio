package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
)

// previewScroll is a frozen copy of the pane history, so new output cannot move
// the view. A zero offset means the preview is live.
type previewScroll struct {
	offset  int
	history string
}

type historyCapturedMsg struct {
	gen     uint64
	content string
	err     error
}

func (m Model) historyCmd() tea.Cmd {
	run := m.handoffDeps.RunTmux
	gen, window := m.preview.gen, m.preview.watched
	return func() tea.Msg {
		out, err := run(context.Background(), []string{"capture-pane", "-p", "-e", "-S", "-", "-t", window})
		return historyCapturedMsg{gen: gen, content: out, err: err}
	}
}

func (m Model) handleHistoryCaptured(msg historyCapturedMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.preview.gen || m.preview.scroll.offset == 0 {
		return m, nil
	}
	if msg.err != nil {
		m.preview.scroll = previewScroll{}
		m.setStatus(fmt.Sprintf("could not read history: %v", msg.err), true)
		return m, nil
	}
	if msg.content == "" {
		m.preview.scroll = previewScroll{}
		return m, nil
	}
	m.preview.scroll.history = msg.content
	return m.clampScroll(), nil
}

// clampScroll stops at the oldest line; with no history it goes back to live.
func (m Model) clampScroll() Model {
	size, ok := m.shownPaneSize()
	if !ok || m.preview.scroll.history == "" {
		return m
	}
	lines := strings.Split(m.preview.scroll.history, "\n")
	m.preview.scroll.offset = min(m.preview.scroll.offset, max(outputHeight(lines)-size.rows, 0))
	if m.preview.scroll.offset == 0 {
		m.preview.scroll = previewScroll{}
	}
	return m
}

// scrollPreview moves the view lines up into history, or back down when negative.
func (m Model) scrollPreview(lines int) (tea.Model, tea.Cmd) {
	offset := max(m.preview.scroll.offset+lines, 0)
	if offset == 0 || m.preview.watched == "" {
		m.preview.scroll = previewScroll{}
		return m, nil
	}
	first := m.preview.scroll.offset == 0
	m.preview.scroll.offset = offset
	if first {
		return m, m.historyCmd()
	}
	return m.clampScroll(), nil
}

// handlePreviewScrollKey reports whether the key scrolled the preview.
func (m Model) handlePreviewScrollKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	size, ok := m.shownPaneSize()
	if !ok {
		return m, nil, false
	}
	page := max(size.rows-1, 1)
	var lines int
	switch {
	case key.Matches(msg, m.keys.PageUp):
		lines = page
	case key.Matches(msg, m.keys.PageDown):
		lines = -page
	case key.Matches(msg, m.keys.Up):
		lines = 1
	case key.Matches(msg, m.keys.Down):
		lines = -1
	case key.Matches(msg, m.keys.Live):
		lines = -m.preview.scroll.offset
	default:
		return m, nil, false
	}
	next, cmd := m.scrollPreview(lines)
	return next, cmd, true
}

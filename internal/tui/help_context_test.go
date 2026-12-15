package tui_test

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestFooterIsContextual(t *testing.T) {
	m := newFinderModel(t, 130, 36)
	specs := m.View()
	if !strings.Contains(specs, "edit request") || !strings.Contains(specs, "find") {
		t.Fatalf("specs footer wrong:\n%s", specs)
	}
	m = typeText(m, "2")
	req := m.View()
	if strings.Contains(req, "edit request") || !strings.Contains(req, "scroll") {
		t.Fatalf("request footer wrong:\n%s", req)
	}
}

func TestFullHelpGrouped(t *testing.T) {
	m := typeText(newFinderModel(t, 130, 36), "?")
	v := m.View()
	for _, want := range []string{"find", "send", "edit request", "case", "open agent", "agents", "detect contracts", "reload", "quit"} {
		if !strings.Contains(v, want) {
			t.Errorf("full help missing %q", want)
		}
	}
	if strings.Contains(v, "prev example") || strings.Contains(v, "next example") {
		t.Errorf("help should say case, not example")
	}
}

func TestFullHelpFitsAt80Cols(t *testing.T) {
	v := typeText(newFinderModel(t, 80, 24), "?").View()
	for _, want := range []string{"agents", "detect contracts", "quit"} {
		if !strings.Contains(v, want) {
			t.Errorf("80-col full help missing %q", want)
		}
	}
}

func TestFooterAt60ColsKeepsFind(t *testing.T) {
	m := newFinderModel(t, 60, 24)
	if !strings.Contains(m.View(), "find") {
		t.Fatalf("60-col footer lost find:\n%s", m.View())
	}
}

func TestEachViewHasFooter(t *testing.T) {
	m := openFinder(t, newFinderModel(t, 130, 36), "")
	if !strings.Contains(m.View(), "esc close") {
		t.Errorf("finder footer missing")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = typeText(m, "e")
	if !strings.Contains(m.View(), "esc discard") {
		t.Errorf("editor footer missing")
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = typeText(m, "c")
	if !strings.Contains(m.View(), "esc back") {
		t.Errorf("contracts footer missing")
	}
}

func TestArrowsCycleCases(t *testing.T) {
	m := newFinderModel(t, 130, 36)
	if m.SelectedExample() != "cat" {
		t.Fatalf("start case %q", m.SelectedExample())
	}
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRight})
	if m.SelectedExample() != "dog" {
		t.Fatalf("right -> %q", m.SelectedExample())
	}
	m = typeText(m, "h")
	if m.SelectedExample() != "cat" {
		t.Fatalf("h -> %q", m.SelectedExample())
	}
	m = typeText(m, "2")
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRight})
	if m.SelectedExample() != "dog" {
		t.Fatalf("request pane right -> %q", m.SelectedExample())
	}
	m = typeText(m, "[")
	if m.SelectedExample() != "cat" {
		t.Fatalf("[ alias -> %q", m.SelectedExample())
	}
}

package tui_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

func TestModelQuitsOnQAndCtrlC(t *testing.T) {
	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'q'}},
		{Type: tea.KeyCtrlC},
	}

	for _, key := range keys {
		t.Run(key.String(), func(t *testing.T) {
			m := tui.NewModel()
			next, cmd := m.Update(key)
			if cmd == nil {
				t.Fatalf("expected quit cmd for %s", key.String())
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatalf("expected tea.QuitMsg for %s", key.String())
			}
			if next.View() != "" {
				t.Fatalf("expected empty view after quit, got %q", next.View())
			}
		})
	}
}

func TestModelIgnoresOtherKeys(t *testing.T) {
	m := tui.NewModel()
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if cmd != nil {
		t.Fatal("expected nil cmd for non-quit key")
	}
	if !strings.Contains(next.View(), "rio") {
		t.Fatalf("expected banner in view, got %q", next.View())
	}
}

func TestRunExitsCleanlyOnQ(t *testing.T) {
	var out bytes.Buffer
	err := tui.Run(
		tea.WithInput(strings.NewReader("q")),
		tea.WithOutput(&out),
		tea.WithoutRenderer(),
	)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

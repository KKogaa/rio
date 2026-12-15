package tui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

func newFinderModel(t *testing.T, width, height int) tui.Model {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, dir, "pets.yaml", petstoreYAML("https://api.example.com"))
	m := tui.NewModelWith(tui.WithSpecsDir(dir), tui.WithTimeout(5*time.Second))
	return initLoadedModel(t, m, width, height)
}

func openFinder(t *testing.T, m tui.Model, query string) tui.Model {
	t.Helper()
	m = typeText(m, "/")
	if !m.FinderOpen() {
		t.Fatalf("finder did not open")
	}
	return typeText(m, query)
}

func enter(m tui.Model) tui.Model {
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	return m
}

func TestFinderJumpsToOperationByPath(t *testing.T) {
	m := openFinder(t, newFinderModel(t, 130, 36), "pets id")
	m = enter(m)
	entry, ok := m.SelectedOperation()
	if m.FinderOpen() || !ok || entry.Operation.Path != "/pets/{id}" || m.Focus() != tui.PaneSpecs {
		t.Fatalf("selected %+v finder open %v", entry.Operation, m.FinderOpen())
	}
}

func TestFinderJumpsByMethodAndPath(t *testing.T) {
	m := newFinderModel(t, 130, 36)
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	m = enter(openFinder(t, m, "post pets"))
	entry, _ := m.SelectedOperation()
	if entry.Operation.Method != "POST" && !strings.EqualFold(entry.Operation.Method, "post") {
		t.Fatalf("selected %s", entry.Operation.Method)
	}
}

func TestFinderJumpsByOperationID(t *testing.T) {
	m := enter(openFinder(t, newFinderModel(t, 130, 36), "createPet"))
	entry, _ := m.SelectedOperation()
	if entry.Operation.OperationID != "createPet" {
		t.Fatalf("selected %q", entry.Operation.OperationID)
	}
}

func TestFinderJumpsToCase(t *testing.T) {
	m := enter(openFinder(t, newFinderModel(t, 130, 36), "case dog"))
	if got := m.SelectedExample(); got != "dog" {
		t.Fatalf("case = %q, want dog", got)
	}
}

func TestFinderJumpsToDocument(t *testing.T) {
	m := newFinderModel(t, 130, 36)
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	m = enter(openFinder(t, m, "pets.yaml"))
	if entry, _ := m.SelectedOperation(); entry.Operation.Path != "/pets" {
		t.Fatalf("selected %s", entry.Operation.Path)
	}
}

func TestFinderEscKeepsSelection(t *testing.T) {
	m := newFinderModel(t, 130, 36)
	before, _ := m.SelectedOperation()
	m = openFinder(t, m, "id")
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	after, _ := m.SelectedOperation()
	if m.FinderOpen() || before.Key() != after.Key() {
		t.Fatalf("esc should close without changing selection")
	}
}

func TestFinderActionRunsDetect(t *testing.T) {
	m := enter(openFinder(t, newFinderModel(t, 130, 36), "detect contracts"))
	if m.FinderOpen() || !strings.Contains(m.View(), "contracts") {
		t.Fatalf("expected contracts view:\n%s", m.View())
	}
}

func TestFinderActionOpensAgentWindows(t *testing.T) {
	m := enter(openFinder(t, newFinderModel(t, 130, 36), "agent windows"))
	if m.FinderOpen() || !strings.Contains(m.View(), "No agent windows yet") {
		t.Fatalf("expected agent windows view:\n%s", m.View())
	}
}

func TestFinderEmptyAndNoDocsStates(t *testing.T) {
	m := openFinder(t, newFinderModel(t, 130, 36), "zzzqq")
	if !strings.Contains(m.View(), "No matches for") {
		t.Fatalf("missing empty state:\n%s", m.View())
	}
	empty := tui.NewModelWith(tui.WithSpecsDir(t.TempDir()), tui.WithTimeout(time.Second))
	empty = initLoadedModel(t, empty, 130, 36)
	empty = typeText(empty, "/")
	if !strings.Contains(empty.View(), "No operations loaded") {
		t.Fatalf("missing no-docs state:\n%s", empty.View())
	}
}

func TestFinderArrowsAndFooter(t *testing.T) {
	m := openFinder(t, newFinderModel(t, 130, 36), "pets")
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if !strings.Contains(m.View(), "type to filter") {
		t.Fatalf("finder footer missing")
	}
}

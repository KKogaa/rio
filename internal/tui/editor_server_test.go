package tui_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

func openEditorWithOverride(t *testing.T, doc, override string) tui.Model {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, dir, "api.yaml", doc)
	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(core.NewHTTPExecutor(5*time.Second)),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 140, 40)
	if override != "" {
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
		m = clearInput(t, m, len("/api/v1"))
		m = typeText(m, override)
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if !m.EditorOpen() {
		t.Fatalf("expected editor to open on 'e'")
	}
	return m
}

func TestCaseEditorPrefillsServerOverride(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	m := openEditorWithOverride(t, noServerDoc, srv.URL)
	if !strings.Contains(m.View(), srv.URL) {
		t.Fatalf("expected editor Server URL prefilled with override %s, got:\n%s", srv.URL, m.View())
	}
}

func TestCaseEditorJoinsRelativeServerPathOntoOverride(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	m := openEditorWithOverride(t, relativeServerDoc, srv.URL)
	if !strings.Contains(m.View(), srv.URL+"/api/v1") {
		t.Fatalf("expected override joined with /api/v1, got:\n%s", m.View())
	}
}

func TestCaseEditorWithoutOverrideKeepsDocumentServer(t *testing.T) {
	m := openEditorWithOverride(t, petstoreYAML("https://real.example.com"), "")
	if !strings.Contains(m.View(), "https://real.example.com") {
		t.Fatalf("expected document server in editor, got:\n%s", m.View())
	}
	if strings.Contains(m.View(), "server override") {
		t.Fatalf("unexpected override without one set")
	}

	m = openEditorWithOverride(t, relativeServerDoc, "")
	if !strings.Contains(m.View(), "/api/v1") {
		t.Fatalf("expected relative document server unchanged, got:\n%s", m.View())
	}
}

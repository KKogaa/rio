package tui_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

const noServerDoc = `openapi: "3.0.3"
info:
  title: NoServer
  version: "1.0.0"
paths:
  /items:
    get:
      operationId: listItems
`

const relativeServerDoc = `openapi: "3.0.3"
info:
  title: Relative
  version: "1.0.0"
servers:
  - url: /api/v1
paths:
  /items:
    get:
      operationId: listItems
`

func press(t *testing.T, m tui.Model, msg tea.KeyMsg) (tui.Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(tui.Model), cmd
}

func clearInput(t *testing.T, m tui.Model, n int) tui.Model {
	t.Helper()
	for i := 0; i < n; i++ {
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyBackspace})
	}
	return m
}

func recordingExecutor(urls *[]string) *stubExecutor {
	return &stubExecutor{fn: func(_ context.Context, req core.Request) (core.Response, error) {
		*urls = append(*urls, req.URL)
		return core.Response{StatusCode: 200, Status: "200 OK"}, nil
	}}
}

func newServerModel(t *testing.T, dir string, exec core.Executor) tui.Model {
	t.Helper()
	m := tui.NewModelWith(tui.WithSpecsDir(dir), tui.WithExecutor(exec), tui.WithTimeout(5*time.Second))
	return initLoadedModel(t, m, 130, 36)
}

func TestServerPromptOpensOnMissingServerAndSendsAfterSubmit(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeTestFile(t, dir, "api.yaml", noServerDoc)
	m := newServerModel(t, dir, core.NewHTTPExecutor(5*time.Second))

	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.InFlight() {
		t.Fatalf("expected no request before a server URL is entered")
	}
	_ = cmd
	if !strings.Contains(m.View(), "Server URL") {
		t.Fatalf("expected server prompt, got:\n%s", m.View())
	}

	m = typeText(m, srv.URL)
	m, cmd = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.InFlight() || cmd == nil {
		t.Fatalf("expected request to be sent right after submit")
	}
	for _, msg := range runBatchCmds(cmd) {
		m, _ = press2(t, m, msg)
	}
	if gotPath != "/items" {
		t.Fatalf("expected GET /items on the entered server, got %q", gotPath)
	}
	if !strings.Contains(m.View(), "server override: "+srv.URL) {
		t.Fatalf("expected override shown in header, got:\n%s", m.View())
	}
}

func press2(t *testing.T, m tui.Model, msg tea.Msg) (tui.Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(tui.Model), cmd
}

func TestServerPromptValidatesURL(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "api.yaml", noServerDoc)
	var urls []string
	m := newServerModel(t, dir, recordingExecutor(&urls))

	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m = typeText(m, "localhost:8080")
	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil || m.InFlight() {
		t.Fatalf("invalid URL must not send")
	}
	view := m.View()
	if !strings.Contains(view, "Validation error") || !strings.Contains(view, "Server URL") {
		t.Fatalf("expected inline validation error with prompt still open, got:\n%s", view)
	}
	if len(urls) != 0 {
		t.Fatalf("executor must not be called, got %v", urls)
	}
}

func TestServerPromptEscCancelsWithoutSending(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "api.yaml", noServerDoc)
	var urls []string
	m := newServerModel(t, dir, recordingExecutor(&urls))

	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m = typeText(m, "http://localhost:1")
	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil || m.InFlight() || len(urls) != 0 {
		t.Fatalf("esc must cancel without sending")
	}
	view := m.View()
	if strings.Contains(view, "enter confirm") || strings.Contains(view, "server override") {
		t.Fatalf("expected prompt closed and no override, got:\n%s", view)
	}
}

func TestServerPromptPrefillsRelativeServerAndJoinsPath(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "api.yaml", relativeServerDoc)
	var urls []string
	m := newServerModel(t, dir, recordingExecutor(&urls))

	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "/api/v1") {
		t.Fatalf("expected prompt prefilled with relative server, got:\n%s", m.View())
	}
	m = clearInput(t, m, len("/api/v1"))
	m = typeText(m, "http://localhost:8080")
	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runBatchCmds(cmd) {
		m, _ = press2(t, m, msg)
	}
	if len(urls) != 1 || urls[0] != "http://localhost:8080/api/v1/items" {
		t.Fatalf("expected joined URL, got %v", urls)
	}
	if !strings.Contains(m.View(), "http://localhost:8080/api/v1/items") {
		t.Fatalf("expected request preview to use the override")
	}
}

func TestServerOverrideIsScopedPerDocumentAndOverridesValidServer(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.yaml", petstoreYAML("https://real.example.com"))
	writeTestFile(t, dir, "b.yaml", noServerDoc)
	var urls []string
	m := newServerModel(t, dir, recordingExecutor(&urls))

	// First entry belongs to a.yaml, which has a valid server: s overrides it.
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if !strings.Contains(m.View(), "Server URL") {
		t.Fatalf("expected s to open the server prompt")
	}
	m = typeText(m, "http://localhost:9000")
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "http://localhost:9000/pets") {
		t.Fatalf("expected preview to use override, got:\n%s", m.View())
	}

	// Walk to the operation of b.yaml: it must not inherit a.yaml's override.
	for i := 0; i < 6 && !strings.Contains(m.View(), "Document: b.yaml"); i++ {
		m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyDown})
	}
	m, _ = press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.InFlight() || len(urls) != 0 {
		t.Fatalf("other document must not use a.yaml override")
	}
	if !strings.Contains(m.View(), "enter confirm") {
		t.Fatalf("expected prompt for the document without server")
	}
}

func TestDocumentWithAbsoluteServerSendsWithoutPrompt(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.yaml", petstoreYAML("https://real.example.com"))
	var urls []string
	m := newServerModel(t, dir, recordingExecutor(&urls))

	m, cmd := press(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.InFlight() || cmd == nil {
		t.Fatalf("expected immediate send")
	}
	for _, msg := range runBatchCmds(cmd) {
		m, _ = press2(t, m, msg)
	}
	if len(urls) != 1 || !strings.HasPrefix(urls[0], "https://real.example.com/") {
		t.Fatalf("unexpected urls %v", urls)
	}
}

package tui_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type stubExecutor struct {
	fn func(ctx context.Context, req core.Request) (core.Response, error)
}

func (e *stubExecutor) Execute(ctx context.Context, req core.Request) (core.Response, error) {
	if e.fn != nil {
		return e.fn(ctx, req)
	}
	return core.Response{}, nil
}

func writeTestFile(t *testing.T, dir, relPath, content string) string {
	t.Helper()
	full := filepath.Join(dir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func runBatchCmds(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		msgs := make([]tea.Msg, 0, len(batch))
		for _, sub := range batch {
			if sub != nil {
				msgs = append(msgs, sub())
			}
		}
		return msgs
	}
	return []tea.Msg{msg}
}

func initLoadedModel(t *testing.T, m tui.Model, width, height int) tui.Model {
	t.Helper()
	if initCmd := m.Init(); initCmd != nil {
		for _, msg := range runBatchCmds(initCmd) {
			next, _ := m.Update(msg)
			m = next.(tui.Model)
		}
	}
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return next.(tui.Model)
}

func petstoreYAML(serverURL string) string {
	return fmt.Sprintf(`openapi: "3.0.3"
info:
  title: Petstore
  version: "1.0.0"
servers:
  - url: %s
paths:
  /pets:
    post:
      operationId: createPet
      summary: Create a pet
      requestBody:
        required: true
        content:
          application/json:
            examples:
              cat:
                value:
                  name: Mochi
                  species: cat
              dog:
                value:
                  name: Rex
                  species: dog
  /pets/{id}:
    get:
      summary: Fetch one pet
      parameters:
        - name: id
          in: path
          required: true
          example: "42"
`, serverURL)
}

func ordersJSON(serverURL string) string {
	return fmt.Sprintf(`{
  "openapi": "3.0.3",
  "info": {"title": "Orders", "version": "1.0.0"},
  "servers": [{"url": %q}],
  "paths": {
    "/orders": {
      "get": {
        "operationId": "listOrders",
        "summary": "List all orders"
      }
    }
  }
}`, serverURL)
}

func TestModelQuitsOnQAndCtrlC(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	keys := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{'q'}},
		{Type: tea.KeyCtrlC},
	}

	for _, key := range keys {
		t.Run(key.String(), func(t *testing.T) {
			m := tui.NewModelWith(tui.WithSpecsDir(t.TempDir()))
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
	m := tui.NewModelWith(tui.WithSpecsDir(t.TempDir()))
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if cmd != nil {
		t.Fatalf("expected nil cmd for unrelated key, got %v", cmd)
	}
	if next.View() == "" {
		t.Fatalf("expected non-empty view for unrelated key")
	}
}

func TestRunExitsCleanlyOnQ(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var out bytes.Buffer
	in := bytes.NewBufferString("q")

	err := tui.Run(
		tea.WithInput(in),
		tea.WithOutput(&out),
		tea.WithoutRenderer(),
	)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}
}

func TestGroupedOperationsListAndNamedExamples(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "petstore.yaml", petstoreYAML("https://api.example.com"))
	writeTestFile(t, dir, "nested/orders.json", ordersJSON("https://orders.example.com"))
	writeTestFile(t, dir, "health.yml", `swagger: "2.0"
info:
  title: Health
  version: "1.0"
host: health.example.com
schemes: ["https"]
paths:
  /health:
    get:
      summary: Service health
`)

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 140, 36)

	view := m.View()
	for _, want := range []string{
		"1 Operations (4)",
		"health.yml",
		"nested/orders.json",
		"petstore.yaml",
		"/health",
		"Service health",
		"/orders",
		"listOrders",
		"/pets",
		"createPet",
		"/pets/{id}",
		"Fetch one pet",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected view to contain %q, got:\n%s", want, view)
		}
	}

	// Navigate to createPet (index 2: health.yml /health, nested/orders.json /orders, petstore.yaml /pets)
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(tui.Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(tui.Model)

	selected, ok := m.SelectedOperation()
	if !ok || selected.Operation.OperationID != "createPet" {
		t.Fatalf("expected createPet selected, got %+v (ok=%v)", selected, ok)
	}
	if m.SelectedExample() != "cat" {
		t.Fatalf("expected default named example 'cat', got %q", m.SelectedExample())
	}
	if !strings.Contains(m.View(), "Mochi") || !strings.Contains(m.View(), "cat (1/2)") {
		t.Fatalf("expected cat example preview in request pane, got:\n%s", m.View())
	}

	// Cycle to next example with ']'
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	m = next.(tui.Model)
	if m.SelectedExample() != "dog" {
		t.Fatalf("expected example 'dog' after ']', got %q", m.SelectedExample())
	}
	if !strings.Contains(m.View(), "Rex") || !strings.Contains(m.View(), "dog (2/2)") {
		t.Fatalf("expected dog example preview in request pane, got:\n%s", m.View())
	}

	// Cycle back to previous example with '['
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'['}})
	m = next.(tui.Model)
	if m.SelectedExample() != "cat" {
		t.Fatalf("expected example 'cat' after '[', got %q", m.SelectedExample())
	}

	// Switch back to 'dog', navigate away and return: selection should be preserved
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	m = next.(tui.Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(tui.Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = next.(tui.Model)
	if m.SelectedExample() != "dog" {
		t.Fatalf("expected preserved example 'dog', got %q", m.SelectedExample())
	}
}

func TestSideBySideResolvesAndExecutesAsyncWithExamples(t *testing.T) {
	var receivedBody map[string]any
	var receivedMethod, receivedPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		receivedPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &receivedBody)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Rio-Trace", "trace-42")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"created":true,"id":7}`))
	}))
	defer server.Close()

	dir := t.TempDir()
	writeTestFile(t, dir, "petstore.yaml", petstoreYAML(server.URL))

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(core.NewHTTPExecutor(5*time.Second)),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 130, 36)

	if m.LayoutMode() != tui.LayoutSideBySide {
		t.Fatalf("expected LayoutSideBySide at 130x36, got %v", m.LayoutMode())
	}

	// Pick the second named example ("dog") before sending
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	m = next.(tui.Model)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	if !m.InFlight() {
		t.Fatalf("expected request to be in-flight")
	}
	if cmd == nil {
		t.Fatalf("expected async command when sending operation")
	}

	// Execute async batch and deliver completion
	for _, msg := range runBatchCmds(cmd) {
		next, _ = m.Update(msg)
		m = next.(tui.Model)
	}

	if m.InFlight() {
		t.Fatalf("expected inFlight=false after completion")
	}
	if receivedMethod != http.MethodPost || receivedPath != "/pets" {
		t.Fatalf("expected POST /pets, got %s %s", receivedMethod, receivedPath)
	}
	if receivedBody["name"] != "Rex" || receivedBody["species"] != "dog" {
		t.Fatalf("expected dog example body, got %+v", receivedBody)
	}

	view := m.View()
	for _, want := range []string{
		"POST",
		server.URL + "/pets",
		"Rex",
		"201 Created",
		"X-Rio-Trace",
		"trace-42",
		`"created": true`,
		"ms",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected side-by-side view to contain %q, got:\n%s", want, view)
		}
	}
}

func TestUnresolvableOperationShowsErrorAndSendsNothing(t *testing.T) {
	tests := []struct {
		name     string
		docYAML  string
		wantText []string
	}{
		{
			name: "missing required path parameter",
			docYAML: `openapi: "3.0.3"
info:
  title: MissingParam
  version: "1.0.0"
servers:
  - url: https://api.example.com
paths:
  /pets/{petId}:
    get:
      operationId: getPet
      parameters:
        - name: petId
          in: path
          required: true
  /ping:
    get:
      operationId: ping
`,
			wantText: []string{"ERROR", "petId"},
		},
		{
			name: "missing server URL",
			docYAML: `openapi: "3.0.3"
info:
  title: MissingServer
  version: "1.0.0"
paths:
  /items:
    get:
      operationId: listItems
`,
			wantText: []string{"ERROR", "server URL"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, dir, "api.yaml", tc.docYAML)

			called := false
			exec := &stubExecutor{
				fn: func(_ context.Context, _ core.Request) (core.Response, error) {
					called = true
					return core.Response{StatusCode: 200, Status: "200 OK"}, nil
				},
			}

			m := tui.NewModelWith(
				tui.WithSpecsDir(dir),
				tui.WithExecutor(exec),
			)
			m = initLoadedModel(t, m, 130, 36)

			next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m = next.(tui.Model)

			if cmd != nil {
				t.Fatalf("expected nil cmd for unresolvable operation, got %v", cmd)
			}
			if called {
				t.Fatalf("expected executor not to be called for unresolvable operation")
			}
			if m.InFlight() {
				t.Fatalf("expected inFlight=false for unresolvable operation")
			}

			view := m.View()
			for _, want := range tc.wantText {
				if !strings.Contains(view, want) {
					t.Fatalf("expected detail pane to contain %q, got:\n%s", want, view)
				}
			}

			// TUI remains usable: can still navigate or quit
			next, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
			if quitCmd == nil {
				t.Fatalf("expected TUI to stay responsive and handle quit")
			}
			if next.View() != "" {
				t.Fatalf("expected empty view after quit")
			}
		})
	}
}

func TestEmptyMalformedLegacyAndInvalidDirectoryShowsEmptyState(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{
			name: "empty directory",
			setup: func(t *testing.T) string {
				return t.TempDir()
			},
		},
		{
			name: "only unrelated, malformed, and legacy rio JSON spec files",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				writeTestFile(t, dir, "package.json", `{"name":"web-app","version":"1.0.0"}`)
				writeTestFile(t, dir, "broken.yaml", "openapi: [unclosed")
				writeTestFile(t, dir, "legacy-spec.json", `{"name":"get-users","method":"GET","url":"https://api.example.com/users"}`)
				writeTestFile(t, dir, "notes.txt", "hello world")
				return dir
			},
		},
		{
			name: "non-existent directory",
			setup: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "does-not-exist")
			},
		},
		{
			name: "file path instead of directory",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				return writeTestFile(t, dir, "plain.txt", "not a dir")
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.setup(t)
			m := tui.NewModelWith(tui.WithSpecsDir(dir))
			m = initLoadedModel(t, m, 120, 32)

			if _, ok := m.SelectedOperation(); ok {
				t.Fatalf("expected no selected operation")
			}

			view := m.View()
			for _, want := range []string{"No OpenAPI documents found", "rio create", "rio convert"} {
				if !strings.Contains(view, want) {
					t.Fatalf("expected empty state to contain %q, got:\n%s", want, view)
				}
			}

			// Pressing enter on empty list must not panic or send
			next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			if cmd != nil {
				t.Fatalf("expected nil cmd when sending on empty list")
			}
			_ = next.View()
		})
	}
}

func TestMixedDirectorySkipsMalformedAndLegacyAndLoadsValidOpenAPI(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "broken.yaml", "openapi: [unclosed")
	writeTestFile(t, dir, "legacy.json", `{"name":"legacy","method":"GET","url":"https://example.com"}`)
	writeTestFile(t, dir, "valid.json", ordersJSON("https://orders.example.com"))

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 120, 32)

	selected, ok := m.SelectedOperation()
	if !ok {
		t.Fatalf("expected valid OpenAPI operation to load")
	}
	if selected.Operation.OperationID != "listOrders" {
		t.Fatalf("expected listOrders, got %q", selected.Operation.OperationID)
	}
}

func TestAsyncSendShowsSpinnerAllowsNavigationAndCancel(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "petstore.yaml", petstoreYAML("https://api.example.com"))

	started := make(chan struct{})
	cancelled := make(chan struct{})
	exec := &stubExecutor{
		fn: func(ctx context.Context, _ core.Request) (core.Response, error) {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return core.Response{}, ctx.Err()
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(exec),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 120, 36)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = next.(tui.Model)
	if !m.InFlight() {
		t.Fatalf("expected request to be in-flight")
	}
	if !strings.Contains(m.View(), "Sending POST") {
		t.Fatalf("expected in-flight loading indicator, got:\n%s", m.View())
	}

	// Start async execution in background
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) < 2 {
		t.Fatalf("expected batch with spinner and exec commands")
	}
	done := make(chan tea.Msg, 1)
	go func() {
		done <- batch[1]()
	}()

	<-started

	// Navigation stays responsive while request is in-flight
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(tui.Model)
	selected, ok := m.SelectedOperation()
	if !ok || selected.Operation.Path != "/pets/{id}" {
		t.Fatalf("expected navigation to second operation while in-flight, got %+v", selected)
	}

	// Navigate back and cancel with esc
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = next.(tui.Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(tui.Model)
	if m.InFlight() {
		t.Fatalf("expected inFlight=false after esc cancel")
	}

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected executor context to be cancelled on esc")
	}

	// Stale completion message must be ignored
	staleMsg := <-done
	next, _ = m.Update(staleMsg)
	m = next.(tui.Model)
	if !strings.Contains(m.View(), "Request cancelled") {
		t.Fatalf("expected cancelled state to persist, got:\n%s", m.View())
	}
}

func TestCancelInvalidatesStaleCompletionMsg(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "orders.json", ordersJSON("https://orders.example.com"))

	started := make(chan struct{})
	release := make(chan struct{})
	exec := &stubExecutor{
		fn: func(_ context.Context, _ core.Request) (core.Response, error) {
			close(started)
			<-release
			return core.Response{
				StatusCode: 200,
				Status:     "200 OK",
				RawBody:    `{"stale":true}`,
			}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(exec),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 120, 36)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)

	batch := cmd().(tea.BatchMsg)
	done := make(chan tea.Msg, 1)
	go func() {
		done <- batch[1]()
	}()
	<-started

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(tui.Model)

	close(release)
	staleMsg := <-done
	next, _ = m.Update(staleMsg)
	m = next.(tui.Model)

	view := m.View()
	if strings.Contains(view, "stale") {
		t.Fatalf("expected stale response to be ignored after cancel, got:\n%s", view)
	}
	if !strings.Contains(view, "Request cancelled") {
		t.Fatalf("expected Request cancelled message, got:\n%s", view)
	}
}

func TestNetworkAndTimeoutErrorsRenderInline(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "orders.json", ordersJSON("https://orders.example.com"))

	exec := &stubExecutor{
		fn: func(_ context.Context, req core.Request) (core.Response, error) {
			return core.Response{}, &core.RequestError{
				Kind:   core.ErrKindTimeout,
				Method: req.Method,
				URL:    req.URL,
				Err:    errors.New("context deadline exceeded"),
			}
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(exec),
	)
	m = initLoadedModel(t, m, 120, 36)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	for _, msg := range runBatchCmds(cmd) {
		next, _ = m.Update(msg)
		m = next.(tui.Model)
	}

	view := m.View()
	for _, want := range []string{"[ERROR: timeout]", "context deadline exceeded", "[error]"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected error view to contain %q, got:\n%s", want, view)
		}
	}
}

func TestIndependentPaneScrollingAndHelpBar(t *testing.T) {
	var bodyLines strings.Builder
	bodyLines.WriteString("{")
	for i := 0; i < 40; i++ {
		if i > 0 {
			bodyLines.WriteString(",")
		}
		fmt.Fprintf(&bodyLines, `"field_%02d":"value_%02d"`, i, i)
	}
	bodyLines.WriteString("}")

	dir := t.TempDir()
	writeTestFile(t, dir, "big.json", fmt.Sprintf(`{
  "openapi": "3.0.3",
  "info": {"title": "Big", "version": "1.0.0"},
  "servers": [{"url": "https://api.example.com"}],
  "paths": {
    "/big": {
      "post": {
        "operationId": "sendBig",
        "requestBody": {
          "content": {
            "application/json": {
              "example": %s
            }
          }
        }
      }
    }
  }
}`, bodyLines.String()))

	exec := &stubExecutor{
		fn: func(_ context.Context, _ core.Request) (core.Response, error) {
			return core.Response{
				StatusCode: 200,
				Status:     "200 OK",
				RawBody:    bodyLines.String(),
			}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(exec),
	)
	m = initLoadedModel(t, m, 120, 22)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	for _, msg := range runBatchCmds(cmd) {
		next, _ = m.Update(msg)
		m = next.(tui.Model)
	}

	// Focus Request pane and scroll down
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	m = next.(tui.Model)
	if m.Focus() != tui.PaneRequest {
		t.Fatalf("expected PaneRequest focus, got %v", m.Focus())
	}
	for range 5 {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = next.(tui.Model)
	}
	if m.RequestScrollOffset() == 0 {
		t.Fatalf("expected request pane to scroll")
	}
	if m.ResponseScrollOffset() != 0 {
		t.Fatalf("expected response pane scroll to remain 0, got %d", m.ResponseScrollOffset())
	}

	// Focus Response pane and scroll down
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
	m = next.(tui.Model)
	for range 5 {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = next.(tui.Model)
	}
	if m.ResponseScrollOffset() == 0 {
		t.Fatalf("expected response pane to scroll")
	}

	// Toggle full help with '?'
	before := m.View()
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	m = next.(tui.Model)
	after := m.View()
	if before == after {
		t.Fatalf("expected '?' to toggle help bar")
	}
}

func TestResponsiveLayoutAndResize(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "orders.json", ordersJSON("https://orders.example.com"))

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 120, 32)
	if m.LayoutMode() != tui.LayoutSideBySide {
		t.Fatalf("expected LayoutSideBySide at 120x32")
	}

	for _, sz := range []struct {
		w, h int
		mode tui.LayoutMode
	}{
		{80, 24, tui.LayoutStacked},
		{60, 24, tui.LayoutStacked},
		{30, 10, tui.LayoutTooSmall},
	} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		m = next.(tui.Model)
		if m.LayoutMode() != sz.mode {
			t.Fatalf("expected mode %v at %dx%d, got %v", sz.mode, sz.w, sz.h, m.LayoutMode())
		}
		view := m.View()
		if sz.mode == tui.LayoutTooSmall && !strings.Contains(view, "terminal too small") {
			t.Fatalf("expected too-small notice, got:\n%s", view)
		}
		if sz.mode != tui.LayoutTooSmall && lipgloss.Height(view) > sz.h+2 {
			t.Fatalf("rendered height %d exceeded terminal height %d", lipgloss.Height(view), sz.h)
		}
	}
}

func TestReloadSpecsMsgRefreshesAndSelectsOperation(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "orders.json", ordersJSON("https://orders.example.com"))

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 120, 32)

	// Add a second document on disk and trigger ReloadSpecsMsg selecting createPet
	writeTestFile(t, dir, "petstore.yaml", petstoreYAML("https://api.example.com"))

	next, cmd := m.Update(tui.ReloadSpecsMsg{SelectSpecName: "createPet"})
	m = next.(tui.Model)
	if cmd == nil {
		t.Fatalf("expected reload command")
	}
	for _, msg := range runBatchCmds(cmd) {
		next, _ = m.Update(msg)
		m = next.(tui.Model)
	}

	selected, ok := m.SelectedOperation()
	if !ok || selected.Operation.OperationID != "createPet" {
		t.Fatalf("expected createPet selected after reload, got %+v (ok=%v)", selected, ok)
	}
}

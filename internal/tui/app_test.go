package tui_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type stubStore struct {
	specs []core.Spec
	err   error
}

func (s *stubStore) Load(path string) (core.Request, error) {
	return core.Request{}, core.ErrSpecNotFound
}

func (s *stubStore) Save(path string, req core.Request) (string, error) {
	return path, nil
}

func (s *stubStore) List(dir string) ([]core.Spec, error) {
	if s.err != nil {
		return nil, s.err
	}
	out := make([]core.Spec, len(s.specs))
	copy(out, s.specs)
	return out, nil
}

func (s *stubStore) FindByName(dir, name string) (core.Spec, error) {
	for _, spec := range s.specs {
		if spec.SpecName == name {
			return spec, nil
		}
	}
	return core.Spec{}, core.ErrSpecNotFound
}

type stubExecutor struct {
	fn func(ctx context.Context, req core.Request) (core.Response, error)
}

func (e *stubExecutor) Execute(ctx context.Context, req core.Request) (core.Response, error) {
	if e.fn != nil {
		return e.fn(ctx, req)
	}
	return core.Response{}, nil
}

func makeTestSpec(t *testing.T, filename string, req core.Request) core.Spec {
	t.Helper()
	spec, err := core.CreateSpec(req, filename)
	if err != nil {
		t.Fatalf("CreateSpec(%s): %v", filename, err)
	}
	return spec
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

func TestSideBySideDisplaysSpecListRequestAndResponse(t *testing.T) {
	specs := []core.Spec{
		makeTestSpec(t, "create-user.json", core.Request{
			Name:    "create-user",
			Method:  "POST",
			URL:     "http://localhost:8080/users",
			Headers: map[string]string{"Content-Type": "application/json", "X-Trace": "abc"},
			Body:    map[string]any{"name": "Ada", "role": "engineer"},
		}),
		makeTestSpec(t, "list-users.json", core.Request{
			Name:   "list-users",
			Method: "GET",
			URL:    "http://localhost:8080/users",
		}),
	}

	exec := &stubExecutor{
		fn: func(ctx context.Context, req core.Request) (core.Response, error) {
			return core.Response{
				StatusCode:  201,
				Status:      "201 Created",
				Headers:     http.Header{"Content-Type": []string{"application/json"}, "X-Request-Id": []string{"req-42"}},
				Body:        map[string]any{"id": 99, "status": "created"},
				RawBody:     `{"id":99,"status":"created"}`,
				ContentType: "application/json",
				Duration:    42 * time.Millisecond,
			}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithStore(&stubStore{specs: specs}),
		tui.WithExecutor(exec),
		tui.WithSpecsDir("./specs"),
	)
	m = initLoadedModel(t, m, 120, 32)

	if m.LayoutMode() != tui.LayoutSideBySide {
		t.Fatalf("expected LayoutSideBySide at 120x32, got %v", m.LayoutMode())
	}

	view := m.View()
	for _, want := range []string{"create-user", "list-users", "POST", "http://localhost:8080/users", "X-Trace", `"Ada"`} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected view to contain %q, got:\n%s", want, view)
		}
	}

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	if !m.InFlight() {
		t.Fatal("expected request to be in-flight after enter")
	}

	for _, msg := range runBatchCmds(cmd) {
		if _, ok := msg.(tui.RequestCompletedMsg); ok {
			next, _ = m.Update(msg)
			m = next.(tui.Model)
		}
	}

	if m.InFlight() {
		t.Fatal("expected request to finish after RequestCompletedMsg")
	}

	afterView := m.View()
	for _, want := range []string{"201 Created", "42 ms", "X-Request-Id", "req-42", `"created"`} {
		if !strings.Contains(afterView, want) {
			t.Fatalf("expected response view to contain %q, got:\n%s", want, afterView)
		}
	}

	if w := lipgloss.Width(afterView); w > 120 {
		t.Fatalf("expected rendered width <= 120, got %d", w)
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(tui.Model)
	sel, ok := m.SelectedSpec()
	if !ok || sel.SpecName != "list-users" {
		t.Fatalf("expected selected spec list-users after down, got %+v (ok=%v)", sel, ok)
	}
}

func TestAsyncSendShowsSpinnerAllowsNavigationAndCancel(t *testing.T) {
	specs := []core.Spec{
		makeTestSpec(t, "slow.json", core.Request{Name: "slow-call", Method: "GET", URL: "http://localhost/slow"}),
		makeTestSpec(t, "fast.json", core.Request{Name: "fast-call", Method: "GET", URL: "http://localhost/fast"}),
	}

	started := make(chan struct{})
	cancelled := make(chan struct{})
	exec := &stubExecutor{
		fn: func(ctx context.Context, req core.Request) (core.Response, error) {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return core.Response{}, ctx.Err()
		},
	}

	m := tui.NewModelWith(
		tui.WithStore(&stubStore{specs: specs}),
		tui.WithExecutor(exec),
	)
	m = initLoadedModel(t, m, 120, 32)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = next.(tui.Model)
	if !m.InFlight() {
		t.Fatal("expected in-flight state after pressing r")
	}
	if !strings.Contains(m.View(), "Sending") {
		t.Fatalf("expected sending spinner state in view, got:\n%s", m.View())
	}

	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) < 2 {
		t.Fatalf("expected batch with spinner tick and exec cmd, got %T", cmd)
	}

	doneMsgCh := make(chan tea.Msg, 1)
	go func() {
		doneMsgCh <- batch[1]()
	}()

	<-started

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(tui.Model)
	if sel, ok := m.SelectedSpec(); !ok || sel.SpecName != "fast-call" {
		t.Fatalf("expected navigation to remain responsive while in-flight, got %+v", sel)
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(tui.Model)
	if m.InFlight() {
		t.Fatal("expected esc to clear in-flight state")
	}

	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected executor context to be cancelled on esc")
	}

	cancelMsg := <-doneMsgCh
	if _, ok := cancelMsg.(tui.RequestCancelledMsg); !ok {
		t.Fatalf("expected RequestCancelledMsg after context cancel, got %T", cancelMsg)
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = next.(tui.Model)
	if !strings.Contains(m.View(), "Request cancelled") {
		t.Fatalf("expected cancelled state on slow-call response pane, got:\n%s", m.View())
	}
}

func TestIndependentPaneScrollingAndHelpBar(t *testing.T) {
	reqHeaders := map[string]string{}
	respHeaders := http.Header{}
	reqBody := map[string]any{}
	respBody := map[string]any{}
	for i := 0; i < 30; i++ {
		reqHeaders[fmt.Sprintf("X-Req-Header-%02d", i)] = fmt.Sprintf("req-val-%02d", i)
		respHeaders.Set(fmt.Sprintf("X-Resp-Header-%02d", i), fmt.Sprintf("resp-val-%02d", i))
		reqBody[fmt.Sprintf("req_field_%02d", i)] = fmt.Sprintf("value-%02d", i)
		respBody[fmt.Sprintf("resp_field_%02d", i)] = fmt.Sprintf("value-%02d", i)
	}

	spec := makeTestSpec(t, "large.json", core.Request{
		Name:    "large-payload",
		Method:  "POST",
		URL:     "http://localhost/large",
		Headers: reqHeaders,
		Body:    reqBody,
	})
	exec := &stubExecutor{
		fn: func(ctx context.Context, req core.Request) (core.Response, error) {
			return core.Response{
				StatusCode: 200,
				Status:     "200 OK",
				Headers:    respHeaders,
				Body:       respBody,
				Duration:   15 * time.Millisecond,
			}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithStore(&stubStore{specs: []core.Spec{spec}}),
		tui.WithExecutor(exec),
	)
	m = initLoadedModel(t, m, 120, 22)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	for _, msg := range runBatchCmds(cmd) {
		if _, ok := msg.(tui.RequestCompletedMsg); ok {
			next, _ = m.Update(msg)
			m = next.(tui.Model)
		}
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(tui.Model)
	if m.Focus() != tui.PaneRequest {
		t.Fatalf("expected focus PaneRequest after tab, got %v", m.Focus())
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = next.(tui.Model)
	reqOffset := m.RequestScrollOffset()
	if reqOffset == 0 {
		t.Fatal("expected request pane to scroll down on pgdown")
	}
	if m.ResponseScrollOffset() != 0 {
		t.Fatalf("expected response pane scroll offset to remain 0, got %d", m.ResponseScrollOffset())
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(tui.Model)
	if m.Focus() != tui.PaneResponse {
		t.Fatalf("expected focus PaneResponse after second tab, got %v", m.Focus())
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	m = next.(tui.Model)
	if m.ResponseScrollOffset() == 0 {
		t.Fatal("expected response pane to scroll down independently")
	}
	if m.RequestScrollOffset() != reqOffset {
		t.Fatalf("expected request pane scroll offset to stay %d, got %d", reqOffset, m.RequestScrollOffset())
	}

	view := m.View()
	if !strings.Contains(view, "send") || !strings.Contains(view, "quit") {
		t.Fatalf("expected keybinding help bar in view, got:\n%s", view)
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	m = next.(tui.Model)
	if !strings.Contains(m.View(), "reload") {
		t.Fatalf("expected expanded help bar after '?', got:\n%s", m.View())
	}
}

func TestResponsiveLayoutAndResize(t *testing.T) {
	spec := makeTestSpec(t, "health.json", core.Request{
		Name:   "health",
		Method: "GET",
		URL:    "http://localhost:8080/health",
	})

	m := tui.NewModelWith(tui.WithStore(&stubStore{specs: []core.Spec{spec}}))
	m = initLoadedModel(t, m, 120, 32)

	cases := []struct {
		name     string
		width    int
		height   int
		wantMode tui.LayoutMode
	}{
		{name: "wide side-by-side", width: 120, height: 32, wantMode: tui.LayoutSideBySide},
		{name: "standard stacked", width: 80, height: 24, wantMode: tui.LayoutStacked},
		{name: "narrow stacked", width: 60, height: 24, wantMode: tui.LayoutStacked},
		{name: "too small", width: 30, height: 10, wantMode: tui.LayoutTooSmall},
		{name: "recover wide", width: 110, height: 28, wantMode: tui.LayoutSideBySide},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next, _ := m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m = next.(tui.Model)
			if m.LayoutMode() != tc.wantMode {
				t.Fatalf("size %dx%d: expected mode %v, got %v", tc.width, tc.height, tc.wantMode, m.LayoutMode())
			}

			view := m.View()
			if strings.TrimSpace(view) == "" {
				t.Fatalf("size %dx%d: expected non-empty view", tc.width, tc.height)
			}

			if tc.wantMode == tui.LayoutTooSmall {
				if !strings.Contains(view, "terminal too small") {
					t.Fatalf("expected too-small message, got %q", view)
				}
				return
			}

			for _, pane := range []string{"1 Specs", "2 Request", "3 Response"} {
				if !strings.Contains(view, pane) {
					t.Fatalf("size %dx%d: expected pane %q in view", tc.width, tc.height, pane)
				}
			}
			if w := lipgloss.Width(view); w > tc.width {
				t.Fatalf("size %dx%d: rendered width %d exceeds terminal width", tc.width, tc.height, w)
			}
		})
	}
}

func TestEmptyDirectoryAndStoreError(t *testing.T) {
	t.Run("empty directory", func(t *testing.T) {
		m := tui.NewModelWith(
			tui.WithStore(&stubStore{specs: []core.Spec{}}),
			tui.WithSpecsDir("./empty"),
		)
		m = initLoadedModel(t, m, 100, 28)

		view := m.View()
		if !strings.Contains(view, "No rio specs found") {
			t.Fatalf("expected empty state message, got:\n%s", view)
		}

		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = next.(tui.Model)
		if cmd != nil || m.InFlight() {
			t.Fatal("expected enter on empty spec list to be a no-op")
		}
	})

	t.Run("store error", func(t *testing.T) {
		m := tui.NewModelWith(
			tui.WithStore(&stubStore{err: errors.New("permission denied")}),
			tui.WithSpecsDir("./restricted"),
		)
		m = initLoadedModel(t, m, 100, 28)

		view := m.View()
		if !strings.Contains(view, "permission denied") {
			t.Fatalf("expected store error inline, got:\n%s", view)
		}
	})
}

func TestNetworkAndTimeoutErrorsRenderInline(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantText string
	}{
		{
			name: "network error",
			err: &core.RequestError{
				Kind:   core.ErrKindNetwork,
				Method: "GET",
				URL:    "http://127.0.0.1:1/fail",
				Err:    errors.New("connection refused"),
			},
			wantText: "[ERROR: network]",
		},
		{
			name: "timeout error",
			err: &core.RequestError{
				Kind:   core.ErrKindTimeout,
				Method: "GET",
				URL:    "http://127.0.0.1:1/slow",
				Err:    context.DeadlineExceeded,
			},
			wantText: "[ERROR: timeout]",
		},
		{
			name: "nil wrapped error",
			err: &core.RequestError{
				Kind:   core.ErrKindNetwork,
				Method: "GET",
				URL:    "http://127.0.0.1:1/nil",
			},
			wantText: "[ERROR: network]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := makeTestSpec(t, "err.json", core.Request{
				Name:   "err-spec",
				Method: "GET",
				URL:    "http://127.0.0.1:1/test",
			})
			exec := &stubExecutor{
				fn: func(ctx context.Context, req core.Request) (core.Response, error) {
					return core.Response{}, tc.err
				},
			}

			m := tui.NewModelWith(
				tui.WithStore(&stubStore{specs: []core.Spec{spec}}),
				tui.WithExecutor(exec),
			)
			m = initLoadedModel(t, m, 120, 30)

			next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			m = next.(tui.Model)
			for _, msg := range runBatchCmds(cmd) {
				if _, ok := msg.(tui.RequestCompletedMsg); ok {
					next, _ = m.Update(msg)
					m = next.(tui.Model)
				}
			}

			view := m.View()
			if !strings.Contains(view, tc.wantText) {
				t.Fatalf("expected inline error %q in view, got:\n%s", tc.wantText, view)
			}
		})
	}
}

func TestReloadSpecsMsgRefreshesAndSelectsSpec(t *testing.T) {
	store := &stubStore{
		specs: []core.Spec{
			makeTestSpec(t, "first.json", core.Request{Name: "first", Method: "GET", URL: "http://localhost/1"}),
		},
	}
	m := tui.NewModelWith(tui.WithStore(store))
	m = initLoadedModel(t, m, 120, 30)

	store.specs = append(store.specs, makeTestSpec(t, "created.json", core.Request{
		Name:   "created-spec",
		Method: "POST",
		URL:    "http://localhost/created",
	}))

	next, cmd := m.Update(tui.ReloadSpecsMsg{SelectSpecName: "created-spec"})
	m = next.(tui.Model)
	for _, msg := range runBatchCmds(cmd) {
		next, _ = m.Update(msg)
		m = next.(tui.Model)
	}

	sel, ok := m.SelectedSpec()
	if !ok || sel.SpecName != "created-spec" {
		t.Fatalf("expected created-spec to be selected after ReloadSpecsMsg, got %+v", sel)
	}
	if !strings.Contains(m.View(), "http://localhost/created") {
		t.Fatalf("expected request pane to reflect newly selected spec, got:\n%s", m.View())
	}
}

func TestCancelInvalidatesStaleCompletionMsg(t *testing.T) {
	spec := makeTestSpec(t, "race.json", core.Request{
		Name:   "race-call",
		Method: "GET",
		URL:    "http://localhost/race",
	})

	exec := &stubExecutor{
		fn: func(ctx context.Context, req core.Request) (core.Response, error) {
			return core.Response{
				StatusCode: 200,
				Status:     "200 OK",
				RawBody:    `{"stale":true}`,
				Duration:   10 * time.Millisecond,
			}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithStore(&stubStore{specs: []core.Spec{spec}}),
		tui.WithExecutor(exec),
	)
	m = initLoadedModel(t, m, 120, 30)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)

	var completedMsg tui.RequestCompletedMsg
	found := false
	for _, msg := range runBatchCmds(cmd) {
		if cm, ok := msg.(tui.RequestCompletedMsg); ok {
			completedMsg = cm
			found = true
		}
	}
	if !found {
		t.Fatal("expected RequestCompletedMsg from send command")
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(tui.Model)

	next, _ = m.Update(completedMsg)
	m = next.(tui.Model)

	view := m.View()
	if !strings.Contains(view, "Request cancelled") {
		t.Fatalf("expected cancelled state to remain after stale completion, got:\n%s", view)
	}
	if strings.Contains(view, "stale") {
		t.Fatalf("expected stale response body to be ignored, got:\n%s", view)
	}
}

func TestWithTimeoutConfiguresDefaultExecutor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	spec := makeTestSpec(t, "timeout.json", core.Request{
		Name:   "timeout-spec",
		Method: "GET",
		URL:    srv.URL,
	})

	m := tui.NewModelWith(
		tui.WithStore(&stubStore{specs: []core.Spec{spec}}),
		tui.WithTimeout(40*time.Millisecond),
	)
	m = initLoadedModel(t, m, 120, 30)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(tui.Model)
	for _, msg := range runBatchCmds(cmd) {
		if _, ok := msg.(tui.RequestCompletedMsg); ok {
			next, _ = m.Update(msg)
			m = next.(tui.Model)
		}
	}

	view := m.View()
	if !strings.Contains(view, "[ERROR: timeout]") {
		t.Fatalf("expected timeout error from default executor with WithTimeout, got:\n%s", view)
	}
}

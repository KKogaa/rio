package tui_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/tui"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

type stubContractDetector struct {
	fn func(ctx context.Context, source, target, harness string) (contracts.DetectResult, error)
}

func (s *stubContractDetector) Detect(ctx context.Context, source, target, harness string) (contracts.DetectResult, error) {
	if s.fn != nil {
		return s.fn(ctx, source, target, harness)
	}
	return contracts.DetectResult{}, nil
}

func pressKey(m tui.Model, keyStr string) (tui.Model, tea.Cmd) {
	var msg tea.KeyMsg
	switch keyStr {
	case "enter":
		msg = tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	case "ctrl+c":
		msg = tea.KeyMsg{Type: tea.KeyCtrlC}
	case "backspace":
		msg = tea.KeyMsg{Type: tea.KeyBackspace}
	case "up":
		msg = tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		msg = tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		msg = tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		msg = tea.KeyMsg{Type: tea.KeyRight}
	case " ":
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(keyStr)}
	}
	next, cmd := m.Update(msg)
	return next.(tui.Model), cmd
}

func drainCmd(m tui.Model, cmd tea.Cmd) (tui.Model, []tea.Cmd) {
	if cmd == nil {
		return m, nil
	}
	var followUps []tea.Cmd
	for _, msg := range runBatchCmds(cmd) {
		if _, isTick := msg.(spinner.TickMsg); isTick {
			continue
		}
		next, nextCmd := m.Update(msg)
		m = next.(tui.Model)
		if nextCmd != nil {
			followUps = append(followUps, nextCmd)
		}
	}
	return m, followUps
}

func TestContractsViewDetectAllSourcesWithSpinner(t *testing.T) {
	dir := t.TempDir()

	var calls []struct {
		source  string
		target  string
		harness string
	}

	detector := &stubContractDetector{
		fn: func(_ context.Context, source, target, harness string) (contracts.DetectResult, error) {
			calls = append(calls, struct {
				source  string
				target  string
				harness string
			}{source: source, target: target, harness: harness})
			return contracts.DetectResult{
				Endpoints: []contracts.Endpoint{
					{Method: "GET", Path: "/pets", OperationID: "listPets", Source: contracts.SourceOpenAPI},
					{Method: "POST", Path: "/pets", OperationID: "createPet", Source: contracts.SourceOpenAPI},
				},
			}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithContractDetector(detector),
	)
	m = initLoadedModel(t, m, 120, 32)

	m, _ = pressKey(m, "c")
	if !m.ContractsOpen() {
		t.Fatal("expected Contracts view to open on 'c'")
	}

	m, cmd := pressKey(m, "d")
	if !m.ContractsBusy() {
		t.Fatal("expected Contracts view to be busy while detecting local files")
	}
	if cmd == nil {
		t.Fatal("expected async tea.Cmd for detection")
	}
	busyView := m.View()
	if !strings.Contains(busyView, "Detecting endpoints from local files") {
		t.Fatalf("expected spinner progress text in View(), got:\n%s", busyView)
	}

	m, _ = drainCmd(m, cmd)
	if m.ContractsBusy() {
		t.Fatal("expected Contracts view to be idle after detection finishes")
	}
	if len(m.DetectedEndpoints()) != 2 {
		t.Fatalf("expected 2 detected endpoints, got %d", len(m.DetectedEndpoints()))
	}

	m, _ = pressKey(m, "2")
	m, _ = pressKey(m, "u")
	m = typeText(m, "http://127.0.0.1:8080")
	m, cmd = pressKey(m, "enter")
	if !m.ContractsBusy() {
		t.Fatal("expected Contracts view to be busy while probing live URL")
	}
	m, _ = drainCmd(m, cmd)

	m, _ = pressKey(m, "3")
	m, _ = pressKey(m, "]")
	if got := m.ActiveHarness(); got != "copilot" {
		t.Fatalf("expected active harness copilot, got %q", got)
	}
	m, cmd = pressKey(m, "d")
	if !m.ContractsBusy() {
		t.Fatal("expected Contracts view to be busy while scanning source code")
	}
	m, _ = drainCmd(m, cmd)

	if len(calls) != 3 {
		t.Fatalf("expected 3 detect calls, got %d", len(calls))
	}
	if calls[0].source != contracts.SourceFiles || calls[0].target != dir {
		t.Errorf("call 0 = %+v, want files/%s", calls[0], dir)
	}
	if calls[1].source != contracts.SourceLive || calls[1].target != "http://127.0.0.1:8080" {
		t.Errorf("call 1 = %+v, want live/http://127.0.0.1:8080", calls[1])
	}
	if calls[2].source != contracts.SourceCode || calls[2].target != dir || calls[2].harness != "copilot" {
		t.Errorf("call 2 = %+v, want code/%s/copilot", calls[2], dir)
	}
}

func TestContractsViewRealRegistryLocalAndLive(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "openapi.yaml", petstoreYAML("http://127.0.0.1:9999"))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi.json" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(ordersJSON("http://127.0.0.1:9999")))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 120, 32)
	m, _ = pressKey(m, "c")

	m, cmd := pressKey(m, "d")
	m, _ = drainCmd(m, cmd)
	if len(m.DetectedEndpoints()) != 2 {
		t.Fatalf("expected 2 endpoints from local OpenAPI file, got %d (err=%q)", len(m.DetectedEndpoints()), m.ContractsError())
	}

	m, _ = pressKey(m, "2")
	m, _ = pressKey(m, "u")
	m = typeText(m, srv.URL)
	m, cmd = pressKey(m, "enter")
	m, _ = drainCmd(m, cmd)
	if m.ContractsError() != "" {
		t.Fatalf("unexpected live detect error: %s", m.ContractsError())
	}
	if len(m.DetectedEndpoints()) == 0 {
		t.Fatal("expected endpoints from live httptest server")
	}
}

func TestContractsViewErrorStatesAndRecovery(t *testing.T) {
	dir := t.TempDir()

	attempt := 0
	detector := &stubContractDetector{
		fn: func(_ context.Context, source, target, _ string) (contracts.DetectResult, error) {
			attempt++
			switch attempt {
			case 1:
				return contracts.DetectResult{Endpoints: []contracts.Endpoint{}}, nil
			case 2:
				return contracts.DetectResult{}, errors.New("dial tcp 127.0.0.1:1: connection refused")
			default:
				return contracts.DetectResult{
					Endpoints: []contracts.Endpoint{
						{Method: "GET", Path: "/health", OperationID: "healthCheck", Source: contracts.SourceLiveDoc},
					},
				}, nil
			}
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithContractDetector(detector),
	)
	m = initLoadedModel(t, m, 100, 28)
	m, _ = pressKey(m, "c")

	m, cmd := pressKey(m, "d")
	m, _ = drainCmd(m, cmd)
	if !strings.Contains(m.ContractsError(), "No endpoints detected") {
		t.Fatalf("expected zero-endpoints error, got %q", m.ContractsError())
	}
	if !strings.Contains(m.View(), "No endpoints detected") {
		t.Fatalf("expected inline error in View(), got:\n%s", m.View())
	}

	m, _ = pressKey(m, "2")
	m, _ = pressKey(m, "u")
	m = typeText(m, "http://127.0.0.1:1")
	m, cmd = pressKey(m, "enter")
	m, _ = drainCmd(m, cmd)
	if !strings.Contains(m.ContractsError(), "connection refused") {
		t.Fatalf("expected unreachable URL error, got %q", m.ContractsError())
	}

	m, cmd = pressKey(m, "d")
	m, _ = drainCmd(m, cmd)
	if m.ContractsError() != "" {
		t.Fatalf("expected error cleared after retry, got %q", m.ContractsError())
	}
	if len(m.DetectedEndpoints()) != 1 {
		t.Fatalf("expected 1 endpoint after retry, got %d", len(m.DetectedEndpoints()))
	}

	m, _ = pressKey(m, "esc")
	if m.ContractsOpen() {
		t.Fatal("expected esc to close Contracts view")
	}
}

func TestContractsViewCancelDetectionMidRun(t *testing.T) {
	dir := t.TempDir()
	cancelledCh := make(chan struct{}, 1)

	detector := &stubContractDetector{
		fn: func(ctx context.Context, _, _, _ string) (contracts.DetectResult, error) {
			<-ctx.Done()
			cancelledCh <- struct{}{}
			return contracts.DetectResult{}, ctx.Err()
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithContractDetector(detector),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 100, 28)
	m, _ = pressKey(m, "c")

	m, cmd := pressKey(m, "d")
	if !m.ContractsBusy() {
		t.Fatal("expected busy state during detection")
	}

	doneMsg := make(chan tea.Msg, 1)
	go func() {
		for _, msg := range runBatchCmds(cmd) {
			if _, isTick := msg.(spinner.TickMsg); !isTick {
				doneMsg <- msg
				return
			}
		}
	}()

	m, _ = pressKey(m, "esc")
	if m.ContractsBusy() {
		t.Fatal("expected esc to clear busy state immediately")
	}
	if !strings.Contains(m.ContractsError(), "cancelled") {
		t.Fatalf("expected cancelled inline state, got %q", m.ContractsError())
	}

	select {
	case <-cancelledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for detector context cancellation")
	}

	late := <-doneMsg
	next, _ := m.Update(late)
	m = next.(tui.Model)
	if !m.ContractsOpen() {
		t.Fatal("expected Contracts view to remain open after cancel")
	}
}

func TestContractsViewHarnessSelectionAndResponsiveSizes(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Harnesses["custom-agent"] = config.HarnessEntry{
		Command: "custom-bin",
		Args:    []string{"-p", "{{prompt}}"},
	}

	m := tui.NewModelWith(
		tui.WithConfig(cfg),
		tui.WithSpecsDir(dir),
	)
	m = initLoadedModel(t, m, 120, 32)
	m, _ = pressKey(m, "c")

	if got := m.ActiveHarness(); got != "claude" {
		t.Fatalf("expected default harness claude, got %q", got)
	}

	seen := map[string]bool{m.ActiveHarness(): true}
	for range 6 {
		m, _ = pressKey(m, "]")
		seen[m.ActiveHarness()] = true
	}
	for _, want := range []string{"claude", "copilot", "opencode", "codex", "agy", "custom-agent"} {
		if !seen[want] {
			t.Errorf("expected harness %q in cycle, saw %v", want, seen)
		}
	}

	sizes := [][2]int{{120, 32}, {80, 24}, {60, 20}, {36, 12}, {20, 8}}
	for _, sz := range sizes {
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m = next.(tui.Model)
		view := m.View()
		if view == "" {
			t.Fatalf("empty View() at size %dx%d", sz[0], sz[1])
		}
		if sz[0] < tui.MinTerminalWidth && !strings.Contains(view, "terminal too small") {
			t.Fatalf("expected terminal too small at %dx%d, got:\n%s", sz[0], sz[1], view)
		}
	}
}

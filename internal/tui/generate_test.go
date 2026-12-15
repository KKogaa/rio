package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/generator"
	"github.com/KKogaa/rio/internal/tui"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

type stubCaseGenerator struct {
	fn func(ctx context.Context, harness string, req generator.GenerateRequest, onEvent func(agent.Event)) (generator.GenerateResult, error)
}

func (s *stubCaseGenerator) Generate(ctx context.Context, harness string, req generator.GenerateRequest, onEvent func(agent.Event)) (generator.GenerateResult, error) {
	if s.fn != nil {
		return s.fn(ctx, harness, req, onEvent)
	}
	return generator.GenerateResult{}, nil
}

type fakeAgentRunner struct {
	output string
}

func (f *fakeAgentRunner) Run(_ context.Context, _ string) (agent.RunResult, error) {
	return agent.RunResult{Output: f.output, ExitCode: 0}, nil
}

func TestGenerateFlowEndToEndSideBySideExecution(t *testing.T) {
	dir := t.TempDir()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/pets" {
			http.NotFound(w, r)
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      101,
			"created": payload["name"],
		})
	}))
	defer srv.Close()

	contractPath := writeTestFile(t, dir, "openapi.yaml", petstoreYAML(srv.URL))

	var capturedHarness string
	var capturedReq generator.GenerateRequest

	agentJSON := `{
		"cases": [
			{
				"operation": "createPet",
				"name": "happy-fox",
				"headers": {"Content-Type": "application/json"},
				"body": {"name": "Kitsune", "species": "fox"}
			}
		]
	}`

	gen := &stubCaseGenerator{
		fn: func(ctx context.Context, harness string, req generator.GenerateRequest, _ func(agent.Event)) (generator.GenerateResult, error) {
			capturedHarness = harness
			capturedReq = req
			svc := generator.NewService(&fakeAgentRunner{output: agentJSON})
			return svc.Generate(ctx, req)
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(core.NewHTTPExecutor(5*time.Second)),
		tui.WithCaseGenerator(gen),
	)
	m = initLoadedModel(t, m, 120, 32)

	m, _ = pressKey(m, "c")
	m, detectCmd := pressKey(m, "d")
	m, _ = drainCmd(m, detectCmd)
	if len(m.DetectedEndpoints()) != 2 {
		t.Fatalf("expected 2 detected endpoints, got %d", len(m.DetectedEndpoints()))
	}

	idx := slices.IndexFunc(m.DetectedEndpoints(), func(ep contracts.Endpoint) bool {
		return ep.OperationID == "createPet"
	})
	if idx < 0 {
		t.Fatal("expected createPet in detected endpoints")
	}
	for range idx {
		m, _ = pressKey(m, "down")
	}
	m, _ = pressKey(m, " ")
	if len(m.SelectedContractEndpoints()) != 1 {
		t.Fatalf("expected 1 selected endpoint, got %d", len(m.SelectedContractEndpoints()))
	}

	m, _ = pressKey(m, "]")
	m, _ = pressKey(m, "]")
	if got := m.ActiveHarness(); got != "opencode" {
		t.Fatalf("expected active harness opencode, got %q", got)
	}

	m, genCmd := pressKey(m, "g")
	if !m.ContractsBusy() {
		t.Fatal("expected busy state during async generation")
	}
	if !strings.Contains(m.View(), "Generating test cases for 1 endpoint(s) via opencode") {
		t.Fatalf("expected generation spinner text in View(), got:\n%s", m.View())
	}

	m, followUps := drainCmd(m, genCmd)
	if m.ContractsOpen() {
		t.Fatalf("expected Contracts view to close after generation (err=%q)", m.ContractsError())
	}
	if capturedHarness != "opencode" {
		t.Errorf("generator harness = %q, want opencode", capturedHarness)
	}
	if capturedReq.ContractPath != contractPath {
		t.Errorf("generator ContractPath = %q, want %q", capturedReq.ContractPath, contractPath)
	}
	if len(followUps) == 0 {
		t.Fatal("expected ReloadSpecsCmd follow-up after generation")
	}
	for _, cmd := range followUps {
		m, _ = drainCmd(m, cmd)
	}

	op, ok := m.SelectedOperation()
	if !ok {
		t.Fatal("expected an operation to be selected after reload")
	}
	if op.Operation.Path != "/pets" || strings.ToUpper(op.Operation.Method) != "POST" {
		t.Fatalf("selected operation = %s %s, want POST /pets", op.Operation.Method, op.Operation.Path)
	}
	if got := m.SelectedExample(); got != "happy-fox" {
		t.Fatalf("selected example = %q, want happy-fox", got)
	}

	m, sendCmd := pressKey(m, "enter")
	m, _ = drainCmd(m, sendCmd)

	if m.LayoutMode() != tui.LayoutSideBySide {
		t.Fatalf("expected side-by-side layout at 120x32, got %v", m.LayoutMode())
	}
	view := m.View()
	if !strings.Contains(view, "Kitsune") {
		t.Fatalf("expected request payload 'Kitsune' in side-by-side View(), got:\n%s", view)
	}
	if !strings.Contains(view, "201") || !strings.Contains(view, "101") {
		t.Fatalf("expected response output (201 / 101) in side-by-side View(), got:\n%s", view)
	}
}

func TestGenerateRequiresSelectionAndRecoversFromHarnessFailure(t *testing.T) {
	dir := t.TempDir()

	detector := &stubContractDetector{
		fn: func(_ context.Context, _, _, _ string) (contracts.DetectResult, error) {
			return contracts.DetectResult{
				Endpoints: []contracts.Endpoint{
					{Method: "GET", Path: "/items", OperationID: "listItems", BaseURL: "http://127.0.0.1:8080", Source: contracts.SourceLiveDoc},
				},
			}, nil
		},
	}

	var triedHarnesses []string
	var lastOutputPath string
	gen := &stubCaseGenerator{
		fn: func(_ context.Context, harness string, req generator.GenerateRequest, _ func(agent.Event)) (generator.GenerateResult, error) {
			triedHarnesses = append(triedHarnesses, harness)
			lastOutputPath = req.OutputPath
			if harness == "claude" {
				return generator.GenerateResult{}, errors.New(`agent harness "claude" binary "claude" not found on PATH`)
			}
			return generator.GenerateResult{
				Document: req.OutputPath,
				Cases: []generator.GeneratedCase{
					{Method: "GET", Path: "/items", OperationID: "listItems", Name: "default-list"},
				},
			}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithContractDetector(detector),
		tui.WithCaseGenerator(gen),
	)
	m = initLoadedModel(t, m, 120, 32)
	m, _ = pressKey(m, "c")

	m, detectCmd := pressKey(m, "d")
	m, _ = drainCmd(m, detectCmd)

	m, genCmd := pressKey(m, "g")
	if genCmd != nil {
		t.Fatal("expected nil cmd when generating with zero endpoints selected")
	}
	if !strings.Contains(m.ContractsError(), "Select at least one endpoint") {
		t.Fatalf("expected selection error, got %q", m.ContractsError())
	}

	m, _ = pressKey(m, "a")
	m, genCmd = pressKey(m, "g")
	m, _ = drainCmd(m, genCmd)
	if !m.ContractsOpen() {
		t.Fatal("expected Contracts view to stay open on harness failure")
	}
	if !strings.Contains(m.ContractsError(), "not found on PATH") {
		t.Fatalf("expected harness failure error, got %q", m.ContractsError())
	}

	m, _ = pressKey(m, "]")
	m, genCmd = pressKey(m, "g")
	m, _ = drainCmd(m, genCmd)
	if m.ContractsOpen() {
		t.Fatalf("expected Contracts view to close after retry succeeded, err=%q", m.ContractsError())
	}
	if len(triedHarnesses) != 2 || triedHarnesses[0] != "claude" || triedHarnesses[1] != "copilot" {
		t.Fatalf("tried harnesses = %v, want [claude copilot]", triedHarnesses)
	}
	if wantOut := filepath.Join(dir, "rio-cases.rio.yaml"); lastOutputPath != wantOut {
		t.Errorf("OutputPath = %q, want %q", lastOutputPath, wantOut)
	}
}

func TestGenerateCancelMidRun(t *testing.T) {
	dir := t.TempDir()
	cancelledCh := make(chan struct{}, 1)

	detector := &stubContractDetector{
		fn: func(_ context.Context, _, _, _ string) (contracts.DetectResult, error) {
			return contracts.DetectResult{
				Endpoints: []contracts.Endpoint{
					{Method: "GET", Path: "/ping", OperationID: "ping", Source: contracts.SourceLiveDoc},
				},
			}, nil
		},
	}

	gen := &stubCaseGenerator{
		fn: func(ctx context.Context, _ string, _ generator.GenerateRequest, _ func(agent.Event)) (generator.GenerateResult, error) {
			<-ctx.Done()
			cancelledCh <- struct{}{}
			return generator.GenerateResult{}, ctx.Err()
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithContractDetector(detector),
		tui.WithCaseGenerator(gen),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 100, 28)
	m, _ = pressKey(m, "c")

	m, detectCmd := pressKey(m, "d")
	m, _ = drainCmd(m, detectCmd)

	m, _ = pressKey(m, " ")
	m, genCmd := pressKey(m, "g")
	if !m.ContractsBusy() {
		t.Fatal("expected busy state during generation")
	}

	doneMsg := make(chan tea.Msg, 1)
	go func() {
		for _, msg := range runBatchCmds(genCmd) {
			if _, isTick := msg.(spinner.TickMsg); !isTick {
				doneMsg <- msg
				return
			}
		}
	}()

	m, _ = pressKey(m, "esc")
	if m.ContractsBusy() {
		t.Fatal("expected esc to cancel generation immediately")
	}
	if !strings.Contains(m.ContractsError(), "cancelled") {
		t.Fatalf("expected cancelled error text, got %q", m.ContractsError())
	}

	select {
	case <-cancelledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for generator context cancellation")
	}

	late := <-doneMsg
	next, _ := m.Update(late)
	m = next.(tui.Model)
	if !m.ContractsOpen() {
		t.Fatal("expected Contracts view to remain open after cancel")
	}
}

func TestGenerateBannerShowsLatestAgentEvent(t *testing.T) {
	dir := t.TempDir()
	detector := &stubContractDetector{
		fn: func(_ context.Context, _, _, _ string) (contracts.DetectResult, error) {
			return contracts.DetectResult{
				Endpoints: []contracts.Endpoint{{Method: "GET", Path: "/ping", OperationID: "ping", Source: contracts.SourceLiveDoc}},
			}, nil
		},
	}
	release := make(chan struct{})
	gen := &stubCaseGenerator{
		fn: func(ctx context.Context, _ string, _ generator.GenerateRequest, onEvent func(agent.Event)) (generator.GenerateResult, error) {
			onEvent(agent.Event{Kind: agent.EventToolCall, Tool: "Bash", Input: "ls"})
			<-release
			return generator.GenerateResult{}, nil
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithContractDetector(detector),
		tui.WithCaseGenerator(gen),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 140, 28)
	m, _ = pressKey(m, "c")
	m, detectCmd := pressKey(m, "d")
	m, _ = drainCmd(m, detectCmd)
	m, _ = pressKey(m, " ")
	m, genCmd := pressKey(m, "g")

	batch, ok := genCmd().(tea.BatchMsg)
	if !ok {
		t.Fatal("expected batched generate command")
	}
	msgs := make(chan tea.Msg, len(batch))
	for _, sub := range batch {
		go func() { msgs <- sub() }()
	}

	var progress tui.GenerateProgressMsg
	var completed tui.GenerateCompletedMsg
	deadline := time.After(3 * time.Second)
	for progress.Event.Kind == "" {
		select {
		case msg := <-msgs:
			if p, isProgress := msg.(tui.GenerateProgressMsg); isProgress {
				progress = p
			}
		case <-deadline:
			t.Fatal("no progress message")
		}
	}

	next, _ := m.Update(progress)
	m = next.(tui.Model)
	if !strings.Contains(m.View(), "tool Bash: ls") {
		t.Fatalf("banner missing latest event:\n%s", m.View())
	}

	next, _ = m.Update(tui.GenerateProgressMsg{OpID: progress.OpID + 100, Event: agent.Event{Kind: agent.EventText, Text: "stale-event"}})
	m = next.(tui.Model)
	if strings.Contains(m.View(), "stale-event") {
		t.Fatal("stale progress message was applied")
	}

	close(release)
	for completed.OpID == 0 {
		select {
		case msg := <-msgs:
			if c, isDone := msg.(tui.GenerateCompletedMsg); isDone {
				completed = c
			}
		case <-deadline:
			t.Fatal("no completion message")
		}
	}
	next, _ = m.Update(completed)
	m = next.(tui.Model)
	if strings.Contains(m.View(), "tool Bash: ls") {
		t.Fatalf("progress not cleared after completion:\n%s", m.View())
	}
}

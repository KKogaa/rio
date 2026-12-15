package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/generator"
	tea "github.com/charmbracelet/bubbletea"
)

const generateEventBuffer = 16

const defaultGeneratedFilename = "rio-cases.rio.yaml"

type CaseGenerator interface {
	Generate(ctx context.Context, harness string, req generator.GenerateRequest, onEvent func(agent.Event)) (generator.GenerateResult, error)
}

type GenerateProgressMsg struct {
	OpID   uint64
	Event  agent.Event
	events <-chan agent.Event
}

func waitGenerateEvent(opID uint64, events <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-events
		if !ok {
			return nil
		}
		return GenerateProgressMsg{OpID: opID, Event: ev, events: events}
	}
}

type GenerateCompletedMsg struct {
	OpID    uint64
	Harness string
	Result  generator.GenerateResult
	Err     error
}

type GenerateCancelledMsg struct {
	OpID    uint64
	Harness string
}

func WithCaseGenerator(gen CaseGenerator) Option {
	return func(m *Model) {
		if gen != nil {
			m.caseGenerator = gen
		}
	}
}

type serviceCaseGenerator struct {
	cfg     config.Config
	workDir string
}

func newServiceCaseGenerator(cfg config.Config, workDir string) *serviceCaseGenerator {
	return &serviceCaseGenerator{
		cfg:     cfg,
		workDir: workDir,
	}
}

func (g *serviceCaseGenerator) Generate(ctx context.Context, harness string, req generator.GenerateRequest, onEvent func(agent.Event)) (generator.GenerateResult, error) {
	hCfg, err := agent.ResolveHarness(g.cfg, harness)
	if err != nil {
		return generator.GenerateResult{}, err
	}
	runner := agent.NewExecRunner(hCfg, agent.RunnerOptions{WorkDir: g.workDir, OnEvent: onEvent})
	svc := generator.NewService(runner)
	return svc.Generate(ctx, req)
}

func (m Model) triggerCaseGenerate() (tea.Model, tea.Cmd) {
	selected := m.contractsView.SelectedEndpoints()
	if len(selected) == 0 {
		m.contractsView.errMsg = "Select at least one endpoint before generating."
		m.contractsView.errHint = "Press space to toggle endpoints or a to select all."
		m.contractsView.statusMsg = ""
		return m, nil
	}

	m.contractsView.Cancel()
	m.contractsView.opID++
	opID := m.contractsView.opID
	m.contractsView.phase = phaseGenerating
	m.contractsView.errMsg = ""
	m.contractsView.errHint = ""
	m.contractsView.statusMsg = ""
	m.contractsView.progress = ""

	req := buildGenerateRequest(m.specsDir, m.contractsView.source, m.contractsView.urlValue, selected)
	harness := m.contractsView.ActiveHarness()
	gen := m.caseGenerator

	ctx, cancel := context.WithTimeout(context.Background(), m.agentTimeout())
	m.contractsView.cancelOp = cancel

	events := make(chan agent.Event, generateEventBuffer)
	onEvent := func(ev agent.Event) {
		select {
		case events <- ev:
		default:
		}
	}

	genCmd := func() tea.Msg {
		defer cancel()
		defer close(events)
		res, err := gen.Generate(ctx, harness, req, onEvent)
		if err != nil && (errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
			return GenerateCancelledMsg{OpID: opID, Harness: harness}
		}
		return GenerateCompletedMsg{
			OpID:    opID,
			Harness: harness,
			Result:  res,
			Err:     err,
		}
	}

	return m, tea.Batch(m.spinner.Tick, genCmd, waitGenerateEvent(opID, events))
}

func (m Model) handleGenerateProgress(msg GenerateProgressMsg) (tea.Model, tea.Cmd) {
	if msg.OpID != m.contractsView.opID || m.contractsView.phase != phaseGenerating {
		return m, nil
	}
	m.contractsView.progress = msg.Event.Summary(0)
	return m, waitGenerateEvent(msg.OpID, msg.events)
}

func (m Model) handleGenerateCompleted(msg GenerateCompletedMsg) (tea.Model, tea.Cmd) {
	if msg.OpID != m.contractsView.opID {
		return m, nil
	}
	m.contractsView.progress = ""
	m.contractsView.cancelOp = nil
	m.contractsView.phase = phaseIdle

	if msg.Err != nil {
		m.contractsView.errMsg = msg.Err.Error()
		m.contractsView.errHint = "Press g to retry or [ / ] to switch harness."
		m.contractsView.statusMsg = ""
		return m, nil
	}

	if len(msg.Result.Cases) == 0 {
		m.contractsView.errMsg = "No test cases were generated."
		m.contractsView.errHint = "Press g to retry or [ / ] to switch harness."
		m.contractsView.statusMsg = ""
		return m, nil
	}

	selector := selectGeneratedCase(&m, msg.Result)
	m.contractsView.errMsg = ""
	m.contractsView.errHint = ""
	m.contractsView.statusMsg = ""
	m.activeView = viewWorkbench
	m.focus = PaneSpecs
	m.loadingSpecs = true
	return m, m.ReloadSpecsCmd(selector)
}

func (v *contractsView) applyGenerateCancelled(msg GenerateCancelledMsg) {
	if msg.OpID != v.opID {
		return
	}
	v.cancelOp = nil
	v.progress = ""
	v.phase = phaseIdle
	v.errMsg = "Test case generation cancelled."
	v.errHint = "Press g to retry or [ / ] to switch harness."
	v.statusMsg = ""
}

func buildGenerateRequest(specsDir string, src contractSource, liveURL string, endpoints []contracts.Endpoint) generator.GenerateRequest {
	dir := strings.TrimSpace(specsDir)
	if dir == "" {
		dir = "."
	}

	req := generator.GenerateRequest{
		Endpoints: endpoints,
	}

	if src == sourceLiveURL {
		req.BaseURL = strings.TrimSpace(liveURL)
	}

	for _, ep := range endpoints {
		if req.BaseURL == "" && strings.TrimSpace(ep.BaseURL) != "" {
			req.BaseURL = strings.TrimSpace(ep.BaseURL)
		}
		if req.ContractPath == "" && ep.Source == contracts.SourceOpenAPI && strings.TrimSpace(ep.SourceRef) != "" {
			ref := strings.TrimSpace(ep.SourceRef)
			if !filepath.IsAbs(ref) {
				ref = filepath.Join(dir, ref)
			}
			req.ContractPath = ref
		}
	}

	if req.ContractPath == "" {
		req.OutputPath = filepath.Join(dir, defaultGeneratedFilename)
	}

	return req
}

func selectGeneratedCase(m *Model, res generator.GenerateResult) string {
	first := res.Cases[0]
	method := strings.ToUpper(strings.TrimSpace(first.Method))
	opPath := strings.TrimSpace(first.Path)
	docPath := strings.TrimSpace(res.Document)

	if docPath != "" && method != "" && opPath != "" {
		docLabel := relativeDocLabel(m.specsDir, docPath)
		entryKey := docLabel + "::" + method + " " + opPath
		if strings.TrimSpace(first.Name) != "" {
			m.selectedExamples[entryKey] = first.Name
		}
		return entryKey
	}

	if strings.TrimSpace(first.OperationID) != "" {
		return first.OperationID
	}
	if method != "" && opPath != "" {
		return method + " " + opPath
	}
	if docPath != "" {
		return relativeDocLabel(m.specsDir, docPath)
	}
	return ""
}

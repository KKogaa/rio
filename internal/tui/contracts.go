package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/contracts"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type viewMode int

const (
	viewWorkbench viewMode = iota
	viewContracts
	viewWorkflows
)

type contractSource int

const (
	sourceLocalFiles contractSource = iota
	sourceLiveURL
	sourceSourceCode
)

type contractsPhase int

const (
	phaseIdle contractsPhase = iota
	phaseEditingURL
	phaseDetecting
	phaseGenerating
)

type ContractDetector interface {
	Detect(ctx context.Context, source, target, harness string) (contracts.DetectResult, error)
}

type ContractsDetectedMsg struct {
	OpID   uint64
	Source contractSource
	Target string
	Result contracts.DetectResult
	Err    error
}

type DetectCancelledMsg struct {
	OpID   uint64
	Source contractSource
}

func WithConfig(cfg config.Config) Option {
	return func(m *Model) {
		m.cfg = cfg
	}
}

func WithContractDetector(detector ContractDetector) Option {
	return func(m *Model) {
		if detector != nil {
			m.detector = detector
		}
	}
}

type registryContractDetector struct {
	cfg     config.Config
	workDir string
}

func newRegistryContractDetector(cfg config.Config, workDir string) *registryContractDetector {
	return &registryContractDetector{
		cfg:     cfg,
		workDir: workDir,
	}
}

func (d *registryContractDetector) Detect(ctx context.Context, source, target, harness string) (contracts.DetectResult, error) {
	registry := contracts.NewDefaultRegistry()
	if source == contracts.SourceCode {
		hCfg, err := agent.ResolveHarness(d.cfg, harness)
		if err != nil {
			return contracts.DetectResult{}, err
		}
		workDir := strings.TrimSpace(target)
		if workDir == "" {
			workDir = d.workDir
		}
		runner := agent.NewExecRunner(hCfg, agent.RunnerOptions{WorkDir: workDir})
		registry.Register(contracts.SourceCode, contracts.NewSourceAgentDetector(runner))
	}
	return registry.Detect(ctx, source, target)
}

type contractsView struct {
	progress   string
	source     contractSource
	phase      contractsPhase
	urlValue   string
	harnesses  []string
	harnessIdx int
	endpoints  []contracts.Endpoint
	selected   []bool
	cursor     int
	offset     int
	errMsg     string
	errHint    string
	statusMsg  string
	opID       uint64
	cancelOp   context.CancelFunc
	width      int
	height     int
}

func newContractsView(cfg config.Config) contractsView {
	resolved := agent.ResolveHarnesses(cfg)
	names := make([]string, 0, len(resolved))
	for _, h := range resolved {
		names = append(names, h.Name)
	}
	if len(names) == 0 {
		names = []string{config.DefaultConfig().DefaultHarness}
	}

	active := agent.ActiveHarnessName(cfg)
	idx := slices.Index(names, active)
	if idx < 0 {
		idx = 0
	}

	return contractsView{
		source:     sourceLocalFiles,
		phase:      phaseIdle,
		harnesses:  names,
		harnessIdx: idx,
		endpoints:  []contracts.Endpoint{},
		selected:   []bool{},
	}
}

func (v *contractsView) SetSize(width, height int) {
	v.width = width
	v.height = height
	v.clampOffset()
}

func (v contractsView) Busy() bool {
	return v.phase == phaseDetecting || v.phase == phaseGenerating
}

func (v contractsView) ActiveHarness() string {
	if len(v.harnesses) == 0 || v.harnessIdx < 0 || v.harnessIdx >= len(v.harnesses) {
		return ""
	}
	return v.harnesses[v.harnessIdx]
}

func (v contractsView) Endpoints() []contracts.Endpoint {
	return v.endpoints
}

func (v contractsView) SelectedEndpoints() []contracts.Endpoint {
	out := make([]contracts.Endpoint, 0, len(v.endpoints))
	for i, ep := range v.endpoints {
		if i < len(v.selected) && v.selected[i] {
			out = append(out, ep)
		}
	}
	return out
}

func (v contractsView) ErrorText() string {
	return v.errMsg
}

func (v *contractsView) Cancel() {
	if v.cancelOp != nil {
		v.cancelOp()
	}
	if v.Busy() {
		v.opID++
	}
	v.cancelOp = nil
	v.progress = ""
	v.phase = phaseIdle
}

func (v *contractsView) setSource(src contractSource) {
	v.source = src
	v.errMsg = ""
	v.errHint = ""
	v.statusMsg = ""
	if src != sourceLiveURL && v.phase == phaseEditingURL {
		v.phase = phaseIdle
	}
}

func (v *contractsView) cycleHarness(delta int) {
	if len(v.harnesses) <= 1 {
		return
	}
	v.harnessIdx = (v.harnessIdx + delta + len(v.harnesses)) % len(v.harnesses)
	v.errMsg = ""
	v.errHint = ""
}

func (v *contractsView) focusURLInput() tea.Cmd {
	v.source = sourceLiveURL
	v.phase = phaseEditingURL
	v.errMsg = ""
	v.errHint = ""
	v.statusMsg = ""
	return nil
}

func (v *contractsView) moveUp() {
	if v.cursor <= 0 {
		return
	}
	v.cursor--
	v.clampOffset()
}

func (v *contractsView) moveDown() {
	if v.cursor >= len(v.endpoints)-1 {
		return
	}
	v.cursor++
	v.clampOffset()
}

func (v *contractsView) toggleCurrent() {
	if len(v.endpoints) == 0 || v.cursor < 0 || v.cursor >= len(v.selected) {
		return
	}
	v.selected[v.cursor] = !v.selected[v.cursor]
	v.errMsg = ""
	v.errHint = ""
}

func (v *contractsView) toggleAll() {
	if len(v.selected) == 0 {
		return
	}
	selectAll := slices.Contains(v.selected, false)
	for i := range v.selected {
		v.selected[i] = selectAll
	}
	v.errMsg = ""
	v.errHint = ""
}

func (v *contractsView) applyDetected(msg ContractsDetectedMsg) {
	if msg.OpID != v.opID {
		return
	}
	v.cancelOp = nil
	v.phase = phaseIdle

	if msg.Err != nil {
		v.errMsg = msg.Err.Error()
		v.errHint = detectErrorHint(msg.Source)
		v.statusMsg = ""
		return
	}

	v.endpoints = slices.Clone(msg.Result.Endpoints)
	v.selected = make([]bool, len(v.endpoints))
	v.cursor = 0
	v.offset = 0

	if len(v.endpoints) == 0 {
		v.errMsg = zeroEndpointsMessage(msg.Source, msg.Result.Warnings)
		v.errHint = detectErrorHint(msg.Source)
		v.statusMsg = ""
		return
	}

	v.errMsg = ""
	v.errHint = ""
	v.statusMsg = fmt.Sprintf("Detected %d endpoint(s) from %s.", len(v.endpoints), sourceLabel(msg.Source))
}

func (v *contractsView) applyDetectCancelled(msg DetectCancelledMsg) {
	if msg.OpID != v.opID {
		return
	}
	v.cancelOp = nil
	v.phase = phaseIdle
	v.errMsg = "Contract detection cancelled."
	v.errHint = detectErrorHint(msg.Source)
	v.statusMsg = ""
}

func (v *contractsView) visibleEndpointRows() int {
	reserved := 10
	if v.source == sourceLiveURL {
		reserved++
	}
	if v.errMsg != "" {
		reserved += 2
	} else if v.statusMsg != "" || v.Busy() {
		reserved++
	}
	return max(v.height-reserved, 1)
}

func (v *contractsView) clampOffset() {
	if len(v.endpoints) == 0 {
		v.offset = 0
		return
	}
	rows := v.visibleEndpointRows()
	if v.cursor < v.offset {
		v.offset = v.cursor
	}
	if v.cursor >= v.offset+rows {
		v.offset = v.cursor - rows + 1
	}
	maxOffset := max(len(v.endpoints)-rows, 0)
	if v.offset > maxOffset {
		v.offset = maxOffset
	}
	if v.offset < 0 {
		v.offset = 0
	}
}

func (m Model) ContractsOpen() bool {
	return m.activeView == viewContracts
}

func (m Model) ActiveHarness() string {
	return m.contractsView.ActiveHarness()
}

func (m Model) ContractsBusy() bool {
	return m.contractsView.Busy()
}

func (m Model) DetectedEndpoints() []contracts.Endpoint {
	return m.contractsView.Endpoints()
}

func (m Model) SelectedContractEndpoints() []contracts.Endpoint {
	return m.contractsView.SelectedEndpoints()
}

func (m Model) ContractsError() string {
	return m.contractsView.ErrorText()
}

func (m *Model) openContractsView() {
	m.activeView = viewContracts
	if m.layout.Width > 0 && m.layout.Height > 0 {
		m.contractsView.SetSize(m.layout.Width, m.layout.Height)
	}
}

func (m Model) handleContractsMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ContractsDetectedMsg:
		m.contractsView.applyDetected(msg)
		return m, nil
	case DetectCancelledMsg:
		m.contractsView.applyDetectCancelled(msg)
		return m, nil
	case GenerateCompletedMsg:
		return m.handleGenerateCompleted(msg)
	case GenerateCancelledMsg:
		m.contractsView.applyGenerateCancelled(msg)
		return m, nil
	case GenerateProgressMsg:
		return m.handleGenerateProgress(msg)
	}
	return m, nil
}

func (m Model) handleContractsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		m.cancelActiveRun()
		m.contractsView.Cancel()
		return m, m.quit()
	}

	if m.contractsView.phase == phaseEditingURL {
		return m.handleURLEditKey(msg)
	}
	if m.contractsView.Busy() {
		return m.handleContractsBusyKey(msg)
	}
	return m.handleContractsIdleKey(msg)
}

func (m Model) handleURLEditKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.contractsView.phase = phaseIdle
		return m, nil
	case tea.KeyEnter:
		m.contractsView.phase = phaseIdle
		return m.triggerContractDetect()
	case tea.KeyBackspace:
		m.contractsView.urlValue = dropLastRune(m.contractsView.urlValue)
		return m, nil
	case tea.KeyCtrlU:
		m.contractsView.urlValue = ""
		return m, nil
	case tea.KeyRunes:
		m.contractsView.urlValue += string(msg.Runes)
		return m, nil
	}
	return m, nil
}

func dropLastRune(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	return string(runes[:len(runes)-1])
}

func (m Model) handleContractsBusyKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() != "esc" {
		return m, nil
	}
	wasGenerating := m.contractsView.phase == phaseGenerating
	src := m.contractsView.source
	m.contractsView.Cancel()
	if wasGenerating {
		m.contractsView.errMsg = "Test case generation cancelled."
		m.contractsView.errHint = "Press g to retry or [ / ] to switch harness."
	} else {
		m.contractsView.errMsg = "Contract detection cancelled."
		m.contractsView.errHint = detectErrorHint(src)
	}
	m.contractsView.statusMsg = ""
	return m, nil
}

func (m Model) handleContractsIdleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.activeView = viewWorkbench
		return m, nil
	case "1":
		m.contractsView.setSource(sourceLocalFiles)
		return m, nil
	case "2":
		m.contractsView.setSource(sourceLiveURL)
		return m, nil
	case "3":
		m.contractsView.setSource(sourceSourceCode)
		return m, nil
	case "left", "h":
		m.contractsView.setSource((m.contractsView.source + 2) % 3)
		return m, nil
	case "right", "l":
		m.contractsView.setSource((m.contractsView.source + 1) % 3)
		return m, nil
	case "u":
		return m, m.contractsView.focusURLInput()
	case "d":
		return m.triggerContractDetect()
	case "enter":
		if len(m.contractsView.SelectedEndpoints()) > 0 {
			return m.triggerCaseGenerate()
		}
		return m.triggerContractDetect()
	case "up", "k":
		m.contractsView.moveUp()
		return m, nil
	case "down", "j":
		m.contractsView.moveDown()
		return m, nil
	case " ":
		m.contractsView.toggleCurrent()
		return m, nil
	case "a":
		m.contractsView.toggleAll()
		return m, nil
	case "[":
		m.contractsView.cycleHarness(-1)
		return m, nil
	case "]":
		m.contractsView.cycleHarness(1)
		return m, nil
	case "g":
		return m.triggerCaseGenerate()
	}
	return m, nil
}

func (m Model) triggerContractDetect() (tea.Model, tea.Cmd) {
	src := m.contractsView.source
	target := m.specsDir
	if src == sourceLiveURL {
		target = strings.TrimSpace(m.contractsView.urlValue)
		if target == "" {
			return m, m.contractsView.focusURLInput()
		}
	}

	m.contractsView.Cancel()
	m.contractsView.opID++
	opID := m.contractsView.opID
	m.contractsView.phase = phaseDetecting
	m.contractsView.errMsg = ""
	m.contractsView.errHint = ""
	m.contractsView.statusMsg = ""

	timeout := m.detectTimeout(src)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	m.contractsView.cancelOp = cancel

	detector := m.detector
	registrySource := registrySourceName(src)
	harness := m.contractsView.ActiveHarness()

	detectCmd := func() tea.Msg {
		defer cancel()
		res, err := detector.Detect(ctx, registrySource, target, harness)
		if err != nil && (errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
			return DetectCancelledMsg{OpID: opID, Source: src}
		}
		return ContractsDetectedMsg{
			OpID:   opID,
			Source: src,
			Target: target,
			Result: res,
			Err:    err,
		}
	}

	return m, tea.Batch(m.spinner.Tick, detectCmd)
}

func (m Model) detectTimeout(src contractSource) time.Duration {
	if src == sourceSourceCode {
		return m.agentTimeout()
	}
	if m.timeout > 0 {
		return m.timeout
	}
	return config.DefaultConfig().Timeout
}

func (m Model) agentTimeout() time.Duration {
	if hCfg, err := agent.ResolveHarness(m.cfg, m.contractsView.ActiveHarness()); err == nil && hCfg.Timeout > 0 {
		return hCfg.Timeout
	}
	if m.timeout > 0 {
		return m.timeout
	}
	return config.DefaultConfig().Timeout
}

func (v contractsView) View(layout Layout, specsDir, spinnerView string, styles Styles) string {
	header := renderContractsHeader(specsDir, v.Busy(), spinnerView, styles)
	bodyHeight := max(layout.Height-layout.HeaderHeight-1, 6)
	innerWidth := max(layout.Width-4, 1)

	lines := make([]string, 0, bodyHeight)
	lines = append(lines, v.renderSourceBar(innerWidth, styles))
	if v.source == sourceLiveURL {
		lines = append(lines, v.renderURLRow(innerWidth, styles))
	}
	lines = append(lines, v.renderHarnessRow(innerWidth, styles))
	lines = append(lines, "")

	if banner := v.renderBanner(innerWidth, spinnerView, styles); banner != "" {
		lines = append(lines, banner, "")
	}

	lines = append(lines, v.renderEndpointsSection(innerWidth, styles)...)

	panel := styles.PaneFocused.
		Width(max(layout.Width-2, 1)).
		Height(max(bodyHeight-2, 1)).
		Render(strings.Join(lines, "\n"))

	helpBar := styles.HelpBar.Render(ansi.Truncate(v.helpText(), max(layout.Width, 1), "…"))
	return lipgloss.JoinVertical(lipgloss.Left, header, panel, helpBar)
}

func renderContractsHeader(specsDir string, busy bool, spinnerView string, styles Styles) string {
	title := styles.Header.Render("rio")
	meta := fmt.Sprintf("contracts · detect endpoints → generate cases  %s", specsDir)
	if busy {
		meta = fmt.Sprintf("contracts  %s  %s working...", specsDir, spinnerView)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, title, styles.HeaderMeta.Render(meta))
}

func (v contractsView) renderSourceBar(innerWidth int, styles Styles) string {
	sources := []struct {
		src   contractSource
		label string
	}{
		{sourceLocalFiles, "1 Local files"},
		{sourceLiveURL, "2 Live URL"},
		{sourceSourceCode, "3 Source code"},
	}

	parts := make([]string, 0, len(sources))
	for _, item := range sources {
		if item.src == v.source {
			parts = append(parts, styles.SelectedItem.Render(" ▸ "+item.label+" "))
			continue
		}
		parts = append(parts, styles.Muted.Render(" "+item.label+" "))
	}

	line := styles.SectionLabel.Render("Source: ") + strings.Join(parts, " ")
	return ansi.Truncate(line, innerWidth, "…")
}

func (v contractsView) renderURLRow(innerWidth int, styles Styles) string {
	if v.phase == phaseEditingURL {
		cursorText := v.urlValue + "_"
		if v.urlValue == "" {
			cursorText = "_  " + styles.Muted.Render("(e.g. http://localhost:8080)")
		}
		return ansi.Truncate(styles.KeyLabel.Render("URL: ")+styles.NormalItem.Render(cursorText), innerWidth, "…")
	}
	val := strings.TrimSpace(v.urlValue)
	if val == "" {
		val = styles.Muted.Render("(press u or d to enter URL)")
	} else {
		val = styles.NormalItem.Render(val) + styles.Muted.Render("  (u edit)")
	}
	return ansi.Truncate(styles.KeyLabel.Render("URL: ")+val, innerWidth, "…")
}

func (v contractsView) renderHarnessRow(innerWidth int, styles Styles) string {
	harness := v.ActiveHarness()
	if harness == "" {
		harness = "(none)"
	}
	line := styles.KeyLabel.Render("Harness: ") +
		styles.NormalItem.Render(harness) +
		styles.Muted.Render("  ([ / ] switch)")
	return ansi.Truncate(line, innerWidth, "…")
}

func (v contractsView) renderBanner(innerWidth int, spinnerView string, styles Styles) string {
	switch v.phase {
	case phaseDetecting:
		msg := fmt.Sprintf("%s Detecting endpoints from %s... (esc to cancel)", spinnerView, sourceLabel(v.source))
		return ansi.Truncate(styles.KeyLabel.Render(msg), innerWidth, "…")
	case phaseGenerating:
		count := len(v.SelectedEndpoints())
		if v.progress != "" {
			msg := fmt.Sprintf("%s %s: %s (esc to cancel)", spinnerView, v.ActiveHarness(), v.progress)
			return ansi.Truncate(styles.KeyLabel.Render(msg), innerWidth, "…")
		}
		msg := fmt.Sprintf("%s Generating test cases for %d endpoint(s) via %s... (esc to cancel)", spinnerView, count, v.ActiveHarness())
		return ansi.Truncate(styles.KeyLabel.Render(msg), innerWidth, "…")
	}

	if v.errMsg != "" {
		errLine := styles.ErrorTitle.Render("Error: ") + styles.ErrorBody.Render(v.errMsg)
		if v.errHint != "" {
			return wrapBlock(errLine, innerWidth) + "\n" + ansi.Truncate(styles.Muted.Render(v.errHint), innerWidth, "…")
		}
		return wrapBlock(errLine, innerWidth)
	}

	if v.statusMsg != "" {
		return ansi.Truncate(styles.StatusOK.Render(v.statusMsg), innerWidth, "…")
	}

	return ""
}

func (v contractsView) renderEndpointsSection(innerWidth int, styles Styles) []string {
	selectedCount := len(v.SelectedEndpoints())
	heading := fmt.Sprintf("Endpoints (%d detected, %d selected)", len(v.endpoints), selectedCount)
	lines := []string{ansi.Truncate(styles.SectionLabel.Render(heading), innerWidth, "…")}

	if len(v.endpoints) == 0 {
		hint := "Press d to detect endpoints from " + sourceLabel(v.source) + "."
		lines = append(lines, ansi.Truncate(styles.EmptyState.Render(hint), innerWidth, "…"))
		return lines
	}

	rows := v.visibleEndpointRows()
	end := min(v.offset+rows, len(v.endpoints))
	for i := v.offset; i < end; i++ {
		lines = append(lines, v.renderEndpointRow(i, innerWidth, styles))
	}
	return lines
}

func (v contractsView) renderEndpointRow(idx, innerWidth int, styles Styles) string {
	ep := v.endpoints[idx]
	mark := "[ ]"
	if idx < len(v.selected) && v.selected[idx] {
		mark = "[x]"
	}
	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	label := ep.OperationID
	if label == "" {
		label = ep.Summary
	}
	text := ep.Path
	if label != "" {
		text += "  " + label
	}

	if idx == v.cursor {
		raw := fmt.Sprintf("▸ %s %-6s %s", mark, method, text)
		return styles.SelectedItem.Width(innerWidth).Render(ansi.Truncate(raw, innerWidth, "…"))
	}

	prefix := fmt.Sprintf("  %s ", mark) + styles.MethodStyle(method).Render(fmt.Sprintf("%-6s", method)) + " "
	avail := max(innerWidth-13, 1)
	return lipgloss.JoinHorizontal(lipgloss.Top, prefix, styles.NormalItem.Render(ansi.Truncate(text, avail, "…")))
}

func (v contractsView) helpText() string {
	switch v.phase {
	case phaseEditingURL:
		return "enter detect · esc cancel edit · ctrl+c quit"
	case phaseDetecting, phaseGenerating:
		return "esc cancel · ctrl+c quit"
	default:
		return "1/2/3 source · u url · d detect · space toggle · a all · [/] harness · g generate · esc back"
	}
}

func registrySourceName(src contractSource) string {
	switch src {
	case sourceLiveURL:
		return contracts.SourceLive
	case sourceSourceCode:
		return contracts.SourceCode
	default:
		return contracts.SourceFiles
	}
}

func sourceLabel(src contractSource) string {
	switch src {
	case sourceLiveURL:
		return "live URL"
	case sourceSourceCode:
		return "source code"
	default:
		return "local files"
	}
}

func detectErrorHint(src contractSource) string {
	switch src {
	case sourceLiveURL:
		return "Press d to retry, u to edit URL, or 1/2/3 to switch source."
	case sourceSourceCode:
		return "Press d to retry, [ / ] to switch harness, or 1/2/3 to switch source."
	default:
		return "Press d to retry or 1/2/3 to switch source."
	}
}

func zeroEndpointsMessage(src contractSource, warnings []contracts.Warning) string {
	base := fmt.Sprintf("No endpoints detected from %s.", sourceLabel(src))
	if len(warnings) > 0 && strings.TrimSpace(warnings[0].Message) != "" {
		return base + " " + warnings[0].Message
	}
	return base
}

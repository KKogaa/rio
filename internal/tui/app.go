package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type Option func(*Model)

func WithExecutor(executor core.Executor) Option {
	return func(m *Model) {
		if executor != nil {
			m.executor = executor
		}
	}
}

func WithSpecsDir(dir string) Option {
	return func(m *Model) {
		if strings.TrimSpace(dir) != "" {
			m.specsDir = dir
		}
	}
}

func WithTimeout(timeout time.Duration) Option {
	return func(m *Model) {
		if timeout > 0 {
			m.timeout = timeout
		}
	}
}

type specResult struct {
	hasResponse bool
	response    core.Response
	err         error
	cancelled   bool
}

type Model struct {
	cfg              config.Config
	executor         core.Executor
	detector         ContractDetector
	caseGenerator    CaseGenerator
	specsDir         string
	timeout          time.Duration
	activeView       viewMode
	contractsView    contractsView
	workflows        workflowState
	specList         SpecList
	requestPane      DetailPane
	responsePane     DetailPane
	focus            FocusPane
	layout           Layout
	keys             KeyMap
	help             help.Model
	spinner          spinner.Model
	styles           Styles
	loadingSpecs     bool
	inFlight         bool
	runID            uint64
	activeKey        string
	activeMethod     string
	activeURL        string
	cancelRun        context.CancelFunc
	selectedExamples map[string]string
	results          map[string]specResult
	editor           *Editor
	serverPrompt     *serverPrompt
	sessionServers   map[string]string
	quitting         bool
	documents        []DocumentGroup
	statusMsg        string
	statusIsErr      bool
	handoffDeps      HandoffDeps
	handoffFiles     *handoffTracker
	overrides        map[string]store.Override
	store            *store.Store
	unsaved          bool
	externalEditor   ExternalEditorDeps
	agents           []AgentSession
	agentList        *agentList
	preview          agentPreview
	sender           keySender
	resizer          windowResizer
	resizedWindows   *windowTracker
	finder           *finder
	envs             envState
	envView          *envView
	sentSecrets      []env.Var
}

func NewModel() Model {
	cfg := config.DefaultConfig()
	if cfgPath, err := config.DefaultPath(); err == nil {
		if loaded, err := config.Load(cfgPath); err == nil {
			cfg = loaded
		}
	}
	return NewModelWith(
		WithConfig(cfg),
		WithExecutor(core.NewHTTPExecutor(cfg.Timeout)),
		WithSpecsDir(cfg.SpecsDir),
		WithTimeout(cfg.Timeout),
	)
}

func NewModelWith(opts ...Option) Model {
	cfg := config.DefaultConfig()
	sp := spinner.New()
	sp.Spinner = spinner.MiniDot

	m := Model{
		cfg:              cfg,
		specsDir:         cfg.SpecsDir,
		timeout:          cfg.Timeout,
		requestPane:      NewDetailPane("2 Request"),
		responsePane:     NewDetailPane("3 Response"),
		focus:            PaneSpecs,
		keys:             DefaultKeyMap(),
		help:             help.New(),
		spinner:          sp,
		styles:           DefaultStyles(),
		selectedExamples: map[string]string{},
		results:          map[string]specResult{},
		sessionServers:   map[string]string{},
		handoffDeps:      defaultHandoffDeps(),
		handoffFiles:     &handoffTracker{},
		resizedWindows:   &windowTracker{},
		overrides:        map[string]store.Override{},
		externalEditor:   defaultExternalEditorDeps(),
		workflows:        newWorkflowState(),
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&m)
		}
	}

	if m.executor == nil {
		m.executor = core.NewHTTPExecutor(m.timeout)
	}
	if m.detector == nil {
		m.detector = newRegistryContractDetector(m.cfg, m.specsDir)
	}
	if m.caseGenerator == nil {
		m.caseGenerator = newServiceCaseGenerator(m.cfg, m.specsDir)
	}

	m.contractsView = newContractsView(m.cfg)
	m.specList = NewSpecList(m.specsDir)
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.ReloadSpecsCmd(""), m.loadStoreCmd(), m.loadWorkflowsCmd(""))
}

func (m Model) ReloadSpecsCmd(selectSpecName string) tea.Cmd {
	dir := m.specsDir
	timeout := m.timeout
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		docs, err := loadDocuments(ctx, dir)
		return SpecsLoadedMsg{
			Documents:      docs,
			Err:            err,
			SelectSpecName: selectSpecName,
		}
	}
}

func (m Model) SelectedOperation() (OperationEntry, bool) {
	return m.specList.Selected()
}

func (m Model) SelectedExample() string {
	entry, ok := m.specList.Selected()
	if !ok {
		return ""
	}
	return m.activeExample(entry)
}

func (m Model) Focus() FocusPane {
	return m.focus
}

func (m Model) LayoutMode() LayoutMode {
	return m.layout.Mode
}

func (m Model) InFlight() bool {
	return m.inFlight
}

func (m Model) RequestScrollOffset() int {
	return m.requestPane.YOffset()
}

func (m Model) ResponseScrollOffset() int {
	return m.responsePane.YOffset()
}

func (m Model) EditorOpen() bool {
	return m.editor != nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.refitAfterJump(msg).update(msg)
	return next.(Model).syncPreview(cmd)
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.applyLayout(msg.Width, msg.Height)
		m.contractsView.SetSize(msg.Width, msg.Height)
		m.sizeStepEditor()
		return m, nil

	case ReloadSpecsMsg:
		m.loadingSpecs = true
		return m, m.ReloadSpecsCmd(msg.SelectSpecName)

	case SpecsLoadedMsg:
		m.loadingSpecs = false
		m.documents = msg.Documents
		if msg.Err != nil {
			m.documents = nil
			m.specList.SetError(msg.Err)
		} else {
			m.specList.SetDocuments(msg.Documents, msg.SelectSpecName)
		}
		m.syncSelectedContent(true)
		return m, nil

	case RequestCompletedMsg:
		if msg.RunID != m.runID {
			return m, nil
		}
		m.clearInFlight()
		m.results[msg.SpecKey] = specResult{
			hasResponse: msg.Err == nil,
			response:    msg.Response,
			err:         msg.Err,
		}
		m.syncResponseContent(true)
		return m, nil

	case RequestCancelledMsg:
		if msg.RunID != m.runID {
			return m, nil
		}
		m.clearInFlight()
		m.results[msg.SpecKey] = specResult{cancelled: true}
		m.syncResponseContent(true)
		return m, nil

	case storeLoadedMsg:
		return m.handleStoreLoaded(msg)

	case storeFailedMsg:
		m.setStatus("could not save edit: "+msg.err.Error(), true)
		if m.editor != nil {
			m.editor.notice = ""
			m.editor.validationErr = "could not save edit: " + msg.err.Error()
			m.editor.saved, m.editor.stored = nil, false
		}
		return m, nil

	case CaseSavedMsg:
		return m.handleCaseSaved(msg)

	case externalEditDoneMsg:
		return m.handleExternalEditDone(msg)

	case AgentHandoffResultMsg:
		return m.handleAgentHandoffResult(msg)

	case agentWindowsMsg:
		return m.handleAgentWindows(msg)

	case agentJumpMsg:
		return m.handleAgentJump(msg)

	case previewTickMsg:
		return m.handlePreviewTick(msg)

	case previewCapturedMsg:
		return m.handlePreviewCaptured(msg)

	case keysSentMsg:
		return m.handleKeysSent(msg)

	case windowResizedMsg:
		m.resizer.busy = false
		return m, nil

	case historyCapturedMsg:
		return m.handleHistoryCaptured(msg)

	case tea.FocusMsg:
		return m.handleFocus()

	case OperationAddedMsg:
		return m.handleOperationAdded(msg)

	case ContractsDetectedMsg, DetectCancelledMsg, GenerateCompletedMsg, GenerateCancelledMsg, GenerateProgressMsg:
		return m.handleContractsMsg(msg)

	case workflowsLoadedMsg, workflowLoadedMsg, workflowSavedMsg, workflowDeletedMsg, workflowEditedMsg, workflowStepMsg, workflowDoneMsg:
		return m.handleWorkflowMsg(msg)

	case spinner.TickMsg:
		if !m.inFlight && !m.contractsView.Busy() && !m.workflows.busy() {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.inFlight {
			m.syncResponseContent(false)
		}
		return m, cmd

	case tea.KeyMsg:
		if m.preview.input {
			return m.handleInputKey(msg)
		}
		if m.agentList != nil {
			return m.handleAgentsKey(msg)
		}
		if m.serverPrompt != nil {
			return m.handleServerPromptKey(msg)
		}
		if m.envView != nil {
			return m.handleEnvKey(msg)
		}
		if m.finder != nil {
			return m.handleFinderKey(msg)
		}
		if m.editor != nil {
			return m.handleEditorKey(msg)
		}
		if m.activeView == viewContracts {
			return m.handleContractsKey(msg)
		}
		if m.activeView == viewWorkflows {
			return m.handleWorkflowKey(msg)
		}
		return m.handleKey(msg)
	}

	if m.serverPrompt != nil {
		var cmd tea.Cmd
		m.serverPrompt.input, cmd = m.serverPrompt.input.Update(msg)
		return m, cmd
	}

	if m.envView != nil {
		return m.updateEnvInput(msg)
	}

	if m.finder != nil {
		var cmd tea.Cmd
		m.finder.input, cmd = m.finder.input.Update(msg)
		return m, cmd
	}

	if m.editor != nil {
		_, cmd := m.editor.Update(msg)
		return m, cmd
	}

	if m.activeView == viewWorkflows {
		return m.updateWorkflowInput(msg)
	}

	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if !key.Matches(msg, m.keys.Help, m.keys.Cancel) {
		m.clearStatus()
	}
	_, previewing := m.pinnedSession()
	if previewing && m.focus == PaneResponse {
		if next, cmd, ok := m.handlePreviewScrollKey(msg); ok {
			return next, cmd
		}
	}
	switch {
	case previewing && key.Matches(msg, m.keys.Input),
		previewing && m.focus == PaneResponse && msg.String() == "enter":
		return m.enterInput(), nil

	case previewing && !m.inFlight && key.Matches(msg, m.keys.Cancel):
		m.clearStatus()
		return m.closePreview(), nil

	case key.Matches(msg, m.keys.Quit):
		m.cancelActiveRun()
		m.cancelWorkflowRun()
		m.contractsView.Cancel()
		return m, m.quit()

	case key.Matches(msg, m.keys.Cancel):
		m.clearStatus()
		if m.inFlight {
			activeKey := m.activeKey
			m.cancelActiveRun()
			m.results[activeKey] = specResult{cancelled: true}
			m.syncResponseContent(true)
		}
		return m, nil

	case key.Matches(msg, m.keys.NextPane):
		m.focus = m.skipHiddenPane(m.focus.Next(), FocusPane.Next)
		return m, nil

	case key.Matches(msg, m.keys.PrevPane):
		m.focus = m.skipHiddenPane(m.focus.Prev(), FocusPane.Prev)
		return m, nil

	case key.Matches(msg, m.keys.FocusSpecs):
		m.focus = PaneSpecs
		return m, nil

	case key.Matches(msg, m.keys.FocusRequest):
		m.focus = m.skipHiddenPane(PaneRequest, FocusPane.Next)
		return m, nil

	case key.Matches(msg, m.keys.FocusResponse):
		m.focus = PaneResponse
		return m, nil

	case m.caseKey(msg, m.keys.PrevExample):
		if m.cycleExample(-1) {
			m.syncSelectedContent(true)
		}
		return m, nil

	case m.caseKey(msg, m.keys.NextExample):
		if m.cycleExample(1) {
			m.syncSelectedContent(true)
		}
		return m, nil

	case key.Matches(msg, m.keys.Find):
		return m.openFinder()

	case key.Matches(msg, m.keys.Help):
		m.help.ShowAll = !m.help.ShowAll
		if m.layout.Width > 0 && m.layout.Height > 0 {
			m.applyLayout(m.layout.Width, m.layout.Height)
		}
		return m, nil

	case key.Matches(msg, m.keys.Contracts):
		m.openContractsView()
		return m, nil

	case key.Matches(msg, m.keys.Reload):
		m.loadingSpecs = true
		return m, m.ReloadSpecsCmd("")

	case key.Matches(msg, m.keys.Send):
		return m.triggerSend()

	case key.Matches(msg, m.keys.Env):
		return m.openEnvView()

	case key.Matches(msg, m.keys.Workflows):
		return m.openWorkflowsView()

	case key.Matches(msg, m.keys.AddToWorkflow):
		return m.openAddToWorkflow()

	case key.Matches(msg, m.keys.Server):
		return m.openServerPromptKey()

	case key.Matches(msg, m.keys.Edit):
		return m.openRequestEditor(false)

	case key.Matches(msg, m.keys.EditBody):
		return m.openRequestEditor(true)

	case key.Matches(msg, m.keys.NewOp):
		return m.openNewOpEditor()

	case key.Matches(msg, m.keys.Agent):
		return m, m.agentHandoffCmd()

	case key.Matches(msg, m.keys.Agents):
		return m.openAgentList()
	}

	return m.routeFocusedKey(msg)
}

func (m Model) routeFocusedKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.focus {
	case PaneSpecs:
		return m.handleSpecsKey(msg)
	case PaneRequest:
		var cmd tea.Cmd
		m.requestPane, cmd = m.requestPane.Update(msg)
		return m, cmd
	case PaneResponse:
		if _, previewing := m.pinnedSession(); previewing {
			return m, nil
		}
		var cmd tea.Cmd
		m.responsePane, cmd = m.responsePane.Update(msg)
		return m, cmd
	default:
		return m, nil
	}
}

func (m Model) handleSpecsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	changed := false
	switch {
	case key.Matches(msg, m.keys.Up):
		changed = m.specList.MoveUp()
	case key.Matches(msg, m.keys.Down):
		changed = m.specList.MoveDown()
	case key.Matches(msg, m.keys.PageUp):
		changed = m.specList.PageUp()
	case key.Matches(msg, m.keys.PageDown):
		changed = m.specList.PageDown()
	}

	if changed {
		m.syncSelectedContent(true)
	}
	return m, nil
}

func (m Model) triggerSend() (tea.Model, tea.Cmd) {
	entry, ok := m.specList.Selected()
	if !ok {
		return m, nil
	}

	m = m.closePreview()
	example := m.activeExample(entry)
	rKey := resultKey(entry, example)
	req, unknown, err := m.resolveRequest(entry, example, varsSend)
	if len(unknown) > 0 {
		err = &unknownVarsError{names: unknown, env: m.envs.active}
	}
	var missingServer *openapi.MissingServerURLError
	if errors.As(err, &missingServer) && m.sessionServers[entry.DocLabel] == "" && !hasTemplatedServer(entry.Operation) {
		return m.openServerPrompt(entry, true)
	}
	if err != nil {
		m.cancelActiveRun()
		m.results[rKey] = specResult{err: err}
		m.syncSelectedContent(false)
		m.syncResponseContent(true)
		return m, nil
	}

	m.cancelActiveRun()
	m.runID++
	runID := m.runID
	m.inFlight = true
	m.activeKey = rKey
	m.activeMethod = req.Method
	preview, _, _ := m.resolveRequest(entry, example, varsPreview)
	m.activeURL = preview.URL

	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	m.cancelRun = cancel
	m.syncResponseContent(true)

	executor := m.executor
	m = m.rememberSecrets()
	mask := m.maskReplacer()
	execCmd := func() tea.Msg {
		defer cancel()
		resp, execErr := executor.Execute(ctx, req)
		if execErr != nil && (errors.Is(execErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
			return RequestCancelledMsg{RunID: runID, SpecKey: rKey}
		}
		return RequestCompletedMsg{
			RunID:    runID,
			SpecKey:  rKey,
			Response: resp,
			Err:      env.ScrubError(execErr, mask),
		}
	}

	return m, tea.Batch(m.spinner.Tick, execCmd)
}

func (m *Model) cycleExample(delta int) bool {
	entry, ok := m.specList.Selected()
	if !ok || len(entry.Operation.Examples) <= 1 {
		return false
	}
	examples := entry.Operation.Examples
	idx := slices.Index(examples, m.activeExample(entry))
	if idx < 0 {
		idx = 0
	}
	nextIdx := (idx + delta + len(examples)) % len(examples)
	m.selectedExamples[entry.Key()] = examples[nextIdx]
	return true
}

func (m Model) activeExample(entry OperationEntry) string {
	examples := entry.Operation.Examples
	if len(examples) == 0 {
		return ""
	}
	if chosen, ok := m.selectedExamples[entry.Key()]; ok && slices.Contains(examples, chosen) {
		return chosen
	}
	return examples[0]
}

func resultKey(entry OperationEntry, example string) string {
	return overrideKey(entry.Key(), example)
}

func overrideKey(opKey, example string) string {
	return opKey + "\x00" + example
}

func (m *Model) cancelActiveRun() {
	if m.cancelRun != nil {
		m.cancelRun()
	}
	if m.inFlight {
		m.runID++
	}
	m.clearInFlight()
}

func (m *Model) clearInFlight() {
	m.inFlight = false
	m.activeKey = ""
	m.activeMethod = ""
	m.activeURL = ""
	m.cancelRun = nil
}

func (m *Model) applyLayout(width, height int) {
	m.layout = computeLayout(width, height, m.help.ShowAll, m.statusMsg != "")
	m.help.Width = width
	if m.editor != nil {
		m.editor.SetSize(width, m.editorHeight())
	}
	if m.layout.Mode == LayoutTooSmall {
		return
	}
	m.specList.SetSize(m.layout.Specs.Width, m.layout.Specs.Height)
	m.requestPane.SetSize(m.layout.Request.Width, m.layout.Request.Height)
	m.responsePane.SetSize(m.layout.Response.Width, m.layout.Response.Height)
	m.syncSelectedContent(false)
}

func (m *Model) syncSelectedContent(resetScroll bool) {
	m.specList.SetActiveExamples(m.selectedExamples)
	entry, ok := m.specList.Selected()
	if !ok {
		m.requestPane.SetContent(m.styles.EmptyState.Render("Select an operation to inspect its request payload."))
		m.responsePane.SetContent(m.styles.EmptyState.Render("Press enter or r on an operation to send a request."))
		if resetScroll {
			m.requestPane.ScrollTop()
			m.responsePane.ScrollTop()
		}
		return
	}

	example := m.activeExample(entry)
	req, unknown, resolveErr := m.resolveRequest(entry, example, varsPreview)
	content := FormatOperationRequest(entry, example, req, resolveErr, m.requestPane.InnerWidth(), m.styles)
	if len(unknown) > 0 {
		warning := wrapBlock("unknown variables: "+strings.Join(unknown, ", "), m.requestPane.InnerWidth())
		content = m.styles.ErrorTitle.Render(warning) + "\n" + content
	}
	m.requestPane.SetContent(content)
	if resetScroll {
		m.requestPane.ScrollTop()
	}
	m.syncResponseContent(resetScroll)
}

func (m *Model) syncResponseContent(resetScroll bool) {
	entry, ok := m.specList.Selected()
	if !ok {
		m.responsePane.SetContent(m.styles.EmptyState.Render("Press enter or r on an operation to send a request."))
		if resetScroll {
			m.responsePane.ScrollTop()
		}
		return
	}

	example := m.activeExample(entry)
	rKey := resultKey(entry, example)
	if m.inFlight && m.activeKey == rKey {
		loading := fmt.Sprintf("%s Sending %s %s...\n\nPress esc to cancel.", m.spinner.View(), strings.ToUpper(m.activeMethod), m.activeURL)
		m.responsePane.SetContent(wrapBlock(loading, m.responsePane.InnerWidth()))
		if resetScroll {
			m.responsePane.ScrollTop()
		}
		return
	}

	res, exists := m.results[rKey]
	if !exists {
		m.responsePane.SetContent(m.styles.EmptyState.Render("No response yet.\nPress enter or r to send this request."))
		if resetScroll {
			m.responsePane.ScrollTop()
		}
		return
	}

	switch {
	case res.cancelled:
		m.responsePane.SetContent(m.styles.Muted.Render("Request cancelled.\nPress enter or r to send again."))
	case res.err != nil:
		m.responsePane.SetContent(FormatError(res.err, m.responsePane.InnerWidth(), m.styles))
	case res.hasResponse:
		m.responsePane.SetContent(FormatResponse(res.response, m.responsePane.InnerWidth(), m.styles))
	}

	if resetScroll {
		m.responsePane.ScrollTop()
	}
}

func (m Model) View() string {
	if m.quitting {
		return ""
	}
	if m.layout.Width == 0 || m.layout.Height == 0 {
		return "rio — interactive HTTP client\n\nLoading operations...\n"
	}
	if m.layout.Mode == LayoutTooSmall {
		return fmt.Sprintf(
			"rio — terminal too small (%dx%d)\nMinimum size: %dx%d. Resize terminal or press q to quit.\n",
			m.layout.Width, m.layout.Height, MinTerminalWidth, MinTerminalHeight,
		)
	}
	if m.activeView == viewContracts {
		return m.contractsView.View(m.layout, m.specsDir, m.spinner.View(), m.styles)
	}
	if m.activeView == viewWorkflows {
		return m.workflowsScreen()
	}

	if m.agentList != nil {
		return m.agentsView()
	}
	if m.serverPrompt != nil {
		return m.serverPromptView()
	}
	if m.envView != nil {
		return m.envScreen()
	}

	header := m.renderHeader()
	if m.finder != nil {
		return m.finderView()
	}

	if m.editor != nil {
		helpView := m.styles.HelpBar.Render(m.help.View(m.editorHelp()))
		return lipgloss.JoinVertical(lipgloss.Left, header, m.editor.View(m.styles), m.editor.ModeLine(m.styles), helpView)
	}

	specsView := m.specList.View(m.focus == PaneSpecs, m.styles)
	reqView := m.requestPane.View(m.focus == PaneRequest, m.requestBadge(), m.styles)
	respView := m.responsePane.View(m.focus == PaneResponse, m.responseBadge(), m.styles)

	var body string
	if s, ok := m.pinnedSession(); ok {
		body = m.workbenchPreview(s, specsView)
	} else if m.layout.Mode == LayoutSideBySide {
		body = lipgloss.JoinHorizontal(lipgloss.Top, specsView, reqView, respView)
	} else {
		body = lipgloss.JoinVertical(lipgloss.Left, specsView, reqView, respView)
	}

	helpView := m.styles.HelpBar.Render(m.help.View(m.workbenchHelp()))
	if m.statusMsg == "" {
		return lipgloss.JoinVertical(lipgloss.Left, header, body, helpView)
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body, m.renderStatus(), helpView)
}

// workbenchPreview gives the preview the room of both the request and response panes.
func (m Model) workbenchPreview(s AgentSession, specsView string) string {
	focused := m.focus == PaneResponse
	width, height := m.workbenchPreviewBox()
	if m.layout.Mode == LayoutSideBySide {
		return lipgloss.JoinHorizontal(lipgloss.Top, specsView, m.previewView(s, width, height, focused))
	}
	view := m.previewView(s, width, height, focused)
	return lipgloss.JoinVertical(lipgloss.Left, specsView, view)
}

func (m Model) renderHeader() string {
	title := m.styles.Header.Render("rio")
	meta := m.specsDir
	if m.inFlight {
		meta = fmt.Sprintf("%s  %s sending...", m.specsDir, m.spinner.View())
	} else if m.loadingSpecs {
		meta = fmt.Sprintf("%s  loading operations...", m.specsDir)
	}
	meta += "  env: " + envLabel(m.envs.active)
	if entry, ok := m.specList.Selected(); ok {
		if srv := m.sessionServers[entry.DocLabel]; srv != "" {
			meta += "  server override: " + srv
		}
	}
	if len(m.agents) > 0 {
		meta += fmt.Sprintf("  agents %d", len(m.agents))
	}
	if m.unsaved {
		meta += "  edits not saved"
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, title, m.styles.HeaderMeta.Render(meta))
}

func (m Model) responseBadge() string {
	entry, ok := m.specList.Selected()
	if !ok {
		return ""
	}
	rKey := resultKey(entry, m.activeExample(entry))
	if m.inFlight && m.activeKey == rKey {
		return m.spinner.View() + " sending"
	}
	res, exists := m.results[rKey]
	if !exists {
		return ""
	}
	if res.cancelled {
		return "[cancelled]"
	}
	if res.err != nil {
		return "[error]"
	}
	if res.hasResponse {
		return fmt.Sprintf("[%d %s]", res.response.StatusCode, formatDuration(res.response.Duration))
	}
	return ""
}

func (m Model) openNewOpEditor() (tea.Model, tea.Cmd) {
	ed := NewOperationEditor()
	m.editor = ed
	if m.layout.Width > 0 && m.layout.Height > 0 {
		ed.SetSize(m.layout.Width, m.editorHeight())
	}
	return m, textinput.Blink
}

// editorHeight leaves room for the header, mode line and help below the editor.
func (m Model) editorHeight() int {
	helpHeight := m.layout.HelpHeight
	if m.help.ShowAll && m.editor != nil {
		for _, column := range m.editorHelp().full {
			helpHeight = max(helpHeight, len(column))
		}
	}
	return max(m.layout.Height-m.layout.HeaderHeight-helpHeight-1, 8)
}

func (m Model) handleEditorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		m.cancelActiveRun()
		return m, m.quit()
	}
	if msg.String() == "?" && m.editor.vim == vimNormal && m.editor.pending == "" {
		m.help.ShowAll = !m.help.ShowAll
		m.applyLayout(m.layout.Width, m.layout.Height)
		return m, nil
	}
	action, cmd := m.editor.Update(msg)
	next, actionCmd := m.runEditorAction(action)
	return next, tea.Batch(cmd, actionCmd)
}

func (m Model) runEditorAction(action editorAction) (tea.Model, tea.Cmd) {
	switch action {
	case actApply:
		return m.applyEditor(false)
	case actApplyQuit:
		return m.applyEditor(true)
	case actQuit, actDiscard:
		m.editor = nil
		return m, nil
	case actSaveSpec:
		return m, m.submitEditor(m.editor)
	case actExternal:
		return m.openExternalEditor()
	default:
		return m, nil
	}
}

// applyEditor saves to the rio store; creating the operation is New Operation's only save.
func (m Model) applyEditor(closeAfter bool) (tea.Model, tea.Cmd) {
	if m.editor.Mode() == EditorModeNewOp {
		return m, m.submitEditor(m.editor)
	}
	return m.applyEditorOverride(closeAfter)
}

func (m Model) submitEditor(ed *Editor) tea.Cmd {
	if ed.Mode() == EditorModeCase {
		caseSpec, err := ed.validateAndBuildCase()
		if err != nil {
			ed.SetError(err.Error())
			return nil
		}
		ed.saving = true
		return saveCaseCmd(m.specsDir, ed.entry, caseSpec, m.timeout)
	}

	serverURL, opSpec, err := ed.validateAndBuildNewOp()
	if err != nil {
		ed.SetError(err.Error())
		return nil
	}
	ed.saving = true

	selectedPath := ""
	if selected, ok := m.specList.Selected(); ok {
		selectedPath = selected.DocPath
	}
	existingPaths := collectUniqueDocPaths(m.specList.Items())
	return addOperationCmd(m.specsDir, existingPaths, selectedPath, serverURL, opSpec, m.timeout)
}

func (m Model) handleCaseSaved(msg CaseSavedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		if m.editor != nil {
			m.editor.SetError(msg.Err.Error())
		}
		return m, nil
	}
	m.editor = nil
	delete(m.overrides, overrideKey(msg.OperationKey, msg.CaseName))
	m.selectedExamples[msg.OperationKey] = msg.CaseName
	m.loadingSpecs = true
	return m, tea.Batch(m.ReloadSpecsCmd(msg.OperationKey), m.deleteOverrideCmd(msg.OperationKey, msg.CaseName))
}

func (m Model) handleOperationAdded(msg OperationAddedMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		if m.editor != nil {
			m.editor.SetError(msg.Err.Error())
		}
		return m, nil
	}
	m.editor = nil
	m.loadingSpecs = true
	return m, m.ReloadSpecsCmd(msg.OperationKey)
}

func collectUniqueDocPaths(items []OperationEntry) []string {
	paths := make([]string, 0, len(items))
	seen := make(map[string]bool)
	for _, item := range items {
		if item.DocPath == "" || seen[item.DocPath] {
			continue
		}
		seen[item.DocPath] = true
		paths = append(paths, item.DocPath)
	}
	return paths
}

func Run(opts ...tea.ProgramOption) error {
	programOpts := make([]tea.ProgramOption, 0, len(opts)+1)
	programOpts = append(programOpts, tea.WithAltScreen(), tea.WithReportFocus())
	programOpts = append(programOpts, opts...)

	path, pathErr := store.DefaultPath()
	st, openErr := store.OpenOrMemory(context.Background(), path)
	defer func() { _ = st.Close() }()

	model := NewModel()
	WithStore(st, errors.Join(pathErr, openErr))(&model)
	defer model.Cleanup()
	p := tea.NewProgram(model, programOpts...)
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("run tui: %w", err)
	}
	return nil
}

func (m Model) agentHandoffCmd() tea.Cmd {
	in := HandoffInput{SpecsDir: m.specsDir, Documents: m.documents, Scrub: m.placeholderReplacer()}
	selectedKey := ""
	if entry, ok := m.specList.Selected(); ok {
		example := m.activeExample(entry)
		in.Selected = &entry
		in.Example = example
		req, _, err := m.resolveRequest(entry, example, varsHandoff)
		in.Request, in.RequestErr = &req, err
		in.Result = m.handoffResult(entry, example)
		selectedKey = entry.Key()
	}
	return prepareAgentHandoffCmd(handoffRequest{
		cfg:      m.cfg,
		deps:     m.handoffDeps,
		tracker:  m.handoffFiles,
		input:    in,
		specsDir: m.specsDir,
		selected: selectedKey,
	})
}

func (m Model) handoffResult(entry OperationEntry, example string) *HandoffResult {
	res, ok := m.results[resultKey(entry, example)]
	if !ok {
		return nil
	}
	out := &HandoffResult{Err: res.err, Cancelled: res.cancelled}
	if res.hasResponse {
		resp := res.response
		out.Response = &resp
	}
	return out
}

func (m *Model) setStatus(text string, isErr bool) {
	hadStatus := m.statusMsg != ""
	m.statusMsg = text
	m.statusIsErr = isErr
	m.relayoutForStatus(hadStatus)
}

func (m *Model) clearStatus() {
	if m.statusMsg == "" {
		return
	}
	m.statusMsg = ""
	m.statusIsErr = false
	m.relayoutForStatus(true)
}

func (m *Model) relayoutForStatus(hadStatus bool) {
	if hadStatus == (m.statusMsg != "") {
		return
	}
	if m.layout.Width > 0 && m.layout.Height > 0 {
		m.applyLayout(m.layout.Width, m.layout.Height)
	}
}

func (m Model) renderStatus() string {
	style := m.styles.Muted
	if m.statusIsErr {
		style = m.styles.ErrorTitle
	}
	return style.Render(ansi.Truncate(m.statusMsg, m.layout.Width, "…"))
}

func (m Model) StatusMessage() string {
	return m.statusMsg
}

func (m Model) Cleanup() {
	m.handoffFiles.Cleanup()
	m.resizedWindows.Release(m.handoffDeps)
}

func (m *Model) quit() tea.Cmd {
	m.quitting = true
	m.Cleanup()
	return tea.Quit
}

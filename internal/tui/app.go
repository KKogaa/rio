package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type Option func(*Model)

func WithStore(store core.Store) Option {
	return func(m *Model) {
		if store != nil {
			m.store = store
		}
	}
}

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
	store        core.Store
	executor     core.Executor
	specsDir     string
	timeout      time.Duration
	specList     SpecList
	requestPane  DetailPane
	responsePane DetailPane
	focus        FocusPane
	layout       Layout
	keys         KeyMap
	help         help.Model
	spinner      spinner.Model
	styles       Styles
	loadingSpecs bool
	inFlight     bool
	runID        uint64
	activeKey    string
	cancelRun    context.CancelFunc
	results      map[string]specResult
	quitting     bool
}

func NewModel() Model {
	cfg := config.DefaultConfig()
	if cfgPath, err := config.DefaultPath(); err == nil {
		if loaded, err := config.Load(cfgPath); err == nil {
			cfg = loaded
		}
	}
	return NewModelWith(
		WithStore(core.NewFileStore()),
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
		specsDir:     cfg.SpecsDir,
		timeout:      cfg.Timeout,
		requestPane:  NewDetailPane("2 Request"),
		responsePane: NewDetailPane("3 Response"),
		focus:        PaneSpecs,
		keys:         DefaultKeyMap(),
		help:         help.New(),
		spinner:      sp,
		styles:       DefaultStyles(),
		results:      map[string]specResult{},
	}

	for _, opt := range opts {
		if opt != nil {
			opt(&m)
		}
	}

	if m.store == nil {
		m.store = core.NewFileStore()
	}
	if m.executor == nil {
		m.executor = core.NewHTTPExecutor(m.timeout)
	}

	m.specList = NewSpecList(m.specsDir)
	return m
}

func (m Model) Init() tea.Cmd {
	return m.ReloadSpecsCmd("")
}

func (m Model) ReloadSpecsCmd(selectSpecName string) tea.Cmd {
	store := m.store
	dir := m.specsDir
	return func() tea.Msg {
		specs, err := store.List(dir)
		return SpecsLoadedMsg{
			Specs:          specs,
			Err:            err,
			SelectSpecName: selectSpecName,
		}
	}
}

func (m Model) SelectedSpec() (core.Spec, bool) {
	return m.specList.Selected()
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

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.applyLayout(msg.Width, msg.Height)
		return m, nil

	case ReloadSpecsMsg:
		m.loadingSpecs = true
		return m, m.ReloadSpecsCmd(msg.SelectSpecName)

	case SpecsLoadedMsg:
		m.loadingSpecs = false
		if msg.Err != nil {
			m.specList.SetError(msg.Err)
		} else {
			m.specList.SetSpecs(msg.Specs, msg.SelectSpecName)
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

	case spinner.TickMsg:
		if !m.inFlight {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		m.syncResponseContent(false)
		return m, cmd

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Quit):
		m.cancelActiveRun()
		m.quitting = true
		return m, tea.Quit

	case key.Matches(msg, m.keys.Cancel):
		if m.inFlight {
			activeKey := m.activeKey
			m.cancelActiveRun()
			m.results[activeKey] = specResult{cancelled: true}
			m.syncResponseContent(true)
		}
		return m, nil

	case key.Matches(msg, m.keys.NextPane):
		m.focus = m.focus.Next()
		return m, nil

	case key.Matches(msg, m.keys.PrevPane):
		m.focus = m.focus.Prev()
		return m, nil

	case key.Matches(msg, m.keys.FocusSpecs):
		m.focus = PaneSpecs
		return m, nil

	case key.Matches(msg, m.keys.FocusRequest):
		m.focus = PaneRequest
		return m, nil

	case key.Matches(msg, m.keys.FocusResponse):
		m.focus = PaneResponse
		return m, nil

	case key.Matches(msg, m.keys.Help):
		m.help.ShowAll = !m.help.ShowAll
		if m.layout.Width > 0 && m.layout.Height > 0 {
			m.applyLayout(m.layout.Width, m.layout.Height)
		}
		return m, nil

	case key.Matches(msg, m.keys.Reload):
		m.loadingSpecs = true
		return m, m.ReloadSpecsCmd("")

	case key.Matches(msg, m.keys.Send):
		return m.triggerSend()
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
	spec, ok := m.specList.Selected()
	if !ok {
		return m, nil
	}

	m.cancelActiveRun()
	m.runID++
	runID := m.runID
	sKey := specKey(spec)
	m.inFlight = true
	m.activeKey = sKey

	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	m.cancelRun = cancel
	m.syncResponseContent(true)

	executor := m.executor
	execCmd := func() tea.Msg {
		defer cancel()
		resp, err := executor.Execute(ctx, spec.Request)
		if err != nil && (errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
			return RequestCancelledMsg{RunID: runID, SpecKey: sKey}
		}
		return RequestCompletedMsg{
			RunID:    runID,
			SpecKey:  sKey,
			Response: resp,
			Err:      err,
		}
	}

	return m, tea.Batch(m.spinner.Tick, execCmd)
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
	m.cancelRun = nil
}

func (m *Model) applyLayout(width, height int) {
	m.layout = ComputeLayout(width, height, m.help.ShowAll)
	m.help.Width = width
	if m.layout.Mode == LayoutTooSmall {
		return
	}
	m.specList.SetSize(m.layout.Specs.Width, m.layout.Specs.Height)
	m.requestPane.SetSize(m.layout.Request.Width, m.layout.Request.Height)
	m.responsePane.SetSize(m.layout.Response.Width, m.layout.Response.Height)
	m.syncSelectedContent(false)
}

func (m *Model) syncSelectedContent(resetScroll bool) {
	spec, ok := m.specList.Selected()
	if !ok {
		m.requestPane.SetContent(m.styles.EmptyState.Render("Select a spec to inspect its request payload."))
		m.responsePane.SetContent(m.styles.EmptyState.Render("Press enter or r on a spec to send a request."))
		if resetScroll {
			m.requestPane.ScrollTop()
			m.responsePane.ScrollTop()
		}
		return
	}

	m.requestPane.SetContent(FormatRequest(spec, m.requestPane.InnerWidth(), m.styles))
	if resetScroll {
		m.requestPane.ScrollTop()
	}
	m.syncResponseContent(resetScroll)
}

func (m *Model) syncResponseContent(resetScroll bool) {
	spec, ok := m.specList.Selected()
	if !ok {
		m.responsePane.SetContent(m.styles.EmptyState.Render("Press enter or r on a spec to send a request."))
		if resetScroll {
			m.responsePane.ScrollTop()
		}
		return
	}

	sKey := specKey(spec)
	if m.inFlight && m.activeKey == sKey {
		loading := fmt.Sprintf("%s Sending %s %s...\n\nPress esc to cancel.", m.spinner.View(), strings.ToUpper(spec.Request.Method), spec.Request.URL)
		m.responsePane.SetContent(wrapBlock(loading, m.responsePane.InnerWidth()))
		if resetScroll {
			m.responsePane.ScrollTop()
		}
		return
	}

	res, exists := m.results[sKey]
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
		return "rio — interactive HTTP client\n\nLoading specs...\n"
	}
	if m.layout.Mode == LayoutTooSmall {
		return fmt.Sprintf(
			"rio — terminal too small (%dx%d)\nMinimum size: %dx%d. Resize terminal or press q to quit.\n",
			m.layout.Width, m.layout.Height, MinTerminalWidth, MinTerminalHeight,
		)
	}

	header := m.renderHeader()
	specsView := m.specList.View(m.focus == PaneSpecs, m.styles)
	reqView := m.requestPane.View(m.focus == PaneRequest, "", m.styles)
	respView := m.responsePane.View(m.focus == PaneResponse, m.responseBadge(), m.styles)

	var body string
	if m.layout.Mode == LayoutSideBySide {
		body = lipgloss.JoinHorizontal(lipgloss.Top, specsView, reqView, respView)
	} else {
		body = lipgloss.JoinVertical(lipgloss.Left, specsView, reqView, respView)
	}

	helpView := m.styles.HelpBar.Render(m.help.View(m.keys))
	return lipgloss.JoinVertical(lipgloss.Left, header, body, helpView)
}

func (m Model) renderHeader() string {
	title := m.styles.Header.Render("rio")
	meta := m.specsDir
	if m.inFlight {
		meta = fmt.Sprintf("%s  %s sending...", m.specsDir, m.spinner.View())
	} else if m.loadingSpecs {
		meta = fmt.Sprintf("%s  loading specs...", m.specsDir)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, title, m.styles.HeaderMeta.Render(meta))
}

func (m Model) responseBadge() string {
	spec, ok := m.specList.Selected()
	if !ok {
		return ""
	}
	sKey := specKey(spec)
	if m.inFlight && m.activeKey == sKey {
		return m.spinner.View() + " sending"
	}
	res, exists := m.results[sKey]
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

func Run(opts ...tea.ProgramOption) error {
	programOpts := make([]tea.ProgramOption, 0, len(opts)+1)
	programOpts = append(programOpts, tea.WithAltScreen())
	programOpts = append(programOpts, opts...)

	p := tea.NewProgram(NewModel(), programOpts...)
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("run tui: %w", err)
	}
	return nil
}

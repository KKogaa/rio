package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	HandoffContextVersion = 1
	maxContextBodyBytes   = 64 * 1024
	redactedValue         = "[REDACTED]"
	tmuxTimeout           = 5 * time.Second
	maxWindowNameLen      = 30
	configHintFile        = "rio/config.json"
)

type HandoffContext struct {
	RioContext    int               `json:"rio_context"`
	Scope         string            `json:"scope"`
	GeneratedAt   string            `json:"generated_at"`
	SpecsDir      string            `json:"specs_dir,omitempty"`
	DocumentPath  string            `json:"document_path,omitempty"`
	DocumentLabel string            `json:"document_label,omitempty"`
	DocumentOwned bool              `json:"document_owned,omitempty"`
	Operation     *HandoffOperation `json:"operation,omitempty"`
	Example       string            `json:"example,omitempty"`
	Request       *HandoffRequest   `json:"request,omitempty"`
	ResolveError  string            `json:"resolve_error,omitempty"`
	Response      *HandoffResponse  `json:"response,omitempty"`
	Error         *HandoffError     `json:"error,omitempty"`
	Documents     []HandoffDocument `json:"documents,omitempty"`
}

type HandoffOperation struct {
	OperationID string   `json:"operation_id,omitempty"`
	Method      string   `json:"method"`
	Path        string   `json:"path"`
	Summary     string   `json:"summary,omitempty"`
	Examples    []string `json:"examples,omitempty"`
}

type HandoffRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body,omitempty"`
}

type HandoffResponse struct {
	StatusCode    int                 `json:"status_code"`
	Status        string              `json:"status"`
	Headers       map[string][]string `json:"headers"`
	ContentType   string              `json:"content_type,omitempty"`
	Body          any                 `json:"body,omitempty"`
	BodyTruncated bool                `json:"body_truncated,omitempty"`
	DurationMS    int64               `json:"duration_ms"`
	Duration      string              `json:"duration"`
}

type HandoffError struct {
	Kind    string `json:"kind,omitempty"`
	Method  string `json:"method,omitempty"`
	URL     string `json:"url,omitempty"`
	Message string `json:"message"`
}

type HandoffDocument struct {
	Path       string             `json:"path"`
	Label      string             `json:"label,omitempty"`
	Owned      bool               `json:"owned,omitempty"`
	Operations []HandoffOperation `json:"operations"`
}

type HandoffResult struct {
	Response  *core.Response
	Err       error
	Cancelled bool
}

type HandoffInput struct {
	SpecsDir  string
	Documents []DocumentGroup
	Selected  *OperationEntry
	Example   string
	Resolve   openapi.ResolveOptions
	Result    *HandoffResult
	// Request and RequestErr, when set, replace resolving Resolve.
	Request    *core.Request
	RequestErr error
	// Scrub removes secret values from the whole context file.
	Scrub *strings.Replacer
}

func BuildHandoffContext(in HandoffInput, now time.Time) HandoffContext {
	hc := HandoffContext{
		RioContext:  HandoffContextVersion,
		GeneratedAt: now.UTC().Format(time.RFC3339),
	}
	if in.Selected == nil {
		return buildDocumentContext(hc, in)
	}
	return buildOperationContext(hc, in)
}

func buildDocumentContext(hc HandoffContext, in HandoffInput) HandoffContext {
	hc.Scope = "document"
	hc.SpecsDir = absPath(in.SpecsDir)
	hc.Documents = make([]HandoffDocument, 0, len(in.Documents))
	for _, doc := range in.Documents {
		hc.Documents = append(hc.Documents, HandoffDocument{
			Path:       absPath(doc.Path),
			Label:      doc.Label,
			Owned:      doc.Owned,
			Operations: handoffOperations(doc.Operations),
		})
	}
	if len(hc.Documents) == 1 {
		hc.DocumentPath = hc.Documents[0].Path
	}
	return hc
}

func buildOperationContext(hc HandoffContext, in HandoffInput) HandoffContext {
	entry := *in.Selected
	op := handoffOperation(entry.Operation)
	hc.Scope = "operation"
	hc.SpecsDir = absPath(in.SpecsDir)
	hc.DocumentPath = absPath(entry.DocPath)
	hc.DocumentLabel = entry.DocLabel
	hc.DocumentOwned = entry.Owned
	hc.Operation = &op
	hc.Example = in.Example

	req, err := handoffResolve(in, entry)
	if err != nil {
		hc.ResolveError = err.Error()
	} else {
		hc.Request = &HandoffRequest{
			Method:  req.Method,
			URL:     req.URL,
			Headers: redactRequestHeaders(req.Headers),
			Body:    req.Body,
		}
	}

	if in.Result == nil {
		return hc
	}
	switch {
	case in.Result.Cancelled:
		hc.Error = &HandoffError{Kind: "cancelled", Message: "request cancelled"}
	case in.Result.Err != nil:
		hc.Error = handoffError(in.Result.Err)
	case in.Result.Response != nil:
		hc.Response = handoffResponse(env.ScrubResponse(*in.Result.Response, in.Scrub))
	}
	return hc
}

func handoffResolve(in HandoffInput, entry OperationEntry) (core.Request, error) {
	switch {
	case in.RequestErr != nil:
		return core.Request{}, in.RequestErr
	case in.Request != nil:
		return *in.Request, nil
	}
	return entry.Operation.Resolve(in.Resolve)
}

func handoffOperations(ops []openapi.Operation) []HandoffOperation {
	out := make([]HandoffOperation, 0, len(ops))
	for _, op := range ops {
		out = append(out, handoffOperation(op))
	}
	return out
}

func handoffOperation(op openapi.Operation) HandoffOperation {
	return HandoffOperation{
		OperationID: op.OperationID,
		Method:      op.Method,
		Path:        op.Path,
		Summary:     op.Summary,
		Examples:    op.Examples,
	}
}

func handoffError(err error) *HandoffError {
	var reqErr *core.RequestError
	if errors.As(err, &reqErr) {
		return &HandoffError{
			Kind:    string(reqErr.Kind),
			Method:  reqErr.Method,
			URL:     reqErr.URL,
			Message: err.Error(),
		}
	}
	return &HandoffError{Message: err.Error()}
}

func handoffResponse(resp core.Response) *HandoffResponse {
	body, truncated := capBody(resp)
	return &HandoffResponse{
		StatusCode:    resp.StatusCode,
		Status:        resp.Status,
		Headers:       redactResponseHeaders(resp.Headers),
		ContentType:   resp.ContentType,
		Body:          body,
		BodyTruncated: truncated,
		DurationMS:    resp.Duration.Milliseconds(),
		Duration:      resp.Duration.String(),
	}
}

func capBody(resp core.Response) (any, bool) {
	if resp.Body == nil {
		return capString(resp.RawBody)
	}
	encoded, err := json.Marshal(resp.Body)
	if err != nil || len(encoded) > maxContextBodyBytes {
		raw := resp.RawBody
		if raw == "" {
			raw = string(encoded)
		}
		text, _ := capString(raw)
		return text, true
	}
	return resp.Body, false
}

func capString(s string) (any, bool) {
	if s == "" {
		return nil, false
	}
	if len(s) <= maxContextBodyBytes {
		return s, false
	}
	cut := maxContextBodyBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func isSensitiveHeader(name string) bool {
	return env.LooksSecret(name)
}

func redactRequestHeaders(headers map[string]string) map[string]string {
	out := make(map[string]string, len(headers))
	for name, value := range headers {
		if isSensitiveHeader(name) {
			value = redactedValue
		}
		out[name] = value
	}
	return out
}

func redactResponseHeaders(headers map[string][]string) map[string][]string {
	out := make(map[string][]string, len(headers))
	for name, values := range headers {
		if isSensitiveHeader(name) {
			out[name] = []string{redactedValue}
			continue
		}
		out[name] = append([]string(nil), values...)
	}
	return out
}

func absPath(p string) string {
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func FormatHandoffContext(hc HandoffContext) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(hc); err != nil {
		return "", fmt.Errorf("encode handoff context: %w", err)
	}

	var out strings.Builder
	out.WriteString("# rio handoff context\n\n")
	out.WriteString(handoffSummary(hc))
	out.WriteString("\n\nSensitive headers are redacted. The JSON below is the full context.\n\n")
	out.WriteString("```json\n")
	out.Write(buf.Bytes())
	out.WriteString("```\n")
	return out.String(), nil
}

func handoffSummary(hc HandoffContext) string {
	if hc.Operation == nil {
		return fmt.Sprintf("Document-level context: %d OpenAPI document(s).", len(hc.Documents))
	}
	return fmt.Sprintf("Selected operation: %s %s in %s.", hc.Operation.Method, hc.Operation.Path, hc.DocumentPath)
}

func handoffPrompt(hc HandoffContext, ctxPath string) string {
	if hc.Operation == nil {
		return fmt.Sprintf("I'm using rio, an OpenAPI HTTP client. Read %s for the OpenAPI documents in this project, then help me with them.", ctxPath)
	}
	return fmt.Sprintf(
		"I'm using rio, an OpenAPI HTTP client, on %s %s. Read %s for the resolved request and the latest response or error, then help me with this operation.",
		hc.Operation.Method, hc.Operation.Path, ctxPath,
	)
}

type handoffTracker struct {
	mu    sync.Mutex
	files []string
}

func (t *handoffTracker) Add(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.files = append(t.files, path)
}

func (t *handoffTracker) Cleanup() {
	t.mu.Lock()
	files := t.files
	t.files = nil
	t.mu.Unlock()
	for _, path := range files {
		_ = os.Remove(path)
	}
}

// windowTracker remembers the agent windows rio resized, to release them on exit.
type windowTracker struct {
	mu      sync.Mutex
	windows map[string]bool
}

func (t *windowTracker) Add(window string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.windows == nil {
		t.windows = map[string]bool{}
	}
	t.windows[window] = true
}

func (t *windowTracker) Release(deps HandoffDeps) {
	t.mu.Lock()
	windows := t.windows
	t.windows = nil
	t.mu.Unlock()
	for window := range windows {
		// A closed window has no size left to release.
		_ = releaseWindow(context.Background(), deps, window)
	}
}

func writeHandoffContextFile(runtimeDir, content string) (string, error) {
	f, err := createContextFile(runtimeDir)
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := writeAndClose(f, content); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func createContextFile(runtimeDir string) (*os.File, error) {
	if runtimeDir != "" {
		if info, err := os.Stat(runtimeDir); err == nil && info.IsDir() {
			if f, err := os.CreateTemp(runtimeDir, "rio-context-*.md"); err == nil {
				return f, nil
			}
		}
	}
	f, err := os.CreateTemp(os.TempDir(), "rio-context-*.md")
	if err != nil {
		return nil, fmt.Errorf("create context file: %w", err)
	}
	return f, nil
}

func writeAndClose(f *os.File, content string) error {
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("chmod context file: %w", err)
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return fmt.Errorf("write context file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close context file: %w", err)
	}
	return nil
}

type HandoffDeps struct {
	LookPath   agent.LookPathFunc
	Getenv     func(string) string
	RuntimeDir func() string
	RunTmux    func(ctx context.Context, tmuxArgs []string) (string, error)
}

func defaultHandoffDeps() HandoffDeps {
	return HandoffDeps{
		LookPath:   exec.LookPath,
		Getenv:     os.Getenv,
		RuntimeDir: func() string { return os.Getenv("XDG_RUNTIME_DIR") },
		RunTmux:    defaultRunTmux,
	}
}

func (d HandoffDeps) withOverrides(o HandoffDeps) HandoffDeps {
	if o.LookPath != nil {
		d.LookPath = o.LookPath
	}
	if o.Getenv != nil {
		d.Getenv = o.Getenv
	}
	if o.RuntimeDir != nil {
		d.RuntimeDir = o.RuntimeDir
	}
	if o.RunTmux != nil {
		d.RunTmux = o.RunTmux
	}
	return d
}

func defaultRunTmux(ctx context.Context, tmuxArgs []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, tmuxTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", tmuxArgs...).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if text := strings.TrimSpace(string(exitErr.Stderr)); text != "" {
				return "", fmt.Errorf("%w: %s", err, text)
			}
		}
		return "", err
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func WithHandoffDeps(deps HandoffDeps) Option {
	return func(m *Model) {
		m.handoffDeps = m.handoffDeps.withOverrides(deps)
	}
}

type HandoffMode string

const (
	HandoffModeWindow  HandoffMode = "tmux-window"
	HandoffModeSession HandoffMode = "tmux-session"
)

const agentTmuxSession = "rio-agents"

var errTmuxMissing = errors.New("tmux not found on PATH")

type handoffRequest struct {
	cfg      config.Config
	deps     HandoffDeps
	tracker  *handoffTracker
	input    HandoffInput
	specsDir string
	selected string
}

func prepareAgentHandoffCmd(req handoffRequest) tea.Cmd {
	return func() tea.Msg {
		return prepareAgentHandoff(req)
	}
}

func prepareAgentHandoff(req handoffRequest) tea.Msg {
	hCfg, err := agent.ResolveHarness(req.cfg, "")
	if err != nil {
		return AgentHandoffResultMsg{Harness: agent.ActiveHarnessName(req.cfg), Err: err}
	}
	if _, err := agent.RenderInteractiveCommand(hCfg, "", "", ""); err != nil {
		return AgentHandoffResultMsg{Harness: hCfg.Name, Err: err}
	}
	binary, err := req.deps.LookPath(hCfg.Command)
	if err != nil {
		return AgentHandoffResultMsg{Harness: hCfg.Name, Err: &agent.AgentError{
			Kind:    agent.ErrKindBinaryNotFound,
			Harness: hCfg.Name,
			Binary:  hCfg.Command,
			Message: fmt.Sprintf("agent binary %q not found", hCfg.Command),
			Err:     err,
		}}
	}

	if _, err := req.deps.LookPath("tmux"); err != nil {
		return AgentHandoffResultMsg{Harness: hCfg.Name, Err: errTmuxMissing}
	}

	hc := BuildHandoffContext(req.input, time.Now())
	content, err := FormatHandoffContext(hc)
	if err != nil {
		return AgentHandoffResultMsg{Harness: hCfg.Name, Err: err}
	}
	if req.input.Scrub != nil {
		content = req.input.Scrub.Replace(content)
	}
	ctxPath, err := writeHandoffContextFile(req.deps.RuntimeDir(), content)
	if err != nil {
		return AgentHandoffResultMsg{Harness: hCfg.Name, Err: err}
	}
	req.tracker.Add(ctxPath)

	workdir := handoffWorkdir(req.specsDir)
	rendered, err := agent.RenderInteractiveCommand(hCfg, handoffPrompt(hc, ctxPath), ctxPath, workdir)
	if err != nil {
		return AgentHandoffResultMsg{Harness: hCfg.Name, Err: err}
	}

	label := handoffLabel(req.input.Selected)
	name := agentWindowName(hCfg.Name, label.name)
	command := append([]string{"--", binary}, rendered.Args...)
	insideTmux := req.deps.Getenv("TMUX") != ""
	mode, tmuxSession := HandoffModeWindow, ""
	if !insideTmux {
		mode, tmuxSession = HandoffModeSession, agentTmuxSession
	}
	windowID, err := openAgentWindow(context.Background(), req.deps, insideTmux, name, workdir, command)
	msg := AgentHandoffResultMsg{Mode: mode, Harness: hCfg.Name, ContextFile: ctxPath, Err: err}
	if err != nil {
		return msg
	}
	msg.Session = AgentSession{
		WindowID:    windowID,
		Name:        name,
		Harness:     hCfg.Name,
		Target:      label.target,
		TmuxSession: tmuxSession,
		StartedAt:   time.Now(),
	}
	return msg
}

type handoffTarget struct{ name, target string }

func handoffLabel(entry *OperationEntry) handoffTarget {
	if entry == nil {
		return handoffTarget{name: "docs", target: "documents"}
	}
	op := entry.Operation
	target := op.Method + " " + op.Path
	if op.OperationID != "" {
		return handoffTarget{name: op.OperationID, target: target}
	}
	return handoffTarget{name: op.Method + "-" + op.Path, target: target}
}

func agentWindowName(harness, label string) string {
	name := "rio-" + harness + "-" + label
	runes := []rune(name)
	for i, r := range runes {
		if !isWindowNameRune(r) {
			runes[i] = '-'
		}
	}
	if len(runes) > maxWindowNameLen {
		runes = runes[:maxWindowNameLen]
	}
	return string(runes)
}

func isWindowNameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
}

func openAgentWindow(ctx context.Context, deps HandoffDeps, insideTmux bool, name, workdir string, command []string) (string, error) {
	create := []string{"-d", "-P", "-F", "#{window_id}", "-n", name, "-c", workdir}
	create = append(create, command...)
	args := append([]string{"new-window"}, create...)
	if !insideTmux {
		args = outsideTmuxArgs(ctx, deps, create)
	}
	out, err := deps.RunTmux(ctx, args)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(out, "@") {
		return "", fmt.Errorf("unexpected tmux output %q", out)
	}
	return out, nil
}

func outsideTmuxArgs(ctx context.Context, deps HandoffDeps, create []string) []string {
	if _, err := deps.RunTmux(ctx, []string{"has-session", "-t", "=" + agentTmuxSession}); err != nil {
		return append([]string{"new-session", "-d", "-s", agentTmuxSession}, create[1:]...)
	}
	return append([]string{"new-window", "-t", "=" + agentTmuxSession + ":"}, create...)
}

func handoffWorkdir(specsDir string) string {
	if abs := absPath(specsDir); abs != "" {
		if info, err := os.Stat(abs); err == nil && info.IsDir() {
			return abs
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func handoffStatus(msg AgentHandoffResultMsg) (string, bool) {
	harness, mode, err := msg.Harness, msg.Mode, msg.Err
	if err == nil {
		return handoffSuccessStatus(msg), false
	}
	if errors.Is(err, errTmuxMissing) {
		return "Agent handoff needs tmux on PATH", true
	}
	var agentErr *agent.AgentError
	if !errors.As(err, &agentErr) {
		if mode == HandoffModeWindow || mode == HandoffModeSession {
			return fmt.Sprintf("Failed to open %s in tmux: %v", harness, err), true
		}
		return fmt.Sprintf("Agent %q handoff failed: %v", harness, err), true
	}
	switch agentErr.Kind {
	case agent.ErrKindBinaryNotFound:
		binary := ""
		if agentErr.Binary != "" && agentErr.Binary != harness {
			binary = fmt.Sprintf(" (%s)", agentErr.Binary)
		}
		return fmt.Sprintf("Agent %q%s not on PATH; set default_harness in %s", harness, binary, configHintFile), true
	case agent.ErrKindNoInteractive:
		return fmt.Sprintf("Agent %q has no interactive_args; set interactive_args in %s", harness, configHintFile), true
	case agent.ErrKindUnknownHarness:
		return fmt.Sprintf("Unknown harness %q; set default_harness in %s", harness, configHintFile), true
	case agent.ErrKindInvalidConfig:
		return fmt.Sprintf("Harness %q has empty command; set command in %s", harness, configHintFile), true
	}
	return fmt.Sprintf("Agent %q handoff failed: %v", harness, err), true
}

package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const defaultOwnedDocName = "rio.yaml"

var supportedHTTPMethods = []string{
	"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS",
}

type EditorMode int

const (
	EditorModeCase EditorMode = iota
	EditorModeNewOp
)

type CaseSavedMsg struct {
	TargetPath   string
	OperationKey string
	CaseName     string
	Err          error
}

type OperationAddedMsg struct {
	TargetPath   string
	OperationKey string
	Err          error
}

type paramField struct {
	name     string
	in       openapi.ParameterLocation
	required bool
	input    textinput.Model
}

type Editor struct {
	mode          EditorMode
	width         int
	height        int
	focusIndex    int
	validationErr string
	saving        bool

	overrideKey    string
	specOpts       openapi.ResolveOptions
	specServer     string
	resetRequested bool
	bodyResolved   bool

	entry            OperationEntry
	targetLabel      string
	caseNameInput    textinput.Model
	serverInput      textinput.Model
	paramFields      []paramField
	extraParamsInput textinput.Model
	headersInput     textarea.Model
	bodyInput        textarea.Model

	opNameInput   textinput.Model
	opMethodInput textinput.Model
	opURLInput    textinput.Model
}

func NewCaseEditor(entry OperationEntry, opts openapi.ResolveOptions, specsDir string) *Editor {
	activeExample := opts.Example
	req, resolveErr := entry.Operation.Resolve(opts)

	caseName := newSingleInput("e.g. happy-path", activeExample)
	serverVal := opts.Server
	if serverVal == "" {
		serverVal = initialServerValue(entry.Operation.Servers)
	}
	server := newSingleInput("https://api.example.com", serverVal)

	params := buildParamFields(entry.Operation, activeExample)
	extraVal := applyParamOverrides(params, opts.Params)
	extraParams := newSingleInput("key=value, key2=value2 (optional)", extraVal)

	cookieFromParams := slices.ContainsFunc(params, func(pf paramField) bool {
		return pf.in == openapi.ParamInCookie && pf.input.Value() != ""
	})
	if _, typed := opts.Headers["Cookie"]; !typed && cookieFromParams {
		delete(req.Headers, "Cookie")
	}
	headersVal := initialHeadersValue(entry.Operation, activeExample, req.Headers, resolveErr == nil)
	headers := newMultiInput("Header-Name: value", headersVal, 3)

	bodyVal := ""
	if resolveErr == nil && req.Body != nil {
		bodyVal = formatAnyBody(req.Body)
	}
	body := newMultiInput(`{"key": "value"}`, bodyVal, 6)
	body.MaxHeight = 0
	body.ShowLineNumbers = true

	ed := &Editor{
		mode:             EditorModeCase,
		entry:            entry,
		targetLabel:      targetDisplayLabel(entry, specsDir),
		caseNameInput:    caseName,
		serverInput:      server,
		paramFields:      params,
		extraParamsInput: extraParams,
		headersInput:     headers,
		bodyInput:        body,
		bodyResolved:     resolveErr == nil,
	}
	ed.applyFocus()
	return ed
}

func NewOperationEditor() *Editor {
	name := newSingleInput("e.g. listUsers", "")
	method := newSingleInput("GET", "GET")
	rawURL := newSingleInput("https://api.example.com/users", "")

	ed := &Editor{
		mode:          EditorModeNewOp,
		opNameInput:   name,
		opMethodInput: method,
		opURLInput:    rawURL,
	}
	ed.applyFocus()
	return ed
}

func (e *Editor) Mode() EditorMode {
	return e.mode
}

func (e *Editor) SetError(msg string) {
	e.saving = false
	e.validationErr = msg
}

func (e *Editor) SetSize(width, height int) {
	e.width = width
	e.height = height
	inputWidth := max(width-10, 20)

	if e.mode == EditorModeNewOp {
		e.opNameInput.Width = inputWidth
		e.opMethodInput.Width = inputWidth
		e.opURLInput.Width = inputWidth
		return
	}

	e.caseNameInput.Width = inputWidth
	e.serverInput.Width = inputWidth
	for i := range e.paramFields {
		e.paramFields[i].input.Width = inputWidth
	}
	e.extraParamsInput.Width = inputWidth
	e.headersInput.SetWidth(inputWidth)
	e.bodyInput.SetWidth(inputWidth)

	bodyHeight := max(height-18-len(e.paramFields)*2, 4)
	e.bodyInput.SetHeight(min(bodyHeight, 10))
}

func (e *Editor) Update(msg tea.Msg, saveFn func(*Editor) tea.Cmd) tea.Cmd {
	if e.saving {
		return nil
	}

	keyMsg, isKey := msg.(tea.KeyMsg)
	if !isKey {
		return e.updateFocusedInput(msg)
	}

	switch keyMsg.String() {
	case "ctrl+s":
		if e.mode == EditorModeNewOp {
			return saveFn(e)
		}
		return nil
	case "ctrl+w":
		if e.mode == EditorModeCase {
			return saveFn(e)
		}
		return nil
	case "tab", "ctrl+n":
		e.moveFocus(1)
		return nil
	case "shift+tab", "ctrl+p":
		e.moveFocus(-1)
		return nil
	case "down":
		if !e.isFocusedTextarea() {
			e.moveFocus(1)
			return nil
		}
	case "up":
		if !e.isFocusedTextarea() {
			e.moveFocus(-1)
			return nil
		}
	case "enter":
		if e.mode == EditorModeNewOp {
			if e.focusIndex == e.fieldCount()-1 {
				return saveFn(e)
			}
			e.moveFocus(1)
			return nil
		}
		if !e.isFocusedTextarea() {
			e.moveFocus(1)
			return nil
		}
	}

	e.validationErr = ""
	return e.updateFocusedInput(msg)
}

func (e *Editor) View(styles Styles) string {
	innerWidth := max(e.width-4, 20)
	var b strings.Builder

	if e.mode == EditorModeNewOp {
		e.renderNewOpBody(&b, innerWidth, styles)
	} else {
		e.renderCaseBody(&b, innerWidth, styles)
	}

	if e.validationErr != "" {
		b.WriteString("\n")
		b.WriteString(styles.ErrorTitle.Render("! Validation error: "))
		b.WriteString(styles.ErrorBody.Render(wrapLine(e.validationErr, max(innerWidth-20, 12))))
		b.WriteString("\n")
	}

	if e.saving {
		b.WriteString("\n")
		b.WriteString(styles.Muted.Render("Saving..."))
		b.WriteString("\n")
	}

	return styles.PaneFocused.
		Width(max(e.width-2, 20)).
		Height(max(e.height-2, 8)).
		Render(b.String())
}

func (e *Editor) HelpLine(styles Styles) string {
	if e.mode == EditorModeNewOp {
		return styles.HelpBar.Render("tab/↑/↓ next field • enter/ctrl+s save • esc discard • ctrl+c quit")
	}
	return styles.HelpBar.Render("tab fields • ctrl+s apply • ctrl+w save as case • ctrl+o $EDITOR • ctrl+r reset • esc discard")
}

func (e *Editor) renderCaseBody(b *strings.Builder, innerWidth int, styles Styles) {
	op := e.entry.Operation
	title := fmt.Sprintf("Edit Request — %s %s → %s", strings.ToUpper(op.Method), op.Path, e.targetLabel)
	b.WriteString(styles.PaneTitleFocus.Render(ansi.Truncate(title, innerWidth, "…")))
	b.WriteString("\n\n")

	idx := 0
	writeFieldBlock(b, "Case Name * (ctrl+w save as case only)", e.focusIndex == idx, e.caseNameInput.View(), styles)
	idx++
	writeFieldBlock(b, "Server URL *", e.focusIndex == idx, e.serverInput.View(), styles)
	idx++

	for i := range e.paramFields {
		pf := e.paramFields[i]
		label := fmt.Sprintf("Param %s (%s)", pf.name, pf.in)
		if pf.required {
			label += " *"
		}
		writeFieldBlock(b, label, e.focusIndex == idx, pf.input.View(), styles)
		idx++
	}

	writeFieldBlock(b, "Extra Params (k=v)", e.focusIndex == idx, e.extraParamsInput.View(), styles)
	idx++
	writeFieldBlock(b, "Headers (Key: Value per line · merged over spec headers; deleting a line keeps the spec header)", e.focusIndex == idx, e.headersInput.View(), styles)
	idx++
	writeFieldBlock(b, e.bodyLabel(), e.focusIndex == idx, e.bodyInput.View(), styles)
}

func (e *Editor) renderNewOpBody(b *strings.Builder, innerWidth int, styles Styles) {
	title := "New Operation — add to rio-owned OpenAPI document"
	b.WriteString(styles.PaneTitleFocus.Render(ansi.Truncate(title, innerWidth, "…")))
	b.WriteString("\n\n")

	writeFieldBlock(b, "Operation Name *", e.focusIndex == 0, e.opNameInput.View(), styles)
	writeFieldBlock(b, "Method *", e.focusIndex == 1, e.opMethodInput.View(), styles)
	writeFieldBlock(b, "URL *", e.focusIndex == 2, e.opURLInput.View(), styles)
}

func writeFieldBlock(b *strings.Builder, label string, focused bool, view string, styles Styles) {
	if focused {
		b.WriteString(styles.KeyLabel.Render("▸ " + label))
	} else {
		b.WriteString(styles.SectionLabel.Render("  " + label))
	}
	b.WriteString("\n")
	b.WriteString(view)
	b.WriteString("\n")
}

func (e *Editor) validateAndBuildCase() (openapi.CaseSpec, error) {
	caseName := strings.TrimSpace(e.caseNameInput.Value())
	if caseName == "" {
		return openapi.CaseSpec{}, errors.New("case name is required")
	}

	server := strings.TrimSpace(e.serverInput.Value())
	if server == "" {
		return openapi.CaseSpec{}, errors.New("server URL is required")
	}
	if !isValidHTTPURL(server) {
		return openapi.CaseSpec{}, fmt.Errorf("server URL %q must be an http:// or https:// URL", server)
	}

	params, err := e.collectParams()
	if err != nil {
		return openapi.CaseSpec{}, err
	}

	headers, err := parseHeaderLines(e.headersInput.Value())
	if err != nil {
		return openapi.CaseSpec{}, err
	}

	body, err := parseBodyValue(e.bodyInput.Value(), headers)
	if err != nil {
		return openapi.CaseSpec{}, err
	}

	return openapi.CaseSpec{
		Name:      caseName,
		Server:    server,
		Params:    params,
		Headers:   headers,
		Body:      body,
		Overwrite: true,
	}, nil
}

func (e *Editor) collectParams() (map[string]string, error) {
	params := make(map[string]string)
	for _, pf := range e.paramFields {
		val := strings.TrimSpace(pf.input.Value())
		if val == "" && pf.required {
			return nil, fmt.Errorf("required parameter %q is empty", pf.name)
		}
		if val != "" {
			params[pf.name] = val
		}
	}

	extra, err := parseExtraParams(e.extraParamsInput.Value())
	if err != nil {
		return nil, err
	}
	maps.Copy(params, extra)
	if len(params) == 0 {
		return nil, nil
	}
	return params, nil
}

func (e *Editor) validateAndBuildNewOp() (string, openapi.OperationSpec, error) {
	name := strings.TrimSpace(e.opNameInput.Value())
	if name == "" {
		return "", openapi.OperationSpec{}, errors.New("operation name is required")
	}

	method := strings.ToUpper(strings.TrimSpace(e.opMethodInput.Value()))
	if !slices.Contains(supportedHTTPMethods, method) {
		return "", openapi.OperationSpec{}, fmt.Errorf("unsupported HTTP method %q", method)
	}

	rawURL := strings.TrimSpace(e.opURLInput.Value())
	if rawURL == "" {
		return "", openapi.OperationSpec{}, errors.New("URL is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || !isValidHTTPURL(rawURL) {
		return "", openapi.OperationSpec{}, fmt.Errorf("URL %q must be an http:// or https:// URL", rawURL)
	}

	serverURL := u.Scheme + "://" + u.Host
	opPath := u.Path
	if opPath == "" {
		opPath = "/"
	}

	return serverURL, openapi.OperationSpec{
		OperationID: name,
		Method:      method,
		Path:        opPath,
	}, nil
}

func (e *Editor) fieldCount() int {
	if e.mode == EditorModeNewOp {
		return 3
	}
	return 5 + len(e.paramFields)
}

func (e *Editor) isFocusedTextarea() bool {
	if e.mode == EditorModeNewOp {
		return false
	}
	headersIdx := 3 + len(e.paramFields)
	return e.focusIndex >= headersIdx
}

func (e *Editor) moveFocus(delta int) {
	count := e.fieldCount()
	e.focusIndex = (e.focusIndex + delta + count) % count
	e.applyFocus()
}

func (e *Editor) applyFocus() {
	if e.mode == EditorModeNewOp {
		e.opNameInput.Blur()
		e.opMethodInput.Blur()
		e.opURLInput.Blur()
		switch e.focusIndex {
		case 0:
			e.opNameInput.Focus()
		case 1:
			e.opMethodInput.Focus()
		case 2:
			e.opURLInput.Focus()
		}
		return
	}

	e.blurCaseInputs()
	e.focusCaseInput(e.focusIndex)
}

func (e *Editor) blurCaseInputs() {
	e.caseNameInput.Blur()
	e.serverInput.Blur()
	for i := range e.paramFields {
		e.paramFields[i].input.Blur()
	}
	e.extraParamsInput.Blur()
	e.headersInput.Blur()
	e.bodyInput.Blur()
}

func (e *Editor) focusCaseInput(idx int) {
	paramCount := len(e.paramFields)
	switch {
	case idx == 0:
		e.caseNameInput.Focus()
	case idx == 1:
		e.serverInput.Focus()
	case idx >= 2 && idx < 2+paramCount:
		e.paramFields[idx-2].input.Focus()
	case idx == 2+paramCount:
		e.extraParamsInput.Focus()
	case idx == 3+paramCount:
		e.headersInput.Focus()
	case idx == 4+paramCount:
		e.bodyInput.Focus()
	}
}

func (e *Editor) updateFocusedInput(msg tea.Msg) tea.Cmd {
	if e.mode == EditorModeNewOp {
		return e.updateNewOpInput(msg)
	}
	return e.updateCaseInput(msg)
}

func (e *Editor) updateNewOpInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch e.focusIndex {
	case 0:
		e.opNameInput, cmd = e.opNameInput.Update(msg)
	case 1:
		e.opMethodInput, cmd = e.opMethodInput.Update(msg)
	case 2:
		e.opURLInput, cmd = e.opURLInput.Update(msg)
	}
	return cmd
}

func (e *Editor) updateCaseInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	paramCount := len(e.paramFields)
	switch {
	case e.focusIndex == 0:
		e.caseNameInput, cmd = e.caseNameInput.Update(msg)
	case e.focusIndex == 1:
		e.serverInput, cmd = e.serverInput.Update(msg)
	case e.focusIndex >= 2 && e.focusIndex < 2+paramCount:
		idx := e.focusIndex - 2
		e.paramFields[idx].input, cmd = e.paramFields[idx].input.Update(msg)
	case e.focusIndex == 2+paramCount:
		e.extraParamsInput, cmd = e.extraParamsInput.Update(msg)
	case e.focusIndex == 3+paramCount:
		e.headersInput, cmd = e.headersInput.Update(msg)
	case e.focusIndex == 4+paramCount:
		e.bodyInput, cmd = e.bodyInput.Update(msg)
	}
	return cmd
}

func saveCaseCmd(specsDir string, entry OperationEntry, caseSpec openapi.CaseSpec, timeout time.Duration) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		targetPath, err := saveCaseToOwnedDoc(ctx, entry, caseSpec)
		if err != nil {
			return CaseSavedMsg{Err: err}
		}

		opKey := relativeDocLabel(specsDir, targetPath) + "::" + entry.Operation.Method + " " + entry.Operation.Path
		return CaseSavedMsg{
			TargetPath:   targetPath,
			OperationKey: opKey,
			CaseName:     caseSpec.Name,
		}
	}
}

func saveCaseToOwnedDoc(ctx context.Context, entry OperationEntry, caseSpec openapi.CaseSpec) (string, error) {
	owned, err := openapi.IsOwned(ctx, entry.DocPath)
	if err != nil {
		return "", fmt.Errorf("check ownership of %s: %w", entry.DocPath, err)
	}

	selector := entry.Operation.DisplayName()
	if owned {
		if err := openapi.SaveCase(ctx, entry.DocPath, selector, caseSpec); err != nil {
			return "", err
		}
		return entry.DocPath, nil
	}

	companionPath := openapi.CompanionPath(entry.DocPath)
	if err := ensureCompanionHasOperation(ctx, companionPath, entry, caseSpec.Server); err != nil {
		return "", err
	}
	if err := openapi.SaveCase(ctx, companionPath, selector, caseSpec); err != nil {
		return "", err
	}
	return companionPath, nil
}

func ensureCompanionHasOperation(ctx context.Context, companionPath string, entry OperationEntry, serverURL string) error {
	op := entry.Operation
	opSpec := openapi.OperationSpec{
		OperationID: op.OperationID,
		Method:      op.Method,
		Path:        op.Path,
		Summary:     op.Summary,
	}

	_, err := os.Stat(companionPath)
	if errors.Is(err, os.ErrNotExist) {
		title := strings.TrimSuffix(filepath.Base(entry.DocPath), filepath.Ext(entry.DocPath))
		if title == "" {
			title = "rio"
		}
		return openapi.Scaffold(ctx, companionPath, openapi.ScaffoldSpec{
			Title:     title,
			ServerURL: serverURL,
			Operation: opSpec,
		})
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", companionPath, err)
	}

	err = openapi.AddOperation(ctx, companionPath, opSpec)
	if err != nil && !errors.Is(err, openapi.ErrOperationExists) {
		return err
	}
	return nil
}

func addOperationCmd(
	specsDir string,
	existingPaths []string,
	selectedPath string,
	serverURL string,
	opSpec openapi.OperationSpec,
	timeout time.Duration,
) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		targetPath, err := addOperationToOwnedDoc(ctx, specsDir, existingPaths, selectedPath, serverURL, opSpec)
		if err != nil {
			return OperationAddedMsg{Err: err}
		}

		opPath := opSpec.Path
		if !strings.HasPrefix(opPath, "/") {
			opPath = "/" + opPath
		}
		opKey := relativeDocLabel(specsDir, targetPath) + "::" + strings.ToUpper(opSpec.Method) + " " + opPath
		return OperationAddedMsg{
			TargetPath:   targetPath,
			OperationKey: opKey,
		}
	}
}

func addOperationToOwnedDoc(
	ctx context.Context,
	specsDir string,
	existingPaths []string,
	selectedPath string,
	serverURL string,
	opSpec openapi.OperationSpec,
) (string, error) {
	if target, found := findOwnedTargetDoc(ctx, selectedPath, existingPaths); found {
		if err := openapi.AddOperation(ctx, target, opSpec); err != nil {
			return "", err
		}
		return target, nil
	}

	dir := specsDir
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	target := filepath.Join(dir, defaultOwnedDocName)
	if err := openapi.Scaffold(ctx, target, openapi.ScaffoldSpec{
		Title:     "rio",
		ServerURL: serverURL,
		Operation: opSpec,
	}); err != nil {
		return "", err
	}
	return target, nil
}

func findOwnedTargetDoc(ctx context.Context, selectedPath string, existingPaths []string) (string, bool) {
	if selectedPath != "" {
		if owned, err := openapi.IsOwned(ctx, selectedPath); err == nil && owned {
			return selectedPath, true
		}
	}
	for _, p := range existingPaths {
		if p == "" || p == selectedPath {
			continue
		}
		if owned, err := openapi.IsOwned(ctx, p); err == nil && owned {
			return p, true
		}
	}
	return "", false
}

func newSingleInput(placeholder, value string) textinput.Model {
	in := textinput.New()
	in.Placeholder = placeholder
	in.SetValue(value)
	in.Prompt = ""
	return in
}

func newMultiInput(placeholder, value string, height int) textarea.Model {
	ta := textarea.New()
	ta.Placeholder = placeholder
	ta.SetValue(value)
	ta.SetHeight(height)
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	return ta
}

func initialServerValue(servers []string) string {
	for _, srv := range servers {
		if isValidHTTPURL(srv) {
			return srv
		}
	}
	if len(servers) > 0 {
		return servers[0]
	}
	return ""
}

func buildParamFields(op openapi.Operation, activeExample string) []paramField {
	fields := make([]paramField, 0, len(op.Parameters))
	seen := make(map[string]bool)

	for _, p := range op.Parameters {
		if p.In == openapi.ParamInHeader {
			continue
		}
		seen[p.Name] = true
		val := resolveInitialParamValue(p, activeExample)
		required := p.Required || p.In == openapi.ParamInPath
		fields = append(fields, paramField{
			name:     p.Name,
			in:       p.In,
			required: required,
			input:    newSingleInput(p.Name, val),
		})
	}

	for _, name := range extractPathParamNames(op.Path) {
		if seen[name] {
			continue
		}
		seen[name] = true
		fields = append(fields, paramField{
			name:     name,
			in:       openapi.ParamInPath,
			required: true,
			input:    newSingleInput(name, ""),
		})
	}

	return fields
}

func applyParamOverrides(fields []paramField, overrides map[string]string) string {
	if len(overrides) == 0 {
		return ""
	}
	rest := maps.Clone(overrides)
	for i := range fields {
		if val, ok := rest[fields[i].name]; ok {
			fields[i].input.SetValue(val)
			delete(rest, fields[i].name)
		}
	}
	parts := make([]string, 0, len(rest))
	for _, k := range slices.Sorted(maps.Keys(rest)) {
		parts = append(parts, k+"="+rest[k])
	}
	return strings.Join(parts, ", ")
}

func resolveInitialParamValue(p openapi.Parameter, activeExample string) string {
	if activeExample != "" {
		if val, ok := p.NamedExamples[activeExample]; ok {
			return contracts.FormatScalar(val)
		}
	}
	if p.HasExample {
		return contracts.FormatScalar(p.Example)
	}
	return ""
}

func extractPathParamNames(opPath string) []string {
	parts := strings.Split(opPath, "{")
	if len(parts) <= 1 {
		return nil
	}
	names := make([]string, 0, len(parts)-1)
	seen := make(map[string]bool)
	for _, part := range parts[1:] {
		name, _, found := strings.Cut(part, "}")
		name = strings.TrimSpace(name)
		if found && name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

func initialHeadersValue(op openapi.Operation, activeExample string, resolved map[string]string, hasResolved bool) string {
	headers := make(map[string]string)
	if hasResolved {
		maps.Copy(headers, resolved)
	} else {
		for _, p := range op.Parameters {
			if p.In != openapi.ParamInHeader {
				continue
			}
			if val := resolveInitialParamValue(p, activeExample); val != "" {
				headers[p.Name] = val
			}
		}
	}

	if len(headers) == 0 {
		return ""
	}
	lines := make([]string, 0, len(headers))
	for _, k := range slices.Sorted(maps.Keys(headers)) {
		lines = append(lines, fmt.Sprintf("%s: %s", k, headers[k]))
	}
	return strings.Join(lines, "\n")
}

func targetDisplayLabel(entry OperationEntry, specsDir string) string {
	if entry.Owned {
		return entry.DocLabel
	}
	companion := openapi.CompanionPath(entry.DocPath)
	return relativeDocLabel(specsDir, companion) + " (companion)"
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func parseHeaderLines(raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	headers := make(map[string]string)
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid header %q: expected Key: Value", line)
		}
		headers[k] = strings.TrimSpace(v)
	}
	if len(headers) == 0 {
		return nil, nil
	}
	return headers, nil
}

func parseExtraParams(raw string) (map[string]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	params := make(map[string]string)
	for _, part := range strings.Split(trimmed, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid parameter %q: expected key=value", part)
		}
		params[k] = strings.TrimSpace(v)
	}
	return params, nil
}

func parseBodyValue(raw string, headers map[string]string) (any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}

	contentType := findHeaderCaseInsensitive(headers, "Content-Type")
	if contentType == "" || isJSONContentType(contentType) {
		if err := validateJSONBody(raw); err != nil {
			return nil, err
		}
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
			return nil, fmt.Errorf("invalid JSON body: %w", err)
		}
		return parsed, nil
	}

	return trimmed, nil
}

func findHeaderCaseInsensitive(headers map[string]string, target string) string {
	for k, v := range headers {
		if strings.EqualFold(k, target) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func isJSONContentType(ct string) bool {
	mediaType, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(ct)), ";")
	mediaType = strings.TrimSpace(mediaType)
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

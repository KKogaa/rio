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
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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

	vim      vimMode
	pending  string
	cmdInput textinput.Model
	notice   string

	register   vimRegister
	histories  map[fieldRef]*vimHistory
	change     *vimSnapshot
	wantColumn int
	quitHinted bool
	// saved holds the field values at open or last apply, for the dirty guard.
	saved []string
	// specValues holds the values of a fresh spec editor; nil for New Operation.
	specValues []string
	// stored reports that the store holds an override for overrideKey.
	stored bool
}

func NewCaseEditor(entry OperationEntry, opts openapi.ResolveOptions, specsDir string) *Editor {
	activeExample := opts.Example
	req, resolveErr := entry.Operation.Resolve(opts)

	caseName := newSingleInput("e.g. happy-path", activeExample)
	serverVal := opts.Server
	if serverVal == "" {
		serverVal = initialServerValue(entry.Operation.Servers)
	}
	server := newSingleInput("e.g. https://api.example.com", serverVal)

	params := buildParamFields(entry.Operation, activeExample)
	extraVal := applyParamOverrides(params, opts.Params)
	extraParams := newSingleInput("e.g. key=value, key2=value2", extraVal)

	cookieFromParams := slices.ContainsFunc(params, func(pf paramField) bool {
		return pf.in == openapi.ParamInCookie && pf.input.Value() != ""
	})
	if _, typed := opts.Headers["Cookie"]; !typed && cookieFromParams {
		delete(req.Headers, "Cookie")
	}
	headersVal := initialHeadersValue(entry.Operation, activeExample, req.Headers, resolveErr == nil)
	headers := newMultiInput("e.g. Header-Name: value", headersVal, 3)

	bodyVal := ""
	if resolveErr == nil && req.Body != nil {
		bodyVal = formatAnyBody(req.Body)
	}
	body := newMultiInput(`e.g. {"key": "value"}`, bodyVal, 6)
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
		cmdInput:         newCommandInput(),
		wantColumn:       -1,
	}
	ed.applyFocus()
	ed.saved = ed.values()
	return ed
}

func NewOperationEditor() *Editor {
	name := newSingleInput("e.g. listUsers", "")
	method := newSingleInput("e.g. GET", "GET")
	rawURL := newSingleInput("e.g. https://api.example.com/users", "")

	ed := &Editor{
		mode:          EditorModeNewOp,
		opNameInput:   name,
		opMethodInput: method,
		opURLInput:    rawURL,
		cmdInput:      newCommandInput(),
		wantColumn:    -1,
	}
	ed.applyFocus()
	ed.saved = ed.values()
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
	inputWidth := max(width-8, 20)

	singleLine := 0
	for _, ref := range e.fields() {
		if isTextarea(ref) {
			e.textArea(ref).SetWidth(inputWidth)
			continue
		}
		e.singleInput(ref).Width = inputWidth
		singleLine++
	}
	if e.mode == EditorModeNewOp {
		return
	}

	const headerHeight, headersBoxHeight, bodyBorders = 4, 5, 2
	bodyHeight := height - headerHeight - 3*singleLine - headersBoxHeight - bodyBorders
	e.bodyInput.SetHeight(min(max(bodyHeight, 3), 15))
}

func (e *Editor) View(styles Styles) string {
	header := e.headerLines(styles)
	boxes := e.renderBoxes(styles)
	if len(header)+lipgloss.Height(boxes[e.focusIndex])+2 > e.height {
		header = header[:1]
	}
	available := max(e.height-len(header), 3)
	body := strings.Join(append(header, windowBoxes(boxes, e.focusIndex, available, styles)...), "\n")
	// Padding keeps the mode line at the bottom of the screen.
	return lipgloss.NewStyle().Height(e.height).MaxHeight(e.height).Render(body)
}

func (e *Editor) headerLines(styles Styles) []string {
	width := max(e.width, 20)
	if e.mode == EditorModeNewOp {
		return []string{
			ansi.Truncate(e.titleLine("New Operation", styles), width, "…"),
			ansi.Truncate(styles.Muted.Render("adds to a rio-owned OpenAPI document"), width, "…"),
			"",
		}
	}
	op := e.entry.Operation
	method := strings.ToUpper(op.Method)
	request := styles.MethodStyle(method).Render(method) + " " + op.Path
	if op.OperationID != "" {
		request += " · " + op.OperationID
	}
	request += " · doc: " + e.entry.DocLabel
	return []string{
		ansi.Truncate(e.titleLine("Edit Request", styles), width, "…"),
		ansi.Truncate(request, width, "…"),
		ansi.Truncate(styles.Muted.Render(":wspec target → "+e.targetLabel), width, "…"),
		"",
	}
}

func (e *Editor) titleLine(title string, styles Styles) string {
	line := styles.PaneTitleFocus.Render(title)
	if e.dirty() {
		line += "  " + styles.FieldChanged.Render("[+] unsaved")
	}
	if e.stored {
		line += "  " + styles.Muted.Render("● edited — saved in rio, spec unchanged")
	}
	return line
}

func (e *Editor) renderBoxes(styles Styles) []string {
	refs := e.fields()
	boxes := make([]string, len(refs))
	for i, ref := range refs {
		box := fieldBox{title: e.fieldTitle(ref), changed: e.differsFromSpec(i), state: boxIdle}
		if i == e.focusIndex {
			box.state = e.focusedBoxState()
		}
		box.body = e.fieldView(ref)
		boxes[i] = renderFieldBox(box, max(e.width, 24), styles)
	}
	return boxes
}

func (e *Editor) focusedBoxState() boxState {
	if e.vim == vimInsert {
		return boxInsert
	}
	return boxFocused
}

func (e *Editor) differsFromSpec(idx int) bool {
	if idx >= len(e.specValues) || e.fields()[idx].kind == fieldCaseName {
		return false
	}
	return e.value(e.fields()[idx]) != e.specValues[idx]
}

func (e *Editor) fieldView(ref fieldRef) string {
	if isTextarea(ref) {
		return e.textArea(ref).View()
	}
	return e.singleInput(ref).View()
}

func (e *Editor) fieldTitle(ref fieldRef) string {
	switch ref.kind {
	case fieldServer:
		return "Server URL *"
	case fieldParam:
		pf := e.paramFields[ref.param]
		title := fmt.Sprintf("Param %s (%s)", pf.name, pf.in)
		if pf.required {
			title += " *"
		}
		return title
	case fieldExtraParams:
		return "Extra params · key=value, comma separated"
	case fieldHeaders:
		return "Headers · Key: Value per line · merged over spec headers"
	case fieldBody:
		return e.bodyLabel()
	case fieldCaseName:
		return "Case name · used only by :wspec"
	case fieldOpName:
		return "Operation name *"
	case fieldOpMethod:
		return "Method *"
	default:
		return "URL *"
	}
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
	if !isServerValue(server) {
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
	if err != nil || !env.IsValidHTTPURL(rawURL) {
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

type fieldKind int

const (
	fieldServer fieldKind = iota
	fieldParam
	fieldExtraParams
	fieldHeaders
	fieldBody
	fieldCaseName
	fieldOpName
	fieldOpMethod
	fieldOpURL
)

type fieldRef struct {
	kind  fieldKind
	param int
}

func (e *Editor) fields() []fieldRef {
	if e.mode == EditorModeNewOp {
		return []fieldRef{{kind: fieldOpName}, {kind: fieldOpMethod}, {kind: fieldOpURL}}
	}
	refs := []fieldRef{{kind: fieldServer}}
	for i := range e.paramFields {
		refs = append(refs, fieldRef{kind: fieldParam, param: i})
	}
	return append(refs,
		fieldRef{kind: fieldExtraParams},
		fieldRef{kind: fieldHeaders},
		fieldRef{kind: fieldBody},
		fieldRef{kind: fieldCaseName},
	)
}

func (e *Editor) focusedRef() fieldRef {
	return e.fields()[e.focusIndex]
}

func (e *Editor) indexOf(kind fieldKind) int {
	return slices.IndexFunc(e.fields(), func(r fieldRef) bool { return r.kind == kind })
}

func isTextarea(ref fieldRef) bool {
	return ref.kind == fieldHeaders || ref.kind == fieldBody
}

func (e *Editor) singleInput(ref fieldRef) *textinput.Model {
	switch ref.kind {
	case fieldServer:
		return &e.serverInput
	case fieldParam:
		return &e.paramFields[ref.param].input
	case fieldExtraParams:
		return &e.extraParamsInput
	case fieldCaseName:
		return &e.caseNameInput
	case fieldOpName:
		return &e.opNameInput
	case fieldOpMethod:
		return &e.opMethodInput
	default:
		return &e.opURLInput
	}
}

func (e *Editor) textArea(ref fieldRef) *textarea.Model {
	if ref.kind == fieldHeaders {
		return &e.headersInput
	}
	return &e.bodyInput
}

func (e *Editor) value(ref fieldRef) string {
	if isTextarea(ref) {
		return e.textArea(ref).Value()
	}
	return e.singleInput(ref).Value()
}

func (e *Editor) values() []string {
	refs := e.fields()
	values := make([]string, len(refs))
	for i, ref := range refs {
		values[i] = e.value(ref)
	}
	return values
}

func (e *Editor) moveFocus(delta int) {
	count := len(e.fields())
	e.setFocus((e.focusIndex + delta + count) % count)
}

func (e *Editor) setFocus(idx int) {
	e.commitChange()
	e.focusIndex = min(max(idx, 0), len(e.fields())-1)
	e.applyFocus()
	if e.vim == vimInsert {
		e.beginChange()
		return
	}
	ref := e.focusedRef()
	b := e.buffer(ref)
	b.clampNormal()
	e.place(ref, b)
}

func (e *Editor) applyFocus() {
	e.blurAll()
	if e.vim == vimCommand {
		return
	}
	ref := e.focusedRef()
	mode := cursor.CursorStatic
	if e.vim == vimInsert {
		mode = cursor.CursorBlink
	}
	e.setCursorMode(ref, mode)
	if isTextarea(ref) {
		e.textArea(ref).Focus()
		return
	}
	e.singleInput(ref).Focus()
}

func (e *Editor) blurAll() {
	for _, ref := range e.fields() {
		if isTextarea(ref) {
			e.textArea(ref).Blur()
			continue
		}
		e.singleInput(ref).Blur()
	}
}

func (e *Editor) updateFocusedInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	ref := e.focusedRef()
	if isTextarea(ref) {
		area := e.textArea(ref)
		*area, cmd = area.Update(msg)
		return cmd
	}
	input := e.singleInput(ref)
	*input, cmd = input.Update(msg)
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
	in.CursorStart()
	in.Prompt = ""
	in.PlaceholderStyle = DefaultStyles().Placeholder
	return in
}

func newMultiInput(placeholder, value string, height int) textarea.Model {
	ta := textarea.New()
	ta.Placeholder = placeholder
	ta.SetValue(value)
	ta.SetHeight(height)
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.FocusedStyle.Placeholder = DefaultStyles().Placeholder
	ta.BlurredStyle.Placeholder = DefaultStyles().Placeholder
	// SetValue leaves the cursor below an unscrolled viewport; start at the top so scrolling lines up.
	ta.Focus()
	ta, _ = ta.Update(tea.KeyMsg{Type: tea.KeyCtrlHome})
	ta.Blur()
	return ta
}

func initialServerValue(servers []string) string {
	for _, srv := range servers {
		if env.IsValidHTTPURL(srv) {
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
			input:    newSingleInput("e.g. "+p.Name, val),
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
			input:    newSingleInput("e.g. "+name, ""),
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

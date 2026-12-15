package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
	tea "github.com/charmbracelet/bubbletea"
)

func applyOverride(o store.Override, opts openapi.ResolveOptions) openapi.ResolveOptions {
	if o.Server != "" {
		opts.Server = o.Server
	}
	opts.Params = o.Params
	opts.Headers = o.Headers
	opts.Body = o.Body
	opts.HasBody = o.HasBody
	return opts
}

func (m Model) overrideFor(entry OperationEntry, example string) (store.Override, bool) {
	o, ok := m.overrides[resultKey(entry, example)]
	return o, ok
}

func (m Model) requestBadge() string {
	entry, ok := m.specList.Selected()
	if !ok {
		return ""
	}
	if _, edited := m.overrideFor(entry, m.activeExample(entry)); edited {
		return "[edited]"
	}
	return ""
}

func (m Model) specResolveOptions(entry OperationEntry, example string) openapi.ResolveOptions {
	return openapi.ResolveOptions{Example: example, Server: m.sessionServerFor(entry)}
}

// newTemplateEditor prefills an editor that keeps {{var}} templates. A templated
// server cannot resolve, so a stand-in fills in the other fields.
func newTemplateEditor(entry OperationEntry, opts openapi.ResolveOptions, specsDir string) *Editor {
	server := opts.Server
	if server == "" {
		server = initialServerValue(entry.Operation.Servers)
	}
	if !env.HasPlaceholder(server) {
		return NewCaseEditor(entry, opts, specsDir)
	}
	opts.Server = standInServer
	ed := NewCaseEditor(entry, opts, specsDir)
	ed.serverInput.SetValue(server)
	return ed
}

func (m Model) openRequestEditor(focusBody bool) (tea.Model, tea.Cmd) {
	entry, ok := m.specList.Selected()
	if !ok {
		return m, nil
	}
	example := m.activeExample(entry)
	ed := newTemplateEditor(entry, m.resolveOptions(entry, example), m.specsDir)
	ed.setSpecBaseline(m.specResolveOptions(entry, example))
	ed.overrideKey = resultKey(entry, example)
	if focusBody {
		ed.focusBody()
	}
	if m.layout.Width > 0 && m.layout.Height > 0 {
		ed.SetSize(m.layout.Width, max(m.layout.Height-m.layout.HeaderHeight-1, 8))
	}
	m.editor = ed
	return m, nil
}

func (m Model) handleRequestEditorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	ed := m.editor
	if ed == nil || ed.Mode() != EditorModeCase || ed.saving {
		return m, nil, false
	}
	switch msg.String() {
	case "ctrl+s":
		next, cmd := m.applyEditorOverride()
		return next, cmd, true
	case "ctrl+o":
		next, cmd := m.openExternalEditor()
		return next, cmd, true
	case "ctrl+r":
		ed.resetFromSpec()
		return m, nil, true
	}
	return m, nil, false
}

func (m Model) applyEditorOverride() (tea.Model, tea.Cmd) {
	ed := m.editor
	opKey, caseName, _ := strings.Cut(ed.overrideKey, "\x00")
	var persist tea.Cmd
	if ed.resetRequested {
		delete(m.overrides, ed.overrideKey)
		persist = m.deleteOverrideCmd(opKey, caseName)
	} else {
		o, err := ed.buildOverride()
		if err != nil {
			ed.SetError(err.Error())
			return m, nil
		}
		o.OpKey, o.Case = opKey, caseName
		m.overrides[ed.overrideKey] = o
		persist = m.saveOverrideCmd(o)
	}
	m.editor = nil
	m.syncSelectedContent(false)
	return m, persist
}

func (e *Editor) setSpecBaseline(opts openapi.ResolveOptions) {
	e.specOpts = opts
	e.specServer = opts.Server
	if e.specServer == "" {
		e.specServer = initialServerValue(e.entry.Operation.Servers)
	}
}

func (e *Editor) focusBody() {
	e.focusIndex = e.fieldCount() - 1
	e.applyFocus()
}

func (e *Editor) resetFromSpec() {
	fresh := newTemplateEditor(e.entry, e.specOpts, "")
	e.serverInput = fresh.serverInput
	e.paramFields = fresh.paramFields
	e.extraParamsInput = fresh.extraParamsInput
	e.headersInput = fresh.headersInput
	e.bodyInput = fresh.bodyInput
	e.bodyResolved = fresh.bodyResolved
	e.resetRequested = true
	e.validationErr = ""
	e.SetSize(e.width, e.height)
	e.applyFocus()
}

func (e *Editor) buildOverride() (store.Override, error) {
	server := strings.TrimSpace(e.serverInput.Value())
	switch {
	case server == e.specServer:
		server = ""
	case server != "" && !isServerValue(server):
		return store.Override{}, fmt.Errorf("server URL %q must be an http:// or https:// URL", server)
	}

	params, err := e.collectParams()
	if err != nil {
		return store.Override{}, err
	}
	headers, err := parseHeaderLines(e.headersInput.Value())
	if err != nil {
		return store.Override{}, err
	}
	body, err := parseBodyValue(e.bodyInput.Value(), headers)
	if err != nil {
		return store.Override{}, err
	}
	contentType := findHeaderCaseInsensitive(headers, "Content-Type")
	if body != nil && (contentType == "" || isJSONContentType(contentType)) {
		body = json.RawMessage(strings.TrimSpace(e.bodyInput.Value()))
	}
	return store.Override{
		Server:  server,
		Params:  maps.Clone(params),
		Headers: headers,
		Body:    body,
		HasBody: body != nil || e.bodyResolved,
	}, nil
}

func (e *Editor) bodyLabel() string {
	raw := e.bodyInput.Value()
	headers, err := parseHeaderLines(e.headersInput.Value())
	if err != nil {
		return "Body"
	}
	contentType := findHeaderCaseInsensitive(headers, "Content-Type")
	if contentType != "" && !isJSONContentType(contentType) {
		return "Body · text (" + contentType + ")"
	}
	if strings.TrimSpace(raw) == "" {
		return "Body · empty"
	}
	if err := validateJSONBody(raw); err != nil {
		return "Body · " + err.Error()
	}
	return "Body · valid JSON"
}

func validateJSONBody(raw string) error {
	var parsed any
	err := json.Unmarshal([]byte(raw), &parsed)
	if err == nil {
		return nil
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		line, col := jsonErrorPosition(raw, syntaxErr.Offset)
		return fmt.Errorf("invalid JSON at %d:%d: %s", line, col, syntaxErr.Error())
	}
	return fmt.Errorf("invalid JSON: %w", err)
}

func jsonErrorPosition(raw string, offset int64) (line, col int) {
	idx := min(max(int(offset)-1, 0), len(raw))
	line, col = 1, 1
	for _, r := range raw[:idx] {
		if r == '\n' {
			line++
			col = 1
			continue
		}
		col++
	}
	return line, col
}

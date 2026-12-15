package tui

import (
	"strings"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type serverPrompt struct {
	docLabel  string
	input     textinput.Model
	err       string
	sendAfter bool
}

func newServerPrompt(entry OperationEntry, current string, sendAfter bool) *serverPrompt {
	value := current
	if value == "" {
		value = firstRelativeServer(entry.Operation)
	}
	in := newSingleInput("http://localhost:8080", value)
	in.Focus()
	in.CursorEnd()
	return &serverPrompt{docLabel: entry.DocLabel, input: in, sendAfter: sendAfter}
}

func firstRelativeServer(op openapi.Operation) string {
	for _, srv := range op.Servers {
		if !isValidHTTPURL(srv) && !isTemplateBase(srv) {
			return srv
		}
	}
	return ""
}

func hasAbsoluteServer(op openapi.Operation) bool {
	for _, srv := range op.Servers {
		if isValidHTTPURL(srv) || isTemplateBase(srv) {
			return true
		}
	}
	return false
}

// isTemplateBase reports a server like {{baseUrl}}/v1, absolute once expanded.
func isTemplateBase(server string) bool {
	return strings.HasPrefix(server, "{{") || strings.Contains(server, "://{{")
}

// isServerValue accepts an http(s) URL or a template that may expand to one.
func isServerValue(value string) bool {
	return isValidHTTPURL(value) || env.HasPlaceholder(value)
}

func joinServerPath(base, rel string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" || strings.HasSuffix(base, "/"+rel) {
		return base
	}
	return base + "/" + rel
}

func (m Model) sessionServerFor(entry OperationEntry) string {
	base := m.sessionServers[entry.DocLabel]
	if base == "" || hasAbsoluteServer(entry.Operation) {
		return base
	}
	return joinServerPath(base, firstRelativeServer(entry.Operation))
}

func (m Model) resolveOptions(entry OperationEntry, example string) openapi.ResolveOptions {
	opts := m.specResolveOptions(entry, example)
	if o, ok := m.overrideFor(entry, example); ok {
		return applyOverride(o, opts)
	}
	return opts
}

func (m Model) openServerPrompt(entry OperationEntry, sendAfter bool) (tea.Model, tea.Cmd) {
	m.serverPrompt = newServerPrompt(entry, m.sessionServers[entry.DocLabel], sendAfter)
	return m, textinput.Blink
}

func (m Model) openServerPromptKey() (tea.Model, tea.Cmd) {
	entry, ok := m.specList.Selected()
	if !ok {
		return m, nil
	}
	return m.openServerPrompt(entry, false)
}

func (m Model) handleServerPromptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.serverPrompt
	switch msg.Type {
	case tea.KeyCtrlC:
		m.cancelActiveRun()
		return m, m.quit()
	case tea.KeyEsc:
		m.serverPrompt = nil
		return m, nil
	case tea.KeyEnter:
		value := strings.TrimSpace(p.input.Value())
		if value == "" && m.sessionServers[p.docLabel] != "" {
			return m.clearServerOverride()
		}
		if !isServerValue(value) {
			p.err = "server URL must start with http:// or https:// and include a host"
			return m, nil
		}
		server := strings.TrimRight(value, "/")
		m.sessionServers[p.docLabel] = server
		m.serverPrompt = nil
		m.syncSelectedContent(false)
		persist := m.saveServerCmd(p.docLabel, server)
		if p.sendAfter {
			next, send := m.triggerSend()
			return next, tea.Batch(persist, send)
		}
		return m, persist
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	p.err = ""
	return m, cmd
}

func (m Model) clearServerOverride() (tea.Model, tea.Cmd) {
	docLabel := m.serverPrompt.docLabel
	delete(m.sessionServers, docLabel)
	m.serverPrompt = nil
	m.syncSelectedContent(false)
	return m, m.deleteServerCmd(docLabel)
}

func (m Model) serverPromptView() string {
	p := m.serverPrompt
	var b strings.Builder
	b.WriteString(m.styles.PaneTitleFocus.Render("Server URL"))
	b.WriteString("\n\n")
	b.WriteString(m.styles.Muted.Render("Saved for this document in rio's local store. Never written to the OpenAPI file. Submit empty to remove it."))
	b.WriteString("\n\n")
	b.WriteString(p.input.View())
	b.WriteString("\n")
	if p.err != "" {
		b.WriteString("\n")
		b.WriteString(m.styles.ErrorTitle.Render("! Validation error: "))
		b.WriteString(m.styles.ErrorBody.Render(p.err))
		b.WriteString("\n")
	}
	box := m.styles.PaneFocused.
		Width(max(m.layout.Width-2, 20)).
		Height(max(m.layout.Height-m.layout.HeaderHeight-3, 6)).
		Render(b.String())
	help := m.styles.HelpBar.Render("enter confirm • esc cancel")
	return lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(), box, help)
}

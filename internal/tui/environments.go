package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// envState holds the environments; list is sorted by name.
type envState struct {
	list    []env.Environment
	active  string
	changed bool
}

type envMode int

const (
	envList envMode = iota
	envNaming
	envEditing
	envConfirmDelete
)

// envView is the environments overlay. Cursor 0 is "none", then one row per environment.
type envView struct {
	mode   envMode
	cursor int
	name   textinput.Model
	vars   textarea.Model
	err    string
}

const noEnvName = "none"

func (s envState) index(name string) int {
	return slices.IndexFunc(s.list, func(e env.Environment) bool { return e.Name == name })
}

func (m Model) activeVars() []env.Var {
	if i := m.envs.index(m.envs.active); i >= 0 {
		return m.envs.list[i].Vars
	}
	return nil
}

func (m Model) restoreEnvironments(list []env.Environment, active string) Model {
	if !m.envs.changed {
		m.envs.list, m.envs.active = list, active
	}
	return m
}

func (m Model) openEnvView() (tea.Model, tea.Cmd) {
	m.envView = &envView{cursor: m.envs.index(m.envs.active) + 1}
	return m, nil
}

// cursorEnv returns the environment under the cursor; false on the "none" row.
func (m Model) cursorEnv() (env.Environment, bool) {
	i := m.envView.cursor - 1
	if i < 0 || i >= len(m.envs.list) {
		return env.Environment{}, false
	}
	return m.envs.list[i], true
}

func (m Model) handleEnvKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		m.cancelActiveRun()
		return m, m.quit()
	}
	switch m.envView.mode {
	case envNaming:
		return m.handleEnvNameKey(msg)
	case envEditing:
		return m.handleEnvVarsKey(msg)
	case envConfirmDelete:
		return m.handleEnvDeleteKey(msg)
	default:
		return m.handleEnvListKey(msg)
	}
}

func (m Model) handleEnvListKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	v := m.envView
	v.err = ""
	switch msg.String() {
	case "esc", "q", "E":
		m.envView = nil
	case "up", "k":
		v.cursor = max(v.cursor-1, 0)
	case "down", "j":
		v.cursor = min(v.cursor+1, len(m.envs.list))
	case "enter":
		selected, _ := m.cursorEnv()
		return m.activateEnv(selected.Name)
	case "n":
		v.mode = envNaming
		v.name = newSingleInput("e.g. dev", "")
		v.name.Width = max(m.layout.Width-10, 20)
		return m, v.name.Focus()
	case "e":
		return m.editEnvVars()
	case "d":
		if _, ok := m.cursorEnv(); ok {
			v.mode = envConfirmDelete
		}
	}
	return m, nil
}

func (m Model) activateEnv(name string) (tea.Model, tea.Cmd) {
	m.envs.active, m.envs.changed = name, true
	m.syncSelectedContent(false)
	return m, m.writeStoreCmd(func(ctx context.Context, st *store.Store, project string) error {
		return st.SetActiveEnvironment(ctx, project, name)
	})
}

func (m Model) handleEnvNameKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	v := m.envView
	switch msg.Type {
	case tea.KeyEsc:
		v.mode, v.err = envList, ""
		return m, nil
	case tea.KeyEnter:
		return m.createEnv(strings.TrimSpace(v.name.Value()))
	}
	var cmd tea.Cmd
	v.name, cmd = v.name.Update(msg)
	v.err = ""
	return m, cmd
}

func (m Model) createEnv(name string) (tea.Model, tea.Cmd) {
	v := m.envView
	switch {
	case name == "":
		v.err = "name is required"
		return m, nil
	case name == noEnvName || m.envs.index(name) >= 0:
		v.err = fmt.Sprintf("%q already exists", name)
		return m, nil
	}
	created := env.Environment{Name: name}
	m.envs.list = append(slices.Clone(m.envs.list), created)
	slices.SortFunc(m.envs.list, func(a, b env.Environment) int { return strings.Compare(a.Name, b.Name) })
	m.envs.changed = true
	v.mode, v.cursor = envList, m.envs.index(name)+1
	return m, m.saveEnvCmd(created)
}

func (m Model) saveEnvCmd(e env.Environment) tea.Cmd {
	return m.writeStoreCmd(func(ctx context.Context, st *store.Store, project string) error {
		return st.PutEnvironment(ctx, project, e)
	})
}

func (m Model) editEnvVars() (tea.Model, tea.Cmd) {
	selected, ok := m.cursorEnv()
	if !ok {
		return m, nil
	}
	lines := make([]string, 0, len(selected.Vars))
	for _, item := range selected.Vars {
		lines = append(lines, item.Key+"="+item.Value)
	}
	v := m.envView
	v.mode = envEditing
	v.vars = textarea.New()
	v.vars.Placeholder = "KEY=value"
	v.vars.Prompt = ""
	v.vars.CharLimit = 0
	v.vars.MaxHeight = 0
	v.vars.SetWidth(max(m.layout.Width-6, 20))
	v.vars.SetHeight(max(m.layout.Height-m.layout.HeaderHeight-8, 3))
	v.vars.SetValue(strings.Join(lines, "\n"))
	return m, v.vars.Focus()
}

func (m Model) handleEnvVarsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	v := m.envView
	switch msg.String() {
	case "esc":
		v.mode, v.err = envList, ""
		return m, nil
	case "ctrl+s":
		return m.saveEnvVars()
	}
	var cmd tea.Cmd
	v.vars, cmd = v.vars.Update(msg)
	v.err = ""
	return m, cmd
}

func (m Model) saveEnvVars() (tea.Model, tea.Cmd) {
	v := m.envView
	selected, ok := m.cursorEnv()
	if !ok {
		return m, nil
	}
	parsed, err := env.ParseVarLines(v.vars.Value())
	if err != nil {
		v.err = err.Error()
		return m, nil
	}
	selected.Vars = parsed
	m.envs.list = slices.Clone(m.envs.list)
	m.envs.list[v.cursor-1] = selected
	m.envs.changed = true
	v.mode = envList
	m.syncSelectedContent(false)
	return m, m.saveEnvCmd(selected)
}

func (m Model) handleEnvDeleteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	v := m.envView
	v.mode = envList
	selected, ok := m.cursorEnv()
	if !ok || msg.String() != "y" {
		return m, nil
	}
	m.envs.list = slices.Delete(slices.Clone(m.envs.list), v.cursor-1, v.cursor)
	m.envs.changed = true
	v.cursor = min(v.cursor, len(m.envs.list))
	wasActive := m.envs.active == selected.Name
	if wasActive {
		m.envs.active = ""
		m.syncSelectedContent(false)
	}
	return m, m.writeStoreCmd(func(ctx context.Context, st *store.Store, project string) error {
		if wasActive {
			if err := st.SetActiveEnvironment(ctx, project, ""); err != nil {
				return err
			}
		}
		return st.DeleteEnvironment(ctx, project, selected.Name)
	})
}

// updateEnvInput forwards non-key messages (paste, cursor blink) to the focused input.
func (m Model) updateEnvInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch m.envView.mode {
	case envNaming:
		m.envView.name, cmd = m.envView.name.Update(msg)
	case envEditing:
		m.envView.vars, cmd = m.envView.vars.Update(msg)
	}
	return m, cmd
}

func (m Model) envScreen() string {
	v := m.envView
	width := max(m.layout.Width-6, 10)
	height := max(m.layout.Height-m.layout.HeaderHeight-3, 6)

	var b strings.Builder
	b.WriteString(m.styles.PaneTitleFocus.Render("Environments"))
	b.WriteString("\n\n")
	footer := "↑↓ move · enter activate · n new · e edit vars · d delete · esc close"
	switch v.mode {
	case envEditing:
		selected, _ := m.cursorEnv()
		b.WriteString(ansi.Truncate("Variables of "+selected.Name+", one KEY=value per line", width, "…") + "\n")
		b.WriteString(v.vars.View())
		footer = "ctrl+s save · esc discard"
	case envNaming:
		b.WriteString("New environment name\n")
		b.WriteString(v.name.View())
		footer = "enter create · esc cancel"
	default:
		m.writeEnvList(&b, width, height-2)
	}
	if v.mode == envConfirmDelete {
		selected, _ := m.cursorEnv()
		b.WriteString("\n" + m.styles.ErrorTitle.Render("delete "+selected.Name+"? y/n"))
		footer = "y delete · n cancel"
	}
	if v.err != "" {
		b.WriteString("\n" + m.styles.ErrorBody.Render("! "+ansi.Truncate(v.err, width-2, "…")))
	}

	box := m.styles.PaneFocused.
		Width(max(m.layout.Width-2, 20)).
		Height(height).
		Render(b.String())
	help := m.styles.HelpBar.Render(ansi.Truncate(footer, m.layout.Width, "…"))
	return lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(), box, help)
}

// writeEnvList draws the environment rows and the masked variables under the cursor.
func (m Model) writeEnvList(b *strings.Builder, width, height int) {
	rows := m.envRows()
	visible := min(max(height/2, 3), len(rows))
	m.writeEnvRows(b, rows, width, visible)
	if selected, ok := m.cursorEnv(); ok {
		b.WriteString("\n")
		m.writeEnvVars(b, selected.Vars, width, max(height-visible-3, 1))
	}
}

func (m Model) envRows() []string {
	rows := []string{m.envRow(noEnvName, "", m.envs.active == "")}
	for _, e := range m.envs.list {
		rows = append(rows, m.envRow(e.Name, fmt.Sprintf("%d vars", len(e.Vars)), m.envs.active == e.Name))
	}
	return rows
}

// writeEnvRows draws a window of rows that keeps the cursor visible.
func (m Model) writeEnvRows(b *strings.Builder, rows []string, width, visible int) {
	first := max(m.envView.cursor-visible+1, 0)
	for i := first; i < min(first+visible, len(rows)); i++ {
		row := ansi.Truncate(rows[i], width, "…")
		if i == m.envView.cursor {
			row = m.styles.SelectedItem.Render(row)
		}
		b.WriteString(row + "\n")
	}
}

func (m Model) writeEnvVars(b *strings.Builder, vars []env.Var, width, room int) {
	for _, item := range vars[:min(room, len(vars))] {
		value := item.Value
		if item.Masked() {
			value = maskedValue
		}
		b.WriteString(ansi.Truncate(item.Key+" = "+value, width, "…") + "\n")
	}
	if more := len(vars) - room; more > 0 {
		b.WriteString(m.styles.Muted.Render(fmt.Sprintf("… and %d more", more)))
	}
}

func (m Model) envRow(name, detail string, active bool) string {
	state := "      "
	if active {
		state = "active"
	}
	return strings.TrimRight(fmt.Sprintf("%s  %s  %s", state, name, detail), " ")
}

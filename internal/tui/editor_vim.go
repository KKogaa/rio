package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type vimMode int

const (
	vimNormal vimMode = iota
	vimInsert
	vimCommand
)

type editorAction int

const (
	actNone editorAction = iota
	actApply
	actApplyQuit
	actQuit
	actDiscard
	actSaveSpec
	actExternal
)

type editorCommand int

const (
	cmdWrite editorCommand = iota
	cmdWriteQuit
	cmdQuit
	cmdForceQuit
	cmdWriteSpec
	cmdReset
	cmdExternal
	cmdFormat
)

var editorCommands = map[string]editorCommand{
	"w":     cmdWrite,
	"wq":    cmdWriteQuit,
	"x":     cmdWriteQuit,
	"q":     cmdQuit,
	"q!":    cmdForceQuit,
	"wspec": cmdWriteSpec,
	"reset": cmdReset,
	"e":     cmdExternal,
	"fmt":   cmdFormat,
}

func parseEditorCommand(raw string) (editorCommand, error) {
	name := strings.TrimPrefix(strings.TrimSpace(raw), ":")
	command, ok := editorCommands[name]
	if !ok {
		return 0, fmt.Errorf("unknown command %q", ":"+name)
	}
	return command, nil
}

var errUnsaved = errors.New("unsaved changes — :q! to discard, :wq to apply")

const appliedNotice = "applied — saved in rio, spec unchanged"

func newCommandInput() textinput.Model {
	in := textinput.New()
	in.Prompt = ":"
	return in
}

func (e *Editor) Update(msg tea.Msg) (editorAction, tea.Cmd) {
	if e.saving {
		return actNone, nil
	}
	key, isKey := msg.(tea.KeyMsg)
	if !isKey {
		return actNone, e.updateInput(msg)
	}

	e.notice = ""
	e.validationErr = ""
	if key.String() == "ctrl+s" {
		e.pending = ""
		e.leaveCommandLine()
		return actApply, nil
	}
	if e.vim != vimInsert && key.Type == tea.KeyRunes && len(key.Runes) > 1 && !key.Paste {
		return e.typedKeys(key.Runes)
	}
	switch e.vim {
	case vimInsert:
		return e.insertKey(key)
	case vimCommand:
		return e.commandKey(key)
	default:
		return e.normalKey(key)
	}
}

// Bubble Tea can deliver several typed runes in one KeyMsg.
func (e *Editor) typedKeys(runes []rune) (editorAction, tea.Cmd) {
	var cmds []tea.Cmd
	for _, r := range runes {
		action, cmd := e.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		cmds = append(cmds, cmd)
		if action != actNone {
			return action, tea.Batch(cmds...)
		}
	}
	return actNone, tea.Batch(cmds...)
}

var vimPrefixes = map[string]bool{"g": true, "Z": true, "d": true, "c": true, "ci": true, "y": true, "=": true, "f": true, "t": true}

var normalActions = map[string]func(*Editor){
	"tab":       func(e *Editor) { e.moveFocus(1) },
	"ctrl+n":    func(e *Editor) { e.moveFocus(1) },
	"shift+tab": func(e *Editor) { e.moveFocus(-1) },
	"ctrl+p":    func(e *Editor) { e.moveFocus(-1) },
	"ctrl+j":    func(e *Editor) { e.setFocus(e.focusIndex + 1) },
	"ctrl+k":    func(e *Editor) { e.setFocus(e.focusIndex - 1) },
	"gg":        func(e *Editor) { e.setFocus(0) },
	"G":         func(e *Editor) { e.setFocus(len(e.fields()) - 1) },
	"ctrl+d":    func(e *Editor) { e.scrollTextarea(1) },
	"ctrl+u":    func(e *Editor) { e.scrollTextarea(-1) },
	"u":         (*Editor).undo,
	"ctrl+r":    (*Editor).redo,
	"yy":        (*Editor).yankLine,
	"==":        (*Editor).formatFocusedBody,
	"esc":       (*Editor).hintQuit,
}

func (e *Editor) normalKey(key tea.KeyMsg) (editorAction, tea.Cmd) {
	name := key.String()
	pending := e.pending
	e.pending = ""
	if pending != "" && name == "esc" {
		return actNone, nil
	}
	name = pending + name
	column := e.wantColumn
	e.wantColumn = -1
	if pending == "f" || pending == "t" {
		e.find(key.Runes, pending == "t")
		return actNone, nil
	}
	if vimPrefixes[name] {
		e.pending = name
		return actNone, nil
	}
	switch name {
	case "j", "down":
		e.moveLine(1, column)
	case "k", "up":
		e.moveLine(-1, column)
	case "ZZ":
		return e.runCommand(cmdWriteQuit), nil
	case "ZQ":
		return e.runCommand(cmdForceQuit), nil
	case ":":
		e.vim = vimCommand
		e.applyFocus()
		e.cmdInput.SetValue("")
		return actNone, e.cmdInput.Focus()
	default:
		return actNone, e.normalEdit(name)
	}
	return actNone, nil
}

func (e *Editor) normalEdit(name string) tea.Cmd {
	if action, ok := normalActions[name]; ok {
		action(e)
		return nil
	}
	if motion, ok := vimMotions[name]; ok {
		e.moveCursor(motion)
		return nil
	}
	if edit, ok := vimEdits[name]; ok {
		return e.applyEdit(edit)
	}
	return nil
}

func (e *Editor) moveCursor(motion func(*vimBuffer)) {
	ref := e.focusedRef()
	b := e.buffer(ref)
	motion(&b)
	b.clampNormal()
	e.place(ref, b)
}

func (e *Editor) moveLine(delta, column int) {
	ref := e.focusedRef()
	b := e.buffer(ref)
	row := b.row + delta
	if isTextarea(ref) && row >= 0 && row < len(b.lines) {
		if column < 0 {
			column = b.col
		}
		e.wantColumn = column
		b.moveTo(row, column)
		b.clampNormal()
		e.place(ref, b)
		return
	}
	next := e.focusIndex + delta
	if next < 0 || next >= len(e.fields()) {
		return
	}
	e.setFocus(next)
	e.enterFrom(delta)
}

func (e *Editor) enterFrom(delta int) {
	ref := e.focusedRef()
	if !isTextarea(ref) {
		return
	}
	b := e.buffer(ref)
	row := 0
	if delta < 0 {
		row = len(b.lines) - 1
	}
	b.moveTo(row, 0)
	e.place(ref, b)
}

func (e *Editor) scrollTextarea(direction int) {
	ref := e.focusedRef()
	if !isTextarea(ref) {
		return
	}
	half := max(e.textArea(ref).Height()/2, 1)
	e.moveCursor(func(b *vimBuffer) { b.moveTo(b.row+direction*half, b.col) })
}

func (e *Editor) find(target []rune, till bool) {
	if len(target) != 1 {
		return
	}
	e.moveCursor(func(b *vimBuffer) { b.findChar(target[0], till) })
}

func (e *Editor) yankLine() {
	b := e.buffer(e.focusedRef())
	e.register = vimRegister{text: string(b.line()), linewise: true}
}

func (e *Editor) formatFocusedBody() {
	if e.focusedRef().kind == fieldBody {
		e.formatBody()
	}
}

func (e *Editor) hintQuit() {
	if !e.quitHinted {
		e.quitHinted = true
		e.notice = "esc stays in NORMAL — :q to close"
	}
}

func (e *Editor) applyEdit(edit vimEdit) tea.Cmd {
	ref := e.focusedRef()
	if edit.needsMultiline && !isTextarea(ref) {
		return nil
	}
	b := e.buffer(ref)
	before := snapshotOf(b)
	ctx := vimEditContext{register: &e.register, json: ref.kind == fieldBody && e.jsonBody(), fieldIsMultiline: isTextarea(ref)}
	if !edit.run(&b, ctx) {
		return nil
	}
	e.change = &before
	if edit.entersInsert {
		e.vim = vimInsert
		e.place(ref, b)
		e.applyFocus()
		return textinput.Blink
	}
	b.clampNormal()
	e.place(ref, b)
	e.commitChange()
	return nil
}

func (e *Editor) leaveInsert() {
	e.commitChange()
	e.vim = vimNormal
	ref := e.focusedRef()
	b := e.buffer(ref)
	b.moveTo(b.row, b.col-1)
	b.clampNormal()
	e.place(ref, b)
	e.applyFocus()
}

func (e *Editor) jsonKey(key tea.KeyMsg) bool {
	ref := e.focusedRef()
	if ref.kind != fieldBody || key.Paste || !e.jsonBody() {
		return false
	}
	b := e.buffer(ref)
	switch {
	case key.Type == tea.KeyEnter:
		b.newline(true)
	case key.Type == tea.KeyRunes && len(key.Runes) == 1 && isCloser(key.Runes[0]):
		b.typeCloser(key.Runes[0])
	default:
		return false
	}
	e.place(ref, b)
	return true
}

func (e *Editor) insertKey(key tea.KeyMsg) (editorAction, tea.Cmd) {
	single := !isTextarea(e.focusedRef())
	switch key.String() {
	case "esc":
		e.leaveInsert()
		return actNone, nil
	case "tab":
		e.moveFocus(1)
		return actNone, nil
	case "shift+tab":
		e.moveFocus(-1)
		return actNone, nil
	case "up":
		if single {
			e.setFocus(e.focusIndex - 1)
			return actNone, nil
		}
	case "down":
		if single {
			e.setFocus(e.focusIndex + 1)
			return actNone, nil
		}
	case "enter":
		if e.mode == EditorModeNewOp && e.focusIndex == len(e.fields())-1 {
			return actApply, nil
		}
		if single {
			e.setFocus(e.focusIndex + 1)
			return actNone, nil
		}
	}
	if e.jsonKey(key) {
		return actNone, nil
	}
	return actNone, e.updateInput(key)
}

func (e *Editor) updateInput(msg tea.Msg) tea.Cmd {
	if e.vim == vimCommand {
		var cmd tea.Cmd
		e.cmdInput, cmd = e.cmdInput.Update(msg)
		return cmd
	}
	before := e.value(e.focusedRef())
	cmd := e.updateFocusedInput(msg)
	if e.value(e.focusedRef()) != before {
		e.resetRequested = false
	}
	return cmd
}

func (e *Editor) commandKey(key tea.KeyMsg) (editorAction, tea.Cmd) {
	switch key.String() {
	case "esc":
		e.leaveCommandLine()
		return actNone, nil
	case "backspace":
		if e.cmdInput.Value() == "" {
			e.leaveCommandLine()
			return actNone, nil
		}
	case "enter":
		raw := e.cmdInput.Value()
		e.leaveCommandLine()
		command, err := parseEditorCommand(raw)
		if err != nil {
			e.SetError(err.Error())
			return actNone, nil
		}
		return e.runCommand(command), nil
	}
	return actNone, e.updateInput(key)
}

func (e *Editor) leaveCommandLine() {
	if e.vim != vimCommand {
		return
	}
	e.vim = vimNormal
	e.cmdInput.Blur()
	e.applyFocus()
}

func (e *Editor) runCommand(command editorCommand) editorAction {
	caseOnly := command == cmdWriteSpec || command == cmdReset || command == cmdExternal || command == cmdFormat
	if caseOnly && e.mode == EditorModeNewOp {
		e.SetError("not available in New Operation")
		return actNone
	}
	switch command {
	case cmdWrite:
		return actApply
	case cmdWriteQuit:
		return actApplyQuit
	case cmdQuit:
		if e.dirty() {
			e.SetError(errUnsaved.Error())
			return actNone
		}
		return actQuit
	case cmdForceQuit:
		return actDiscard
	case cmdWriteSpec:
		return actSaveSpec
	case cmdFormat:
		e.formatBody()
		return actNone
	case cmdReset:
		e.resetFromSpec()
		e.notice = "reset to spec — :w to apply"
		return actNone
	default:
		return actExternal
	}
}

func (e *Editor) dirty() bool {
	return !slices.Equal(e.values(), e.saved)
}

func (e *Editor) markApplied() {
	e.saved = e.values()
	e.stored = !e.resetRequested
	e.resetRequested = false
	e.notice = appliedNotice
}

func (e *Editor) requestChanged() bool {
	if e.saved == nil {
		return true
	}
	last := e.indexOf(fieldCaseName)
	return !slices.Equal(e.values()[:last], e.saved[:last])
}

func (e *Editor) ModeLine(styles Styles) string {
	if e.vim == vimCommand {
		return e.cmdInput.View()
	}
	line := styles.ModeNormal.Render("-- NORMAL --")
	if e.vim == vimInsert {
		line = styles.ModeInsert.Render("-- INSERT --")
	}
	switch {
	case e.validationErr != "":
		line += " " + styles.ErrorBody.Render("! "+e.validationErr)
	case e.saving:
		line += " " + styles.Muted.Render("Saving...")
	case e.notice != "":
		line += " " + styles.Muted.Render(e.notice)
	}
	return ansi.Truncate(strings.ReplaceAll(line, "\n", " "), max(e.width, 20), "…")
}

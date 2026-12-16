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

// editorAction is what the Model must do after the Editor handled a key.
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

// Update handles one message and reports what the Model must do next.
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
		e.pending = 0
		e.leaveCommandLine()
		return actApply, nil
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

func (e *Editor) normalKey(key tea.KeyMsg) (editorAction, tea.Cmd) {
	if pending := e.pending; pending != 0 {
		e.pending = 0
		return e.chord(string(pending) + key.String()), nil
	}
	switch key.String() {
	case "j", "down":
		e.setFocus(e.focusIndex + 1)
	case "k", "up":
		e.setFocus(e.focusIndex - 1)
	case "tab", "ctrl+n":
		e.moveFocus(1)
	case "shift+tab", "ctrl+p":
		e.moveFocus(-1)
	case "g", "Z":
		e.pending = key.Runes[0]
	case "G":
		e.setFocus(len(e.fields()) - 1)
	case "i", "enter":
		return actNone, e.enterInsert(false)
	case "a":
		return actNone, e.enterInsert(true)
	case "esc":
		return e.runCommand(cmdQuit), nil
	case "E":
		return e.runCommand(cmdExternal), nil
	case "ctrl+d":
		e.scrollTextarea(tea.KeyDown)
	case "ctrl+u":
		e.scrollTextarea(tea.KeyUp)
	case ":":
		e.vim = vimCommand
		e.cmdInput.SetValue("")
		return actNone, e.cmdInput.Focus()
	}
	return actNone, nil
}

// chord runs a two-key NORMAL command; unknown pairs do nothing.
func (e *Editor) chord(keys string) editorAction {
	switch keys {
	case "gg":
		e.setFocus(0)
	case "ZZ":
		return e.runCommand(cmdWriteQuit)
	case "ZQ":
		return e.runCommand(cmdForceQuit)
	}
	return actNone
}

func (e *Editor) enterInsert(atEnd bool) tea.Cmd {
	e.vim = vimInsert
	e.applyFocus()
	if ref := e.focusedRef(); atEnd && !isTextarea(ref) {
		e.singleInput(ref).CursorEnd()
	}
	return textinput.Blink
}

func (e *Editor) insertKey(key tea.KeyMsg) (editorAction, tea.Cmd) {
	single := !isTextarea(e.focusedRef())
	switch key.String() {
	case "esc":
		e.vim = vimNormal
		e.applyFocus()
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
	return actNone, e.updateInput(key)
}

// updateInput feeds the focused field; a changed value cancels a pending reset.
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
}

func (e *Editor) runCommand(command editorCommand) editorAction {
	caseOnly := command == cmdWriteSpec || command == cmdReset || command == cmdExternal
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

// scrollTextarea moves the focused textarea half a page. A blurred textarea
// ignores Update, and only Update repositions its viewport.
func (e *Editor) scrollTextarea(direction tea.KeyType) {
	ref := e.focusedRef()
	if !isTextarea(ref) {
		return
	}
	area := e.textArea(ref)
	area.Focus()
	for range max(area.Height()/2, 1) {
		*area, _ = area.Update(tea.KeyMsg{Type: direction})
	}
	area.Blur()
}

// ModeLine shows the mode or the command line, followed by any error or notice.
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
	return ansi.Truncate(line, max(e.width, 20), "…")
}

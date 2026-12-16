package tui

import (
	"fmt"

	"github.com/charmbracelet/bubbles/cursor"
)

func (e *Editor) buffer(ref fieldRef) vimBuffer {
	if !isTextarea(ref) {
		input := e.singleInput(ref)
		return newVimBuffer(input.Value(), 0, input.Position())
	}
	area := e.textArea(ref)
	info := area.LineInfo()
	return newVimBuffer(area.Value(), area.Line(), info.StartColumn+info.ColumnOffset)
}

func (e *Editor) place(ref fieldRef, b vimBuffer) {
	text := b.text()
	changed := text != e.value(ref)
	if changed {
		e.resetRequested = false
	}
	if !isTextarea(ref) {
		input := e.singleInput(ref)
		if changed {
			input.SetValue(text)
		}
		input.SetCursor(b.col)
		return
	}
	e.placeTextarea(ref, b, changed)
}

func (e *Editor) placeTextarea(ref fieldRef, b vimBuffer, changed bool) {
	area := e.textArea(ref)
	if changed {
		area.SetValue(b.text())
	}
	// CursorUp and CursorDown step over wrapped lines, so walk until the row matches.
	steps := len([]rune(b.text())) + len(b.lines)
	for i := 0; i < steps && area.Line() > b.row; i++ {
		area.CursorUp()
	}
	for i := 0; i < steps && area.Line() < b.row; i++ {
		area.CursorDown()
	}
	area.SetCursor(b.col)

	focused := area.Focused()
	area.Focus()
	// Only View loads the viewport and only Update scrolls it to the cursor.
	area.View()
	*area, _ = area.Update(nil)
	if !focused {
		area.Blur()
	}
}

func (e *Editor) setCursorMode(ref fieldRef, mode cursor.Mode) {
	if isTextarea(ref) {
		e.textArea(ref).Cursor.SetMode(mode)
		return
	}
	e.singleInput(ref).Cursor.SetMode(mode)
}

type vimSnapshot struct {
	text     string
	row, col int
}

type vimHistory struct {
	undo, redo []vimSnapshot
}

func snapshotOf(b vimBuffer) vimSnapshot {
	return vimSnapshot{text: b.text(), row: b.row, col: b.col}
}

func (e *Editor) history(ref fieldRef) *vimHistory {
	if e.histories == nil {
		e.histories = map[fieldRef]*vimHistory{}
	}
	if e.histories[ref] == nil {
		e.histories[ref] = &vimHistory{}
	}
	return e.histories[ref]
}

func (e *Editor) beginChange() {
	before := snapshotOf(e.buffer(e.focusedRef()))
	e.change = &before
}

func (e *Editor) commitChange() {
	if e.change == nil {
		return
	}
	ref := e.focusedRef()
	if e.value(ref) != e.change.text {
		h := e.history(ref)
		h.undo = append(h.undo, *e.change)
		h.redo = nil
	}
	e.change = nil
}

func (e *Editor) replaceBody(text string) {
	ref := fieldRef{kind: fieldBody}
	before := snapshotOf(e.buffer(ref))
	e.bodyInput.SetValue(text)
	if e.value(ref) == before.text {
		return
	}
	h := e.history(ref)
	h.undo = append(h.undo, before)
	h.redo = nil
}

func (e *Editor) undo() {
	h := e.history(e.focusedRef())
	e.stepHistory(&h.undo, &h.redo, "already at the oldest change")
}

func (e *Editor) redo() {
	h := e.history(e.focusedRef())
	e.stepHistory(&h.redo, &h.undo, "already at the newest change")
}

func (e *Editor) stepHistory(from, to *[]vimSnapshot, empty string) {
	if len(*from) == 0 {
		e.notice = empty
		return
	}
	ref := e.focusedRef()
	*to = append(*to, snapshotOf(e.buffer(ref)))
	last := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	b := newVimBuffer(last.text, last.row, last.col)
	b.clampNormal()
	e.place(ref, b)
}

func (e *Editor) jsonBody() bool {
	return e.nonJSONContentType() == ""
}

func (e *Editor) nonJSONContentType() string {
	headers, err := parseHeaderLines(e.headersInput.Value())
	if err != nil {
		return ""
	}
	contentType := findHeaderCaseInsensitive(headers, "Content-Type")
	if isJSONContentType(contentType) {
		return ""
	}
	return contentType
}

func (e *Editor) formatBody() {
	if contentType := e.nonJSONContentType(); contentType != "" {
		e.SetError(fmt.Sprintf("body is %s, not JSON", contentType))
		return
	}
	ref := fieldRef{kind: fieldBody}
	raw := e.value(ref)
	if raw == "" {
		return
	}
	formatted, err := indentJSON(raw)
	if err != nil {
		e.showJSONProblem(raw, err)
		return
	}
	e.focusBody()
	e.beginChange()
	e.place(ref, newVimBuffer(formatted, 0, 0))
	e.commitChange()
	e.notice = "formatted"
}

func (e *Editor) showJSONProblem(raw string, err error) {
	e.focusBody()
	if problem := jsonSyntaxProblem(raw); problem != nil {
		b := newVimBuffer(raw, problem.line-1, problem.col-1)
		b.clampNormal()
		e.place(fieldRef{kind: fieldBody}, b)
	}
	e.SetError(err.Error())
}

package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/help"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func bodyEditor(body string) *Editor {
	ed := vimEditor()
	ed.bodyInput.SetValue(body)
	ed.setFocus(ed.indexOf(fieldBody))
	ed.place(ed.focusedRef(), newVimBuffer(body, 0, 0))
	return ed
}

func typeKeys(e *Editor, keys string) {
	for _, r := range keys {
		if r == '\n' {
			feed(e, "enter")
			continue
		}
		feed(e, string(r))
	}
}

func cursorOf(e *Editor) (row, col int) {
	b := e.buffer(e.focusedRef())
	return b.row, b.col
}

func TestNormalMotionsStayInTheFieldAndNeverClose(t *testing.T) {
	ed := vimEditor()
	before := ed.values()
	for _, key := range []string{"w", "b", "e", "W", "B", "E", "0", "^", "$", "h", "l", "esc", "esc"} {
		if got := feed(ed, key); got != actNone || ed.focusIndex != 0 || ed.vim != vimNormal {
			t.Fatalf("%s: action %d, focus %d, mode %d", key, got, ed.focusIndex, ed.vim)
		}
	}
	feed(ed, "0", "w")
	if _, col := cursorOf(ed); col != len("https") {
		t.Fatalf("col = %d after w", col)
	}
	feed(ed, "$")
	if _, col := cursorOf(ed); col != len(before[0])-1 {
		t.Fatalf("col = %d after $", col)
	}
	if !ed.serverInput.Focused() || ed.serverInput.Cursor.Mode() != cursor.CursorStatic {
		t.Fatal("NORMAL keeps the field focused with a steady cursor")
	}
	feed(ed, "i")
	if ed.serverInput.Cursor.Mode() != cursor.CursorBlink {
		t.Fatal("INSERT blinks")
	}
}

func TestKeysArrivingTogetherRunOneByOne(t *testing.T) {
	ed := bodyEditor("a\nb\nc")
	feed(ed, "jj")
	if row, _ := cursorOf(ed); row != 2 {
		t.Fatalf("row = %d", row)
	}
	if got := feed(ed, ":q"); got != actNone || ed.cmdInput.Value() != "q" {
		t.Fatalf("action %d, command %q", got, ed.cmdInput.Value())
	}
}

func TestEditorHelpFitsAt80Cols(t *testing.T) {
	view := help.New().FullHelpView(editorFullHelp(false))
	if width := lipgloss.Width(view); width > 80 {
		t.Fatalf("help is %d wide:\n%s", width, view)
	}
}

func TestUndoAfterExternalEdit(t *testing.T) {
	ed := bodyEditor("abc")
	typeKeys(ed, "x")
	path := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(path, []byte("external\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	Model{editor: ed}.handleExternalEditDone(externalEditDoneMsg{Path: path})
	typeKeys(ed, "u")
	if got := ed.bodyInput.Value(); got != "bc" {
		t.Fatalf("after undo = %q", got)
	}
}

func TestCloserArrivingWithOtherRunesDedents(t *testing.T) {
	ed := bodyEditor("{\n  ")
	typeKeys(ed, "ji")
	ed.bodyInput.SetCursor(2)
	feed(ed, "},")
	if got := ed.bodyInput.Value(); got != "{\n}," {
		t.Fatalf("body = %q", got)
	}
}

func TestEscHintsOnce(t *testing.T) {
	ed := vimEditor()
	feed(ed, "esc")
	if !strings.Contains(ed.notice, ":q") {
		t.Fatalf("notice = %q", ed.notice)
	}
	feed(ed, "esc")
	if ed.notice != "" {
		t.Fatalf("hint repeated: %q", ed.notice)
	}
}

func TestJKWalkLinesThenFields(t *testing.T) {
	ed := bodyEditor("first line\nx\nthird line")
	body := ed.focusIndex
	typeKeys(ed, "$j")
	if row, col := cursorOf(ed); row != 1 || col != 0 {
		t.Fatalf("after j: %d:%d", row, col)
	}
	feed(ed, "j")
	if row, col := cursorOf(ed); row != 2 || col != 9 {
		t.Fatalf("column not kept: %d:%d", row, col)
	}
	feed(ed, "j")
	if ed.focusIndex != body+1 {
		t.Fatalf("j past the last line: focus %d", ed.focusIndex)
	}
	feed(ed, "k")
	if row, _ := cursorOf(ed); ed.focusIndex != body || row != 2 {
		t.Fatalf("k back into body: focus %d row %d", ed.focusIndex, row)
	}
	typeKeys(ed, "kkk")
	if ed.focusIndex != body-1 {
		t.Fatalf("k past the first line: focus %d", ed.focusIndex)
	}
	feed(ed, "ctrl+j", "ctrl+j")
	if ed.focusIndex != body+1 {
		t.Fatalf("ctrl+j: focus %d", ed.focusIndex)
	}
	feed(ed, "ctrl+k")
	if ed.focusIndex != body {
		t.Fatalf("ctrl+k: focus %d", ed.focusIndex)
	}
}

func TestEditKeysAndUndoRedo(t *testing.T) {
	const body = "one two\nthree"
	tests := []struct{ name, keys, want string }{
		{"dd", "dd", "three"},
		{"x", "x", "ne two\nthree"},
		{"D", "wD", "one \nthree"},
		{"C", "wCx\x1b", "one x\nthree"},
		{"cc", "ccnew\x1b", "new\nthree"},
		{"cw", "cwun\x1b", "un two\nthree"},
		{"ciw", "wlciwx\x1b", "one x\nthree"},
		{"o", "onew\x1b", "one two\nnew\nthree"},
		{"O", "Onew\x1b", "new\none two\nthree"},
		{"I", "$I-\x1b", "-one two\nthree"},
		{"A", "A!\x1b", "one two!\nthree"},
		{"yy p", "yyp", "one two\none two\nthree"},
		{"f", "ftx", "one wo\nthree"},
		{"t", "ttx", "onetwo\nthree"},
	}
	for _, tc := range tests {
		ed := bodyEditor(body)
		for _, r := range tc.keys {
			if r == '\x1b' {
				feed(ed, "esc")
				continue
			}
			feed(ed, string(r))
		}
		if got := ed.bodyInput.Value(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		feed(ed, "u")
		if got := ed.bodyInput.Value(); got != body {
			t.Errorf("%s: undo gave %q", tc.name, got)
		}
		feed(ed, "ctrl+r")
		if got := ed.bodyInput.Value(); got != tc.want {
			t.Errorf("%s: redo gave %q", tc.name, got)
		}
	}
}

func TestDeleteLineThenPutMovesIt(t *testing.T) {
	ed := bodyEditor("one\ntwo")
	typeKeys(ed, "ddp")
	if got := ed.bodyInput.Value(); got != "two\none" {
		t.Fatalf("body = %q", got)
	}
}

func TestChangeInsideQuotesInSingleField(t *testing.T) {
	ed := vimEditor()
	ed.setFocus(ed.indexOf(fieldExtraParams))
	ed.extraParamsInput.SetValue(`q="old value"`)
	typeKeys(ed, "0ci\"new")
	feed(ed, "esc")
	if got := ed.extraParamsInput.Value(); got != `q="new"` {
		t.Fatalf("value = %q", got)
	}
	typeKeys(ed, "ddp")
	if got := ed.extraParamsInput.Value(); got != `q="new"` {
		t.Fatalf("dd p in a single field = %q", got)
	}
}

func TestTypingNestedJSONAutoIndents(t *testing.T) {
	ed := bodyEditor("")
	feed(ed, "i")
	typeKeys(ed, "{\n\"a\": {\n\"b\": [\n1\n]\n}\n}")
	want := "{\n  \"a\": {\n    \"b\": [\n      1\n    ]\n  }\n}"
	if got := ed.bodyInput.Value(); got != want {
		t.Fatalf("body:\n%s\nwant:\n%s", got, want)
	}
	if label := ed.bodyLabel(); label != "Body · JSON ✓" {
		t.Fatalf("label = %q", label)
	}
}

func TestPasteIsNotReindented(t *testing.T) {
	ed := bodyEditor("")
	feed(ed, "i")
	ed.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("{\n\"a\": 1\n}"), Paste: true})
	if got := ed.bodyInput.Value(); got != "{\n\"a\": 1\n}" {
		t.Fatalf("body = %q", got)
	}
}

func TestFormatCommandAndOperator(t *testing.T) {
	for _, keys := range [][]string{{":", "f", "m", "t", "enter"}, {"=", "="}} {
		ed := bodyEditor(`{"a":[1]}`)
		feed(ed, keys...)
		want := "{\n  \"a\": [\n    1\n  ]\n}"
		if got := ed.bodyInput.Value(); got != want {
			t.Fatalf("%q: body %q", keys, got)
		}
		feed(ed, "u")
		if got := ed.bodyInput.Value(); got != `{"a":[1]}` {
			t.Fatalf("%q: undo %q", keys, got)
		}
	}
}

func TestFormatInvalidBodyMovesToTheError(t *testing.T) {
	const body = "{\n  \"a\": }"
	ed := bodyEditor(body)
	ed.setFocus(0)
	feed(ed, ":", "f", "m", "t", "enter")
	row, col := cursorOf(ed)
	if ed.focusedRef().kind != fieldBody || row != 1 || col != 7 {
		t.Fatalf("focus %v cursor %d:%d", ed.focusedRef(), row, col)
	}
	if ed.bodyInput.Value() != body || !strings.Contains(ed.validationErr, "at 2:8") {
		t.Fatalf("body %q error %q", ed.bodyInput.Value(), ed.validationErr)
	}
	if label := ed.bodyLabel(); !strings.Contains(label, "JSON ✗ 2:8") {
		t.Fatalf("label = %q", label)
	}
}

func TestNonJSONBodyIsLeftAlone(t *testing.T) {
	ed := bodyEditor("{")
	ed.headersInput.SetValue("Content-Type: text/plain")
	feed(ed, ":", "f", "m", "t", "enter")
	if !strings.Contains(ed.validationErr, "not JSON") {
		t.Fatalf("error = %q", ed.validationErr)
	}
	feed(ed, "A", "enter", "x")
	if got := ed.bodyInput.Value(); got != "{\nx" {
		t.Fatalf("body = %q", got)
	}
}

func TestLongBodyKeepsCursorVisible(t *testing.T) {
	ed := bodyEditor(strings.Repeat("line\n", 60) + "last")
	feed(ed, "ctrl+d", "ctrl+d", "ctrl+d")
	row, _ := cursorOf(ed)
	if row == 0 || !strings.Contains(ed.bodyInput.View(), " "+strconv.Itoa(row+1)+" ") {
		t.Fatalf("line %d not visible:\n%s", row+1, ed.bodyInput.View())
	}
}

func TestWrappedLinesKeepTheCursorPosition(t *testing.T) {
	long := strings.Repeat("word ", 60)
	ed := bodyEditor(long + "\nend")
	feed(ed, "$")
	if row, col := cursorOf(ed); row != 0 || col != len(long)-1 {
		t.Fatalf("$: %d:%d", row, col)
	}
	feed(ed, "j")
	if row, _ := cursorOf(ed); row != 1 {
		t.Fatalf("j: row %d", row)
	}
	typeKeys(ed, "k0w")
	if row, col := cursorOf(ed); row != 0 || col != 5 {
		t.Fatalf("k0w: %d:%d", row, col)
	}
}

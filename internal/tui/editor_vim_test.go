package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/openapi"
	tea "github.com/charmbracelet/bubbletea"
)

func vimEntry() OperationEntry {
	return OperationEntry{
		DocLabel: "pets.yaml",
		Operation: openapi.Operation{
			Method:      "POST",
			Path:        "/pets/{id}",
			OperationID: "updatePet",
			Servers:     []string{"https://api.example.com"},
		},
	}
}

func vimEditor() *Editor {
	ed := NewCaseEditor(vimEntry(), openapi.ResolveOptions{}, "")
	ed.setSpecBaseline(openapi.ResolveOptions{})
	ed.SetSize(100, 40)
	return ed
}

func keyMsg(name string) tea.KeyMsg {
	special := map[string]tea.KeyType{
		"esc": tea.KeyEsc, "enter": tea.KeyEnter, "tab": tea.KeyTab, "shift+tab": tea.KeyShiftTab,
		"up": tea.KeyUp, "down": tea.KeyDown, "backspace": tea.KeyBackspace,
		"ctrl+n": tea.KeyCtrlN, "ctrl+p": tea.KeyCtrlP, "ctrl+s": tea.KeyCtrlS,
		"ctrl+d": tea.KeyCtrlD, "ctrl+u": tea.KeyCtrlU,
		"ctrl+j": tea.KeyCtrlJ, "ctrl+k": tea.KeyCtrlK, "ctrl+r": tea.KeyCtrlR,
	}
	if kind, ok := special[name]; ok {
		return tea.KeyMsg{Type: kind}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

func feed(e *Editor, keys ...string) editorAction {
	action := actNone
	for _, k := range keys {
		action, _ = e.Update(keyMsg(k))
	}
	return action
}

func TestEditorOpensInNormalAndIgnoresText(t *testing.T) {
	for name, ed := range map[string]*Editor{"case": vimEditor(), "new op": NewOperationEditor()} {
		before := ed.values()
		feed(ed, "z", "q", "Q")
		if ed.vim != vimNormal || !slices.Equal(before, ed.values()) {
			t.Errorf("%s: mode %d, values %q -> %q", name, ed.vim, before, ed.values())
		}
	}
}

func TestEditorInsertEditsOnlyFocusedField(t *testing.T) {
	for _, enter := range []string{"i", "a", "enter"} {
		ed := vimEditor()
		ed.setFocus(ed.indexOf(fieldExtraParams))
		before := ed.values()
		feed(ed, enter, "q", "esc")
		after := ed.values()
		changed := ed.indexOf(fieldExtraParams)
		if after[changed] != "q" || ed.vim != vimNormal {
			t.Fatalf("%s: values %q, mode %d", enter, after, ed.vim)
		}
		before[changed] = "q"
		if !slices.Equal(before, after) {
			t.Fatalf("%s: other fields changed: %q", enter, after)
		}
	}
}

func TestEditorMotions(t *testing.T) {
	last := len(vimEditor().fields()) - 1
	tests := []struct {
		name string
		keys []string
		want int
		mode vimMode
	}{
		{"k clamps at top", []string{"k"}, 0, vimNormal},
		{"j moves down", []string{"j", "down"}, 2, vimNormal},
		{"j clamps at bottom", []string{"G", "j"}, last, vimNormal},
		{"gg", []string{"G", "g", "g"}, 0, vimNormal},
		{"tab wraps", []string{"G", "tab"}, 0, vimNormal},
		{"shift+tab wraps", []string{"shift+tab"}, last, vimNormal},
		{"ctrl+n ctrl+p", []string{"ctrl+n", "ctrl+n", "ctrl+p"}, 1, vimNormal},
		{"insert tab keeps insert", []string{"i", "tab"}, 1, vimInsert},
		{"insert enter moves single line", []string{"i", "enter"}, 1, vimInsert},
		{"insert up", []string{"i", "down", "down", "up"}, 1, vimInsert},
	}
	for _, tc := range tests {
		ed := vimEditor()
		feed(ed, tc.keys...)
		if ed.focusIndex != tc.want || ed.vim != tc.mode {
			t.Errorf("%s: focus %d mode %d, want %d %d", tc.name, ed.focusIndex, ed.vim, tc.want, tc.mode)
		}
	}
}

func TestParseEditorCommand(t *testing.T) {
	for raw, want := range map[string]editorCommand{
		"w": cmdWrite, "wq": cmdWriteQuit, "x": cmdWriteQuit, "q": cmdQuit, "q!": cmdForceQuit,
		"wspec": cmdWriteSpec, "reset": cmdReset, "e": cmdExternal, " w ": cmdWrite,
	} {
		got, err := parseEditorCommand(raw)
		if err != nil || got != want {
			t.Errorf("parse %q = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"foo", ""} {
		if _, err := parseEditorCommand(raw); err == nil || !strings.Contains(err.Error(), "unknown command") {
			t.Errorf("parse %q err = %v", raw, err)
		}
	}
}

func TestEditorKeysMapToActions(t *testing.T) {
	tests := []struct {
		name  string
		keys  []string
		dirty bool
		want  editorAction
		err   string
	}{
		{name: ":w", keys: []string{":", "w", "enter"}, want: actApply},
		{name: ":wq", keys: []string{":", "w", "q", "enter"}, want: actApplyQuit},
		{name: ":x", keys: []string{":", "x", "enter"}, want: actApplyQuit},
		{name: "ZZ", keys: []string{"Z", "Z"}, want: actApplyQuit},
		{name: "ZQ", keys: []string{"Z", "Q"}, dirty: true, want: actDiscard},
		{name: "ctrl+s in insert", keys: []string{"i", "ctrl+s"}, want: actApply},
		{name: "ctrl+s in command", keys: []string{":", "ctrl+s"}, want: actApply},
		{name: "E is a motion", keys: []string{"E"}, want: actNone},
		{name: ":e", keys: []string{":", "e", "enter"}, want: actExternal},
		{name: ":wspec", keys: []string{":", "w", "s", "p", "e", "c", "enter"}, want: actSaveSpec},
		{name: ":q clean", keys: []string{":", "q", "enter"}, want: actQuit},
		{name: "esc clean", keys: []string{"esc"}, want: actNone},
		{name: ":q dirty", keys: []string{":", "q", "enter"}, dirty: true, want: actNone, err: "unsaved changes"},
		{name: "esc dirty", keys: []string{"esc"}, dirty: true, want: actNone},
		{name: ":q! dirty", keys: []string{":", "q", "!", "enter"}, dirty: true, want: actDiscard},
		{name: "unknown", keys: []string{":", "z", "enter"}, want: actNone, err: `unknown command ":z"`},
		{name: "backspace on empty cancels", keys: []string{":", "backspace", "Z", "Z"}, want: actApplyQuit},
		{name: "esc cancels command", keys: []string{":", "w", "esc"}, want: actNone},
	}
	for _, tc := range tests {
		ed := vimEditor()
		if tc.dirty {
			feed(ed, "i", "x", "esc")
		}
		if got := feed(ed, tc.keys...); got != tc.want {
			t.Errorf("%s: action %d, want %d", tc.name, got, tc.want)
		}
		if !strings.Contains(ed.validationErr, tc.err) {
			t.Errorf("%s: error %q, want %q", tc.name, ed.validationErr, tc.err)
		}
	}
}

func TestCaseOnlyCommandsAreRejectedForNewOperation(t *testing.T) {
	for _, keys := range [][]string{
		{":", "w", "s", "p", "e", "c", "enter"},
		{":", "r", "e", "s", "e", "t", "enter"},
		{":", "e", "enter"},
		{":", "f", "m", "t", "enter"},
	} {
		ed := NewOperationEditor()
		if got := feed(ed, keys...); got != actNone || ed.validationErr != "not available in New Operation" {
			t.Errorf("%q: action %d, error %q", keys, got, ed.validationErr)
		}
	}
}

func TestResetSurvivesMotionsUntilAValueChanges(t *testing.T) {
	ed := vimEditor()
	feed(ed, ":", "r", "e", "s", "e", "t", "enter", "j", "i", "esc")
	if !ed.resetRequested {
		t.Fatal("motions must keep the pending reset")
	}
	feed(ed, "i", "x")
	if ed.resetRequested {
		t.Fatal("an edit must cancel the pending reset")
	}
}

func TestChangedMarkerAndPlaceholders(t *testing.T) {
	ed := vimEditor()
	view := ed.View(DefaultStyles())
	if strings.Contains(view, "●") || !strings.Contains(view, "e.g.") {
		t.Fatalf("fresh editor: unexpected marker or missing placeholder:\n%s", view)
	}
	feed(ed, "i", "x", "esc")
	view = ed.View(DefaultStyles())
	if strings.Count(view, "●") != 1 || !strings.Contains(view, "[+] unsaved") {
		t.Fatalf("expected one marker and the unsaved badge:\n%s", view)
	}
}

func TestFocusedBoxStaysVisibleOnShortTerminal(t *testing.T) {
	ed := vimEditor()
	ed.SetSize(80, 21)
	for range ed.fields() {
		view := ed.View(DefaultStyles())
		title := ed.fieldTitle(ed.focusedRef())
		if !strings.Contains(view, title) {
			t.Fatalf("focused box %q hidden:\n%s", title, view)
		}
		if lines := strings.Count(view, "\n") + 1; lines > 21 {
			t.Fatalf("view has %d lines, want at most 21:\n%s", lines, view)
		}
		feed(ed, "j")
	}
}

func TestCtrlDScrollsBody(t *testing.T) {
	ed := vimEditor()
	ed.bodyInput.SetValue(strings.Repeat("line\n", 30))
	for range 40 {
		ed.bodyInput.CursorUp()
	}
	ed.setFocus(ed.indexOf(fieldBody))
	start := ed.bodyInput.Line()
	feed(ed, "ctrl+d")
	down := ed.bodyInput.Line()
	feed(ed, "ctrl+u")
	if down <= start || ed.bodyInput.Line() >= down {
		t.Fatalf("lines %d -> %d -> %d, focused %v", start, down, ed.bodyInput.Line(), ed.bodyInput.Focused())
	}
}

func TestRequestChangedIgnoresCaseName(t *testing.T) {
	ed := vimEditor()
	ed.markApplied()
	ed.singleInput(fieldRef{kind: fieldCaseName}).SetValue("only-a-name")
	if ed.requestChanged() {
		t.Fatal("a case name alone must not count as a request edit")
	}
}

func TestMultiInputStartsAtTop(t *testing.T) {
	ta := newMultiInput("", strings.Repeat("line\n", 60), 15)
	if ta.Line() != 0 {
		t.Fatalf("cursor on line %d, want 0", ta.Line())
	}
}

package tui

import (
	"strings"
	"testing"
)

func cursorBuffer(t *testing.T, marked string) vimBuffer {
	t.Helper()
	before, after, found := strings.Cut(marked, "|")
	if !found {
		t.Fatalf("no cursor in %q", marked)
	}
	b := newVimBuffer(before+after, 0, 0)
	b.moveToOffset(len([]rune(before)))
	return b
}

func markCursor(b vimBuffer) string {
	text := []rune(b.text())
	off := b.offset()
	return string(text[:off]) + "|" + string(text[off:])
}

func TestVimMotions(t *testing.T) {
	tests := []struct{ key, in, want string }{
		{"h", "a|bc", "|abc"},
		{"h", "ab\n|cd", "ab\n|cd"},
		{"l", "a|bc", "ab|c"},
		{"l", "ab|\ncd", "ab|\ncd"},
		{"0", "  ab|c", "|  abc"},
		{"^", "  ab|c", "  |abc"},
		{"$", "|abc\nx", "abc|\nx"},
		{"w", "|foo bar", "foo |bar"},
		{"w", "|foo.bar", "foo|.bar"},
		{"w", "f|oo\n  bar", "foo\n  |bar"},
		{"w", "|foo\n\nbar", "foo\n|\nbar"},
		{"w", "ba|r", "bar|"},
		{"w", "|ñandú épée", "ñandú |épée"},
		{"W", "|foo.bar baz", "foo.bar |baz"},
		{"b", "foo ba|r", "foo |bar"},
		{"b", "foo |bar", "|foo bar"},
		{"b", "|foo", "|foo"},
		{"b", "foo\n\n|bar", "foo\n|\nbar"},
		{"B", "a foo.ba|r", "a |foo.bar"},
		{"e", "|foo bar", "fo|o bar"},
		{"e", "fo|o.bar", "foo|.bar"},
		{"e", "fo|o\nbar", "foo\nba|r"},
		{"E", "|foo.bar baz", "foo.ba|r baz"},
		{"w", "|", "|"},
		{"b", "|", "|"},
		{"e", "|", "|"},
	}
	for _, tc := range tests {
		b := cursorBuffer(t, tc.in)
		vimMotions[tc.key](&b)
		if got := markCursor(b); got != tc.want {
			t.Errorf("%s on %q = %q, want %q", tc.key, tc.in, got, tc.want)
		}
	}
}

func TestVimFindChar(t *testing.T) {
	tests := []struct {
		in, want string
		r        rune
		till     bool
	}{
		{"|a.b.c", "a|.b.c", '.', false},
		{"|abc.d", "ab|c.d", '.', true},
		{"|abc", "|abc", 'z', false},
		{"ab|c", "ab|c", 'c', true},
	}
	for _, tc := range tests {
		b := cursorBuffer(t, tc.in)
		b.findChar(tc.r, tc.till)
		if got := markCursor(b); got != tc.want {
			t.Errorf("find %q till=%v on %q = %q, want %q", tc.r, tc.till, tc.in, got, tc.want)
		}
	}
}

func TestVimEdits(t *testing.T) {
	tests := []struct{ key, in, want, register string }{
		{"x", "a|bc", "a|c", "b"},
		{"x", "|", "|", ""},
		{"D", "ab|cd\nef", "ab|\nef", "cd"},
		{"dd", "ab\nc|d\n  ef", "ab\n  |ef", "cd"},
		{"dd", "a|b", "|", "ab"},
		{"cc", "  ab|c", "  |", "  abc"},
		{"cw", "foo b|ar.x", "foo b|.x", "ar"},
		{"cw", "a|  b", "a|b", "  "},
		{"ciw", "one tw|o three", "one | three", "two"},
		{"ci\"", `{"k|ey": "v"}`, `{"|": "v"}`, "key"},
		{"ci\"", `{"a": |1, "b": "x\"y"}`, `{"a": 1, "|": "x\"y"}`, "b"},
		{"ci\"", `{"a": "x\"|y"}`, `{"a": "|"}`, `x\"y`},
		{"ci\"", "no |quotes", "no |quotes", ""},
		{"p", "a|b", "ab|Z", "Z"},
		{"o", "  {|\nx", "  {\n    |\nx", ""},
		{"O", "a\n  b|c", "a\n  |\n  bc", ""},
	}
	for _, tc := range tests {
		b := cursorBuffer(t, tc.in)
		reg := vimRegister{}
		if tc.key == "p" {
			reg.text = tc.register
		}
		vimEdits[tc.key].run(&b, vimEditContext{register: &reg, json: true})
		if got := markCursor(b); got != tc.want {
			t.Errorf("%s on %q = %q, want %q", tc.key, tc.in, got, tc.want)
		}
		if reg.text != tc.register {
			t.Errorf("%s on %q: register %q, want %q", tc.key, tc.in, reg.text, tc.register)
		}
	}
}

func TestVimPutLinewise(t *testing.T) {
	b := cursorBuffer(t, "a|\nc")
	vimEdits["p"].run(&b, vimEditContext{register: &vimRegister{text: "  b", linewise: true}, fieldIsMultiline: true})
	if got := markCursor(b); got != "a\n  |b\nc" {
		t.Fatalf("got %q", got)
	}
}

func TestJSONNewline(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"keeps indent", "  \"a\": 1,|", "  \"a\": 1,\n  |"},
		{"after brace", "{|", "{\n  |"},
		{"after bracket", "  \"a\": [|", "  \"a\": [\n    |"},
		{"splits braces", "{|}", "{\n  |\n}"},
		{"splits brackets", "  [|]", "  [\n    |\n  ]"},
		{"splits a line", "[1,| 2]", "[1,\n|2]"},
		{"at start", "|{}", "\n|{}"},
	}
	for _, tc := range tests {
		b := cursorBuffer(t, tc.in)
		b.newline(true)
		if got := markCursor(b); got != tc.want {
			t.Errorf("%s: %q = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestJSONTypeCloser(t *testing.T) {
	for in, want := range map[string]string{"    |": "  }|", "|": "}|", "[1|": "[1}|"} {
		b := cursorBuffer(t, in)
		b.typeCloser('}')
		if got := markCursor(b); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestFormatJSON(t *testing.T) {
	got, err := indentJSON(` {"b":1.50,"a":[{}, 2]} `)
	want := "{\n  \"b\": 1.50,\n  \"a\": [\n    {},\n    2\n  ]\n}"
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := indentJSON("{\n  \"a\": }"); err == nil || !strings.Contains(err.Error(), "at 2:8") {
		t.Fatalf("err = %v, want position 2:8", err)
	}
}

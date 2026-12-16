package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

const jsonIndent = "  "

func isOpener(r rune) bool { return r == '{' || r == '[' }

func isCloser(r rune) bool { return r == '}' || r == ']' }

func (b *vimBuffer) newline(json bool) {
	line := b.line()
	head, tail := slices.Clone(line[:b.col]), slices.Clone(line[b.col:])
	indent := string(head[:min(b.firstNonBlank(), len(head))])
	opened := json && endsWithOpener(head)
	inner := indent
	if opened {
		inner += jsonIndent
	}
	rest := strings.TrimLeftFunc(string(tail), unicode.IsSpace)
	b.lines[b.row] = head
	added := [][]rune{[]rune(inner + rest)}
	if opened && rest != "" && isCloser([]rune(rest)[0]) {
		added = [][]rune{[]rune(inner), []rune(indent + rest)}
	}
	b.lines = slices.Insert(b.lines, b.row+1, added...)
	b.moveTo(b.row+1, len([]rune(inner)))
}

func endsWithOpener(head []rune) bool {
	trimmed := []rune(strings.TrimRightFunc(string(head), unicode.IsSpace))
	return len(trimmed) > 0 && isOpener(trimmed[len(trimmed)-1])
}

func (b *vimBuffer) typeCloser(r rune) {
	if b.firstNonBlank() >= b.col {
		b.cut(max(b.col-len(jsonIndent), 0), b.col)
	}
	b.insert(string(r))
}

type jsonProblem struct {
	line, col int
	msg       string
}

func (p *jsonProblem) Error() string {
	return fmt.Sprintf("invalid JSON at %d:%d: %s", p.line, p.col, p.msg)
}

func jsonSyntaxProblem(raw string) *jsonProblem {
	var parsed any
	err := json.Unmarshal([]byte(raw), &parsed)
	if err == nil {
		return nil
	}
	offset := int64(len(raw))
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		offset = syntaxErr.Offset
	}
	line, col := jsonErrorPosition(raw, offset)
	return &jsonProblem{line: line, col: col, msg: err.Error()}
}

func indentJSON(raw string) (string, error) {
	if problem := jsonSyntaxProblem(raw); problem != nil {
		return "", problem
	}
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(strings.TrimSpace(raw)), "", jsonIndent); err != nil {
		return "", fmt.Errorf("format JSON: %w", err)
	}
	return out.String(), nil
}

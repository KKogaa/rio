package tui

import (
	"slices"
	"strings"
	"unicode"
)

type vimBuffer struct {
	lines    [][]rune
	row, col int
}

type vimRegister struct {
	text     string
	linewise bool
}

func newVimBuffer(text string, row, col int) vimBuffer {
	parts := strings.Split(text, "\n")
	lines := make([][]rune, len(parts))
	for i, part := range parts {
		lines[i] = []rune(part)
	}
	b := vimBuffer{lines: lines}
	b.moveTo(row, col)
	return b
}

func (b vimBuffer) text() string {
	parts := make([]string, len(b.lines))
	for i, line := range b.lines {
		parts[i] = string(line)
	}
	return strings.Join(parts, "\n")
}

func (b *vimBuffer) line() []rune {
	return b.lines[b.row]
}

func (b *vimBuffer) moveTo(row, col int) {
	b.row = min(max(row, 0), len(b.lines)-1)
	b.col = min(max(col, 0), len(b.line()))
}

func (b *vimBuffer) clampNormal() {
	b.col = min(b.col, max(len(b.line())-1, 0))
}

func (b *vimBuffer) firstNonBlank() int {
	line := b.line()
	idx := slices.IndexFunc(line, func(r rune) bool { return !unicode.IsSpace(r) })
	if idx < 0 {
		return len(line)
	}
	return idx
}

func (b *vimBuffer) offset() int {
	off := b.col
	for _, line := range b.lines[:b.row] {
		off += len(line) + 1
	}
	return off
}

func (b *vimBuffer) moveToOffset(off int) {
	row := 0
	for i := range b.lines[:len(b.lines)-1] {
		if off <= len(b.lines[i]) {
			break
		}
		off -= len(b.lines[i]) + 1
		row = i + 1
	}
	b.moveTo(row, off)
}

type runeClass int

const (
	classSpace runeClass = iota
	classWord
	classPunct
)

func classOf(r rune, big bool) runeClass {
	switch {
	case unicode.IsSpace(r):
		return classSpace
	case big || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return classWord
	default:
		return classPunct
	}
}

func isWordStart(text []rune, i int, big bool) bool {
	afterNewline := i == 0 || text[i-1] == '\n'
	if i == len(text) || text[i] == '\n' {
		return afterNewline
	}
	class := classOf(text[i], big)
	return class != classSpace && (i == 0 || classOf(text[i-1], big) != class)
}

func isWordEnd(text []rune, i int, big bool) bool {
	class := classOf(text[i], big)
	return class != classSpace && (i == len(text)-1 || classOf(text[i+1], big) != class)
}

func (b *vimBuffer) wordForward(big bool) {
	text := []rune(b.text())
	for i := b.offset() + 1; i < len(text); i++ {
		if isWordStart(text, i, big) {
			b.moveToOffset(i)
			return
		}
	}
	b.moveToOffset(len(text))
}

func (b *vimBuffer) wordBackward(big bool) {
	text := []rune(b.text())
	for i := b.offset() - 1; i > 0; i-- {
		if isWordStart(text, i, big) {
			b.moveToOffset(i)
			return
		}
	}
	b.moveToOffset(0)
}

func (b *vimBuffer) wordEnd(big bool) {
	text := []rune(b.text())
	for i := b.offset() + 1; i < len(text); i++ {
		if isWordEnd(text, i, big) {
			b.moveToOffset(i)
			return
		}
	}
	b.moveToOffset(len(text))
}

var vimMotions = map[string]func(*vimBuffer){
	"h":     func(b *vimBuffer) { b.moveTo(b.row, b.col-1) },
	"left":  func(b *vimBuffer) { b.moveTo(b.row, b.col-1) },
	"l":     func(b *vimBuffer) { b.moveTo(b.row, b.col+1) },
	"right": func(b *vimBuffer) { b.moveTo(b.row, b.col+1) },
	"0":     func(b *vimBuffer) { b.col = 0 },
	"home":  func(b *vimBuffer) { b.col = 0 },
	"^":     func(b *vimBuffer) { b.col = b.firstNonBlank() },
	"$":     func(b *vimBuffer) { b.col = len(b.line()) },
	"end":   func(b *vimBuffer) { b.col = len(b.line()) },
	"w":     func(b *vimBuffer) { b.wordForward(false) },
	"W":     func(b *vimBuffer) { b.wordForward(true) },
	"b":     func(b *vimBuffer) { b.wordBackward(false) },
	"B":     func(b *vimBuffer) { b.wordBackward(true) },
	"e":     func(b *vimBuffer) { b.wordEnd(false) },
	"E":     func(b *vimBuffer) { b.wordEnd(true) },
}

func (b *vimBuffer) findChar(r rune, till bool) {
	start := b.col + 1
	if till {
		start++
	}
	line := b.line()
	if start >= len(line) {
		return
	}
	idx := slices.Index(line[start:], r)
	if idx < 0 {
		return
	}
	b.col = start + idx
	if till {
		b.col--
	}
}

func (b *vimBuffer) cut(from, to int) string {
	line := b.line()
	to = min(to, len(line))
	from = min(from, to)
	removed := string(line[from:to])
	b.lines[b.row] = slices.Concat(line[:from], line[to:])
	b.col = from
	return removed
}

func (b *vimBuffer) insert(text string) {
	line := b.line()
	runes := []rune(text)
	b.lines[b.row] = slices.Concat(line[:b.col], runes, line[b.col:])
	b.col += len(runes)
}

func (b *vimBuffer) runEnd() int {
	line := b.line()
	class := classOf(line[b.col], false)
	end := slices.IndexFunc(line[b.col:], func(r rune) bool { return classOf(r, false) != class })
	if end < 0 {
		return len(line)
	}
	return b.col + end
}

func (b *vimBuffer) runStart() int {
	line := b.line()
	class := classOf(line[b.col], false)
	for i := b.col; i > 0; i-- {
		if classOf(line[i-1], false) != class {
			return i
		}
	}
	return 0
}

func quotePositions(line []rune) []int {
	var quotes []int
	escaped := false
	for i, r := range line {
		if r == '"' && !escaped {
			quotes = append(quotes, i)
		}
		escaped = r == '\\' && !escaped
	}
	return quotes
}

func (b *vimBuffer) quotedAtOrAfterCursor() (from, to int, ok bool) {
	quotes := quotePositions(b.line())
	for i := 1; i < len(quotes); i += 2 {
		if b.col <= quotes[i] {
			return quotes[i-1] + 1, quotes[i], true
		}
	}
	return 0, 0, false
}

type vimEditContext struct {
	register         *vimRegister
	json             bool
	fieldIsMultiline bool
}

type vimEdit struct {
	run            func(*vimBuffer, vimEditContext) bool
	entersInsert   bool
	needsMultiline bool
}

var vimEdits = map[string]vimEdit{
	"i":     {run: func(*vimBuffer, vimEditContext) bool { return true }, entersInsert: true},
	"enter": {run: func(*vimBuffer, vimEditContext) bool { return true }, entersInsert: true},
	"a": {entersInsert: true, run: func(b *vimBuffer, _ vimEditContext) bool {
		b.moveTo(b.row, b.col+1)
		return true
	}},
	"I": {entersInsert: true, run: func(b *vimBuffer, _ vimEditContext) bool {
		b.col = b.firstNonBlank()
		return true
	}},
	"A": {entersInsert: true, run: func(b *vimBuffer, _ vimEditContext) bool {
		b.col = len(b.line())
		return true
	}},
	"o":    {run: openBelow, entersInsert: true, needsMultiline: true},
	"O":    {run: openAbove, entersInsert: true, needsMultiline: true},
	"x":    {run: deleteChar},
	"D":    {run: deleteToEnd},
	"C":    {run: deleteToEnd, entersInsert: true},
	"dd":   {run: deleteLine},
	"cc":   {run: changeLine, entersInsert: true},
	"S":    {run: changeLine, entersInsert: true},
	"cw":   {run: changeWord, entersInsert: true},
	"ciw":  {run: changeInnerWord, entersInsert: true},
	"ci\"": {run: changeInnerQuotes, entersInsert: true},
	"p":    {run: putRegister},
}

func (c vimEditContext) yank(text string, linewise bool) {
	*c.register = vimRegister{text: text, linewise: linewise}
}

func deleteChar(b *vimBuffer, c vimEditContext) bool {
	if len(b.line()) == 0 {
		return false
	}
	c.yank(b.cut(b.col, b.col+1), false)
	return true
}

func deleteToEnd(b *vimBuffer, c vimEditContext) bool {
	c.yank(b.cut(b.col, len(b.line())), false)
	return true
}

func deleteLine(b *vimBuffer, c vimEditContext) bool {
	c.yank(string(b.line()), true)
	b.lines = slices.Delete(b.lines, b.row, b.row+1)
	if len(b.lines) == 0 {
		b.lines = [][]rune{{}}
	}
	b.moveTo(b.row, 0)
	b.col = b.firstNonBlank()
	return true
}

func changeLine(b *vimBuffer, c vimEditContext) bool {
	c.yank(string(b.line()), true)
	b.cut(b.firstNonBlank(), len(b.line()))
	return true
}

func changeWord(b *vimBuffer, c vimEditContext) bool {
	if b.col < len(b.line()) {
		c.yank(b.cut(b.col, b.runEnd()), false)
	}
	return true
}

func changeInnerWord(b *vimBuffer, c vimEditContext) bool {
	if b.col < len(b.line()) {
		c.yank(b.cut(b.runStart(), b.runEnd()), false)
	}
	return true
}

func changeInnerQuotes(b *vimBuffer, c vimEditContext) bool {
	from, to, ok := b.quotedAtOrAfterCursor()
	if ok {
		c.yank(b.cut(from, to), false)
	}
	return ok
}

func putRegister(b *vimBuffer, c vimEditContext) bool {
	reg := *c.register
	if reg.text == "" && !reg.linewise {
		return false
	}
	b.moveTo(b.row, b.col+1)
	if !reg.linewise || !c.fieldIsMultiline {
		b.insert(reg.text)
		b.col--
		return true
	}
	b.lines = slices.Insert(b.lines, b.row+1, []rune(reg.text))
	b.moveTo(b.row+1, 0)
	b.col = b.firstNonBlank()
	return true
}

func openBelow(b *vimBuffer, c vimEditContext) bool {
	b.col = len(b.line())
	b.newline(c.json)
	return true
}

func openAbove(b *vimBuffer, c vimEditContext) bool {
	indent := b.line()[:b.firstNonBlank()]
	b.lines = slices.Insert(b.lines, b.row, slices.Clone(indent))
	b.col = len(indent)
	return true
}

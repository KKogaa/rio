package tui

import (
	"sort"
	"strings"
	"unicode"
)

const (
	scoreMatch       = 16
	scoreConsecutive = 12
	scoreStart       = 14
	scoreBoundary    = 10
	scoreCamel       = 8
	penaltyGap       = 1
	penaltyLead      = 1
)

func fuzzyMatch(query, text string) (int, []int, bool) {
	tokens := strings.Fields(query)
	runes := []rune(text)
	if len(tokens) == 0 {
		return 0, nil, true
	}
	total := 0
	var positions []int
	for _, token := range tokens {
		score, pos, ok := matchToken([]rune(token), runes)
		if !ok {
			return 0, nil, false
		}
		total += score
		positions = append(positions, pos...)
	}
	sort.Ints(positions)
	return total, dedupeInts(positions), true
}

func dedupeInts(in []int) []int {
	out := in[:0]
	for i, v := range in {
		if i == 0 || v != in[i-1] {
			out = append(out, v)
		}
	}
	return out
}

func matchToken(token, text []rune) (int, []int, bool) {
	best := -1 << 30
	var bestPos []int
	for start := range text {
		if !runeEqual(token[0], text[start]) {
			continue
		}
		score, pos, ok := matchFrom(token, text, start)
		if ok && score > best {
			best, bestPos = score, pos
		}
	}
	if bestPos == nil {
		return 0, nil, false
	}
	return best, bestPos, true
}

func matchFrom(token, text []rune, start int) (int, []int, bool) {
	pos := make([]int, 0, len(token))
	score := -penaltyLead * start
	ti := 0
	prev := -2
	for i := start; i < len(text) && ti < len(token); i++ {
		if !runeEqual(token[ti], text[i]) {
			continue
		}
		score += scoreMatch + boundaryBonus(text, i)
		switch {
		case prev == i-1:
			score += scoreConsecutive
		case prev >= 0:
			score -= penaltyGap * (i - prev - 1)
		}
		pos = append(pos, i)
		prev = i
		ti++
	}
	if ti < len(token) {
		return 0, nil, false
	}
	return score, pos, true
}

func boundaryBonus(text []rune, i int) int {
	if i == 0 {
		return scoreStart
	}
	p, c := text[i-1], text[i]
	switch p {
	case '/', '_', '-', '.', ' ', '{':
		return scoreBoundary
	}
	if unicode.IsLower(p) && unicode.IsUpper(c) {
		return scoreCamel
	}
	return 0
}

func runeEqual(a, b rune) bool {
	return unicode.ToLower(a) == unicode.ToLower(b)
}

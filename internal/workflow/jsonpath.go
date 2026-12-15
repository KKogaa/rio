package workflow

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/KKogaa/rio/internal/env"
)

// segment is one step of a path: an object key or an array index.
type segment struct {
	text    string
	key     string
	index   int
	isIndex bool
}

// segmentPattern matches .key, [0], ['key'] or ["key"] at the start of a path.
var segmentPattern = regexp.MustCompile(`^(?:\.([^.\[\]*?\s'"]+)|\[(\d+)\]|\['([^']*)'\]|\["([^"]*)"\])`)

func parsePath(path string) ([]segment, error) {
	if path == "" || path[0] != '$' {
		return nil, fmt.Errorf("path %q must start with $", path)
	}
	var segments []segment
	for offset, width := 1, 0; offset < len(path); offset += width {
		rest := path[offset:]
		m := segmentPattern.FindStringSubmatch(rest)
		if m == nil {
			return nil, fmt.Errorf("path %q: unsupported syntax at %q", path, rest)
		}
		s, err := newSegment(m)
		if err != nil {
			return nil, fmt.Errorf("path %q: %w", path, err)
		}
		segments = append(segments, s)
		width = len(m[0])
	}
	return segments, nil
}

func newSegment(m []string) (segment, error) {
	if m[2] == "" {
		return segment{text: m[0], key: m[1] + m[3] + m[4]}, nil
	}
	index, err := strconv.Atoi(m[2])
	if err != nil {
		return segment{}, fmt.Errorf("index %s: %w", m[0], err)
	}
	return segment{text: m[0], index: index, isIndex: true}, nil
}

// Lookup returns the value at path in a decoded JSON body. The supported subset
// is $, .key, ['key'] and [n]. Errors name the segment that missed, never values.
func Lookup(body any, path string) (any, error) {
	segments, err := parsePath(path)
	if err != nil {
		return nil, err
	}
	current, at := body, "$"
	for _, s := range segments {
		at += s.text
		current, err = s.of(current)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", at, err)
		}
	}
	return current, nil
}

func (s segment) of(v any) (any, error) {
	if s.isIndex {
		list, ok := v.([]any)
		if !ok {
			return nil, errors.New("not an array")
		}
		if s.index >= len(list) {
			return nil, errors.New("index out of range")
		}
		return list[s.index], nil
	}
	object, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("not an object")
	}
	item, ok := object[s.key]
	if !ok {
		return nil, errors.New("missing key")
	}
	return item, nil
}

// Render is the variable value of a looked up value: strings as they are,
// everything else as compact JSON.
func Render(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	out, err := env.EncodeJSON(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return out
}

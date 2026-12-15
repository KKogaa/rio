package agent

import (
	"strings"
	"unicode"
)

type EventKind string

const (
	EventText       EventKind = "text"
	EventToolCall   EventKind = "tool_call"
	EventToolResult EventKind = "tool_result"
	EventFinal      EventKind = "final"
	EventError      EventKind = "error"
)

type StreamFormat string

const (
	StreamFormatLines    StreamFormat = "lines"
	StreamFormatClaude   StreamFormat = "claude"
	StreamFormatCodex    StreamFormat = "codex"
	StreamFormatOpenCode StreamFormat = "opencode"
)

type Event struct {
	Kind      EventKind `json:"kind"`
	Text      string    `json:"text,omitempty"`
	Tool      string    `json:"tool,omitempty"`
	Input     string    `json:"input,omitempty"`
	IsError   bool      `json:"is_error,omitempty"`
	SessionID string    `json:"session_id,omitempty"`
}

func (e Event) Summary(maxRunes int) string {
	var line string
	switch e.Kind {
	case EventText:
		line = firstNonEmptyLine(e.Text)
	case EventToolCall:
		line = "tool " + e.Tool
		if e.Input != "" {
			line += ": " + e.Input
		}
	case EventToolResult:
		line = e.toolResultSummary()
	case EventFinal:
		line = "done"
		if e.SessionID != "" {
			line += " (session " + e.SessionID + ")"
		}
	case EventError:
		line = "error: " + e.Text
	default:
		line = e.Text
	}
	return truncateRunes(strings.Join(strings.Fields(stripControl(line)), " "), maxRunes)
}

func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func (e Event) toolResultSummary() string {
	if !e.IsError {
		return "tool " + e.Tool + " done"
	}
	line := "tool " + e.Tool + " failed"
	if text := firstNonEmptyLine(e.Text); text != "" {
		line += ": " + text
	}
	return line
}

func firstNonEmptyLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			return line
		}
	}
	return ""
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

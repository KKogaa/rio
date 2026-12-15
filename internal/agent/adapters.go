package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

type streamAdapter interface {
	ParseLine(line []byte) []Event
	Result(rawStdout string) (output, sessionID string)
}

var adapterFactories = map[StreamFormat]func() streamAdapter{
	"":                   func() streamAdapter { return linesAdapter{} },
	StreamFormatLines:    func() streamAdapter { return linesAdapter{} },
	StreamFormatClaude:   func() streamAdapter { return &claudeAdapter{tools: map[string]string{}} },
	StreamFormatCodex:    func() streamAdapter { return &codexAdapter{} },
	StreamFormatOpenCode: func() streamAdapter { return &openCodeAdapter{} },
}

func newAdapter(format StreamFormat) (streamAdapter, bool) {
	factory, ok := adapterFactories[format]
	if !ok {
		return nil, false
	}
	return factory(), true
}

type linesAdapter struct{}

func (linesAdapter) ParseLine(line []byte) []Event { return textLine(line) }

func (linesAdapter) Result(rawStdout string) (string, string) { return rawStdout, "" }

func textLine(line []byte) []Event {
	if len(bytes.TrimSpace(line)) == 0 {
		return nil
	}
	return []Event{{Kind: EventText, Text: string(line)}}
}

type jsonObject = map[string]any

func decodeObject(line []byte) (jsonObject, bool) {
	var obj jsonObject
	if err := json.Unmarshal(line, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

func asObject(v any) jsonObject {
	obj, _ := v.(jsonObject)
	return obj
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func compactJSON(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func objects(v any) []jsonObject {
	items, _ := v.([]any)
	out := make([]jsonObject, 0, len(items))
	for _, item := range items {
		if obj := asObject(item); obj != nil {
			out = append(out, obj)
		}
	}
	return out
}

func textParts(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	parts := make([]string, 0)
	for _, part := range objects(v) {
		if text := asString(part["text"]); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

type claudeAdapter struct {
	session   string
	final     string
	sawResult bool
	tools     map[string]string
}

func (a *claudeAdapter) ParseLine(line []byte) []Event {
	obj, ok := decodeObject(line)
	if !ok {
		return textLine(line)
	}
	switch asString(obj["type"]) {
	case "system":
		a.rememberSession(obj)
		return nil
	case "assistant":
		return a.assistantEvents(obj)
	case "user":
		return a.userEvents(obj)
	case "result":
		return a.resultEvents(obj)
	}
	return nil
}

func (a *claudeAdapter) rememberSession(obj jsonObject) {
	if id := asString(obj["session_id"]); id != "" {
		a.session = id
	}
}

func (a *claudeAdapter) assistantEvents(obj jsonObject) []Event {
	var events []Event
	for _, block := range objects(asObject(obj["message"])["content"]) {
		switch asString(block["type"]) {
		case "text":
			events = append(events, Event{Kind: EventText, Text: asString(block["text"])})
		case "tool_use":
			name := asString(block["name"])
			a.tools[asString(block["id"])] = name
			events = append(events, Event{Kind: EventToolCall, Tool: name, Input: compactJSON(block["input"])})
		}
	}
	return events
}

func (a *claudeAdapter) userEvents(obj jsonObject) []Event {
	var events []Event
	for _, block := range objects(asObject(obj["message"])["content"]) {
		if asString(block["type"]) != "tool_result" {
			continue
		}
		isErr, _ := block["is_error"].(bool)
		events = append(events, Event{
			Kind:    EventToolResult,
			Tool:    a.tools[asString(block["tool_use_id"])],
			Text:    textParts(block["content"]),
			IsError: isErr,
		})
	}
	return events
}

func (a *claudeAdapter) resultEvents(obj jsonObject) []Event {
	a.rememberSession(obj)
	a.sawResult = true
	a.final = asString(obj["result"])
	if isErr, _ := obj["is_error"].(bool); !isErr {
		return nil
	}
	return []Event{{Kind: EventError, Text: claudeErrorText(obj)}}
}

func claudeErrorText(obj jsonObject) string {
	if text := asString(obj["result"]); text != "" {
		return text
	}
	if items, ok := obj["errors"].([]any); ok && len(items) > 0 {
		parts := make([]string, len(items))
		for i, item := range items {
			parts[i] = fmt.Sprint(item)
		}
		return strings.Join(parts, "; ")
	}
	return asString(obj["subtype"])
}

func (a *claudeAdapter) Result(rawStdout string) (string, string) {
	if !a.sawResult {
		return rawStdout, a.session
	}
	return a.final, a.session
}

type codexAdapter struct {
	session string
	final   string
	sawText bool
}

func (a *codexAdapter) ParseLine(line []byte) []Event {
	obj, ok := decodeObject(line)
	if !ok {
		return textLine(line)
	}
	switch asString(obj["type"]) {
	case "thread.started":
		if id := asString(obj["thread_id"]); id != "" {
			a.session = id
		}
	case "item.started":
		return codexToolCall(asObject(obj["item"]))
	case "item.completed":
		return a.completedEvents(asObject(obj["item"]))
	case "turn.failed":
		return []Event{{Kind: EventError, Text: asString(asObject(obj["error"])["message"])}}
	case "error":
		return []Event{{Kind: EventError, Text: asString(obj["message"])}}
	}
	return nil
}

func codexTool(item jsonObject) (tool, input string, ok bool) {
	switch asString(item["type"]) {
	case "command_execution":
		return "command", asString(item["command"]), true
	case "mcp_tool_call":
		return asString(item["server"]) + "/" + asString(item["tool"]), compactJSON(item["arguments"]), true
	case "web_search":
		return "web_search", asString(item["query"]), true
	}
	return "", "", false
}

func codexToolCall(item jsonObject) []Event {
	tool, input, ok := codexTool(item)
	if !ok {
		return nil
	}
	return []Event{{Kind: EventToolCall, Tool: tool, Input: input}}
}

func (a *codexAdapter) completedEvents(item jsonObject) []Event {
	if tool, _, ok := codexTool(item); ok {
		return []Event{codexToolResult(tool, item)}
	}
	switch asString(item["type"]) {
	case "file_change":
		paths := make([]string, 0)
		for _, change := range objects(item["changes"]) {
			paths = append(paths, asString(change["path"]))
		}
		return []Event{{Kind: EventToolResult, Tool: "file_change", Text: strings.Join(paths, ", ")}}
	case "agent_message":
		a.final = asString(item["text"])
		a.sawText = true
		return []Event{{Kind: EventText, Text: a.final}}
	case "error":
		return []Event{{Kind: EventError, Text: asString(item["message"])}}
	}
	return nil
}

func codexToolResult(tool string, item jsonObject) Event {
	text := asString(item["aggregated_output"])
	if text == "" {
		text = codexResultText(item)
	}
	status := asString(item["status"])
	exitCode, hasExit := item["exit_code"].(float64)
	failed := status == "failed" || status == "declined" || (hasExit && exitCode != 0)
	return Event{Kind: EventToolResult, Tool: tool, Text: text, IsError: failed}
}

func codexResultText(item jsonObject) string {
	if msg := asString(asObject(item["error"])["message"]); msg != "" {
		return msg
	}
	return compactJSON(item["result"])
}

func (a *codexAdapter) Result(rawStdout string) (string, string) {
	if !a.sawText {
		return rawStdout, a.session
	}
	return a.final, a.session
}

type openCodeAdapter struct {
	session string
	final   strings.Builder
}

func (a *openCodeAdapter) ParseLine(line []byte) []Event {
	obj, ok := decodeObject(line)
	if !ok {
		return textLine(line)
	}
	if id := asString(obj["sessionID"]); id != "" {
		a.session = id
	}
	part := asObject(obj["part"])
	switch asString(obj["type"]) {
	case "text":
		text := asString(part["text"])
		a.final.WriteString(text)
		return []Event{{Kind: EventText, Text: text}}
	case "tool_use":
		return openCodeToolEvents(part)
	case "error":
		return []Event{{Kind: EventError, Text: openCodeErrorText(asObject(obj["error"]))}}
	}
	return nil
}

func openCodeToolEvents(part jsonObject) []Event {
	tool := asString(part["tool"])
	state := asObject(part["state"])
	text := asString(state["output"])
	if text == "" {
		text = asString(state["error"])
	}
	return []Event{
		{Kind: EventToolCall, Tool: tool, Input: compactJSON(state["input"])},
		{Kind: EventToolResult, Tool: tool, Text: text, IsError: asString(state["status"]) == "error"},
	}
}

func openCodeErrorText(errObj jsonObject) string {
	if msg := asString(errObj["message"]); msg != "" {
		return msg
	}
	if msg := asString(asObject(errObj["data"])["message"]); msg != "" {
		return msg
	}
	return asString(errObj["name"])
}

func (a *openCodeAdapter) Result(rawStdout string) (string, string) {
	if a.final.Len() == 0 {
		return rawStdout, a.session
	}
	return a.final.String(), a.session
}

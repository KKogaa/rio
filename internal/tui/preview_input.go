package tui

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

const pasteBuffer = "rio-input"

// keyBatch is one pending delivery to an agent window: literal text, pasted text or a named key.
type keyBatch struct {
	window string
	text   string
	paste  bool
	name   string
}

// keySender delivers one batch at a time so keystrokes keep their order.
type keySender struct {
	queue []keyBatch
	busy  bool
}

type keysSentMsg struct {
	window string
	err    error
}

var tmuxKeyNames = map[string]string{
	"enter": "Enter", "backspace": "BSpace", "tab": "Tab", "esc": "Escape",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"home": "Home", "end": "End", "pgup": "PageUp", "pgdown": "PageDown",
	"delete": "DC", "insert": "IC", "@": "Space", " ": "Space",
	"f1": "F1", "f2": "F2", "f3": "F3", "f4": "F4", "f5": "F5", "f6": "F6",
	"f7": "F7", "f8": "F8", "f9": "F9", "f10": "F10", "f11": "F11", "f12": "F12",
}

var tmuxModifiers = []struct{ prefix, tmux string }{
	{"alt+", "M-"},
	{"ctrl+", "C-"},
	{"shift+", "S-"},
}

// tmuxKeyName maps a Bubble Tea key to the name tmux send-keys expects, or "" if it has none.
func tmuxKeyName(msg tea.KeyMsg) string {
	base, mods := msg.String(), ""
	if base == "shift+tab" {
		return "BTab"
	}
	for _, mod := range tmuxModifiers {
		rest, found := strings.CutPrefix(base, mod.prefix)
		if found {
			base, mods = rest, mods+mod.tmux
		}
	}
	if name, ok := tmuxKeyNames[base]; ok {
		return mods + name
	}
	if len([]rune(base)) == 1 {
		return mods + base
	}
	return ""
}

func keyToBatch(window string, msg tea.KeyMsg) (keyBatch, bool) {
	isText := msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace
	if isText && !msg.Alt {
		return keyBatch{window: window, text: string(msg.Runes), paste: msg.Paste}, true
	}
	name := tmuxKeyName(msg)
	return keyBatch{window: window, name: name}, name != ""
}

// escapeSemicolon stops tmux from reading a trailing ";" as a command separator.
func escapeSemicolon(arg string) string {
	if head, found := strings.CutSuffix(arg, ";"); found {
		return head + `\;`
	}
	return arg
}

func (b keyBatch) tmuxCommands() [][]string {
	switch {
	case b.name != "":
		return [][]string{{"send-keys", "-t", b.window, escapeSemicolon(b.name)}}
	case b.paste:
		return [][]string{
			{"set-buffer", "-b", pasteBuffer, "--", escapeSemicolon(b.text)},
			{"paste-buffer", "-p", "-d", "-b", pasteBuffer, "-t", b.window},
		}
	default:
		return [][]string{{"send-keys", "-t", b.window, "-l", "--", escapeSemicolon(b.text)}}
	}
}

func (s keySender) push(b keyBatch) keySender {
	queue := append([]keyBatch(nil), s.queue...)
	last := len(queue) - 1
	if last >= 0 && b.name == "" && !b.paste && queue[last].name == "" && !queue[last].paste && queue[last].window == b.window {
		queue[last].text += b.text
		s.queue = queue
		return s
	}
	s.queue = append(queue, b)
	return s
}

func (m Model) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == m.cfg.AgentInputExitKey {
		return m.leaveInput(), nil
	}
	batch, ok := keyToBatch(m.preview.watched, msg)
	if !ok {
		return m, nil
	}
	m.sender = m.sender.push(batch)
	return m.sendNextKeys()
}

func (m Model) sendNextKeys() (Model, tea.Cmd) {
	if m.sender.busy || len(m.sender.queue) == 0 {
		return m, nil
	}
	batch := m.sender.queue[0]
	m.sender = keySender{queue: m.sender.queue[1:], busy: true}
	run := m.handoffDeps.RunTmux
	return m, func() tea.Msg {
		for _, args := range batch.tmuxCommands() {
			if _, err := run(context.Background(), args); err != nil {
				return keysSentMsg{window: batch.window, err: err}
			}
		}
		return keysSentMsg{window: batch.window}
	}
}

func (m Model) handleKeysSent(msg keysSentMsg) (tea.Model, tea.Cmd) {
	m.sender.busy = false
	if msg.err != nil {
		m.sender.queue = nil
		return m.endSession(msg.window), nil
	}
	return m.sendNextKeys()
}

package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type ExternalEditorDeps struct {
	Getenv      func(string) string
	ExecProcess func(*exec.Cmd, tea.ExecCallback) tea.Cmd
}

func defaultExternalEditorDeps() ExternalEditorDeps {
	return ExternalEditorDeps{Getenv: os.Getenv, ExecProcess: tea.ExecProcess}
}

func WithExternalEditorDeps(deps ExternalEditorDeps) Option {
	return func(m *Model) {
		if deps.Getenv != nil {
			m.externalEditor.Getenv = deps.Getenv
		}
		if deps.ExecProcess != nil {
			m.externalEditor.ExecProcess = deps.ExecProcess
		}
	}
}

type externalEditDoneMsg struct {
	Path string
	Err  error
}

func (d ExternalEditorDeps) command() []string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if fields := strings.Fields(d.Getenv(name)); len(fields) > 0 {
			return fields
		}
	}
	return []string{"vi"}
}

func (d ExternalEditorDeps) tempDir() string {
	if dir := d.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return os.TempDir()
}

func (m Model) openExternalEditor() (tea.Model, tea.Cmd) {
	ed := m.editor
	ext := ".txt"
	if headers, err := parseHeaderLines(ed.headersInput.Value()); err == nil {
		if ct := findHeaderCaseInsensitive(headers, "Content-Type"); ct == "" || isJSONContentType(ct) {
			ext = ".json"
		}
	}

	f, err := os.CreateTemp(m.externalEditor.tempDir(), "rio-body-*"+ext)
	if err != nil {
		ed.SetError(fmt.Sprintf("create temp file: %v", err))
		return m, nil
	}
	_, writeErr := f.WriteString(ed.bodyInput.Value())
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(f.Name())
		ed.SetError(fmt.Sprintf("write temp file: %v", firstErr(writeErr, closeErr)))
		return m, nil
	}

	args := append(m.externalEditor.command(), f.Name())
	path := f.Name()
	cmd := exec.Command(args[0], args[1:]...)
	return m, m.externalEditor.ExecProcess(cmd, func(err error) tea.Msg {
		return externalEditDoneMsg{Path: path, Err: err}
	})
}

func (m Model) handleExternalEditDone(msg externalEditDoneMsg) (tea.Model, tea.Cmd) {
	data, readErr := os.ReadFile(msg.Path)
	_ = os.Remove(msg.Path)
	if m.editor == nil {
		return m, nil
	}
	if err := firstErr(msg.Err, readErr); err != nil {
		m.editor.SetError(fmt.Sprintf("external editor: %v", err))
		return m, nil
	}
	m.editor.bodyInput.SetValue(strings.TrimRight(string(data), "\n"))
	m.editor.validationErr = ""
	m.editor.resetRequested = false
	return m, nil
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

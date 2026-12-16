package tui_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

type recordedRequest struct {
	Method  string
	Query   string
	Headers http.Header
	Body    string
}

type recorder struct {
	mu   sync.Mutex
	reqs []recordedRequest
	srv  *httptest.Server
	// echo answers with the request body instead of the fixed reply.
	echo bool
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.reqs = append(r.reqs, recordedRequest{Method: req.Method, Query: req.URL.RawQuery, Headers: req.Header.Clone(), Body: string(raw)})
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		reply := []byte(`{"ok":true}`)
		if r.echo {
			reply = raw
		}
		_, _ = w.Write(reply)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recorder) all() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedRequest(nil), r.reqs...)
}

func (r *recorder) last(t *testing.T) recordedRequest {
	t.Helper()
	reqs := r.all()
	if len(reqs) == 0 {
		t.Fatal("server received no request")
	}
	return reqs[len(reqs)-1]
}

func echoSpecYAML(serverURL string, withBody bool) string {
	body := ""
	if withBody {
		body = `
      requestBody:
        content:
          application/json:
            examples:
              one:
                value: {"n": 1}
              two:
                value: {"n": 2}`
	}
	return `openapi: "3.1.0"
info:
  title: Echo
  version: "1"
servers:
  - url: ` + serverURL + `
paths:
  /echo:
    post:
      operationId: echo
      parameters:
        - name: q
          in: query
          example: orig
        - name: X-Trace
          in: header
          example: orig-trace` + body + `
      responses:
        "200":
          description: ok
`
}

func newEchoModel(t *testing.T, rec *recorder, withBody bool, opts ...tui.Option) tui.Model {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, dir, "echo.yaml", echoSpecYAML(rec.srv.URL, withBody))
	base := []tui.Option{
		tui.WithSpecsDir(dir),
		tui.WithExecutor(core.NewHTTPExecutor(5 * time.Second)),
		tui.WithTimeout(5 * time.Second),
	}
	m := tui.NewModelWith(append(base, opts...)...)
	return initLoadedModel(t, m, 140, 40)
}

func pressR(m tui.Model, r rune) tui.Model {
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	return m
}

func pressType(m tui.Model, k tea.KeyType) tui.Model {
	m, _ = sendKey(m, tea.KeyMsg{Type: k})
	return m
}

// runCmd types a ':' command in NORMAL mode and runs what it returns.
func runCmd(m tui.Model, command string) tui.Model {
	m = typeText(m, command)
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	return drainCmds(m, cmd)
}

// openInsert opens the editor with key and enters INSERT mode.
func openInsert(m tui.Model, key rune) tui.Model {
	return pressR(pressR(m, key), 'i')
}

// leaveAndRun returns from INSERT to NORMAL and runs a ':' command.
func leaveAndRun(m tui.Model, command string) tui.Model {
	return runCmd(pressType(m, tea.KeyEsc), command)
}

func sendSelected(m tui.Model) tui.Model {
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	return drainCmds(m, cmd)
}

func TestEditedBodyIsSent(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, false)

	m = pressR(m, 'b')
	if !m.EditorOpen() {
		t.Fatal("expected editor to open on 'b'")
	}
	m = pressR(m, 'i')
	m = typeText(m, `{"hello":"world"}`)
	m = leaveAndRun(m, ":wq")
	if m.EditorOpen() {
		t.Fatalf("expected editor to close after apply, view:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "[edited]") {
		t.Fatalf("expected [edited] badge, view:\n%s", m.View())
	}

	m = sendSelected(m)
	got := rec.last(t)
	if got.Body != `{"hello":"world"}` {
		t.Fatalf("server body = %q, want edited body", got.Body)
	}
	if got.Query != "q=orig" {
		t.Fatalf("query = %q, want q=orig", got.Query)
	}
}

func TestEditedHeadersAndParamsAreSent(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, false)

	m = openInsert(m, 'e')
	m = pressType(m, tea.KeyTab) // q
	m = clearSingleInput(m)
	m = typeText(m, "edited")
	m = pressType(m, tea.KeyTab) // extra params
	m = pressType(m, tea.KeyTab) // headers
	m = clearTextArea(m, 40)
	m = typeText(m, "X-Trace: edited-trace")
	m = pressType(m, tea.KeyEnter)
	m = typeText(m, "X-Extra: yes")
	m = leaveAndRun(m, ":wq")
	if m.EditorOpen() {
		t.Fatalf("expected editor to close, view:\n%s", m.View())
	}

	m = sendSelected(m)
	got := rec.last(t)
	if got.Query != "q=edited" {
		t.Fatalf("query = %q, want q=edited", got.Query)
	}
	if got.Headers.Get("X-Trace") != "edited-trace" || got.Headers.Get("X-Extra") != "yes" {
		t.Fatalf("headers = %v, want edited X-Trace and X-Extra", got.Headers)
	}
}

func TestInvalidJSONBlocksApply(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, false)

	m = openInsert(m, 'b')
	m = typeText(m, `{"a":`)
	if !strings.Contains(m.View(), "invalid JSON at 1:") {
		t.Fatalf("expected live JSON error in body label, view:\n%s", m.View())
	}
	m = pressType(m, tea.KeyCtrlS)
	if !m.EditorOpen() {
		t.Fatal("editor must stay open while the body is invalid")
	}
	if !strings.Contains(m.View(), "invalid JSON at") {
		t.Fatalf("expected inline error, view:\n%s", m.View())
	}
	if n := len(rec.all()); n != 0 {
		t.Fatalf("server received %d requests, want 0", n)
	}

	m = typeText(m, `1}`)
	if !strings.Contains(m.View(), "valid JSON") {
		t.Fatalf("expected valid JSON label, view:\n%s", m.View())
	}
}

func TestEscDiscardsAndResetRestoresSpec(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, true)

	m = openInsert(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":0}`)
	m = leaveAndRun(m, ":q!")
	if m.EditorOpen() || strings.Contains(m.View(), "[edited]") {
		t.Fatalf("esc must discard the edit, view:\n%s", m.View())
	}

	m = openInsert(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":99}`)
	m = leaveAndRun(m, ":wq")
	m = sendSelected(m)
	if got := rec.last(t).Body; !strings.Contains(got, "99") {
		t.Fatalf("body = %q, want edited n=99", got)
	}

	m = pressR(m, 'e')
	m = runCmd(m, ":reset")
	m = runCmd(m, ":wq")
	if strings.Contains(m.View(), "[edited]") {
		t.Fatalf("reset must drop the override, view:\n%s", m.View())
	}
	m = sendSelected(m)
	if got := rec.last(t).Body; strings.Contains(got, "99") || !strings.Contains(got, "1") {
		t.Fatalf("body = %q, want spec body n=1", got)
	}
}

func TestOverrideIsPerCaseAndShowsBadge(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, true)

	m = openInsert(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":10}`)
	m = leaveAndRun(m, ":wq")
	if !strings.Contains(m.View(), "[edited]") {
		t.Fatalf("expected badge on edited case, view:\n%s", m.View())
	}

	m = pressR(m, ']')
	if strings.Contains(m.View(), "[edited]") {
		t.Fatalf("other case must not show the badge, view:\n%s", m.View())
	}
	m = sendSelected(m)
	if got := rec.last(t).Body; !strings.Contains(got, "2") || strings.Contains(got, "10") {
		t.Fatalf("second case body = %q, want spec n=2", got)
	}

	m = pressR(m, '[')
	if !strings.Contains(m.View(), "[edited]") {
		t.Fatalf("badge must return on the edited case, view:\n%s", m.View())
	}
}

func TestExternalEditorReplacesBody(t *testing.T) {
	rec := newRecorder(t)
	runtimeDir := t.TempDir()
	env := map[string]string{"VISUAL": "code -w", "EDITOR": "nano", "XDG_RUNTIME_DIR": runtimeDir}
	var gotArgs []string
	deps := tui.ExternalEditorDeps{
		Getenv: func(k string) string { return env[k] },
		ExecProcess: func(cmd *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			gotArgs = cmd.Args
			return func() tea.Msg {
				path := cmd.Args[len(cmd.Args)-1]
				return cb(os.WriteFile(path, []byte("{\"from\":\"editor\"}\n"), 0o600))
			}
		},
	}
	m := newEchoModel(t, rec, false, tui.WithExternalEditorDeps(deps))

	m = pressR(m, 'e')
	m = runCmd(m, ":e")
	if len(gotArgs) != 3 || gotArgs[0] != "code" || gotArgs[1] != "-w" || !strings.HasPrefix(filepath.Base(gotArgs[2]), "rio-body-") || filepath.Ext(gotArgs[2]) != ".json" {
		t.Fatalf("editor args = %v, want VISUAL split plus rio-body-*.json", gotArgs)
	}
	if filepath.Dir(gotArgs[2]) != runtimeDir {
		t.Fatalf("temp file dir = %s, want %s", filepath.Dir(gotArgs[2]), runtimeDir)
	}
	if _, err := os.Stat(gotArgs[2]); !os.IsNotExist(err) {
		t.Fatalf("temp file must be removed, stat err = %v", err)
	}
	if !m.EditorOpen() {
		t.Fatal("editor must stay open after the external editor returns")
	}

	m = runCmd(m, ":wq")
	m = sendSelected(m)
	if got := rec.last(t).Body; got != `{"from":"editor"}` {
		t.Fatalf("body = %q, want body from external editor", got)
	}
}

func TestExternalEditAfterResetIsApplied(t *testing.T) {
	rec := newRecorder(t)
	deps := tui.ExternalEditorDeps{
		Getenv: func(string) string { return "" },
		ExecProcess: func(cmd *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			return func() tea.Msg {
				return cb(os.WriteFile(cmd.Args[len(cmd.Args)-1], []byte(`{"after":"reset"}`), 0o600))
			}
		},
	}
	m := newEchoModel(t, rec, false, tui.WithExternalEditorDeps(deps))

	m = pressR(m, 'e')
	m = runCmd(m, ":reset")
	m = runCmd(m, ":e")
	m = runCmd(m, ":wq")
	m = sendSelected(m)
	if got := rec.last(t).Body; got != `{"after":"reset"}` {
		t.Fatalf("body = %q, want the edit made after reset", got)
	}
}

func TestExternalEditorFallsBackToEDITOR(t *testing.T) {
	rec := newRecorder(t)
	env := map[string]string{"EDITOR": "nano"}
	var gotArgs []string
	deps := tui.ExternalEditorDeps{
		Getenv: func(k string) string { return env[k] },
		ExecProcess: func(cmd *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			gotArgs = cmd.Args
			return func() tea.Msg { return cb(nil) }
		},
	}
	m := newEchoModel(t, rec, false, tui.WithExternalEditorDeps(deps))
	m = pressR(m, 'e')
	_ = runCmd(m, ":e")
	if len(gotArgs) != 2 || gotArgs[0] != "nano" {
		t.Fatalf("editor args = %v, want EDITOR when VISUAL unset", gotArgs)
	}
}

func TestSaveAsCaseDropsOverride(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, true)

	m = openInsert(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":20}`)
	m = leaveAndRun(m, ":wq")
	m = openInsert(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":30}`)
	m = leaveAndRun(m, ":wspec")

	if strings.Contains(m.View(), "[edited]") {
		t.Fatalf("override must be dropped after save, view:\n%s", m.View())
	}
	sendSelected(m)
	if got := rec.last(t).Body; got != `{"n":30}` {
		t.Fatalf("server body = %q, want saved body", got)
	}
}

func TestUnresolvedRequestKeepsSpecBody(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "u.yaml", `openapi: "3.1.0"
info: {title: U, version: "1"}
servers: [{url: `+rec.srv.URL+`}]
paths:
  /u/{id}:
    post:
      operationId: u
      parameters:
        - {name: id, in: path, required: true}
      requestBody:
        content:
          application/json:
            example: {"n": 1}
      responses:
        "200": {description: ok}
`)
	m := initLoadedModel(t, tui.NewModelWith(tui.WithSpecsDir(dir), tui.WithExecutor(core.NewHTTPExecutor(5*time.Second))), 140, 40)

	m = openInsert(m, 'e')
	m = pressType(m, tea.KeyTab)
	m = typeText(m, "7")
	m = leaveAndRun(m, ":wq")
	sendSelected(m)

	if got := rec.last(t).Body; got != `{"n":1}` {
		t.Fatalf("server body = %q, want spec body", got)
	}
}

func TestEditedCookieParamIsSent(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "c.yaml", `openapi: "3.1.0"
info: {title: C, version: "1"}
servers: [{url: `+rec.srv.URL+`}]
paths:
  /c:
    get:
      operationId: c
      parameters:
        - {name: sid, in: cookie, example: old}
      responses:
        "200": {description: ok}
`)
	m := initLoadedModel(t, tui.NewModelWith(tui.WithSpecsDir(dir), tui.WithExecutor(core.NewHTTPExecutor(5*time.Second))), 140, 40)

	m = openInsert(m, 'e')
	m = pressType(m, tea.KeyTab)
	m = clearSingleInput(m)
	m = typeText(m, "new")
	m = leaveAndRun(m, ":wq")
	sendSelected(m)

	if got := rec.last(t).Headers.Get("Cookie"); got != "sid=new" {
		t.Fatalf("Cookie = %q, want sid=new", got)
	}
}

func TestLargeIntegerIsSentUnchanged(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, false)

	m = pressR(m, 'b')
	m = pressR(m, 'i')
	m = typeText(m, `{"id":9007199254740993}`)
	m = leaveAndRun(m, ":wq")
	sendSelected(m)

	if got := rec.last(t).Body; got != `{"id":9007199254740993}` {
		t.Fatalf("server body = %q, want exact integer", got)
	}
}

func TestSaveAsCaseKeepsSavedCookieHeader(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "c.yaml", `openapi: "3.1.0"
info: {title: C, version: "1"}
x-rio-owned: true
servers: [{url: `+rec.srv.URL+`}]
paths:
  /c:
    get:
      operationId: c
      parameters:
        - {name: Cookie, in: header, examples: {saved: {value: session=abc}}}
      responses:
        "200": {description: ok}
`)
	m := initLoadedModel(t, tui.NewModelWith(tui.WithSpecsDir(dir), tui.WithExecutor(core.NewHTTPExecutor(5*time.Second))), 140, 40)

	m = pressR(m, 'e')
	m = runCmd(m, ":wspec")
	sendSelected(m)

	if got := rec.last(t).Headers.Get("Cookie"); got != "session=abc" {
		t.Fatalf("Cookie = %q, want saved header", got)
	}
}

func TestColonWWritesStoreNotSpec(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	spec := echoSpecYAML(rec.srv.URL, false)
	specPath := writeTestFile(t, dir, "echo.yaml", spec)
	m, quit := startRio(t, dir, filepath.Join(t.TempDir(), "rio.db"))
	defer quit()

	m = openInsert(m, 'b')
	m = typeText(m, `{"w":1}`)
	m = leaveAndRun(m, ":w")
	if !m.EditorOpen() || !strings.Contains(m.View(), "applied — saved in rio, spec unchanged") {
		t.Fatalf("expected open editor with notice:\n%s", m.View())
	}
	if after, err := os.ReadFile(specPath); err != nil || string(after) != spec {
		t.Fatalf("spec file changed: %v\n%s", err, after)
	}
	m = runCmd(m, ":w")
	if !strings.Contains(m.View(), "no changes") {
		t.Fatalf("expected no changes:\n%s", m.View())
	}
	m = runCmd(m, ":q")
	if m.EditorOpen() || !strings.Contains(m.View(), "[edited]") {
		t.Fatalf("expected closed editor with badge:\n%s", m.View())
	}
	sendSelected(m)
	if got := rec.last(t).Body; got != `{"w":1}` {
		t.Fatalf("server body = %q", got)
	}
}

func TestColonQRefusesWhenDirty(t *testing.T) {
	m := newEchoModel(t, newRecorder(t), false)
	m = openInsert(m, 'b')
	m = typeText(m, "1")
	m = leaveAndRun(m, ":q")
	if !m.EditorOpen() || !strings.Contains(m.View(), "unsaved changes") {
		t.Fatalf("expected refusal:\n%s", m.View())
	}
}

func TestColonWqAndZZApplyAndClose(t *testing.T) {
	for _, keys := range []string{":wq", "ZZ"} {
		m := newEchoModel(t, newRecorder(t), false)
		m = openInsert(m, 'b')
		m = typeText(m, "1")
		m = pressType(m, tea.KeyEsc)
		m = typeText(m, keys)
		if keys == ":wq" {
			m = pressType(m, tea.KeyEnter)
		}
		if m.EditorOpen() || !strings.Contains(m.View(), "[edited]") {
			t.Fatalf("%s: expected applied and closed:\n%s", keys, m.View())
		}
	}
}

func TestColonResetThenWDropsOverride(t *testing.T) {
	m := newEchoModel(t, newRecorder(t), true)
	m = openInsert(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":5}`)
	m = leaveAndRun(m, ":wq")

	m = pressR(m, 'e')
	if !strings.Contains(m.View(), "edited — saved in rio") {
		t.Fatalf("expected stored badge:\n%s", m.View())
	}
	m = runCmd(m, ":reset")
	m = runCmd(m, ":w")
	if strings.Contains(m.View(), "edited — saved in rio") {
		t.Fatalf("stored badge must go:\n%s", m.View())
	}
	m = runCmd(m, ":q")
	if m.EditorOpen() || strings.Contains(m.View(), "[edited]") {
		t.Fatalf("override must be dropped:\n%s", m.View())
	}
}

func TestEditorHelpToggle(t *testing.T) {
	m := newEchoModel(t, newRecorder(t), false)
	m = pressR(pressR(m, 'e'), '?')
	view := m.View()
	for _, want := range []string{"save to spec", "gg/G", "apply to rio", "-- NORMAL --"} {
		if !strings.Contains(view, want) {
			t.Fatalf("full help missing %q:\n%s", want, view)
		}
	}
	if lines := strings.Count(view, "\n") + 1; lines > 40 {
		t.Fatalf("view has %d lines, want at most 40:\n%s", lines, view)
	}
}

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
	m = typeText(m, `{"hello":"world"}`)
	m = pressType(m, tea.KeyCtrlS)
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

	m = pressR(m, 'e')
	m = pressType(m, tea.KeyTab) // server
	m = pressType(m, tea.KeyTab) // q
	m = clearSingleInput(m)
	m = typeText(m, "edited")
	m = pressType(m, tea.KeyTab) // extra params
	m = pressType(m, tea.KeyTab) // headers
	m = clearTextArea(m, 40)
	m = typeText(m, "X-Trace: edited-trace")
	m = pressType(m, tea.KeyEnter)
	m = typeText(m, "X-Extra: yes")
	m = pressType(m, tea.KeyCtrlS)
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

	m = pressR(m, 'b')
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

	m = pressR(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":0}`)
	m = pressType(m, tea.KeyEsc)
	if m.EditorOpen() || strings.Contains(m.View(), "[edited]") {
		t.Fatalf("esc must discard the edit, view:\n%s", m.View())
	}

	m = pressR(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":99}`)
	m = pressType(m, tea.KeyCtrlS)
	m = sendSelected(m)
	if got := rec.last(t).Body; !strings.Contains(got, "99") {
		t.Fatalf("body = %q, want edited n=99", got)
	}

	m = pressR(m, 'e')
	m = pressType(m, tea.KeyCtrlR)
	m = pressType(m, tea.KeyCtrlS)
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

	m = pressR(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":10}`)
	m = pressType(m, tea.KeyCtrlS)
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
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	m = drainCmds(m, cmd)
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

	m = pressType(m, tea.KeyCtrlS)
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
	m = pressType(m, tea.KeyCtrlR)
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	m = drainCmds(m, cmd)
	m = pressType(m, tea.KeyCtrlS)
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
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	_ = drainCmds(m, cmd)
	if len(gotArgs) != 2 || gotArgs[0] != "nano" {
		t.Fatalf("editor args = %v, want EDITOR when VISUAL unset", gotArgs)
	}
}

func TestSaveAsCaseDropsOverride(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, true)

	m = pressR(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":20}`)
	m = pressType(m, tea.KeyCtrlS)
	m = pressR(m, 'b')
	m = clearTextArea(m, 40)
	m = typeText(m, `{"n":30}`)
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlW})
	m = drainCmds(m, cmd)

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

	m = pressR(m, 'e')
	m = pressType(m, tea.KeyTab)
	m = pressType(m, tea.KeyTab)
	m = typeText(m, "7")
	m = pressType(m, tea.KeyCtrlS)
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

	m = pressR(m, 'e')
	m = pressType(m, tea.KeyTab)
	m = pressType(m, tea.KeyTab)
	m = clearSingleInput(m)
	m = typeText(m, "new")
	m = pressType(m, tea.KeyCtrlS)
	sendSelected(m)

	if got := rec.last(t).Headers.Get("Cookie"); got != "sid=new" {
		t.Fatalf("Cookie = %q, want sid=new", got)
	}
}

func TestLargeIntegerIsSentUnchanged(t *testing.T) {
	rec := newRecorder(t)
	m := newEchoModel(t, rec, false)

	m = pressR(m, 'b')
	m = typeText(m, `{"id":9007199254740993}`)
	m = pressType(m, tea.KeyCtrlS)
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
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlW})
	m = drainCmds(m, cmd)
	sendSelected(m)

	if got := rec.last(t).Headers.Get("Cookie"); got != "session=abc" {
		t.Fatalf("Cookie = %q, want saved header", got)
	}
}

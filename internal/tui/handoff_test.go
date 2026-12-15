package tui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

type fakeHandoff struct {
	mu         sync.Mutex
	env        map[string]string
	runtimeDir string
	lookErr    error
	tmuxErr    error
	subErr     map[string]error
	subOut     map[string]string
	missing    map[string]bool
	tmuxCalls  [][]string
}

func (f *fakeHandoff) calls(sub string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.tmuxCalls {
		if c[0] == sub {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeHandoff) runTmux(_ context.Context, args []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tmuxCalls = append(f.tmuxCalls, args)
	if err := f.subErr[args[0]]; err != nil {
		return "", err
	}
	if f.tmuxErr != nil {
		return "", f.tmuxErr
	}
	if out, ok := f.subOut[args[0]]; ok {
		return out, nil
	}
	if args[0] == "new-window" || args[0] == "new-session" {
		return "@7", nil
	}
	return "", nil
}

func (f *fakeHandoff) deps() tui.HandoffDeps {
	return tui.HandoffDeps{
		LookPath: func(file string) (string, error) {
			if f.missing[filepath.Base(file)] {
				return "", exec.ErrNotFound
			}
			if f.lookErr != nil {
				return "", f.lookErr
			}
			return "/fake/bin/" + filepath.Base(file), nil
		},
		Getenv:     func(k string) string { return f.env[k] },
		RuntimeDir: func() string { return f.runtimeDir },
		RunTmux:    f.runTmux,
	}
}

const handoffDoc = `openapi: "3.0.3"
info:
  title: Handoff
  version: "1.0.0"
servers:
  - url: %s
paths:
  /things:
    get:
      operationId: listThings
      summary: List things
      parameters:
        - {name: Authorization, in: header, example: "Bearer s3cr3t-auth"}
        - {name: Proxy-Authorization, in: header, example: "Basic s3cr3t-proxy"}
        - {name: Cookie, in: header, example: "sid=s3cr3t-cookie"}
        - {name: X-API-Key, in: header, example: "s3cr3t-apikey"}
        - {name: x-auth-token, in: header, example: "s3cr3t-token"}
        - {name: X-Client-Secret, in: header, example: "s3cr3t-client"}
        - {name: Accept, in: header, example: "application/json"}
        - {name: X-Request-ID, in: header, example: "req-1"}
  /other:
    get:
      operationId: other
      summary: Other
`

type envOpts struct {
	exe      core.Executor
	mutate   func(*config.Config)
	docs     map[string]string
	realLook bool
}

type handoffEnv struct {
	t       *testing.T
	dir     string
	runtime string
	fake    *fakeHandoff
	model   tui.Model
}

func docWith(serverURL string) string {
	return fmt.Sprintf(handoffDoc, serverURL)
}

func newHandoffEnv(t *testing.T, o envOpts) *handoffEnv {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	runtime := t.TempDir()
	docs := o.docs
	if docs == nil {
		docs = map[string]string{"things.yaml": docWith("http://api.invalid")}
	}
	for name, content := range docs {
		writeTestFile(t, dir, name, content)
	}
	cfg := config.DefaultConfig()
	cfg.SpecsDir = dir
	if o.mutate != nil {
		o.mutate(&cfg)
	}
	fake := &fakeHandoff{env: map[string]string{}, runtimeDir: runtime}
	deps := fake.deps()
	if o.realLook {
		deps.LookPath = exec.LookPath
	}
	opts := []tui.Option{tui.WithConfig(cfg), tui.WithSpecsDir(dir), tui.WithHandoffDeps(deps)}
	if o.exe != nil {
		opts = append(opts, tui.WithExecutor(o.exe))
	}
	m := initLoadedModel(t, tui.NewModelWith(opts...), 120, 32)
	return &handoffEnv{t: t, dir: dir, runtime: runtime, fake: fake, model: m}
}

func (e *handoffEnv) feed(msg tea.Msg) tea.Cmd {
	e.t.Helper()
	next, cmd := e.model.Update(msg)
	e.model = next.(tui.Model)
	return cmd
}

func (e *handoffEnv) key(r string) tea.Cmd {
	e.t.Helper()
	switch r {
	case "esc":
		return e.feed(tea.KeyMsg{Type: tea.KeyEsc})
	case "ctrl+c":
		return e.feed(tea.KeyMsg{Type: tea.KeyCtrlC})
	}
	return e.feed(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(r)})
}

func (e *handoffEnv) send() {
	e.t.Helper()
	for _, msg := range runBatchCmds(e.key("r")) {
		e.feed(msg)
	}
}

func (e *handoffEnv) handoff() tea.Cmd {
	e.t.Helper()
	cmd := e.key("a")
	if cmd == nil {
		e.t.Fatal("expected a command after pressing a")
	}
	return e.feed(cmd())
}

func (e *handoffEnv) contextFiles() []string {
	e.t.Helper()
	files, err := filepath.Glob(filepath.Join(e.runtime, "rio-context-*.md"))
	if err != nil {
		e.t.Fatal(err)
	}
	return files
}

func (e *handoffEnv) onlyContext() tui.HandoffContext {
	e.t.Helper()
	files := e.contextFiles()
	if len(files) != 1 {
		e.t.Fatalf("expected 1 context file, got %v", files)
	}
	hc, _ := readContext(e.t, files[0])
	return hc
}

func readContext(t *testing.T, path string) (tui.HandoffContext, string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read context: %v", err)
	}
	text := string(data)
	const open = "```json\n"
	start := strings.Index(text, open)
	end := strings.LastIndex(text, "\n```")
	if start < 0 || end < start {
		t.Fatalf("no fenced json block in %q", text)
	}
	var hc tui.HandoffContext
	if err := json.Unmarshal([]byte(text[start+len(open):end]), &hc); err != nil {
		t.Fatalf("parse context json: %v", err)
	}
	return hc, text
}

func harnessWith(name string, entry config.HarnessEntry) func(*config.Config) {
	return func(c *config.Config) {
		c.DefaultHarness = name
		c.Harnesses[name] = entry
	}
}

func TestHandoffWritesRedactedOperationContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "session=s3cr3t-setcookie")
		w.Header().Set("X-Request-ID", "resp-1")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	e := newHandoffEnv(t, envOpts{docs: map[string]string{"things.yaml": docWith(srv.URL)}})
	e.key("j")
	e.send()
	e.handoff()

	files := e.contextFiles()
	if len(files) != 1 {
		t.Fatalf("expected 1 context file, got %v", files)
	}
	info, err := os.Stat(files[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("context perms = %v (%v), want 0600", info.Mode().Perm(), err)
	}
	hc, text := readContext(t, files[0])
	if hc.RioContext != 1 || hc.Scope != "operation" {
		t.Fatalf("unexpected header: %+v", hc)
	}
	if hc.Operation == nil || hc.Operation.OperationID != "listThings" || hc.Operation.Method != "GET" || hc.Operation.Path != "/things" {
		t.Fatalf("unexpected operation: %+v", hc.Operation)
	}
	if !strings.HasSuffix(hc.DocumentPath, "things.yaml") || !filepath.IsAbs(hc.DocumentPath) {
		t.Fatalf("document path = %q", hc.DocumentPath)
	}
	if hc.Request == nil || hc.Request.URL != srv.URL+"/things" {
		t.Fatalf("request = %+v", hc.Request)
	}
	if hc.Response == nil || hc.Response.StatusCode != 200 || hc.Response.Duration == "" {
		t.Fatalf("response = %+v", hc.Response)
	}
	if hc.Request.Headers["Accept"] != "application/json" || hc.Request.Headers["X-Request-ID"] != "req-1" {
		t.Errorf("benign request headers lost: %v", hc.Request.Headers)
	}
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "X-API-Key", "x-auth-token", "X-Client-Secret"} {
		if got := hc.Request.Headers[name]; got != "[REDACTED]" {
			t.Errorf("request header %s = %q, want [REDACTED]", name, got)
		}
	}
	if got := hc.Response.Headers["Set-Cookie"]; len(got) != 1 || got[0] != "[REDACTED]" {
		t.Errorf("Set-Cookie = %v", got)
	}
	if got := hc.Response.Headers["X-Request-Id"]; len(got) != 1 || got[0] != "resp-1" {
		t.Errorf("benign response header lost: %v", hc.Response.Headers)
	}
	if !strings.Contains(fmt.Sprint(hc.Response.Body), "true") {
		t.Errorf("response body = %v", hc.Response.Body)
	}
	if strings.Contains(text, "s3cr3t") {
		t.Errorf("secret leaked into context file")
	}

	news := e.fake.calls("new-window")
	if len(news) != 1 {
		t.Fatalf("expected one new-window call, got %v", e.fake.tmuxCalls)
	}
	args := news[0]
	if last := args[len(args)-1]; !strings.Contains(last, files[0]) {
		t.Errorf("prompt should reference context file, args=%v", args)
	}

	e.key("q")
	if left := e.contextFiles(); len(left) != 0 {
		t.Errorf("context files left after quit: %v", left)
	}
}

func TestHandoffCleanupOnCtrlCAndCleanup(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.handoff()
	e.handoff()
	if n := len(e.contextFiles()); n != 2 {
		t.Fatalf("expected 2 files, got %d", n)
	}
	e.key("ctrl+c")
	if n := len(e.contextFiles()); n != 0 {
		t.Fatalf("ctrl+c left %d files", n)
	}

	e = newHandoffEnv(t, envOpts{})
	e.handoff()
	e.model.Cleanup()
	e.model.Cleanup()
	if n := len(e.contextFiles()); n != 0 {
		t.Fatalf("Cleanup left %d files", n)
	}
}

func TestHandoffRuntimeDirFallsBackToTempDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e := newHandoffEnv(t, envOpts{})
	e.fake.runtimeDir = filepath.Join(e.dir, "missing")
	e.handoff()
	files, _ := filepath.Glob(filepath.Join(tmp, "rio-context-*.md"))
	if len(files) != 1 {
		t.Fatalf("expected fallback to TMPDIR, got %v", files)
	}
	e.key("q")
}

func TestHandoffErrorAndTruncatedBodyContext(t *testing.T) {
	big := strings.Repeat("x", 70*1024)
	cases := []struct {
		name  string
		exe   core.Executor
		check func(t *testing.T, hc tui.HandoffContext)
	}{
		{
			name: "transport error",
			exe: &stubExecutor{fn: func(context.Context, core.Request) (core.Response, error) {
				return core.Response{}, &core.RequestError{Kind: core.ErrKindNetwork, Method: "GET", URL: "http://api.invalid/things", Err: errors.New("dial failed")}
			}},
			check: func(t *testing.T, hc tui.HandoffContext) {
				if hc.Response != nil || hc.Error == nil || hc.Error.Kind != "network" || !strings.Contains(hc.Error.Message, "dial failed") {
					t.Fatalf("error context = %+v / %+v", hc.Response, hc.Error)
				}
			},
		},
		{
			name: "large body",
			exe: &stubExecutor{fn: func(context.Context, core.Request) (core.Response, error) {
				return core.Response{StatusCode: 200, Status: "200 OK", RawBody: big}, nil
			}},
			check: func(t *testing.T, hc tui.HandoffContext) {
				if hc.Response == nil {
					t.Fatal("missing response")
				}
				body, _ := hc.Response.Body.(string)
				if !hc.Response.BodyTruncated || len(body) != 64*1024 {
					t.Fatalf("truncation: truncated=%v len=%d", hc.Response.BodyTruncated, len(body))
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newHandoffEnv(t, envOpts{exe: c.exe})
			e.send()
			e.handoff()
			c.check(t, e.onlyContext())
		})
	}
}

func TestHandoffUnresolvedRequestRecordsResolveError(t *testing.T) {
	doc := strings.Replace(handoffDoc, "servers:\n  - url: %s\n", "", 1)
	e := newHandoffEnv(t, envOpts{docs: map[string]string{"things.yaml": doc}})
	e.handoff()
	hc := e.onlyContext()
	if hc.Request != nil || hc.ResolveError == "" || hc.Scope != "operation" {
		t.Fatalf("expected resolve_error only, got request=%+v err=%q", hc.Request, hc.ResolveError)
	}
}

func TestHandoffInsideTmuxOpensDetachedWindow(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.key("j")
	e.fake.env["TMUX"] = "/tmp/tmux-1/default,1,0"
	e.handoff()

	if len(e.fake.tmuxCalls) != 1 {
		t.Fatalf("tmux calls = %v", e.fake.tmuxCalls)
	}
	args := e.fake.tmuxCalls[0]
	want := "new-window -d -P -F #{window_id} -n rio-claude-listThings -c " + e.dir + " -- /fake/bin/claude"
	if len(args) < 11 || strings.Join(args[:11], " ") != want {
		t.Fatalf("tmux args = %v", args)
	}
	if len(e.fake.calls("split-window")) != 0 {
		t.Error("must not split rio's pane")
	}
	sessions := e.model.AgentSessions()
	if len(sessions) != 1 || sessions[0].WindowID != "@7" || sessions[0].Target != "GET /things" || sessions[0].TmuxSession != "" {
		t.Fatalf("sessions = %+v", sessions)
	}
	if got := e.model.StatusMessage(); got != "Opened claude in tmux window rio-claude-listThings · A agents" {
		t.Errorf("status = %q", got)
	}
	if !strings.Contains(e.model.View(), "Operations") || !strings.Contains(e.model.View(), "agents 1") {
		t.Error("rio should stay on screen with agent count")
	}
	before, _ := e.model.SelectedOperation()
	e.key("k")
	after, _ := e.model.SelectedOperation()
	if before.Key() == after.Key() {
		t.Error("navigation should work right after handoff")
	}
	if e.model.StatusMessage() != "" {
		t.Errorf("status should clear on navigation, got %q", e.model.StatusMessage())
	}
}

func TestHandoffOutsideTmuxStartsDetachedSession(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.key("j")
	e.fake.subErr = map[string]error{"has-session": errors.New("no session")}
	e.handoff()

	if len(e.fake.calls("new-session")) != 1 {
		t.Fatalf("calls = %v", e.fake.tmuxCalls)
	}
	got := strings.Join(e.fake.calls("new-session")[0][:10], " ")
	want := "new-session -d -s rio-agents -P -F #{window_id} -n rio-claude-listThings -c"
	if !strings.HasPrefix(got, want) {
		t.Errorf("new-session args = %q", got)
	}
	if status := e.model.StatusMessage(); !strings.Contains(status, "tmux attach -t rio-agents") {
		t.Errorf("status = %q", status)
	}

	e.fake.subErr = nil
	e.handoff()
	news := e.fake.calls("new-window")
	if len(news) != 1 || news[0][1] != "-t" || news[0][2] != "=rio-agents:" || news[0][3] != "-d" {
		t.Fatalf("second handoff should add a window to the session: %v", news)
	}
	if n := len(e.model.AgentSessions()); n != 2 {
		t.Errorf("sessions = %d", n)
	}
	if s := e.model.AgentSessions()[0]; s.TmuxSession != "rio-agents" {
		t.Errorf("session = %+v", s)
	}
}

func TestHandoffWithoutTmuxShowsError(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.fake.missing = map[string]bool{"tmux": true}
	e.handoff()
	if got := e.model.StatusMessage(); got != "Agent handoff needs tmux on PATH" {
		t.Errorf("status = %q", got)
	}
	if len(e.fake.tmuxCalls) != 0 || len(e.contextFiles()) != 0 || len(e.model.AgentSessions()) != 0 {
		t.Error("nothing should be run or written")
	}
}

func TestHandoffBadTmuxOutputIsAnError(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.fake.env["TMUX"] = "x"
	e.fake.subOut = map[string]string{"new-window": "oops"}
	e.handoff()
	if got := e.model.StatusMessage(); !strings.Contains(got, "unexpected tmux output") {
		t.Errorf("status = %q", got)
	}
	if len(e.model.AgentSessions()) != 0 {
		t.Error("no session should be tracked")
	}
}

func TestHandoffTmuxFailureShowsStatus(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.fake.env["TMUX"] = "x"
	e.fake.tmuxErr = errors.New("no server")
	e.handoff()
	if got := e.model.StatusMessage(); got != "Failed to open claude in tmux: no server" {
		t.Errorf("status = %q", got)
	}
}

func TestFocusReloadsDocumentsOnlyAfterAgentStarted(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.key("j")
	added := docWith("http://api.invalid") + "  /added:\n    get:\n      operationId: addedByAgent\n      summary: Added\n"
	writeTestFile(t, e.dir, "things.yaml", added)

	if cmd := e.feed(tea.FocusMsg{}); cmd != nil {
		t.Fatal("focus before any agent started must not reload")
	}
	e.handoff()
	cmd := e.feed(tea.FocusMsg{})
	if cmd == nil {
		t.Fatal("expected reload cmd after focus")
	}
	for _, msg := range runBatchCmds(cmd) {
		e.feed(msg)
	}
	sel, ok := e.model.SelectedOperation()
	if !ok || sel.Operation.OperationID != "other" && sel.Operation.OperationID != "listThings" {
		t.Fatalf("selection lost: %+v", sel.Operation)
	}
	if !strings.Contains(e.model.View(), "addedByAgent") {
		t.Error("view should contain the operation added while away")
	}
	if len(e.fake.calls("list-windows")) != 1 {
		t.Errorf("focus should refresh liveness: %v", e.fake.tmuxCalls)
	}
}

func startAgents(e *handoffEnv, n int) {
	e.fake.env["TMUX"] = "x"
	for i := 0; i < n; i++ {
		e.fake.subOut = map[string]string{"new-window": fmt.Sprintf("@%d", 10+i)}
		e.handoff()
	}
}

func TestAgentsListShowsAndJumps(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.key("j")
	startAgents(e, 2)
	e.fake.subOut = map[string]string{"list-windows": "@10\n@11"}
	for _, msg := range runBatchCmds(e.key("A")) {
		e.feed(msg)
	}
	view := e.model.View()
	for _, want := range []string{"Agent windows", "running", "rio-claude-listThings", "GET /things", "enter jump"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q:\n%s", want, view)
		}
	}
	e.feed(tea.KeyMsg{Type: tea.KeyDown})
	cmd := e.feed(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected jump cmd")
	}
	e.feed(cmd())
	sel := e.fake.calls("select-window")
	if len(sel) != 1 || strings.Join(sel[0], " ") != "select-window -t @11" {
		t.Fatalf("select-window calls = %v", sel)
	}
	e.key("esc")
	if strings.Contains(e.model.View(), "Agent windows") {
		t.Error("esc should close the list")
	}
}

func TestAgentsListMarksExitedWindows(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	startAgents(e, 1)
	e.fake.subOut = map[string]string{"list-windows": "@99"}
	for _, msg := range runBatchCmds(e.key("A")) {
		e.feed(msg)
	}
	if view := e.model.View(); !strings.Contains(view, "exited") {
		t.Errorf("view should mark exited:\n%s", view)
	}
	if cmd := e.feed(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		t.Error("exited window must not be jumped to")
	}
	if got := e.model.StatusMessage(); got != "window closed" {
		t.Errorf("status = %q", got)
	}
	if len(e.fake.calls("select-window")) != 0 {
		t.Error("select-window must not run")
	}
}

func TestAgentsListForgetAndEmpty(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.key("A")
	if view := e.model.View(); !strings.Contains(view, "No agent windows yet. Select an operation and press a.") {
		t.Errorf("empty state missing:\n%s", view)
	}
	e.key("esc")
	startAgents(e, 1)
	for _, msg := range runBatchCmds(e.key("A")) {
		e.feed(msg)
	}
	e.key("x")
	if n := len(e.model.AgentSessions()); n != 0 {
		t.Errorf("sessions after forget = %d", n)
	}
	if len(e.fake.calls("kill-window")) != 0 {
		t.Error("forget must never kill a window")
	}
}

func TestAgentsListOutsideTmuxShowsAttachHint(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.handoff()
	e.fake.subOut = map[string]string{"list-windows": "@7"}
	for _, msg := range runBatchCmds(e.key("A")) {
		e.feed(msg)
	}
	e.feed(tea.KeyMsg{Type: tea.KeyEnter})
	if got := e.model.StatusMessage(); got != "run: tmux attach -t rio-agents" {
		t.Errorf("status = %q", got)
	}
}

func TestHandoffWithoutSelectionUsesDocumentScope(t *testing.T) {
	e := newHandoffEnv(t, envOpts{docs: map[string]string{"README.txt": "not openapi"}})
	if _, ok := e.model.SelectedOperation(); ok {
		t.Fatal("expected no selection")
	}
	e.handoff()
	hc := e.onlyContext()
	if hc.Scope != "document" || hc.Operation != nil || hc.Request != nil || hc.Response != nil || hc.Error != nil {
		t.Fatalf("unexpected document context: %+v", hc)
	}
	if hc.SpecsDir == "" || len(e.fake.calls("new-window")) != 1 {
		t.Fatalf("specs_dir=%q tmux=%v", hc.SpecsDir, e.fake.tmuxCalls)
	}
}

func TestBuildHandoffContextDocumentScope(t *testing.T) {
	docs := []tui.DocumentGroup{
		{Label: "a.yaml", Path: "a.yaml", Owned: true, Operations: []openapi.Operation{{OperationID: "x", Method: "GET", Path: "/x"}}},
		{Label: "b.yaml", Path: "b.yaml", Operations: []openapi.Operation{{Method: "POST", Path: "/y"}}},
	}
	hc := tui.BuildHandoffContext(tui.HandoffInput{SpecsDir: "specs", Documents: docs}, time.Now())
	if hc.Scope != "document" || len(hc.Documents) != 2 || hc.DocumentPath != "" {
		t.Fatalf("context = %+v", hc)
	}
	if hc.Documents[0].Operations[0].OperationID != "x" || hc.Documents[1].Operations[0].Method != "POST" || !filepath.IsAbs(hc.Documents[0].Path) {
		t.Fatalf("documents = %+v", hc.Documents)
	}
	one := tui.BuildHandoffContext(tui.HandoffInput{Documents: docs[:1]}, time.Now())
	if one.DocumentPath == "" {
		t.Error("single document should set document_path")
	}
}

func TestHandoffMissingHarnessOrInteractiveCommand(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*config.Config)
		look   error
		want   []string
	}{
		{"binary not on PATH", nil, exec.ErrNotFound, []string{`Agent "claude"`, "PATH", "config.json"}},
		{"custom without interactive_args", harnessWith("mine", config.HarnessEntry{Command: "mine"}), nil, []string{`Agent "mine"`, "interactive_args", "config.json"}},
		{"builtin disabled", func(c *config.Config) { c.Harnesses["claude"] = config.HarnessEntry{InteractiveArgs: []string{}} }, nil, []string{`Agent "claude"`, "interactive_args"}},
		{"unknown default harness", func(c *config.Config) { c.DefaultHarness = "nope" }, nil, []string{`"nope"`, "default_harness"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newHandoffEnv(t, envOpts{mutate: c.mutate})
			e.fake.lookErr = c.look
			cmd := e.key("a")
			e.feed(cmd())
			status := e.model.StatusMessage()
			for _, w := range c.want {
				if !strings.Contains(status, w) {
					t.Errorf("status %q missing %q", status, w)
				}
			}
			if len(e.fake.tmuxCalls) != 0 || len(e.contextFiles()) != 0 {
				t.Errorf("nothing should be launched or written")
			}
			for _, size := range [][2]int{{80, 24}, {120, 32}} {
				e.feed(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				view := e.model.View()
				if !strings.Contains(view, c.want[0]) {
					t.Errorf("%dx%d view missing %q", size[0], size[1], c.want[0])
				}
				if lines := strings.Count(view, "\n") + 1; lines > size[1] {
					t.Errorf("%dx%d view has %d lines", size[0], size[1], lines)
				}
			}
		})
	}
}

func TestHandoffKeyListedInHelp(t *testing.T) {
	found := false
	for _, b := range tui.DefaultKeyMap().ShortHelp() {
		found = found || (b.Help().Key == "a" && b.Help().Desc == "open agent")
	}
	if !found {
		t.Error("ShortHelp should list a open agent")
	}
	e := newHandoffEnv(t, envOpts{})
	e.key("?")
	if view := e.model.View(); !strings.Contains(view, "agent") {
		t.Error("full help should list agent")
	}
}

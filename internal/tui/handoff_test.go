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
	tmuxCalls  [][]string
	execCmds   []*exec.Cmd
	runExec    bool
}

func (f *fakeHandoff) deps() tui.HandoffDeps {
	return tui.HandoffDeps{
		LookPath: func(file string) (string, error) {
			if f.lookErr != nil {
				return "", f.lookErr
			}
			return "/fake/bin/" + filepath.Base(file), nil
		},
		Getenv:     func(k string) string { return f.env[k] },
		RuntimeDir: func() string { return f.runtimeDir },
		RunTmux: func(_ context.Context, args []string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.tmuxCalls = append(f.tmuxCalls, args)
			return f.tmuxErr
		},
		ExecProcess: func(cmd *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			f.mu.Lock()
			f.execCmds = append(f.execCmds, cmd)
			f.mu.Unlock()
			return func() tea.Msg {
				var err error
				if f.runExec {
					err = cmd.Run()
				}
				return cb(err)
			}
		},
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
	runExec  bool
	realLook bool
	agentDoc string
	agentNew string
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
	if o.agentDoc != "" {
		o.mutate = fakeAgentHarness(t, filepath.Join(dir, o.agentDoc), o.agentNew)
		o.runExec = true
		o.realLook = true
	}
	if o.mutate != nil {
		o.mutate(&cfg)
	}
	fake := &fakeHandoff{env: map[string]string{}, runtimeDir: runtime, runExec: o.runExec}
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

	if len(e.fake.execCmds) != 1 {
		t.Fatalf("expected one ExecProcess call, got %d", len(e.fake.execCmds))
	}
	cmd := e.fake.execCmds[0]
	if cmd.Dir != e.dir || cmd.Path != "/fake/bin/claude" {
		t.Errorf("cmd = %v dir=%q", cmd.Path, cmd.Dir)
	}
	if len(cmd.Args) != 2 || !strings.Contains(cmd.Args[1], files[0]) {
		t.Errorf("prompt should reference context file, args=%v", cmd.Args)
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

func TestHandoffInsideTmuxSplitsPaneAndStaysUsable(t *testing.T) {
	e := newHandoffEnv(t, envOpts{})
	e.fake.env["TMUX"] = "/tmp/tmux-1/default,1,0"
	e.handoff()

	if len(e.fake.execCmds) != 0 {
		t.Fatal("ExecProcess must not run inside tmux")
	}
	if len(e.fake.tmuxCalls) != 1 {
		t.Fatalf("tmux calls = %v", e.fake.tmuxCalls)
	}
	args := e.fake.tmuxCalls[0]
	if len(args) < 7 || strings.Join(args[:5], " ") != "split-window -h -c "+e.dir+" --" || args[5] != "/fake/bin/claude" {
		t.Fatalf("tmux args = %v", args)
	}
	if got := e.model.StatusMessage(); got != "Opened claude in tmux pane" {
		t.Errorf("status = %q", got)
	}
	before, _ := e.model.SelectedOperation()
	e.key("j")
	after, _ := e.model.SelectedOperation()
	if before.Key() == after.Key() {
		t.Error("navigation should work right after handoff")
	}
	if e.model.StatusMessage() != "" {
		t.Errorf("status should clear on navigation, got %q", e.model.StatusMessage())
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

func fakeAgentHarness(t *testing.T, doc, replacement string) func(*config.Config) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-agent.sh")
	body := fmt.Sprintf("#!/bin/sh\ntest -f \"$1\" || exit 3\ncat > %q <<'EOF'\n%sEOF\n", doc, replacement)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return harnessWith("fake", config.HarnessEntry{Command: script, InteractiveArgs: []string{"{{context_file}}"}})
}

func TestHandoffOutsideTmuxReloadsAndKeepsOrFallsBackSelection(t *testing.T) {
	added := docWith("http://api.invalid") + "  /added:\n    get:\n      operationId: addedByAgent\n      summary: Added\n"
	full := docWith("http://api.invalid")
	deleted := strings.Split(full, "  /things:")[0] + "  /other:" + strings.Split(full, "  /other:")[1]
	cases := []struct {
		name        string
		replacement string
		wantID      string
		wantInView  string
	}{
		{"agent adds operation", added, "listThings", "addedByAgent"},
		{"agent deletes selected operation", deleted, "other", "other"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newHandoffEnv(t, envOpts{agentDoc: "things.yaml", agentNew: c.replacement})
			e.key("j")
			if sel, _ := e.model.SelectedOperation(); sel.Operation.OperationID != "listThings" {
				t.Fatalf("setup: selected %q", sel.Operation.OperationID)
			}

			cmd := e.handoff()
			if cmd == nil {
				t.Fatal("expected ExecProcess cmd")
			}
			cmd = e.feed(cmd())
			if cmd == nil {
				t.Fatal("expected reload cmd after agent exit")
			}
			e.feed(cmd())

			sel, ok := e.model.SelectedOperation()
			if !ok || sel.Operation.OperationID != c.wantID {
				t.Fatalf("selected = %q ok=%v, want %q", sel.Operation.OperationID, ok, c.wantID)
			}
			if got := e.model.StatusMessage(); !strings.Contains(got, "Returned from fake") {
				t.Errorf("status = %q", got)
			}
			if !strings.Contains(e.model.View(), c.wantInView) {
				t.Errorf("view should contain %q after reload", c.wantInView)
			}
		})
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
	if hc.SpecsDir == "" || len(e.fake.execCmds) != 1 {
		t.Fatalf("specs_dir=%q execs=%d", hc.SpecsDir, len(e.fake.execCmds))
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
			if len(e.fake.tmuxCalls) != 0 || len(e.fake.execCmds) != 0 || len(e.contextFiles()) != 0 {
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
		found = found || (b.Help().Key == "a" && b.Help().Desc == "agent")
	}
	if !found {
		t.Error("ShortHelp should list a agent")
	}
	e := newHandoffEnv(t, envOpts{})
	e.key("?")
	if view := e.model.View(); !strings.Contains(view, "agent") {
		t.Error("full help should list agent")
	}
}

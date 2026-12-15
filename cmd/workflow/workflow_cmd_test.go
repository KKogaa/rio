package workflow_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	workflowcmd "github.com/KKogaa/rio/cmd/workflow"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
	"github.com/KKogaa/rio/internal/workflow"
)

const fakeToken = "fake-token-value"

const apiDoc = `openapi: 3.0.3
info: {title: API, version: "1"}
servers:
  - url: "{{base}}"
paths:
  /login:
    post:
      operationId: login
      responses:
        "200": {description: ok}
  /users/{id}:
    parameters:
      - {name: id, in: path, required: true, example: "0"}
    get:
      operationId: getUser
      responses:
        "200": {description: ok}
`

type fixture struct {
	dir, project string
	hits         *atomic.Int32
}

// newFixture saves a two-step workflow "lifecycle" whose env holds a secret.
func newFixture(t *testing.T) fixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx := context.Background()

	hits := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Echo", r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, `{"access_token":"`+fakeToken+`","id":"`+r.URL.Query().Get("unused")+`7"}`)
	}))
	t.Cleanup(server.Close)

	f := fixture{dir: t.TempDir(), project: t.TempDir(), hits: hits}
	write(t, filepath.Join(f.project, "api.yaml"), apiDoc)

	dbPath, err := store.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	vars := []env.Var{{Key: "base", Value: server.URL}, {Key: "api_token", Value: "fake-env-secret"}}
	if err := st.PutEnvironment(ctx, f.project, env.Environment{Name: "dev", Vars: vars}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetActiveEnvironment(ctx, f.project, "dev"); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(f.dir, "lifecycle.yaml"), `name: lifecycle
description: log in and read a user
vars: {user: "1"}
steps:
  - name: login
    project: `+f.project+`
    operation: login
    headers: {X-Api: "{{api_token}}"}
    extract: {token: $.access_token}
  - name: read
    project: `+f.project+`
    operation: getUser
    params: {id: "{{user}}"}
    headers: {Authorization: "Bearer {{token}}"}
`)
	return f
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func execute(t *testing.T, opts workflowcmd.Options, args ...string) (string, string, error) {
	t.Helper()
	cmd := workflowcmd.NewCommand(opts)
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return stdout.String(), stderr.String(), err
}

func assertNoSecrets(t *testing.T, outputs ...string) {
	t.Helper()
	for _, output := range outputs {
		for _, secret := range []string{fakeToken, "fake-env-secret", "fake-cli-secret"} {
			if strings.Contains(output, secret) {
				t.Errorf("output holds the secret %q:\n%s", secret, output)
			}
		}
	}
}

func wantKind(t *testing.T, err error, kind string) {
	t.Helper()
	var commandErr *cli.CommandError
	if !errors.As(err, &commandErr) || commandErr.Detail.Kind != kind {
		t.Fatalf("error = %v, want kind %s", err, kind)
	}
}

func TestList(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.dir, "broken.yaml"), "name: broken\nsteps: []\n")

	out, _, err := execute(t, workflowcmd.Options{}, "list", "--dir", f.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"broken", "error:", "at least one step", "lifecycle", "2 steps  log in and read a user"} {
		if !strings.Contains(out, want) {
			t.Errorf("list output lacks %q:\n%s", want, out)
		}
	}

	out, _, err = execute(t, workflowcmd.Options{}, "list", "--json", "--dir", f.dir)
	if err != nil {
		t.Fatal(err)
	}
	var summaries []workflow.Summary
	if err := json.Unmarshal([]byte(out), &summaries); err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 2 || summaries[0].Error == "" || summaries[1].Steps != 2 {
		t.Errorf("summaries = %+v", summaries)
	}
}

func TestListUsesConfiguredAndDefaultDir(t *testing.T) {
	f := newFixture(t)
	configPath := filepath.Join(t.TempDir(), "config.json")
	write(t, configPath, `{"workflows_dir": "`+f.dir+`"}`)

	out, _, err := execute(t, workflowcmd.Options{ConfigPath: configPath}, "list")
	if err != nil || !strings.Contains(out, "lifecycle") {
		t.Fatalf("configured dir: %q, %v", out, err)
	}

	out, _, err = execute(t, workflowcmd.Options{}, "list")
	if err != nil || !strings.Contains(out, "No workflows in") {
		t.Fatalf("default dir: %q, %v", out, err)
	}
}

func TestRunByNameAndPath(t *testing.T) {
	f := newFixture(t)

	out, stderr, err := execute(t, workflowcmd.Options{}, "run", "lifecycle", "--dir", f.dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"✓ 1 login  POST /login  200", "✓ 2 read  GET /users/1  200", "passed: 2 passed, 0 failed, 0 skipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("run output lacks %q:\n%s", want, out)
		}
	}
	assertNoSecrets(t, out, stderr)

	out, stderr, err = execute(t, workflowcmd.Options{WorkDir: f.dir}, "run", "lifecycle.yaml", "--var", "user=42", "--json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var result workflow.RunResult
	decoder := json.NewDecoder(strings.NewReader(out))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Status != workflow.StatusPassed || result.Passed != 2 || result.Workflow != "lifecycle" {
		t.Errorf("result = %+v", result)
	}
	if !strings.HasSuffix(result.Steps[1].Request.URL, "/users/42") {
		t.Errorf("--var did not win: %s", result.Steps[1].Request.URL)
	}
	assertNoSecrets(t, out, stderr)
}

func TestRunFailureStillPrintsTheResult(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.dir, "failing.yaml"), `name: failing
steps:
  - {name: login, project: `+f.project+`, operation: login, headers: {X-Api: "{{api_token}}"}, extract: {token: $.access_token}, expect: {status: 201}}
  - {name: read, project: `+f.project+`, operation: getUser}
`)

	out, stderr, err := execute(t, workflowcmd.Options{}, "run", "failing", "--dir", f.dir, "--var", "api_key=fake-cli-secret")
	wantKind(t, err, "workflow_failed")
	for _, want := range []string{"✗ 1 login", "got 200", "– 2 read  getUser  skipped", "failed: 0 passed, 1 failed, 1 skipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("run output lacks %q:\n%s", want, out)
		}
	}
	assertNoSecrets(t, out, stderr, err.Error())

	out, stderr, err = execute(t, workflowcmd.Options{}, "run", "failing", "--dir", f.dir, "--json")
	wantKind(t, err, "workflow_failed")
	var result workflow.RunResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if result.Failed != 1 || result.Skipped != 1 {
		t.Errorf("result = %+v", result)
	}
	assertNoSecrets(t, out, stderr, err.Error())
}

func TestRunReportEscapesServerData(t *testing.T) {
	f := newFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"7\n✓ 3 forged\u001b[2J"}`)
	}))
	t.Cleanup(server.Close)
	write(t, filepath.Join(f.dir, "echo.yaml"), `name: echo
vars: {base: "`+server.URL+`"}
steps:
  - {name: first, project: `+f.project+`, operation: getUser, env: none, extract: {id: $.id}}
  - {name: second, project: `+f.project+`, operation: getUser, env: none, params: {id: "{{id}}"}}
`)

	out, _, err := execute(t, workflowcmd.Options{}, "run", "echo", "--dir", f.dir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "\n✓ 3 forged") {
		t.Errorf("server data reached the report unescaped: %q", out)
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.dir, "broken.yaml"), "name: broken\nsteps: []\n")

	for name, tc := range map[string]struct {
		args []string
		kind string
	}{
		"var without =":     {[]string{"run", "lifecycle", "--var", "fake-cli-secret"}, cli.ErrKindInvalidArgument},
		"var without key":   {[]string{"run", "lifecycle", "--var", "=fake-cli-secret"}, cli.ErrKindInvalidArgument},
		"unknown name":      {[]string{"run", "missing"}, "workflow_not_found"},
		"unknown file":      {[]string{"run", "missing.yaml"}, "workflow_not_found"},
		"invalid workflow":  {[]string{"run", "broken"}, "invalid_workflow"},
		"name leaving dir":  {[]string{"run", "../lifecycle"}, "invalid_workflow"},
		"new invalid name":  {[]string{"new", "../escape"}, cli.ErrKindInvalidArgument},
		"new existing name": {[]string{"new", "lifecycle"}, cli.ErrKindIO},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, err := execute(t, workflowcmd.Options{}, append(tc.args, "--dir", f.dir)...)
			wantKind(t, err, tc.kind)
			assertNoSecrets(t, out, stderr, err.Error())
		})
	}
	if got := f.hits.Load(); got != 0 {
		t.Errorf("requests sent = %d, want 0", got)
	}
}

func TestNewScaffolds(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(t.TempDir(), "flows")

	out, _, err := execute(t, workflowcmd.Options{WorkDir: f.project}, "new", "smoke", "--dir", dir, "--operation", "login")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != filepath.Join(dir, "smoke.yaml") {
		t.Errorf("printed path = %q", out)
	}
	w, err := workflow.Load(context.Background(), dir, "smoke")
	if err != nil {
		t.Fatal(err)
	}
	if w.Steps[0].Project != f.project || w.Steps[0].Operation != "login" {
		t.Errorf("step = %+v", w.Steps[0])
	}

	before, err := os.ReadFile(w.Path)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = execute(t, workflowcmd.Options{}, "new", "smoke", "--dir", dir, "--project", "~/other")
	wantKind(t, err, cli.ErrKindIO)
	after, err := os.ReadFile(w.Path)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("the existing file changed: %v", err)
	}
}

func TestCompletionListsNames(t *testing.T) {
	f := newFixture(t)
	out, _, err := execute(t, workflowcmd.Options{}, "__complete", "run", "--dir", f.dir, "life")
	if err != nil || !strings.Contains(out, "lifecycle\n") {
		t.Fatalf("completion = %q, %v", out, err)
	}
}

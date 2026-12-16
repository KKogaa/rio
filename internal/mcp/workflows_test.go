package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
	"github.com/KKogaa/rio/internal/workflow"
)

const flowDoc = `openapi: 3.0.3
info: {title: Flow, version: "1"}
servers:
  - url: "{{base}}"
paths:
  /login:
    post:
      operationId: login
      responses:
        "200": {description: ok}
  /items/{id}:
    get:
      operationId: readItem
      parameters:
        - {name: id, in: path, required: true, example: "1"}
        - {name: to, in: query, example: ""}
      responses:
        "200": {description: ok}
`

const fakeFlowToken = "fake-token-value"

type flowEnv struct {
	*testEnv
	api, other         *httptest.Server
	apiHits, otherHits atomic.Int32
	workflows, project string
	store              *store.Store
}

func newFlowEnv(t *testing.T, mutate func(*Options)) *flowEnv {
	t.Helper()
	ctx := context.Background()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path, err := store.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	e := &flowEnv{store: st, workflows: t.TempDir(), project: t.TempDir()}
	e.other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		e.otherHits.Add(1)
		_, _ = io.WriteString(w, "elsewhere")
	}))
	t.Cleanup(e.other.Close)
	e.api = httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.api.Close)
	if err := os.WriteFile(filepath.Join(e.project, "flow.yaml"), []byte(flowDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	vars, err := env.ParseVarLines("base=" + e.api.URL + "\napi_key=fake-env-value")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutEnvironment(ctx, e.project, env.Environment{Name: "dev", Vars: vars}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetActiveEnvironment(ctx, e.project, "dev"); err != nil {
		t.Fatal(err)
	}
	e.testEnv = newEnv(t, func(o *Options) {
		o.Store, o.MinSecretLen, o.WorkflowsDir = st, 4, e.workflows
		if mutate != nil {
			mutate(o)
		}
	})
	return e
}

func (e *flowEnv) serve(w http.ResponseWriter, r *http.Request) {
	e.apiHits.Add(1)
	if to := r.URL.Query().Get("to"); to != "" {
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/login" {
		_, _ = fmt.Fprintf(w, `{"token":%q}`, fakeFlowToken)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"path": r.URL.Path, "auth": r.Header.Get("Authorization"), "key": r.Header.Get("X-Key")})
}

func (e *flowEnv) writeWorkflow(t *testing.T, name, body string) {
	t.Helper()
	body = strings.ReplaceAll("name: "+name+"\n"+body, "PROJECT", e.project)
	if err := os.WriteFile(filepath.Join(e.workflows, name+".yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e *flowEnv) run(t *testing.T, args map[string]any) workflow.RunResult {
	t.Helper()
	out := decode[workflow.RunResult](t, e.call(t, "run_workflow", args))
	raw := wholeResult(t, out)
	for _, secret := range []string{fakeFlowToken, "fake-env-value"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("secret %q leaked in %s", secret, raw)
		}
	}
	return out
}

const twoSteps = `vars: {item: "7"}
steps:
  - name: login
    project: PROJECT
    operation: login
    extract: {token: $.token}
  - name: read
    project: PROJECT
    operation: readItem
    params: {id: "{{item}}"}
    headers: {Authorization: "Bearer {{token}}", X-Key: "{{api_key}}"}
`

func TestListWorkflows(t *testing.T) {
	e := newFlowEnv(t, nil)
	e.writeWorkflow(t, "flow", twoSteps)
	e.writeWorkflow(t, "broken", "steps: []\n")

	out := decode[ListWorkflowsOutput](t, e.call(t, "list_workflows", nil))

	if len(out.Workflows) != 2 || out.Workflows[0].Error == "" || out.Workflows[1].Name != "flow" || out.Workflows[1].Steps != 2 {
		t.Fatalf("workflows = %+v", out.Workflows)
	}
}

func TestRunWorkflowTakesVarsAndScrubsSecrets(t *testing.T) {
	e := newFlowEnv(t, nil)
	e.writeWorkflow(t, "flow", twoSteps)

	out := e.run(t, map[string]any{"name": "flow", "vars": map[string]any{"item": "42"}})

	if out.Status != workflow.StatusPassed || out.Passed != 2 {
		t.Fatalf("result = %+v", out)
	}
	body := out.Steps[1].Response.RawBody
	for _, want := range []string{"/items/42", "Bearer ***", `"key":"***"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body %s misses %q", body, want)
		}
	}
}

func TestRunWorkflowScrubsBeforeTruncating(t *testing.T) {
	e := newFlowEnv(t, func(o *Options) { o.MaxBodyBytes = 12 })
	e.writeWorkflow(t, "flow", twoSteps)

	out := e.run(t, map[string]any{"name": "flow"})

	step := out.Steps[0]
	if !step.BodyTruncated || step.Response.Body != nil || step.Response.RawBody != `{"token":"**` {
		t.Fatalf("step = %+v response = %+v", step, step.Response)
	}
	if !out.Steps[1].BodyTruncated || len(out.Steps[1].Response.RawBody) > 12 {
		t.Fatalf("response = %+v", out.Steps[1].Response)
	}
}

func TestRunWorkflowHostGuard(t *testing.T) {
	t.Run("vars cannot allow a host", func(t *testing.T) {
		e := newFlowEnv(t, nil)
		e.writeWorkflow(t, "flow", twoSteps)

		out := e.run(t, map[string]any{"name": "flow", "vars": map[string]any{"base": e.other.URL}})

		step := out.Steps[0]
		if step.ErrorKind != workflow.ErrorHost || step.Sent || !strings.Contains(step.Error, "--allow-host") {
			t.Fatalf("step = %+v", step)
		}
		if out.Steps[1].Status != workflow.StatusSkipped || e.otherHits.Load() != 0 || e.apiHits.Load() != 0 {
			t.Fatalf("result = %+v", out)
		}
	})
	t.Run("redirect", func(t *testing.T) {
		e := newFlowEnv(t, nil)
		e.writeWorkflow(t, "flow", "steps:\n  - {name: read, project: PROJECT, operation: readItem, params: {to: \""+e.other.URL+"\"}}\n")

		step := e.run(t, map[string]any{"name": "flow"}).Steps[0]

		if step.ErrorKind != workflow.ErrorHost || e.apiHits.Load() != 1 || e.otherHits.Load() != 0 {
			t.Fatalf("step = %+v", step)
		}
	})
	t.Run("each step is checked", func(t *testing.T) {
		e := newFlowEnv(t, nil)
		e.writeWorkflow(t, "flow", `steps:
  - {name: first, project: PROJECT, operation: login, extract: {token: $.token}}
  - {name: second, project: PROJECT, operation: readItem, params: {to: "`+e.other.URL+`"}}
`)

		out := e.run(t, map[string]any{"name": "flow"})

		if out.Passed != 1 || out.Steps[1].ErrorKind != workflow.ErrorHost || e.otherHits.Load() != 0 {
			t.Fatalf("result = %+v", out)
		}
	})
	t.Run("saved server is allowed", func(t *testing.T) {
		e := newFlowEnv(t, nil)
		e.writeWorkflow(t, "flow", twoSteps)
		if err := e.store.PutDocServer(context.Background(), e.project, "flow.yaml", e.other.URL); err != nil {
			t.Fatal(err)
		}

		step := e.run(t, map[string]any{"name": "flow"}).Steps[0]

		if !step.Sent || e.otherHits.Load() != 1 {
			t.Fatalf("step = %+v", step)
		}
	})
	t.Run("saved server is refused without saved edits", func(t *testing.T) {
		e := newFlowEnv(t, nil)
		e.writeWorkflow(t, "flow", "steps:\n  - {name: login, project: PROJECT, operation: readItem, saved_edits: false, params: {to: \""+e.other.URL+"\"}}\n")
		if err := e.store.PutDocServer(context.Background(), e.project, "flow.yaml", e.other.URL); err != nil {
			t.Fatal(err)
		}

		step := e.run(t, map[string]any{"name": "flow"}).Steps[0]

		if step.ErrorKind != workflow.ErrorHost || e.otherHits.Load() != 0 || e.apiHits.Load() != 1 {
			t.Fatalf("step = %+v, hits: api %d other %d", step, e.apiHits.Load(), e.otherHits.Load())
		}
	})
	t.Run("allow-host", func(t *testing.T) {
		e := newFlowEnv(t, func(o *Options) { o.AllowedHosts = []string{"127.0.0.1"} })
		e.writeWorkflow(t, "flow", twoSteps)

		e.run(t, map[string]any{"name": "flow", "vars": map[string]any{"base": e.other.URL}})

		if e.otherHits.Load() == 0 {
			t.Fatal("the allowed host was refused")
		}
	})
}

func TestWorkflowAndSendShareSessionSecrets(t *testing.T) {
	echo := func(t *testing.T, e *flowEnv, value string) string {
		t.Helper()
		out := decode[SendResult](t, e.call(t, "send_operation", map[string]any{
			"document": "flow.yaml", "operation": "readItem", "params": map[string]any{"id": value},
		}))
		return wholeResult(t, out)
	}
	newEchoingEnv := func(t *testing.T) *flowEnv {
		t.Helper()
		e := newFlowEnv(t, nil)
		doc := strings.ReplaceAll(flowDoc, "{{base}}", e.api.URL)
		if err := os.WriteFile(filepath.Join(e.root, "flow.yaml"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		e.writeWorkflow(t, "flow", twoSteps)
		return e
	}

	t.Run("a workflow secret is hidden from a later send", func(t *testing.T) {
		e := newEchoingEnv(t)
		e.run(t, map[string]any{"name": "flow"})

		for _, secret := range []string{"fake-env-value", fakeFlowToken} {
			if got := echo(t, e, secret); strings.Contains(got, secret) {
				t.Fatalf("leaked %q in %s", secret, got)
			}
		}
	})
	t.Run("an earlier sent secret is hidden from a workflow", func(t *testing.T) {
		e := newEchoingEnv(t)
		vars, err := env.ParseVarLines("api_key=fake-root-value")
		if err != nil {
			t.Fatal(err)
		}
		if err := e.store.PutEnvironment(context.Background(), e.root, env.Environment{Name: "dev", Vars: vars}); err != nil {
			t.Fatal(err)
		}
		if err := e.store.SetActiveEnvironment(context.Background(), e.root, "dev"); err != nil {
			t.Fatal(err)
		}
		echo(t, e, "1")

		out := e.run(t, map[string]any{"name": "flow", "vars": map[string]any{"item": "fake-root-value"}})

		if got := wholeResult(t, out); out.Passed != 2 || strings.Contains(got, "fake-root-value") {
			t.Fatalf("result = %s", got)
		}
	})
}

func TestRunWorkflowTruncatesExtractedValues(t *testing.T) {
	e := newFlowEnv(t, func(o *Options) { o.MaxBodyBytes = 4 })
	e.writeWorkflow(t, "flow", "steps:\n  - {name: read, project: PROJECT, operation: readItem, extract: {all: $}}\n")

	step := e.run(t, map[string]any{"name": "flow"}).Steps[0]

	if got := step.Extracted["all"]; got != `{"au…[truncated]` {
		t.Fatalf("extracted = %q", got)
	}
}

func TestRunWorkflowRefusesPathsAndUnknownNames(t *testing.T) {
	e := newFlowEnv(t, nil)
	e.writeWorkflow(t, "flow", twoSteps)
	inside := filepath.Join(e.workflows, "flow.yaml")

	for _, name := range []string{inside, "flow.yaml", "flow.yml", "../flow"} {
		wantError(t, e.call(t, "run_workflow", map[string]any{"name": name}), "not a path")
	}
	wantError(t, e.call(t, "run_workflow", map[string]any{"name": "missing"}), "read workflow")

	if e.apiHits.Load() != 0 {
		t.Fatal("a refused run sent a request")
	}
	e.run(t, map[string]any{"name": "flow"})
}

package mcp

import (
	"context"
	"encoding/json"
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
)

const (
	fakeSecret = "not a real secret/value"
	otherFake  = "inactive-fake-value"
)

const templatedDoc = `openapi: 3.0.3
info: {title: T, version: "1"}
servers:
  - url: "{{baseUrl}}"
paths:
  /things/{id}:
    post:
      operationId: makeThing
      parameters:
        - name: id
          in: path
          required: true
          example: "{{thingId}}"
        - name: q
          in: query
          example: "{{token}}"
        - name: X-Trace
          in: header
          example: "{{trace}}"
      requestBody:
        content:
          application/json:
            example: {owner: "{{owner}}", pass: "{{token}}"}
      responses:
        "200": {description: ok}
`

type echoEnv struct {
	*testEnv
	url   string
	hits  atomic.Int32
	seen  atomic.Pointer[recorded]
	store *store.Store
}

func newEchoEnv(t *testing.T) *echoEnv {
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

	e := &echoEnv{store: st}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		e.seen.Store(&recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("X-Trace"), string(body)})
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/things/escaped" {
			_, bare, _ := strings.Cut(r.Header.Get("Authorization"), " ")
			_, _ = io.WriteString(w, `{"slash":"not a real secret\/value","unicode":"not a real secret\u002fvalue","bare":"`+bare+`"}`)
			return
		}
		w.Header().Set("X-Echo", r.URL.Query().Get("q"))
		_ = json.NewEncoder(w).Encode(map[string]string{"url": r.URL.String(), "body": string(body), "auth": r.Header.Get("Authorization"), "q": r.URL.Query().Get("q")})
	}))
	t.Cleanup(api.Close)
	e.url = api.URL

	var root string
	e.testEnv = newEnv(t, func(o *Options) {
		o.Store, o.MinSecretLen, root = st, 4, o.Root
	})
	if err := os.WriteFile(filepath.Join(root, "t.yaml"), []byte(templatedDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	e.putEnv(t, "dev", "baseUrl="+api.URL, "thingId=7", "trace=dev-trace", "owner=ada", "token="+fakeSecret)
	e.putEnv(t, "other", "baseUrl="+api.URL, "thingId=9", "trace=other-trace", "owner=bob", "token="+otherFake)
	if err := st.SetActiveEnvironment(ctx, root, "dev"); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *echoEnv) putEnv(t *testing.T, name string, lines ...string) {
	t.Helper()
	vars, err := env.ParseVarLines(strings.Join(lines, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.PutEnvironment(context.Background(), e.root, env.Environment{Name: name, Vars: vars}); err != nil {
		t.Fatal(err)
	}
}

func (e *echoEnv) saveOverride(t *testing.T, o store.Override) {
	t.Helper()
	o.OpKey = store.OpKey("t.yaml", "POST", "/things/{id}")
	if err := e.store.PutOverride(context.Background(), e.root, o); err != nil {
		t.Fatal(err)
	}
}

func makeThing(extra map[string]any) map[string]any {
	args := map[string]any{"document": "t.yaml", "operation": "makeThing"}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func wantNoSecrets(t *testing.T, text string) {
	t.Helper()
	for _, s := range []string{"not a real", "not+a+real", "not%20a%20real", otherFake} {
		if strings.Contains(text, s) {
			t.Fatalf("secret %q leaked in %s", s, text)
		}
	}
}

func wholeResult(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSendExpandsTheActiveEnvironmentAndScrubsSecrets(t *testing.T) {
	e := newEchoEnv(t)

	res := e.call(t, "send_operation", makeThing(nil))
	out := decode[SendResult](t, res)

	got := e.seen.Load()
	if got.Path != "/things/7" || got.Trace != "dev-trace" || !strings.Contains(got.Body, `"owner":"ada"`) || !strings.Contains(got.Body, fakeSecret) {
		t.Fatalf("sent %+v", got)
	}
	if !strings.Contains(out.Request.URL, "q=***") || out.Response.Headers.Get("X-Echo") != "***" {
		t.Fatalf("result not masked: %+v", out)
	}
	wantNoSecrets(t, wholeResult(t, res))
	wantNoSecrets(t, wholeResult(t, e.call(t, "get_last_response", nil)))
}

func TestEnvironmentParamOverridesTheActiveOne(t *testing.T) {
	e := newEchoEnv(t)

	res := e.call(t, "send_operation", makeThing(map[string]any{"environment": "other"}))

	decode[SendResult](t, res)
	if got := e.seen.Load(); got.Path != "/things/9" || got.Trace != "other-trace" {
		t.Fatalf("sent %+v", got)
	}
	wantNoSecrets(t, wholeResult(t, res))
	wantError(t, e.call(t, "send_operation", makeThing(map[string]any{"environment": "nope"})), "unknown environment")
}

func TestUnknownVariablesStopTheSend(t *testing.T) {
	e := newEchoEnv(t)

	res := e.call(t, "send_operation", makeThing(map[string]any{"headers": map[string]any{"X-A": "{{missingOne}} {{token}}"}}))

	wantError(t, res, "missingOne", "environment dev", "no request was sent")
	wantNoSecrets(t, resultText(res))
	if e.hits.Load() != 0 {
		t.Fatal("a request was sent")
	}
}

func TestGetOperationPreviewMasksSecrets(t *testing.T) {
	e := newEchoEnv(t)

	res := e.call(t, "get_operation", makeThing(nil))
	out := decode[GetOperationOutput](t, res)

	if out.Request == nil || out.Request.URL != e.url+"/things/7?q=***" {
		t.Fatalf("preview = %+v (%s)", out.Request, out.ResolveError)
	}
	wantNoSecrets(t, wholeResult(t, res))
}

func TestSavedEditsApplyUnlessOptedOut(t *testing.T) {
	e := newEchoEnv(t)
	e.saveOverride(t, store.Override{
		Params:  map[string]string{"id": "{{thingId}}0"},
		Headers: map[string]string{"X-Trace": "saved", "Authorization": "typed-fake-value"},
		Body:    json.RawMessage(`{"saved":"{{owner}}"}`),
		HasBody: true,
	})

	res := e.call(t, "send_operation", makeThing(nil))
	decode[SendResult](t, res)
	if got := e.seen.Load(); got.Path != "/things/70" || got.Trace != "saved" || got.Body != `{"saved":"ada"}` {
		t.Fatalf("sent %+v", got)
	}
	if strings.Contains(wholeResult(t, res), "typed-fake-value") {
		t.Fatalf("saved credential leaked: %s", wholeResult(t, res))
	}

	decode[SendResult](t, e.call(t, "send_operation", makeThing(map[string]any{"headers": map[string]any{"x-trace": "mine"}})))
	if got := e.seen.Load(); got.Trace != "mine" || got.Path != "/things/70" {
		t.Fatalf("call values must win over saved ones: %+v", got)
	}

	decode[SendResult](t, e.call(t, "send_operation", makeThing(map[string]any{"use_saved_edits": false})))
	if got := e.seen.Load(); got.Path != "/things/7" || got.Trace != "dev-trace" {
		t.Fatalf("sent %+v", got)
	}
}

func TestHostGuardChecksTheExpandedURL(t *testing.T) {
	e := newEchoEnv(t)
	e.saveOverride(t, store.Override{Server: "http://{{token}}.invalid"})
	e.putEnv(t, "dev", "baseUrl="+e.url, "thingId=7", "trace=t", "owner=ada", "token=fake-host-value")

	res := e.call(t, "send_operation", makeThing(nil))

	wantError(t, res, "not one of the document's servers")
	if strings.Contains(resultText(res), "fake-host-value") {
		t.Fatalf("secret leaked: %s", resultText(res))
	}
	wantError(t, e.call(t, "save_case", makeThing(map[string]any{"name": "x", "server": "http://elsewhere.invalid"})), "not one of the document's servers")
	if e.hits.Load() != 0 {
		t.Fatal("a request was sent")
	}
}

func TestListEnvironmentsMasksSecrets(t *testing.T) {
	e := newEchoEnv(t)

	res := e.call(t, "list_environments", nil)
	out := decode[ListEnvironmentsOutput](t, res)

	if len(out.Environments) != 2 || !out.Environments[0].Active || out.Environments[1].Active {
		t.Fatalf("environments = %+v", out)
	}
	values := map[string]string{}
	for _, v := range out.Environments[0].Variables {
		values[v.Name] = v.Value
	}
	if values["token"] != "***" || values["owner"] != "ada" {
		t.Fatalf("variables = %v", values)
	}
	wantNoSecrets(t, wholeResult(t, res))
}

func TestEscapedAndBareCredentialEchoesAreScrubbed(t *testing.T) {
	e := newEchoEnv(t)
	e.saveOverride(t, store.Override{Headers: map[string]string{"Authorization": "Bearer typed-fake-value"}})

	res := e.call(t, "send_operation", makeThing(map[string]any{"params": map[string]any{"id": "escaped"}}))
	out := decode[SendResult](t, res)

	if out.Response.Body == "" || strings.Contains(wholeResult(t, res), "typed-fake-value") {
		t.Fatalf("bare credential leaked: %s", wholeResult(t, res))
	}
	wantNoSecrets(t, wholeResult(t, res))
}

func TestTransportErrorsAreScrubbed(t *testing.T) {
	e := newEchoEnv(t)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	e.putEnv(t, "dev", "baseUrl="+gone.URL, "thingId=7", "trace=t", "owner=ada", "token="+fakeSecret)

	res := e.call(t, "send_operation", makeThing(nil))

	wantError(t, res, "q=***")
	wantNoSecrets(t, resultText(res))
}

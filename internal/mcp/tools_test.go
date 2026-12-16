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
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const testDoc = `openapi: 3.0.3
info:
  title: Users
  version: "1"
servers:
  - url: %s
paths:
  /users/{id}:
    get:
      operationId: getUser
      parameters:
        - name: id
          in: path
          required: true
          examples:
            ada: {value: "42"}
        - name: expand
          in: query
          example: profile
        - name: X-Trace
          in: header
          example: trace-1
      responses:
        "200": {description: ok}
  /users:
    post:
      operationId: createUser
      requestBody:
        content:
          application/json:
            example: {name: ada}
      responses:
        "200": {description: ok}
  /items/{item}:
    get:
      operationId: getItem
      parameters:
        - name: item
          in: path
          required: true
      responses:
        "200": {description: ok}
  /big:
    get:
      operationId: big
      responses:
        "200": {description: ok}
  /redir:
    get:
      operationId: redir
      responses:
        "200": {description: ok}
`

type testEnv struct {
	root    string
	api     *httptest.Server
	apiHits atomic.Int32
	lastReq atomic.Pointer[recorded]
	cs      *sdk.ClientSession
}

type recorded struct {
	Method, Path, Query, Trace, Body string
}

func newEnv(t *testing.T, mutate func(*Options), docs ...string) *testEnv {
	t.Helper()
	e := &testEnv{root: t.TempDir()}
	var other *httptest.Server
	_ = other
	e.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.apiHits.Add(1)
		b, _ := io.ReadAll(r.Body)
		e.lastReq.Store(&recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("X-Trace"), string(b)})
		switch r.URL.Path {
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("é", 20)))
		case "/redir":
			http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	t.Cleanup(e.api.Close)
	e.writeDoc(t, "api.yaml", e.api.URL)
	for _, d := range docs {
		e.writeDoc(t, d, e.api.URL)
	}

	opts := Options{Root: e.root, MaxBodyBytes: 65536}
	if mutate != nil {
		mutate(&opts)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, ct := sdk.NewInMemoryTransports()
	ss, err := newServer(opts).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	e.cs, err = sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.cs.Close() })
	return e
}

func (e *testEnv) writeDoc(t *testing.T, name, serverURL string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.root, name), []byte(fmt.Sprintf(testDoc, serverURL)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) call(t *testing.T, tool string, args map[string]any) *sdk.CallToolResult {
	t.Helper()
	res, err := e.cs.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", tool, err)
	}
	return res
}

func resultText(res *sdk.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func decode[T any](t *testing.T, res *sdk.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %s", resultText(res))
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantError(t *testing.T, res *sdk.CallToolResult, substrs ...string) {
	t.Helper()
	if !res.IsError {
		t.Fatalf("expected tool error, got %s", resultText(res))
	}
	for _, s := range substrs {
		if !strings.Contains(resultText(res), s) {
			t.Fatalf("error %q missing %q", resultText(res), s)
		}
	}
}

func TestListToolsReturnsEightToolsWithSchemas(t *testing.T) {
	e := newEnv(t, nil)
	res, err := e.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
		if tool.InputSchema == nil {
			t.Fatalf("tool %s has no input schema", tool.Name)
		}
	}
	for _, name := range []string{"list_operations", "get_operation", "send_operation", "get_last_response", "save_case", "list_environments", "list_workflows", "run_workflow"} {
		if !got[name] {
			t.Fatalf("missing tool %s (got %v)", name, got)
		}
	}
	if len(got) != 8 {
		t.Fatalf("got %d tools, want 8", len(got))
	}
}

func TestListOperationsModes(t *testing.T) {
	t.Run("directory", func(t *testing.T) {
		e := newEnv(t, nil, "second.yaml")
		out := decode[ListOperationsOutput](t, e.call(t, "list_operations", nil))
		docs := map[string]bool{}
		for _, op := range out.Operations {
			docs[op.Document] = true
		}
		if !docs["api.yaml"] || !docs["second.yaml"] {
			t.Fatalf("documents = %v", docs)
		}
	})
	t.Run("single document with companion", func(t *testing.T) {
		e := newEnv(t, func(o *Options) { o.Document = "api.yaml" }, "other.yaml")
		e.call(t, "save_case", map[string]any{"operation": "getUser", "name": "c1"})
		out := decode[ListOperationsOutput](t, e.call(t, "list_operations", nil))
		docs := map[string]bool{}
		for _, op := range out.Operations {
			docs[op.Document] = true
		}
		if !docs["api.yaml"] || !docs["api.rio.yaml"] || docs["other.yaml"] {
			t.Fatalf("documents = %v", docs)
		}
	})
}

func TestGetOperationPreviewsWithoutSending(t *testing.T) {
	e := newEnv(t, nil)
	out := decode[GetOperationOutput](t, e.call(t, "get_operation", map[string]any{"document": "api.yaml", "operation": "getUser", "example": "ada"}))
	if out.Request == nil || !strings.HasSuffix(out.Request.URL, "/users/42?expand=profile") {
		t.Fatalf("request = %+v", out.Request)
	}
	if e.apiHits.Load() != 0 {
		t.Fatal("get_operation sent a request")
	}
}

func TestSendOperation(t *testing.T) {
	e := newEnv(t, nil)
	t.Run("by operation id with overrides", func(t *testing.T) {
		out := decode[SendResult](t, e.call(t, "send_operation", map[string]any{
			"document": "api.yaml", "operation": "getUser", "example": "ada",
			"params": map[string]any{"expand": "full"}, "headers": map[string]any{"X-Trace": "t2"},
		}))
		got := e.lastReq.Load()
		if got.Path != "/users/42" || got.Query != "expand=full" || got.Trace != "t2" {
			t.Fatalf("server saw %+v", got)
		}
		if out.Response.StatusCode != 200 || out.Response.Headers == nil || out.Response.Body != `{"ok":true}` {
			t.Fatalf("response = %+v", out.Response)
		}
	})
	t.Run("by method and path with body override", func(t *testing.T) {
		decode[SendResult](t, e.call(t, "send_operation", map[string]any{
			"document": "api.yaml", "operation": "POST /users", "body": map[string]any{"name": "grace"},
		}))
		got := e.lastReq.Load()
		if got.Method != "POST" || !strings.Contains(got.Body, "grace") {
			t.Fatalf("server saw %+v", got)
		}
	})
	t.Run("string body sent raw", func(t *testing.T) {
		decode[SendResult](t, e.call(t, "send_operation", map[string]any{
			"document": "api.yaml", "operation": "createUser", "body": "plain text",
		}))
		if got := e.lastReq.Load(); got.Body != "plain text" {
			t.Fatalf("server saw %+v", got)
		}
	})
	t.Run("get_last_response matches last send", func(t *testing.T) {
		sent := decode[SendResult](t, e.call(t, "send_operation", map[string]any{"document": "api.yaml", "operation": "big"}))
		last := decode[SendResult](t, e.call(t, "get_last_response", nil))
		a, _ := json.Marshal(sent)
		b, _ := json.Marshal(last)
		if string(a) != string(b) {
			t.Fatalf("last = %s, want %s", b, a)
		}
	})
}

func TestSendOperationTruncatesBody(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.MaxBodyBytes = 15 })
	out := decode[SendResult](t, e.call(t, "send_operation", map[string]any{"document": "api.yaml", "operation": "big"}))
	if !out.Response.BodyTruncated || out.Response.BodyBytes != 40 {
		t.Fatalf("response = %+v", out.Response)
	}
	if !utf8.ValidString(out.Response.Body) || len(out.Response.Body) > 15 {
		t.Fatalf("body %q invalid or too long", out.Response.Body)
	}
}

func TestGetLastResponseBeforeAnySend(t *testing.T) {
	e := newEnv(t, nil)
	wantError(t, e.call(t, "get_last_response", nil), "no request has been sent")
}

func TestHostGuard(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherHits.Add(1)
		_, _ = w.Write([]byte("hi"))
	}))
	t.Cleanup(other.Close)
	args := map[string]any{"document": "api.yaml", "operation": "getUser", "example": "ada", "server": other.URL}

	t.Run("blocked by default", func(t *testing.T) {
		e := newEnv(t, nil)
		wantError(t, e.call(t, "send_operation", args), "--allow-host", "mcp.allowed_hosts")
		if otherHits.Load() != 0 {
			t.Fatal("blocked host was contacted")
		}
	})
	t.Run("allowed host is sent", func(t *testing.T) {
		host := strings.TrimPrefix(other.URL, "http://")
		e := newEnv(t, func(o *Options) { o.AllowedHosts = []string{host} })
		decode[SendResult](t, e.call(t, "send_operation", args))
		if otherHits.Load() != 1 {
			t.Fatalf("other hits = %d, want 1", otherHits.Load())
		}
	})
	t.Run("redirect to a non-allowed host", func(t *testing.T) {
		before := otherHits.Load()
		e := newEnv(t, nil)
		wantError(t, e.call(t, "send_operation", map[string]any{
			"document": "api.yaml", "operation": "redir", "params": map[string]any{"to": other.URL},
		}))
		if otherHits.Load() != before {
			t.Fatal("redirect target was contacted")
		}
	})
}

func TestSaveCase(t *testing.T) {
	t.Run("unowned contract gets a companion", func(t *testing.T) {
		e := newEnv(t, nil)
		contract := filepath.Join(e.root, "api.yaml")
		before, _ := os.ReadFile(contract)
		out := decode[SaveCaseOutput](t, e.call(t, "save_case", map[string]any{
			"document": "api.yaml", "operation": "getUser", "name": "mine", "server": e.api.URL, "params": map[string]any{"id": "7", "expand": "x"},
		}))
		if out.Document != "api.rio.yaml" || !out.Companion {
			t.Fatalf("out = %+v", out)
		}
		after, _ := os.ReadFile(contract)
		if string(before) != string(after) {
			t.Fatal("contract was modified")
		}
		decode[SendResult](t, e.call(t, "send_operation", map[string]any{"document": "api.rio.yaml", "operation": "getUser", "example": "mine"}))
		if got := e.lastReq.Load(); got.Path != "/users/7" || got.Query != "expand=x" {
			t.Fatalf("server saw %+v", got)
		}
		wantError(t, e.call(t, "save_case", map[string]any{"document": "api.yaml", "operation": "getUser", "name": "mine"}), "already exists")
	})
	t.Run("owned document is saved in place", func(t *testing.T) {
		e := newEnv(t, nil)
		e.call(t, "save_case", map[string]any{"document": "api.yaml", "operation": "getUser", "name": "a", "server": e.api.URL})
		out := decode[SaveCaseOutput](t, e.call(t, "save_case", map[string]any{"document": "api.rio.yaml", "operation": "getUser", "name": "b"}))
		if out.Document != "api.rio.yaml" || out.Companion {
			t.Fatalf("out = %+v", out)
		}
	})
}

func TestToolErrorsKeepSessionAlive(t *testing.T) {
	e := newEnv(t, nil)
	wantError(t, e.call(t, "send_operation", map[string]any{"document": "api.yaml", "operation": "nope"}), "available:", "getUser")
	wantError(t, e.call(t, "send_operation", map[string]any{"document": "api.yaml", "operation": "getItem"}), "item")

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL := closed.URL
	closed.Close()
	host := strings.TrimPrefix(closedURL, "http://")
	e2 := newEnv(t, func(o *Options) { o.AllowedHosts = []string{host} })
	wantError(t, e2.call(t, "send_operation", map[string]any{"document": "api.yaml", "operation": "getUser", "example": "ada", "server": closedURL}))

	decode[SendResult](t, e.call(t, "send_operation", map[string]any{"document": "api.yaml", "operation": "getUser", "example": "ada"}))
	decode[SendResult](t, e2.call(t, "send_operation", map[string]any{"document": "api.yaml", "operation": "getUser", "example": "ada"}))
}

func TestDocumentConfinement(t *testing.T) {
	e := newEnv(t, nil)
	abs := filepath.Join(e.root, "api.yaml")
	for _, doc := range []string{"../x.yaml", abs} {
		wantError(t, e.call(t, "send_operation", map[string]any{"document": doc, "operation": "getUser"}), "must be inside")
	}
	wantError(t, e.call(t, "send_operation", map[string]any{"operation": "getUser"}), "document is required")

	single := newEnv(t, func(o *Options) { o.Document = "api.yaml" }, "other.yaml")
	wantError(t, single.call(t, "send_operation", map[string]any{"document": "other.yaml", "operation": "getUser"}), "document must be")
}

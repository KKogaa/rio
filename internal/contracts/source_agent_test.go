package contracts_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/contracts"
)

type fakeAgentRunner struct {
	result     agent.RunResult
	err        error
	lastPrompt string
	calls      int
}

func (f *fakeAgentRunner) Run(ctx context.Context, prompt string) (agent.RunResult, error) {
	f.calls++
	f.lastPrompt = prompt
	if ctxErr := ctx.Err(); ctxErr != nil {
		return agent.RunResult{}, ctxErr
	}
	return f.result, f.err
}

func TestSourceAgentDetectorParsesRawJSONAndNormalizesFields(t *testing.T) {
	dir := t.TempDir()
	runner := &fakeAgentRunner{
		result: agent.RunResult{
			Output: `[
				{
					"method": "post",
					"path": "/users/{id}",
					"base_url": "https://api.example.com",
					"summary": "Update user",
					"operation_id": "updateUser",
					"headers": {" Content-Type ": " application/json ", "": "ignored"},
					"body_sample": {"name": "Ada"},
					"source_file": "internal/api/users.go:42"
				}
			]`,
			ExitCode: 0,
		},
	}

	detector := contracts.NewSourceAgentDetector(runner)
	endpoints, err := detector.Detect(context.Background(), dir)
	if err != nil {
		t.Fatalf("Detect returned error: %v", err)
	}
	if runner.calls != 1 {
		t.Fatalf("expected 1 runner call, got %d", runner.calls)
	}
	if !strings.Contains(runner.lastPrompt, dir) || !strings.Contains(runner.lastPrompt, `"method"`) {
		t.Fatalf("expected structured route-extraction prompt referencing dir %q, got %q", dir, runner.lastPrompt)
	}
	if len(endpoints) != 1 {
		t.Fatalf("expected 1 endpoint, got %d", len(endpoints))
	}

	ep := endpoints[0]
	if ep.Method != "POST" || ep.Path != "/users/{id}" || ep.BaseURL != "https://api.example.com" {
		t.Fatalf("unexpected endpoint core fields: %+v", ep)
	}
	if ep.Summary != "Update user" || ep.OperationID != "updateUser" {
		t.Fatalf("unexpected endpoint metadata: %+v", ep)
	}
	if ep.Source != contracts.SourceAgent || ep.SourceRef != "internal/api/users.go:42" {
		t.Fatalf("unexpected endpoint source fields: %+v", ep)
	}
	if ep.Headers["Content-Type"] != "application/json" || len(ep.Headers) != 1 {
		t.Fatalf("unexpected headers: %+v", ep.Headers)
	}
	body, ok := ep.BodySample.(map[string]any)
	if !ok || body["name"] != "Ada" {
		t.Fatalf("unexpected body sample: %#v", ep.BodySample)
	}
}

func TestParseAgentEndpointsExtractsJSONFromProseAndFences(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantPath string
		wantRef  string
	}{
		{
			name: "fenced json block wrapped in prose",
			raw: "I inspected the repository and found the following routes:\n\n```json\n" +
				`[{"method":"GET","path":"/orders","summary":"List orders","source_ref":"routes/orders.go:10"}]` +
				"\n```\n\nLet me know if you need anything else.",
			wantPath: "/orders",
			wantRef:  "routes/orders.go:10",
		},
		{
			name: "multiple fenced blocks with code snippet first",
			raw: "Route registration:\n```go\nr.Get(\"/health\", handleHealth)\n```\n\nResult:\n```\n" +
				`[{"method":"GET","path":"/health","summary":"Health check","source_ref":"main.go:12"}]` +
				"\n```",
			wantPath: "/health",
			wantRef:  "main.go:12",
		},
		{
			name:     "unfenced json array in prose with leading brackets and quoted brackets",
			raw:      `[info] Found 1 route: [{"method":"DELETE","path":"/items/{id}","summary":"Delete [archived] item","source_ref":"items.ts:8"}] Done.`,
			wantPath: "/items/{id}",
			wantRef:  "items.ts:8",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			endpoints, err := contracts.ParseAgentEndpoints(tc.raw)
			if err != nil {
				t.Fatalf("ParseAgentEndpoints returned error: %v", err)
			}
			if len(endpoints) != 1 {
				t.Fatalf("expected 1 endpoint, got %d: %+v", len(endpoints), endpoints)
			}
			if endpoints[0].Path != tc.wantPath || endpoints[0].SourceRef != tc.wantRef || endpoints[0].Source != contracts.SourceAgent {
				t.Fatalf("unexpected endpoint: %+v", endpoints[0])
			}
		})
	}
}

func TestParseAgentEndpointsEmptyArrayAndInvalidOutputErrors(t *testing.T) {
	t.Run("explicit empty json array returns empty slice", func(t *testing.T) {
		endpoints, err := contracts.ParseAgentEndpoints("[]")
		if err != nil {
			t.Fatalf("expected nil error for [], got %v", err)
		}
		if endpoints == nil || len(endpoints) != 0 {
			t.Fatalf("expected non-nil empty slice, got %#v", endpoints)
		}
	})

	invalidCases := []struct {
		name string
		raw  string
	}{
		{name: "empty output", raw: ""},
		{name: "whitespace only", raw: "   \n\t  "},
		{name: "prose without json", raw: "I could not find any HTTP routes in this codebase."},
		{name: "malformed json array", raw: `[{"method": "GET", "path": "/users"`},
		{name: "fenced invalid json", raw: "```json\n[{\"method\": \"GET\",]\n```"},
		{name: "json object instead of array", raw: `{"method":"GET","path":"/users"}`},
		{name: "invalid http method", raw: `[{"method":"FETCH","path":"/users"}]`},
		{name: "missing method", raw: `[{"path":"/users"}]`},
		{name: "missing path", raw: `[{"method":"GET"}]`},
		{name: "path without leading slash", raw: `[{"method":"GET","path":"users"}]`},
		{name: "null entry in array", raw: `[null]`},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := contracts.ParseAgentEndpoints(tc.raw)
			if !errors.Is(err, contracts.ErrInvalidAgentOutput) {
				t.Fatalf("expected ErrInvalidAgentOutput for %q, got %v", tc.name, err)
			}
		})
	}
}

func TestSourceAgentDetectorPropagatesRunnerAndContextErrors(t *testing.T) {
	dir := t.TempDir()

	t.Run("runner error propagated", func(t *testing.T) {
		wantErr := &agent.AgentError{
			Kind:    agent.ErrKindTimeout,
			Harness: "claude",
			Message: `agent harness "claude" (claude) timed out`,
		}
		detector := contracts.NewSourceAgentDetector(&fakeAgentRunner{err: wantErr})
		_, err := detector.Detect(context.Background(), dir)
		if !errors.Is(err, wantErr) {
			t.Fatalf("expected wrapped timeout error, got %v", err)
		}
	})

	t.Run("non-zero exit code without runner error fails explicitly", func(t *testing.T) {
		detector := contracts.NewSourceAgentDetector(&fakeAgentRunner{
			result: agent.RunResult{Output: "[]", ExitCode: 2},
		})
		_, err := detector.Detect(context.Background(), dir)
		if err == nil || !strings.Contains(err.Error(), "status 2") {
			t.Fatalf("expected non-zero exit error, got %v", err)
		}
	})

	t.Run("nil runner from factory returns ErrNoAgentRunner", func(t *testing.T) {
		detector := contracts.NewSourceAgentDetectorWithFactory(func(context.Context, string) (agent.Runner, error) {
			return nil, nil
		})
		_, err := detector.Detect(context.Background(), dir)
		if !errors.Is(err, contracts.ErrNoAgentRunner) {
			t.Fatalf("expected ErrNoAgentRunner, got %v", err)
		}
	})

	t.Run("canceled context stops before invoking runner", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		runner := &fakeAgentRunner{}
		detector := contracts.NewSourceAgentDetector(runner)
		_, err := detector.Detect(ctx, dir)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if runner.calls != 0 {
			t.Fatalf("expected 0 runner calls on canceled context, got %d", runner.calls)
		}
	})
}

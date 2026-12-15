package generator

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/openapi"
)

type fakeRunner struct {
	result     agent.RunResult
	err        error
	lastPrompt string
	calls      int
}

func (f *fakeRunner) Run(ctx context.Context, prompt string) (agent.RunResult, error) {
	if err := ctx.Err(); err != nil {
		return agent.RunResult{}, err
	}
	f.calls++
	f.lastPrompt = prompt
	return f.result, f.err
}

const sampleOpenAPIContract = `openapi: 3.0.3
info:
  title: Users API
  version: 1.0.0
servers:
  - url: http://localhost:8080
paths:
  /health:
    get:
      operationId: healthCheck
      summary: Health check
      responses:
        "200":
          description: OK
  /users/{id}:
    get:
      operationId: getUser
      summary: Fetch user by ID
      parameters:
        - name: id
          in: path
          required: true
          schema:
            type: string
        - name: include
          in: query
          required: true
          schema:
            type: string
        - name: X-Tenant-ID
          in: header
          required: true
          schema:
            type: string
      responses:
        "200":
          description: OK
  /users:
    post:
      operationId: createUser
      summary: Create a user
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              properties:
                name:
                  type: string
      responses:
        "201":
          description: Created
`

func writeTestContract(t *testing.T, dir, name, content string) (string, []byte) {
	t.Helper()
	path := filepath.Join(dir, name)
	data := []byte(content)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write contract: %v", err)
	}
	return path, data
}

func TestGenerateCompanionDocumentAndPreservesContract(t *testing.T) {
	dir := t.TempDir()
	contractPath, originalBytes := writeTestContract(t, dir, "users.yaml", sampleOpenAPIContract)

	runner := &fakeRunner{
		result: agent.RunResult{
			ExitCode: 0,
			Output: "Here are the generated cases:\n```json\n" + `[
  {
    "operation": "healthCheck",
    "name": "happy-path"
  },
  {
    "operation": "getUser",
    "name": "happy-path",
    "params": {"id": "42", "include": "roles"},
    "headers": {"X-Tenant-ID": "acme"}
  },
  {
    "operation": "createUser",
    "name": "valid-user",
    "headers": {"Content-Type": "application/json"},
    "body": {"name": "Alice"}
  }
]` + "\n```",
		},
	}

	svc := NewService(runner)
	result, err := svc.Generate(context.Background(), GenerateRequest{
		Endpoints: []contracts.Endpoint{
			{Method: "GET", Path: "/health", OperationID: "healthCheck", Source: contracts.SourceOpenAPI, SourceRef: contractPath},
			{Method: "GET", Path: "/users/{id}", OperationID: "getUser", Source: contracts.SourceOpenAPI, SourceRef: contractPath},
			{Method: "POST", Path: "/users", OperationID: "createUser", Headers: map[string]string{"Content-Type": "application/json"}, Source: contracts.SourceOpenAPI, SourceRef: contractPath},
		},
		BaseURL:      "http://127.0.0.1:9999",
		ContractPath: contractPath,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	wantDoc := filepath.Join(dir, "users.rio.yaml")
	if result.Document != wantDoc {
		t.Fatalf("Document = %q, want %q", result.Document, wantDoc)
	}
	if len(result.Cases) != 3 {
		t.Fatalf("len(Cases) = %d, want 3", len(result.Cases))
	}

	afterBytes, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatalf("read contract after generate: %v", err)
	}
	if !bytes.Equal(afterBytes, originalBytes) {
		t.Fatalf("user contract file bytes were modified")
	}

	owned, err := openapi.IsOwned(context.Background(), result.Document)
	if err != nil || !owned {
		t.Fatalf("IsOwned(%q) = %v, %v; want true, nil", result.Document, owned, err)
	}

	doc, err := openapi.Load(context.Background(), result.Document)
	if err != nil {
		t.Fatalf("Load(%q) error = %v", result.Document, err)
	}

	reqHealth, err := doc.Resolve("healthCheck", openapi.ResolveOptions{Example: "happy-path"})
	if err != nil {
		t.Fatalf("Resolve(healthCheck, happy-path) error = %v", err)
	}
	if reqHealth.URL != "http://127.0.0.1:9999/health" {
		t.Fatalf("health URL = %q, want http://127.0.0.1:9999/health", reqHealth.URL)
	}

	reqUser, err := doc.Resolve("getUser", openapi.ResolveOptions{Example: "happy-path"})
	if err != nil {
		t.Fatalf("Resolve(getUser, happy-path) error = %v", err)
	}
	if reqUser.URL != "http://127.0.0.1:9999/users/42?include=roles" {
		t.Fatalf("getUser URL = %q, want http://127.0.0.1:9999/users/42?include=roles", reqUser.URL)
	}
	if reqUser.Headers["X-Tenant-ID"] != "acme" {
		t.Fatalf("X-Tenant-ID = %q, want acme", reqUser.Headers["X-Tenant-ID"])
	}

	reqCreate, err := doc.Resolve("createUser", openapi.ResolveOptions{Example: "valid-user"})
	if err != nil {
		t.Fatalf("Resolve(createUser, valid-user) error = %v", err)
	}
	if reqCreate.URL != "http://127.0.0.1:9999/users" {
		t.Fatalf("createUser URL = %q, want http://127.0.0.1:9999/users", reqCreate.URL)
	}
	bodyMap, ok := reqCreate.Body.(map[string]any)
	if !ok || bodyMap["name"] != "Alice" {
		t.Fatalf("createUser Body = %#v, want map[name:Alice]", reqCreate.Body)
	}
}

func TestGenerateExistingDocumentOverwriteAndCollisionHandling(t *testing.T) {
	dir := t.TempDir()
	docPath := filepath.Join(dir, "custom.rio.yaml")

	if err := openapi.Scaffold(context.Background(), docPath, openapi.ScaffoldSpec{
		Title:     "Existing",
		ServerURL: "http://127.0.0.1:8080",
		Operation: openapi.OperationSpec{
			OperationID: "getOrder",
			Method:      "GET",
			Path:        "/orders/{id}",
		},
	}); err != nil {
		t.Fatalf("Scaffold error = %v", err)
	}
	if err := openapi.SaveCase(context.Background(), docPath, "getOrder", openapi.CaseSpec{
		Name:   "existing-order",
		Params: map[string]string{"id": "ord-1"},
	}); err != nil {
		t.Fatalf("SaveCase(existing-order) error = %v", err)
	}
	if err := openapi.AddOperation(context.Background(), docPath, openapi.OperationSpec{
		OperationID: "getUser",
		Method:      "GET",
		Path:        "/users/{id}",
	}); err != nil {
		t.Fatalf("AddOperation(getUser) error = %v", err)
	}
	if err := openapi.SaveCase(context.Background(), docPath, "getUser", openapi.CaseSpec{
		Name:   "happy-path",
		Params: map[string]string{"id": "original-user"},
	}); err != nil {
		t.Fatalf("SaveCase(happy-path) error = %v", err)
	}

	runner := &fakeRunner{
		result: agent.RunResult{
			ExitCode: 0,
			Output:   `[{"operation":"getUser","name":"happy-path","params":{"id":"new-user"}}]`,
		},
	}
	svc := NewService(runner)

	resNoOverwrite, err := svc.Generate(context.Background(), GenerateRequest{
		Endpoints:  []contracts.Endpoint{{Method: "GET", Path: "/users/{id}", OperationID: "getUser"}},
		BaseURL:    "http://127.0.0.1:8080",
		OutputPath: docPath,
		Overwrite:  false,
	})
	if err != nil {
		t.Fatalf("Generate(overwrite=false) error = %v", err)
	}
	if len(resNoOverwrite.Cases) != 1 || resNoOverwrite.Cases[0].Name != "happy-path-2" {
		t.Fatalf("expected non-colliding name happy-path-2, got %+v", resNoOverwrite.Cases)
	}

	doc, err := openapi.Load(context.Background(), docPath)
	if err != nil {
		t.Fatalf("Load error = %v", err)
	}
	origReq, err := doc.Resolve("getUser", openapi.ResolveOptions{Example: "happy-path"})
	if err != nil {
		t.Fatalf("Resolve(happy-path) error = %v", err)
	}
	if origReq.URL != "http://127.0.0.1:8080/users/original-user" {
		t.Fatalf("original case was clobbered: got URL %q", origReq.URL)
	}
	newReq, err := doc.Resolve("getUser", openapi.ResolveOptions{Example: "happy-path-2"})
	if err != nil {
		t.Fatalf("Resolve(happy-path-2) error = %v", err)
	}
	if newReq.URL != "http://127.0.0.1:8080/users/new-user" {
		t.Fatalf("new case URL = %q, want .../users/new-user", newReq.URL)
	}
	if _, err := doc.Resolve("getOrder", openapi.ResolveOptions{Example: "existing-order"}); err != nil {
		t.Fatalf("unrelated operation/case was not preserved: %v", err)
	}

	resOverwrite, err := svc.Generate(context.Background(), GenerateRequest{
		Endpoints:  []contracts.Endpoint{{Method: "GET", Path: "/users/{id}", OperationID: "getUser"}},
		BaseURL:    "http://127.0.0.1:8080",
		OutputPath: docPath,
		Overwrite:  true,
	})
	if err != nil {
		t.Fatalf("Generate(overwrite=true) error = %v", err)
	}
	if len(resOverwrite.Cases) != 1 || resOverwrite.Cases[0].Name != "happy-path" {
		t.Fatalf("expected overwritten name happy-path, got %+v", resOverwrite.Cases)
	}

	docAfter, err := openapi.Load(context.Background(), docPath)
	if err != nil {
		t.Fatalf("Load after overwrite error = %v", err)
	}
	overwrittenReq, err := docAfter.Resolve("getUser", openapi.ResolveOptions{Example: "happy-path"})
	if err != nil {
		t.Fatalf("Resolve(happy-path) after overwrite error = %v", err)
	}
	if overwrittenReq.URL != "http://127.0.0.1:8080/users/new-user" {
		t.Fatalf("overwritten case URL = %q, want .../users/new-user", overwrittenReq.URL)
	}
	if _, err := docAfter.Resolve("getOrder", openapi.ResolveOptions{Example: "existing-order"}); err != nil {
		t.Fatalf("unrelated operation was lost after overwrite: %v", err)
	}
}

func TestGenerateValidationErrorsLeaveDocumentUntouched(t *testing.T) {
	dir := t.TempDir()
	contractPath, _ := writeTestContract(t, dir, "api.yaml", sampleOpenAPIContract)

	tests := []struct {
		name       string
		output     string
		wantSubstr string
	}{
		{
			name:       "empty agent output",
			output:     "   ",
			wantSubstr: "empty output",
		},
		{
			name:       "malformed JSON",
			output:     "```json\n[{\"operation\": \"getUser\", }\n```",
			wantSubstr: "malformed JSON",
		},
		{
			name:       "unknown operation",
			output:     `[{"operation":"deleteEverything","name":"bad-op"}]`,
			wantSubstr: "unknown operation",
		},
		{
			name:       "missing required path parameter",
			output:     `[{"operation":"getUser","name":"missing-id","params":{"include":"roles"},"headers":{"X-Tenant-ID":"acme"}}]`,
			wantSubstr: `missing required path parameter "id"`,
		},
		{
			name:       "missing required query and header parameters from contract",
			output:     `[{"operation":"getUser","name":"missing-query-header","params":{"id":"42"}}]`,
			wantSubstr: `missing required query parameter "include"`,
		},
		{
			name:       "unparseable JSON body string",
			output:     `[{"operation":"createUser","name":"bad-json","headers":{"Content-Type":"application/json"},"body":"{not-valid-json"}]`,
			wantSubstr: "not valid JSON",
		},
		{
			name:       "unparseable XML body",
			output:     `[{"operation":"createUser","name":"bad-xml","headers":{"Content-Type":"application/xml"},"body":"<user><unclosed>"}]`,
			wantSubstr: "not valid XML",
		},
		{
			name:       "plain text rejected for XML content type",
			output:     `[{"operation":"createUser","name":"plain-xml","headers":{"Content-Type":"application/xml"},"body":"not xml at all"}]`,
			wantSubstr: "not valid XML",
		},
		{
			name:       "partial batch with one invalid case rejects all",
			output:     `[{"operation":"healthCheck","name":"good"},{"operation":"unknownOp","name":"bad"}]`,
			wantSubstr: "unknown operation",
		},
	}

	endpoints := []contracts.Endpoint{
		{Method: "GET", Path: "/health", OperationID: "healthCheck", Source: contracts.SourceOpenAPI, SourceRef: contractPath},
		{Method: "GET", Path: "/users/{id}", OperationID: "getUser", Source: contracts.SourceOpenAPI, SourceRef: contractPath},
		{Method: "POST", Path: "/users", OperationID: "createUser", Headers: map[string]string{"Content-Type": "application/json"}, Source: contracts.SourceOpenAPI, SourceRef: contractPath},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outPath := filepath.Join(t.TempDir(), "out.rio.yaml")
			svc := NewService(&fakeRunner{
				result: agent.RunResult{ExitCode: 0, Output: tc.output},
			})

			_, err := svc.Generate(context.Background(), GenerateRequest{
				Endpoints:    endpoints,
				BaseURL:      "http://127.0.0.1:8080",
				ContractPath: contractPath,
				OutputPath:   outPath,
			})
			if err == nil {
				t.Fatalf("expected validation error, got nil")
			}
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("error = %v, want errors.Is(_, ErrValidation)", err)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
			if _, statErr := os.Stat(outPath); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("output file should not exist after validation failure, stat err = %v", statErr)
			}
		})
	}
}

func TestGenerateRefusesNonOwnedOutputFile(t *testing.T) {
	dir := t.TempDir()
	contractPath, originalBytes := writeTestContract(t, dir, "users.yaml", sampleOpenAPIContract)

	runner := &fakeRunner{
		result: agent.RunResult{
			ExitCode: 0,
			Output:   `[{"operation":"healthCheck","name":"happy-path"}]`,
		},
	}
	svc := NewService(runner)

	_, err := svc.Generate(context.Background(), GenerateRequest{
		Endpoints:  []contracts.Endpoint{{Method: "GET", Path: "/health", OperationID: "healthCheck"}},
		BaseURL:    "http://127.0.0.1:8080",
		OutputPath: contractPath,
	})
	if !errors.Is(err, openapi.ErrNotOwned) {
		t.Fatalf("error = %v, want ErrNotOwned", err)
	}
	if runner.calls != 0 {
		t.Fatalf("expected agent runner not to be called for non-owned output, calls = %d", runner.calls)
	}
	afterBytes, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatalf("read contract: %v", err)
	}
	if !bytes.Equal(afterBytes, originalBytes) {
		t.Fatalf("non-owned contract file bytes were modified")
	}
}

func TestGeneratePreservesNonJSONEndpointContentType(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "xml.rio.yaml")
	runner := &fakeRunner{
		result: agent.RunResult{
			ExitCode: 0,
			Output:   `[{"operation":"submitOrder","name":"valid-xml","body":"<order><id>1</id></order>"}]`,
		},
	}

	svc := NewService(runner)
	result, err := svc.Generate(context.Background(), GenerateRequest{
		Endpoints: []contracts.Endpoint{
			{
				Method:      "POST",
				Path:        "/orders",
				OperationID: "submitOrder",
				Headers:     map[string]string{"Content-Type": "application/xml"},
			},
		},
		BaseURL:    "http://127.0.0.1:8080",
		OutputPath: outPath,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	doc, err := openapi.Load(context.Background(), result.Document)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	req, err := doc.Resolve("submitOrder", openapi.ResolveOptions{Example: "valid-xml"})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if req.Headers["Content-Type"] != "application/xml" {
		t.Fatalf("Content-Type = %q, want application/xml", req.Headers["Content-Type"])
	}
	if req.Body != "<order><id>1</id></order>" {
		t.Fatalf("Body = %#v, want <order><id>1</id></order>", req.Body)
	}
}

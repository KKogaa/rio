package examples_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/KKogaa/rio/internal/openapi"
)

func loadExampleDocument(t *testing.T) *openapi.Document {
	t.Helper()
	doc, err := openapi.Load(context.Background(), "openapi.yaml")
	if err != nil {
		t.Fatalf("load examples/openapi.yaml: %v", err)
	}
	return doc
}

func assertOperationResolves(t *testing.T, op openapi.Operation) {
	t.Helper()
	if _, err := op.Resolve(openapi.ResolveOptions{}); err != nil {
		t.Fatalf("resolve default request: %v", err)
	}
	for _, example := range op.Examples {
		if _, err := op.Resolve(openapi.ResolveOptions{Example: example}); err != nil {
			t.Fatalf("resolve example %q: %v", example, err)
		}
	}
}

func TestExampleDocumentResolvesEveryOperation(t *testing.T) {
	doc := loadExampleDocument(t)
	ops := doc.Operations()
	if len(ops) == 0 {
		t.Fatal("examples/openapi.yaml has no operations")
	}

	for _, op := range ops {
		t.Run(op.DisplayName(), func(t *testing.T) {
			assertOperationResolves(t, op)
		})
	}
}

func TestExampleDocumentCoversGetAndPostWithExamples(t *testing.T) {
	doc := loadExampleDocument(t)
	hasExamples := map[string]bool{}
	for _, op := range doc.Operations() {
		if len(op.Examples) > 0 {
			hasExamples[op.Method] = true
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if !hasExamples[method] {
			t.Errorf("examples/openapi.yaml needs a %s operation with named examples", method)
		}
	}
}

func TestExampleDocumentResolvesExpectedRequests(t *testing.T) {
	doc := loadExampleDocument(t)
	tests := []struct {
		selector string
		example  string
		wantURL  string
		wantBody bool
	}{
		{selector: "listUsers", wantURL: "http://localhost:8080/users?limit=10"},
		{selector: "listUsers", example: "small", wantURL: "http://localhost:8080/users?limit=2"},
		{selector: "GET /users/{userId}", wantURL: "http://localhost:8080/users/42"},
		{selector: "getUser", example: "admin", wantURL: "http://localhost:8080/users/1"},
		{selector: "createUser", example: "admin", wantURL: "http://localhost:8080/users", wantBody: true},
	}

	for _, tt := range tests {
		t.Run(tt.selector+"/"+tt.example, func(t *testing.T) {
			req, err := doc.Resolve(tt.selector, openapi.ResolveOptions{Example: tt.example})
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if req.URL != tt.wantURL {
				t.Errorf("URL = %q, want %q", req.URL, tt.wantURL)
			}
			if tt.wantBody != (req.Body != nil) {
				t.Errorf("body present = %v, want %v", req.Body != nil, tt.wantBody)
			}
		})
	}
}

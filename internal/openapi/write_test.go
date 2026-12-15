package openapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
)

func TestScaffoldRoundTripFormats(t *testing.T) {
	tests := []struct {
		name         string
		filename     string
		expectJSON   bool
		spec         openapi.ScaffoldSpec
		selector     string
		expectedReq  core.Request
		expectedServ []string
	}{
		{
			name:       "yaml with headers and body",
			filename:   "users.yaml",
			expectJSON: false,
			spec: openapi.ScaffoldSpec{
				Title:     "Users API",
				ServerURL: "https://api.example.com/v1/",
				Operation: openapi.OperationSpec{
					OperationID: "createUser",
					Method:      "post",
					Path:        "/users",
					Summary:     "Create a user",
					Headers: map[string]string{
						"Authorization": "Bearer secret",
						"X-Trace":       "trace-1",
					},
					Body: map[string]any{
						"name":  "Ada",
						"admin": true,
					},
				},
			},
			selector: "createUser",
			expectedReq: core.Request{
				Name:   "createUser",
				Method: "POST",
				URL:    "https://api.example.com/v1/users",
				Headers: map[string]string{
					"Authorization": "Bearer secret",
					"X-Trace":       "trace-1",
					"Content-Type":  "application/json",
				},
				Body: map[string]any{
					"name":  "Ada",
					"admin": true,
				},
			},
			expectedServ: []string{"https://api.example.com/v1"},
		},
		{
			name:       "yml without headers or body",
			filename:   "health.yml",
			expectJSON: false,
			spec: openapi.ScaffoldSpec{
				Title:     "Health API",
				ServerURL: "http://localhost:8080",
				Operation: openapi.OperationSpec{
					Method: "GET",
					Path:   "health",
				},
			},
			selector: "GET /health",
			expectedReq: core.Request{
				Name:    "GET /health",
				Method:  "GET",
				URL:     "http://localhost:8080/health",
				Headers: nil,
				Body:    nil,
			},
			expectedServ: []string{"http://localhost:8080"},
		},
		{
			name:       "json with custom content-type and body",
			filename:   "events.json",
			expectJSON: true,
			spec: openapi.ScaffoldSpec{
				Title:     "Events API",
				ServerURL: "https://events.example.com",
				Operation: openapi.OperationSpec{
					OperationID: "sendEvent",
					Method:      "PUT",
					Path:        "/events",
					Headers: map[string]string{
						"Content-Type": "text/plain",
						"X-Source":     "cli",
					},
					Body: "hello world",
				},
			},
			selector: "sendEvent",
			expectedReq: core.Request{
				Name:   "sendEvent",
				Method: "PUT",
				URL:    "https://events.example.com/events",
				Headers: map[string]string{
					"Content-Type": "text/plain",
					"X-Source":     "cli",
				},
				Body: "hello world",
			},
			expectedServ: []string{"https://events.example.com"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), tc.filename)

			if err := openapi.Scaffold(ctx, path, tc.spec); err != nil {
				t.Fatalf("Scaffold() error = %v", err)
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile() error = %v", err)
			}

			if tc.expectJSON {
				var parsed map[string]any
				if err := json.Unmarshal(raw, &parsed); err != nil {
					t.Fatalf("expected valid JSON output, got error: %v\n%s", err, string(raw))
				}
			} else {
				if strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
					t.Fatalf("expected YAML output, got JSON:\n%s", string(raw))
				}
			}

			owned, err := openapi.IsOwned(ctx, path)
			if err != nil {
				t.Fatalf("IsOwned() error = %v", err)
			}
			if !owned {
				t.Fatal("expected scaffolded document to carry rio-owned marker")
			}

			doc, err := openapi.Load(ctx, path)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if doc.Version != contracts.SpecVersionOpenAPI3 {
				t.Fatalf("doc.Version = %q, want %q", doc.Version, contracts.SpecVersionOpenAPI3)
			}
			if !reflect.DeepEqual(doc.Servers, tc.expectedServ) {
				t.Fatalf("doc.Servers = %v, want %v", doc.Servers, tc.expectedServ)
			}

			gotReq, err := doc.Resolve(tc.selector, openapi.ResolveOptions{})
			if err != nil {
				t.Fatalf("Resolve(%q) error = %v", tc.selector, err)
			}
			if !reflect.DeepEqual(gotReq, tc.expectedReq) {
				t.Fatalf("Resolve(%q) =\n%#v\nwant:\n%#v", tc.selector, gotReq, tc.expectedReq)
			}
		})
	}
}

func TestSaveCaseRoundTripAndAtomicWrite(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "orders.rio.yaml")

	err := openapi.Scaffold(ctx, path, openapi.ScaffoldSpec{
		Title:     "Orders API",
		ServerURL: "https://api.example.com",
		Operation: openapi.OperationSpec{
			OperationID: "updateOrder",
			Method:      "PATCH",
			Path:        "/orders/{id}",
		},
	})
	if err != nil {
		t.Fatalf("Scaffold() error = %v", err)
	}

	err = openapi.SaveCase(ctx, path, "updateOrder", openapi.CaseSpec{
		Name:   "rush-order",
		Server: "https://staging.example.com/api/",
		Params: map[string]string{
			"id":     "ord-42",
			"notify": "true",
		},
		Headers: map[string]string{
			"X-Tenant": "acme",
		},
		Body: map[string]any{
			"status": "expedited",
		},
	})
	if err != nil {
		t.Fatalf("SaveCase() error = %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() error = %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "orders.rio.yaml" {
		t.Fatalf("expected no leftover temp files, got %d entries", len(entries))
	}

	doc, err := openapi.Load(ctx, path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	got, err := doc.Resolve("updateOrder", openapi.ResolveOptions{Example: "rush-order"})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}

	want := core.Request{
		Name:   "updateOrder",
		Method: "PATCH",
		URL:    "https://staging.example.com/api/orders/ord-42?notify=true",
		Headers: map[string]string{
			"X-Tenant":     "acme",
			"Content-Type": "application/json",
		},
		Body: map[string]any{
			"status": "expedited",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Resolve(rush-order) =\n%#v\nwant:\n%#v", got, want)
	}
}

func TestSaveCaseConflictAndOverwrite(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "items.rio.yaml")

	err := openapi.Scaffold(ctx, path, openapi.ScaffoldSpec{
		Title:     "Items API",
		ServerURL: "https://api.example.com",
		Operation: openapi.OperationSpec{
			OperationID: "updateItem",
			Method:      "PUT",
			Path:        "/items/{id}",
		},
	})
	if err != nil {
		t.Fatalf("Scaffold() error = %v", err)
	}

	err = openapi.SaveCase(ctx, path, "updateItem", openapi.CaseSpec{
		Name:    "alpha",
		Params:  map[string]string{"id": "1", "mode": "strict"},
		Headers: map[string]string{"X-Old": "old-val", "X-Shared": "a"},
		Body:    map[string]any{"name": "alpha-v1"},
	})
	if err != nil {
		t.Fatalf("SaveCase(alpha) error = %v", err)
	}

	err = openapi.SaveCase(ctx, path, "updateItem", openapi.CaseSpec{
		Name:    "beta",
		Params:  map[string]string{"id": "2", "mode": "relaxed"},
		Headers: map[string]string{"X-Shared": "b"},
		Body:    map[string]any{"name": "beta-v1"},
	})
	if err != nil {
		t.Fatalf("SaveCase(beta) error = %v", err)
	}

	beforeBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}

	err = openapi.SaveCase(ctx, path, "updateItem", openapi.CaseSpec{
		Name:   "alpha",
		Params: map[string]string{"id": "999"},
	})
	if !errors.Is(err, openapi.ErrCaseExists) {
		t.Fatalf("SaveCase(duplicate) error = %v, want ErrCaseExists", err)
	}
	var conflictErr *openapi.CaseExistsError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected *CaseExistsError, got %T", err)
	}

	afterConflictBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(afterConflictBytes) != string(beforeBytes) {
		t.Fatal("file bytes changed after conflict error")
	}

	err = openapi.SaveCase(ctx, path, "updateItem", openapi.CaseSpec{
		Name:      "alpha",
		Params:    map[string]string{"id": "10", "mode": "fast"},
		Headers:   map[string]string{"X-Shared": "a2"},
		Body:      map[string]any{"name": "alpha-v2"},
		Overwrite: true,
	})
	if err != nil {
		t.Fatalf("SaveCase(overwrite alpha) error = %v", err)
	}

	doc, err := openapi.Load(ctx, path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	gotAlpha, err := doc.Resolve("updateItem", openapi.ResolveOptions{Example: "alpha"})
	if err != nil {
		t.Fatalf("Resolve(alpha) error = %v", err)
	}
	wantAlpha := core.Request{
		Name:   "updateItem",
		Method: "PUT",
		URL:    "https://api.example.com/items/10?mode=fast",
		Headers: map[string]string{
			"X-Shared":     "a2",
			"Content-Type": "application/json",
		},
		Body: map[string]any{"name": "alpha-v2"},
	}
	if !reflect.DeepEqual(gotAlpha, wantAlpha) {
		t.Fatalf("Resolve(alpha) =\n%#v\nwant:\n%#v", gotAlpha, wantAlpha)
	}

	gotBeta, err := doc.Resolve("updateItem", openapi.ResolveOptions{Example: "beta"})
	if err != nil {
		t.Fatalf("Resolve(beta) error = %v", err)
	}
	wantBeta := core.Request{
		Name:   "updateItem",
		Method: "PUT",
		URL:    "https://api.example.com/items/2?mode=relaxed",
		Headers: map[string]string{
			"X-Shared":     "b",
			"Content-Type": "application/json",
		},
		Body: map[string]any{"name": "beta-v1"},
	}
	if !reflect.DeepEqual(gotBeta, wantBeta) {
		t.Fatalf("Resolve(beta) =\n%#v\nwant:\n%#v", gotBeta, wantBeta)
	}
}

func TestAddOperationPreservesExistingOperationsAndCases(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "api.rio.yaml")

	err := openapi.Scaffold(ctx, path, openapi.ScaffoldSpec{
		Title:     "Users API",
		ServerURL: "https://api.example.com",
		Operation: openapi.OperationSpec{
			OperationID: "getUser",
			Method:      "GET",
			Path:        "/users/{id}",
		},
	})
	if err != nil {
		t.Fatalf("Scaffold() error = %v", err)
	}

	err = openapi.SaveCase(ctx, path, "getUser", openapi.CaseSpec{
		Name:   "admin",
		Params: map[string]string{"id": "1"},
	})
	if err != nil {
		t.Fatalf("SaveCase() error = %v", err)
	}

	err = openapi.AddOperation(ctx, path, openapi.OperationSpec{
		OperationID: "deleteUser",
		Method:      "DELETE",
		Path:        "/users/{id}",
		Headers:     map[string]string{"X-Confirm": "yes"},
	})
	if err != nil {
		t.Fatalf("AddOperation(DELETE /users/{id}) error = %v", err)
	}

	err = openapi.AddOperation(ctx, path, openapi.OperationSpec{
		OperationID: "listUsers",
		Method:      "GET",
		Path:        "/users",
	})
	if err != nil {
		t.Fatalf("AddOperation(GET /users) error = %v", err)
	}

	err = openapi.AddOperation(ctx, path, openapi.OperationSpec{
		Method: "GET",
		Path:   "/users",
	})
	if !errors.Is(err, openapi.ErrOperationExists) {
		t.Fatalf("duplicate AddOperation() error = %v, want ErrOperationExists", err)
	}

	doc, err := openapi.Load(ctx, path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(doc.Operations()) != 3 {
		t.Fatalf("len(Operations()) = %d, want 3", len(doc.Operations()))
	}

	reqAdmin, err := doc.Resolve("getUser", openapi.ResolveOptions{Example: "admin"})
	if err != nil {
		t.Fatalf("Resolve(getUser/admin) error = %v", err)
	}
	if reqAdmin.URL != "https://api.example.com/users/1" {
		t.Fatalf("reqAdmin.URL = %q, want https://api.example.com/users/1", reqAdmin.URL)
	}

	reqDel, err := doc.Resolve("deleteUser", openapi.ResolveOptions{Params: map[string]string{"id": "7"}})
	if err != nil {
		t.Fatalf("Resolve(deleteUser) error = %v", err)
	}
	if reqDel.Method != "DELETE" || reqDel.URL != "https://api.example.com/users/7" || reqDel.Headers["X-Confirm"] != "yes" {
		t.Fatalf("unexpected deleteUser request: %#v", reqDel)
	}

	reqList, err := doc.Resolve("listUsers", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve(listUsers) error = %v", err)
	}
	if reqList.Method != "GET" || reqList.URL != "https://api.example.com/users" {
		t.Fatalf("unexpected listUsers request: %#v", reqList)
	}
}

func TestRefusesUnownedDocumentWithoutModifyingBytes(t *testing.T) {
	ctx := context.Background()
	unownedContent := `openapi: 3.0.3
info:
  title: External Contract
  version: 1.0.0
servers:
  - url: https://api.example.com
paths:
  /pets:
    get:
      operationId: listPets
      responses:
        "200":
          description: OK
`
	path := filepath.Join(t.TempDir(), "external.yaml")
	if err := os.WriteFile(path, []byte(unownedContent), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	owned, err := openapi.IsOwned(ctx, path)
	if err != nil {
		t.Fatalf("IsOwned() error = %v", err)
	}
	if owned {
		t.Fatal("IsOwned() = true, want false")
	}

	assertUnownedErr := func(t *testing.T, opName string, err error) {
		t.Helper()
		if !errors.Is(err, openapi.ErrNotOwned) {
			t.Fatalf("%s error = %v, want ErrNotOwned", opName, err)
		}
		var notOwned *openapi.NotOwnedError
		if !errors.As(err, &notOwned) {
			t.Fatalf("%s error type = %T, want *NotOwnedError", opName, err)
		}
		gotBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("ReadFile() error = %v", readErr)
		}
		if string(gotBytes) != unownedContent {
			t.Fatalf("%s modified unowned file bytes", opName)
		}
	}

	assertUnownedErr(t, "SaveCase", openapi.SaveCase(ctx, path, "listPets", openapi.CaseSpec{
		Name:   "default",
		Params: map[string]string{"limit": "10"},
	}))

	assertUnownedErr(t, "AddOperation", openapi.AddOperation(ctx, path, openapi.OperationSpec{
		Method: "POST",
		Path:   "/pets",
	}))

	assertUnownedErr(t, "Scaffold", openapi.Scaffold(ctx, path, openapi.ScaffoldSpec{
		Title:     "Overwrite Attempt",
		ServerURL: "https://evil.example.com",
		Operation: openapi.OperationSpec{Method: "GET", Path: "/x"},
	}))
}

func TestCompanionPath(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "api/openapi.yaml", want: filepath.Join("api", "openapi.rio.yaml")},
		{input: "api/openapi.yml", want: filepath.Join("api", "openapi.rio.yaml")},
		{input: "api/swagger.json", want: filepath.Join("api", "swagger.rio.yaml")},
		{input: "petstore.v2.yaml", want: "petstore.v2.rio.yaml"},
		{input: "/tmp/specs/orders.json", want: filepath.Join("/tmp/specs", "orders.rio.yaml")},
		{input: "api/openapi", want: filepath.Join("api", "openapi.rio.yaml")},
		{input: "api/openapi.rio.yaml", want: filepath.Join("api", "openapi.rio.yaml")},
	}

	for _, tc := range tests {
		got := openapi.CompanionPath(tc.input)
		if got != tc.want {
			t.Errorf("CompanionPath(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestWriteContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	path := filepath.Join(t.TempDir(), "cancelled.yaml")

	if _, err := openapi.IsOwned(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("IsOwned() error = %v, want context.Canceled", err)
	}
	if err := openapi.Scaffold(ctx, path, openapi.ScaffoldSpec{
		Title:     "Test",
		Operation: openapi.OperationSpec{Method: "GET", Path: "/ping"},
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Scaffold() error = %v, want context.Canceled", err)
	}
	if err := openapi.AddOperation(ctx, path, openapi.OperationSpec{
		Method: "GET",
		Path:   "/ping",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("AddOperation() error = %v, want context.Canceled", err)
	}
	if err := openapi.SaveCase(ctx, path, "GET /ping", openapi.CaseSpec{
		Name: "c1",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveCase() error = %v, want context.Canceled", err)
	}
}

func TestSaveCaseByMethodPathAndErrors(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pets.json")

	err := openapi.Scaffold(ctx, path, openapi.ScaffoldSpec{
		Title:     "Pets API",
		ServerURL: "https://api.example.com",
		Operation: openapi.OperationSpec{
			Method: "GET",
			Path:   "/pets/{petId}",
		},
	})
	if err != nil {
		t.Fatalf("Scaffold() error = %v", err)
	}

	err = openapi.SaveCase(ctx, path, "GET /pets/{petId}", openapi.CaseSpec{
		Name:   "dog",
		Params: map[string]string{"petId": "99"},
	})
	if err != nil {
		t.Fatalf("SaveCase(by method+path) error = %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("expected valid JSON after SaveCase, got error: %v", err)
	}

	doc, err := openapi.Load(ctx, path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	req, err := doc.Resolve("GET /pets/{petId}", openapi.ResolveOptions{Example: "dog"})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if req.URL != "https://api.example.com/pets/99" {
		t.Fatalf("req.URL = %q, want https://api.example.com/pets/99", req.URL)
	}

	err = openapi.SaveCase(ctx, path, "GET /missing", openapi.CaseSpec{Name: "x"})
	if !errors.Is(err, openapi.ErrOperationNotFound) {
		t.Fatalf("SaveCase(missing op) error = %v, want ErrOperationNotFound", err)
	}

	if _, err := openapi.IsOwnedBytes([]byte(`{"hello":"world"}`), "plain.json"); !errors.Is(err, openapi.ErrNotOpenAPI) {
		t.Fatalf("IsOwnedBytes(non-openapi) error = %v, want ErrNotOpenAPI", err)
	}

	owned, err := openapi.IsOwnedBytes([]byte("openapi: 3.1.0\nx-rio-owned: false\npaths: {}\n"), "false.yaml")
	if err != nil {
		t.Fatalf("IsOwnedBytes(false) error = %v", err)
	}
	if owned {
		t.Fatal("IsOwnedBytes(x-rio-owned: false) = true, want false")
	}
}

package openapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
)

const openAPI3SampleYAML = `
openapi: "3.0.3"
info:
  title: Orders API
  version: "1.0.0"
servers:
  - url: https://api.example.com/v1/
  - url: https://staging.example.com/v1
components:
  examples:
    VipOrderID:
      value: ord-vip-99
  parameters:
    TenantHeader:
      name: X-Tenant-ID
      in: header
      required: true
      example: acme
paths:
  /orders/{orderId}:
    parameters:
      - $ref: "#/components/parameters/TenantHeader"
      - name: orderId
        in: path
        required: true
        examples:
          standard:
            value: ord-100
          vip:
            $ref: "#/components/examples/VipOrderID"
    get:
      operationId: getOrder
      summary: Fetch one order
      parameters:
        - name: expand
          in: query
          required: false
          examples:
            standard:
              value: items
            vip:
              value: items,customer
      responses:
        200:
          description: OK
    patch:
      operationId: updateOrder
      summary: Update an order
      requestBody:
        required: true
        content:
          application/json:
            examples:
              standard:
                value:
                  status: confirmed
                  priority: normal
              vip:
                value:
                  status: expedited
                  priority: high
      responses:
        200:
          description: Updated
`

const swagger2SampleJSON = `{
  "swagger": "2.0",
  "info": {"title": "Pets API", "version": "1.0"},
  "host": "pets.example.com",
  "basePath": "/api/v2/",
  "schemes": ["https", "http"],
  "consumes": ["application/json"],
  "paths": {
    "/pets/{petId}": {
      "put": {
        "operationId": "updatePet",
        "summary": "Update pet",
        "parameters": [
          {"name": "petId", "in": "path", "required": true, "type": "integer", "example": 42},
          {"name": "dryRun", "in": "query", "required": false, "type": "boolean", "default": false},
          {"name": "X-Api-Key", "in": "header", "required": true, "type": "string", "example": "secret-123"},
          {
            "name": "body",
            "in": "body",
            "required": true,
            "schema": {
              "type": "object",
              "properties": {
                "name": {"type": "string", "example": "Milo"}
              }
            }
          }
        ],
        "responses": {"200": {"description": "OK"}}
      }
    }
  }
}`

func TestListOperationsOpenAPI3YAML(t *testing.T) {
	doc, err := openapi.LoadBytes([]byte(openAPI3SampleYAML), "orders.yaml")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	ops := doc.Operations()
	if len(ops) != 2 {
		t.Fatalf("expected 2 operations, got %d", len(ops))
	}

	getOp := ops[0]
	if getOp.OperationID != "getOrder" || getOp.Method != "GET" || getOp.Path != "/orders/{orderId}" {
		t.Fatalf("unexpected getOp identity: %+v", getOp)
	}
	if getOp.Summary != "Fetch one order" {
		t.Fatalf("expected summary 'Fetch one order', got %q", getOp.Summary)
	}
	wantServers := []string{"https://api.example.com/v1", "https://staging.example.com/v1"}
	if !reflect.DeepEqual(getOp.Servers, wantServers) {
		t.Fatalf("servers mismatch: got %v want %v", getOp.Servers, wantServers)
	}
	wantExamples := []string{"standard", "vip"}
	if !reflect.DeepEqual(getOp.Examples, wantExamples) {
		t.Fatalf("examples mismatch: got %v want %v", getOp.Examples, wantExamples)
	}
	if len(getOp.Parameters) != 3 {
		t.Fatalf("expected 3 parameters, got %d: %+v", len(getOp.Parameters), getOp.Parameters)
	}

	if getOp.Parameters[0].Name != "X-Tenant-ID" || getOp.Parameters[0].In != openapi.ParamInHeader || !getOp.Parameters[0].Required || getOp.Parameters[0].Example != "acme" {
		t.Fatalf("unexpected header param: %+v", getOp.Parameters[0])
	}
	if getOp.Parameters[1].Name != "orderId" || getOp.Parameters[1].In != openapi.ParamInPath || !getOp.Parameters[1].Required || getOp.Parameters[1].Example != "ord-100" {
		t.Fatalf("unexpected path param: %+v", getOp.Parameters[1])
	}
	if getOp.Parameters[2].Name != "expand" || getOp.Parameters[2].In != openapi.ParamInQuery || getOp.Parameters[2].Required || getOp.Parameters[2].Example != "items" {
		t.Fatalf("unexpected query param: %+v", getOp.Parameters[2])
	}
}

func TestListAndResolveSwagger2JSON(t *testing.T) {
	doc, err := openapi.LoadBytes([]byte(swagger2SampleJSON), "pets.json")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	ops := doc.Operations()
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	wantServers := []string{"https://pets.example.com/api/v2", "http://pets.example.com/api/v2"}
	if !reflect.DeepEqual(ops[0].Servers, wantServers) {
		t.Fatalf("servers mismatch: got %v want %v", ops[0].Servers, wantServers)
	}

	req, err := doc.Resolve("PUT /pets/{petId}", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if req.Method != "PUT" {
		t.Fatalf("expected PUT, got %q", req.Method)
	}
	if req.URL != "https://pets.example.com/api/v2/pets/42?dryRun=false" {
		t.Fatalf("unexpected URL: %q", req.URL)
	}
	if req.Headers["X-Api-Key"] != "secret-123" || req.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected headers: %+v", req.Headers)
	}
	wantBody := map[string]any{"name": "Milo"}
	if !reflect.DeepEqual(req.Body, wantBody) {
		t.Fatalf("body mismatch: got %#v want %#v", req.Body, wantBody)
	}
}

func TestResolveByOperationIDAndMethodPathWithoutOverrides(t *testing.T) {
	doc, err := openapi.LoadBytes([]byte(openAPI3SampleYAML), "orders.yaml")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	reqByID, err := doc.Resolve("updateOrder", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve by operationId failed: %v", err)
	}
	reqByMethodPath, err := doc.Resolve("patch /orders/{orderId}", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve by METHOD /path failed: %v", err)
	}
	if !reflect.DeepEqual(reqByID, reqByMethodPath) {
		t.Fatalf("expected identical requests:\nbyID: %+v\nbyMP: %+v", reqByID, reqByMethodPath)
	}

	if reqByID.URL != "https://api.example.com/v1/orders/ord-100" {
		t.Fatalf("unexpected URL: %q", reqByID.URL)
	}
	if reqByID.Headers["X-Tenant-ID"] != "acme" || reqByID.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected headers: %+v", reqByID.Headers)
	}
	wantBody := map[string]any{"status": "confirmed", "priority": "normal"}
	if !reflect.DeepEqual(reqByID.Body, wantBody) {
		t.Fatalf("body mismatch: got %#v want %#v", reqByID.Body, wantBody)
	}
}

func TestResolveWithOverridesPreservesNonOverriddenValues(t *testing.T) {
	doc, err := openapi.LoadBytes([]byte(openAPI3SampleYAML), "orders.yaml")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	req, err := doc.Resolve("updateOrder", openapi.ResolveOptions{
		Server: "https://custom.local:8443/api/",
		Params: map[string]string{
			"orderId": "ord-custom/1",
			"source":  "cli",
		},
		Headers: map[string]string{
			"content-type":  "application/merge-patch+json",
			"Authorization": "Bearer tok",
		},
		Body: map[string]any{"status": "cancelled"},
	})
	if err != nil {
		t.Fatalf("Resolve with overrides failed: %v", err)
	}

	if req.URL != "https://custom.local:8443/api/orders/ord-custom%2F1?source=cli" {
		t.Fatalf("unexpected URL: %q", req.URL)
	}
	if req.Headers["X-Tenant-ID"] != "acme" {
		t.Fatalf("expected non-overridden X-Tenant-ID header to remain, got %+v", req.Headers)
	}
	if req.Headers["Authorization"] != "Bearer tok" {
		t.Fatalf("expected Authorization override, got %+v", req.Headers)
	}
	if req.Headers["content-type"] != "application/merge-patch+json" || req.Headers["Content-Type"] != "" {
		t.Fatalf("expected case-insensitive Content-Type replacement, got %+v", req.Headers)
	}
	wantBody := map[string]any{"status": "cancelled"}
	if !reflect.DeepEqual(req.Body, wantBody) {
		t.Fatalf("body mismatch: got %#v want %#v", req.Body, wantBody)
	}
}

func TestResolveNamedExampleSelectionAndNotFound(t *testing.T) {
	doc, err := openapi.LoadBytes([]byte(openAPI3SampleYAML), "orders.yaml")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	req, err := doc.Resolve("updateOrder", openapi.ResolveOptions{Example: "vip"})
	if err != nil {
		t.Fatalf("Resolve with named example failed: %v", err)
	}
	if req.URL != "https://api.example.com/v1/orders/ord-vip-99" {
		t.Fatalf("expected vip path param, got URL %q", req.URL)
	}
	wantBody := map[string]any{"status": "expedited", "priority": "high"}
	if !reflect.DeepEqual(req.Body, wantBody) {
		t.Fatalf("expected vip body: got %#v want %#v", req.Body, wantBody)
	}

	getReq, err := doc.Resolve("getOrder", openapi.ResolveOptions{Example: "vip"})
	if err != nil {
		t.Fatalf("Resolve getOrder vip failed: %v", err)
	}
	if getReq.URL != "https://api.example.com/v1/orders/ord-vip-99?expand=items%2Ccustomer" {
		t.Fatalf("expected vip query param, got URL %q", getReq.URL)
	}

	_, err = doc.Resolve("updateOrder", openapi.ResolveOptions{Example: "missing"})
	if err == nil {
		t.Fatalf("expected error for unknown named example")
	}
	if !errors.Is(err, openapi.ErrExampleNotFound) {
		t.Fatalf("expected ErrExampleNotFound, got %v", err)
	}
	var exErr *openapi.ExampleNotFoundError
	if !errors.As(err, &exErr) {
		t.Fatalf("expected *ExampleNotFoundError, got %T", err)
	}
	if !reflect.DeepEqual(exErr.Available, []string{"standard", "vip"}) {
		t.Fatalf("unexpected available examples: %v", exErr.Available)
	}
	if !strings.Contains(err.Error(), "standard") || !strings.Contains(err.Error(), "vip") {
		t.Fatalf("expected error message to list available examples, got %q", err.Error())
	}
}

func TestResolveMissingRequiredPathParameterFails(t *testing.T) {
	spec := `
openapi: "3.0.3"
servers:
  - url: https://api.example.com
paths:
  /users/{userId}:
    get:
      operationId: getUser
      parameters:
        - name: userId
          in: path
          required: true
          schema:
            type: string
      responses:
        200:
          description: OK
`
	doc, err := openapi.LoadBytes([]byte(spec), "users.yaml")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	req, err := doc.Resolve("getUser", openapi.ResolveOptions{})
	if err == nil {
		t.Fatalf("expected error for missing required path parameter, got request %+v", req)
	}
	if !errors.Is(err, openapi.ErrMissingParameter) {
		t.Fatalf("expected ErrMissingParameter, got %v", err)
	}
	var paramErr *openapi.MissingParameterError
	if !errors.As(err, &paramErr) {
		t.Fatalf("expected *MissingParameterError, got %T", err)
	}
	if paramErr.Parameter != "userId" || paramErr.Location != openapi.ParamInPath {
		t.Fatalf("unexpected MissingParameterError: %+v", paramErr)
	}
	if !strings.Contains(err.Error(), "userId") {
		t.Fatalf("expected error message to name parameter userId, got %q", err.Error())
	}
	if req.URL != "" || req.Method != "" {
		t.Fatalf("expected zero core.Request on error, got %+v", req)
	}

	okReq, err := doc.Resolve("getUser", openapi.ResolveOptions{Params: map[string]string{"userId": "u-7"}})
	if err != nil {
		t.Fatalf("expected override to satisfy required path param, got %v", err)
	}
	if okReq.URL != "https://api.example.com/users/u-7" {
		t.Fatalf("unexpected URL: %q", okReq.URL)
	}
}

func TestResolveMissingOrRelativeServerURLFails(t *testing.T) {
	cases := []struct {
		name string
		spec string
	}{
		{
			name: "no servers in openapi 3",
			spec: "openapi: \"3.0.3\"\npaths:\n  /ping:\n    get:\n      operationId: ping\n      responses:\n        200:\n          description: OK\n",
		},
		{
			name: "only relative server in openapi 3",
			spec: "openapi: \"3.0.3\"\nservers:\n  - url: /api/v1\npaths:\n  /ping:\n    get:\n      operationId: ping\n      responses:\n        200:\n          description: OK\n",
		},
		{
			name: "swagger 2 with only basePath and no host",
			spec: "swagger: \"2.0\"\nbasePath: /v1\npaths:\n  /ping:\n    get:\n      operationId: ping\n      responses:\n        200:\n          description: OK\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := openapi.LoadBytes([]byte(tc.spec), "test.yaml")
			if err != nil {
				t.Fatalf("LoadBytes failed: %v", err)
			}

			_, err = doc.Resolve("ping", openapi.ResolveOptions{})
			if err == nil {
				t.Fatalf("expected MissingServerURLError")
			}
			if !errors.Is(err, openapi.ErrMissingServerURL) {
				t.Fatalf("expected ErrMissingServerURL, got %v", err)
			}
			var srvErr *openapi.MissingServerURLError
			if !errors.As(err, &srvErr) {
				t.Fatalf("expected *MissingServerURLError, got %T", err)
			}
			if !strings.Contains(strings.ToLower(err.Error()), "server url is required") {
				t.Fatalf("expected error message to say server URL is required, got %q", err.Error())
			}

			req, err := doc.Resolve("ping", openapi.ResolveOptions{Server: "https://override.example.com"})
			if err != nil {
				t.Fatalf("expected server override to succeed, got %v", err)
			}
			if req.URL != "https://override.example.com/ping" {
				t.Fatalf("unexpected URL: %q", req.URL)
			}
		})
	}
}

func TestTypedErrorsNotOpenAPIVsOperationNotFound(t *testing.T) {
	oldRioSpec := `{"name": "list-users", "method": "GET", "url": "https://api.example.com/users"}`
	_, err := openapi.LoadBytes([]byte(oldRioSpec), "users.json")
	if err == nil {
		t.Fatalf("expected error for old rio JSON spec")
	}
	if !errors.Is(err, openapi.ErrNotOpenAPI) {
		t.Fatalf("expected ErrNotOpenAPI, got %v", err)
	}
	if errors.Is(err, openapi.ErrOperationNotFound) {
		t.Fatalf("NotOpenAPI error must not match ErrOperationNotFound")
	}
	var notDocErr *openapi.NotOpenAPIError
	if !errors.As(err, &notDocErr) {
		t.Fatalf("expected *NotOpenAPIError, got %T", err)
	}

	doc, err := openapi.LoadBytes([]byte(openAPI3SampleYAML), "orders.yaml")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}
	_, err = doc.Resolve("doesNotExist", openapi.ResolveOptions{})
	if err == nil {
		t.Fatalf("expected error for unknown operation selector")
	}
	if !errors.Is(err, openapi.ErrOperationNotFound) {
		t.Fatalf("expected ErrOperationNotFound, got %v", err)
	}
	if errors.Is(err, openapi.ErrNotOpenAPI) {
		t.Fatalf("OperationNotFound error must not match ErrNotOpenAPI")
	}
	var opErr *openapi.OperationNotFoundError
	if !errors.As(err, &opErr) {
		t.Fatalf("expected *OperationNotFoundError, got %T", err)
	}
	if opErr.Selector != "doesNotExist" {
		t.Fatalf("expected selector doesNotExist, got %q", opErr.Selector)
	}
}

func TestLoadFromFileAndContextCancellation(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "api.yaml")
	if err := os.WriteFile(specPath, []byte(openAPI3SampleYAML), 0o600); err != nil {
		t.Fatalf("write temp spec: %v", err)
	}

	doc, err := openapi.Load(context.Background(), specPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(doc.Operations()) != 2 {
		t.Fatalf("expected 2 operations, got %d", len(doc.Operations()))
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = openapi.Load(ctx, specPath)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestResolvedRequestExecutesAgainstHTTPTestServer(t *testing.T) {
	var gotMethod, gotPath, gotTenant, gotContentType string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.RequestURI()
		gotTenant = r.Header.Get("X-Tenant-ID")
		gotContentType = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	doc, err := openapi.LoadBytes([]byte(openAPI3SampleYAML), "orders.yaml")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}

	req, err := doc.Resolve("updateOrder", openapi.ResolveOptions{
		Server:  srv.URL,
		Example: "vip",
	})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	exec := core.NewHTTPExecutor(0)
	resp, err := exec.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	if gotMethod != "PATCH" || gotPath != "/orders/ord-vip-99" {
		t.Fatalf("unexpected request line: %s %s", gotMethod, gotPath)
	}
	if gotTenant != "acme" || gotContentType != "application/json" {
		t.Fatalf("unexpected headers: tenant=%q ct=%q", gotTenant, gotContentType)
	}
	wantBody := map[string]any{"status": "expedited", "priority": "high"}
	if !reflect.DeepEqual(gotBody, wantBody) {
		t.Fatalf("received body mismatch: got %#v want %#v", gotBody, wantBody)
	}
}

func TestOpenAPI31ServerVariablesAndOperationServers(t *testing.T) {
	spec := `{
		"openapi": "3.1.0",
		"servers": [
			{
				"url": "https://{env}.example.com/v1",
				"variables": {
					"env": {"default": "api"}
				}
			}
		],
		"paths": {
			"/items": {
				"get": {
					"operationId": "listItems",
					"servers": [{"url": "https://override.example.com/v2/"}],
					"parameters": [
						{
							"name": "tag",
							"in": "query",
							"schema": {"type": "string", "examples": ["featured"]}
						}
					],
					"responses": {"200": {"description": "OK"}}
				}
			}
		}
	}`

	doc, err := openapi.LoadBytes([]byte(spec), "items.json")
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}
	if !reflect.DeepEqual(doc.Servers, []string{"https://api.example.com/v1"}) {
		t.Fatalf("expected expanded doc server, got %v", doc.Servers)
	}

	req, err := doc.Resolve("listItems", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if req.URL != "https://override.example.com/v2/items?tag=featured" {
		t.Fatalf("unexpected URL: %q", req.URL)
	}
}

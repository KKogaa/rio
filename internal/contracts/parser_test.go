package contracts_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/contracts"
)

func TestParseSpecBytesOpenAPI3YAML(t *testing.T) {
	spec := `
openapi: "3.0.3"
info:
  title: Users API
  version: "1.0.0"
servers:
  - url: https://api.example.com/v1/
components:
  parameters:
    TenantHeader:
      name: X-Tenant-ID
      in: header
      required: true
      schema:
        type: string
        example: acme
  schemas:
    CreateUser:
      type: object
      properties:
        email:
          type: string
          format: email
        role:
          type: string
          enum: [admin, member]
        age:
          type: integer
          default: 21
paths:
  /users:
    parameters:
      - $ref: "#/components/parameters/TenantHeader"
    get:
      summary: List users
      operationId: listUsers
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
            example: 25
        - name: active
          in: query
          schema:
            type: boolean
            default: true
      responses:
        200:
          description: OK
    post:
      summary: Create user
      operationId: createUser
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/CreateUser"
      responses:
        201:
          description: Created
`

	endpoints, err := contracts.ParseSpecBytes([]byte(spec), "api/openapi.yaml")
	if err != nil {
		t.Fatalf("ParseSpecBytes returned error: %v", err)
	}
	if len(endpoints) != 2 {
		t.Fatalf("expected 2 endpoints, got %d", len(endpoints))
	}

	getEp := endpoints[0]
	if getEp.Method != "GET" || getEp.Path != "/users?active=true&limit=25" {
		t.Fatalf("unexpected GET endpoint: %+v", getEp)
	}
	if getEp.BaseURL != "https://api.example.com/v1" {
		t.Fatalf("expected trimmed base URL, got %q", getEp.BaseURL)
	}
	if getEp.Summary != "List users" || getEp.OperationID != "listUsers" {
		t.Fatalf("unexpected metadata: %+v", getEp)
	}
	if getEp.Headers["X-Tenant-ID"] != "acme" {
		t.Fatalf("expected X-Tenant-ID header from path ref, got %+v", getEp.Headers)
	}
	if getEp.Source != contracts.SourceOpenAPI || getEp.SourceRef != "api/openapi.yaml" {
		t.Fatalf("unexpected source fields: %+v", getEp)
	}

	postEp := endpoints[1]
	if postEp.Method != "POST" || postEp.Path != "/users" {
		t.Fatalf("unexpected POST endpoint: %+v", postEp)
	}
	if postEp.Headers["Content-Type"] != "application/json" || postEp.Headers["X-Tenant-ID"] != "acme" {
		t.Fatalf("unexpected POST headers: %+v", postEp.Headers)
	}
	wantBody := map[string]any{
		"age":   21,
		"email": "user@example.com",
		"role":  "admin",
	}
	if !reflect.DeepEqual(postEp.BodySample, wantBody) {
		t.Fatalf("body sample mismatch:\ngot:  %#v\nwant: %#v", postEp.BodySample, wantBody)
	}
}

func TestParseSpecBytesOpenAPI31JSON(t *testing.T) {
	spec := `{
  "openapi": "3.1.0",
  "info": {"title": "Orders API", "version": "1.0.0"},
  "servers": [{"url": "https://orders.example.com"}],
  "components": {
    "schemas": {
      "BaseOrder": {
        "type": "object",
        "properties": {
          "id": {"type": ["string", "null"], "format": "uuid"}
        }
      },
      "OrderInput": {
        "allOf": [
          {"$ref": "#/components/schemas/BaseOrder"},
          {
            "type": "object",
            "properties": {
              "tags": {"type": "array", "items": {"type": "string", "examples": ["urgent"]}}
            }
          }
        ]
      }
    }
  },
  "paths": {
    "/orders": {
      "post": {
        "summary": "Submit order",
        "requestBody": {
          "content": {
            "application/json": {
              "schema": {"$ref": "#/components/schemas/OrderInput"}
            }
          }
        }
      }
    }
  }
}`

	endpoints, err := contracts.ParseSpecBytes([]byte(spec), "orders.openapi.json")
	if err != nil {
		t.Fatalf("ParseSpecBytes returned error: %v", err)
	}
	if len(endpoints) != 1 {
		t.Fatalf("expected 1 endpoint, got %d", len(endpoints))
	}

	ep := endpoints[0]
	wantBody := map[string]any{
		"id":   "00000000-0000-0000-0000-000000000000",
		"tags": []any{"urgent"},
	}
	if !reflect.DeepEqual(ep.BodySample, wantBody) {
		t.Fatalf("body sample mismatch:\ngot:  %#v\nwant: %#v", ep.BodySample, wantBody)
	}
}

func TestParseSpecBytesSwagger2YAMLAndJSON(t *testing.T) {
	spec := `
swagger: "2.0"
info:
  title: Petstore
  version: "1.0.0"
host: petstore.example.com
basePath: /api/v2
schemes:
  - http
consumes:
  - application/json
definitions:
  Pet:
    type: object
    properties:
      name:
        type: string
        example: doggie
      status:
        type: string
        enum: [available, sold]
paths:
  /pets/{petId}:
    get:
      summary: Get pet by ID
      operationId: getPetById
      parameters:
        - name: petId
          in: path
          required: true
          type: string
        - name: X-API-Key
          in: header
          type: string
          default: secret
    put:
      summary: Update pet
      parameters:
        - name: body
          in: body
          schema:
            $ref: "#/definitions/Pet"
`

	endpoints, err := contracts.ParseSpecBytes([]byte(spec), "swagger.yaml")
	if err != nil {
		t.Fatalf("ParseSpecBytes returned error: %v", err)
	}
	if len(endpoints) != 2 {
		t.Fatalf("expected 2 endpoints, got %d", len(endpoints))
	}

	getEp := endpoints[0]
	if getEp.Method != "GET" || getEp.Path != "/pets/{petId}" {
		t.Fatalf("unexpected GET endpoint: %+v", getEp)
	}
	if getEp.BaseURL != "http://petstore.example.com/api/v2" {
		t.Fatalf("unexpected Swagger 2.0 baseURL: %q", getEp.BaseURL)
	}
	if getEp.Headers["X-API-Key"] != "secret" {
		t.Fatalf("unexpected headers: %+v", getEp.Headers)
	}

	putEp := endpoints[1]
	if putEp.Method != "PUT" || putEp.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected PUT endpoint: %+v", putEp)
	}
	wantBody := map[string]any{
		"name":   "doggie",
		"status": "available",
	}
	if !reflect.DeepEqual(putEp.BodySample, wantBody) {
		t.Fatalf("body sample mismatch:\ngot:  %#v\nwant: %#v", putEp.BodySample, wantBody)
	}
}

func TestParseSpecBytesCyclicSchemaDoesNotLoop(t *testing.T) {
	spec := `
openapi: "3.0.0"
components:
  schemas:
    Node:
      type: object
      properties:
        name:
          type: string
        next:
          $ref: "#/components/schemas/Node"
paths:
  /nodes:
    post:
      requestBody:
        content:
          application/json:
            schema:
              $ref: "#/components/schemas/Node"
`
	endpoints, err := contracts.ParseSpecBytes([]byte(spec), "cyclic.yaml")
	if err != nil {
		t.Fatalf("ParseSpecBytes returned error: %v", err)
	}
	if len(endpoints) != 1 {
		t.Fatalf("expected 1 endpoint, got %d", len(endpoints))
	}
	body, ok := endpoints[0].BodySample.(map[string]any)
	if !ok || body["name"] != "string" {
		t.Fatalf("unexpected cyclic body sample: %#v", endpoints[0].BodySample)
	}
}

func TestParseSpecBytesIgnoresNonContractFiles(t *testing.T) {
	cases := []struct {
		name   string
		source string
		data   string
	}{
		{
			name:   "package json",
			source: "package.json",
			data:   `{"name": "demo", "dependencies": {"swagger-ui": "^5.0.0"}}`,
		},
		{
			name:   "github workflow",
			source: ".github/workflows/ci.yml",
			data:   "name: CI\non: [push]\njobs:\n  test:\n    runs-on: ubuntu-latest\n",
		},
		{
			name:   "rio request spec",
			source: "examples/get_users.json",
			data:   `{"name": "Get Users", "method": "GET", "url": "https://example.com/users"}`,
		},
		{
			name:   "json array",
			source: "data.json",
			data:   `[1, 2, 3]`,
		},
		{
			name:   "empty file",
			source: "empty.yaml",
			data:   "   \n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := contracts.ParseSpecBytes([]byte(tc.data), tc.source)
			if !errors.Is(err, contracts.ErrNotContract) {
				t.Fatalf("expected ErrNotContract for %s, got %v", tc.source, err)
			}
		})
	}
}

func TestParseSpecBytesMalformedContractReturnsParseError(t *testing.T) {
	cases := []struct {
		name   string
		source string
		data   string
	}{
		{
			name:   "invalid yaml syntax in openapi file",
			source: "broken/openapi.yaml",
			data:   "openapi: 3.0.0\npaths:\n  /users: [unclosed",
		},
		{
			name:   "invalid json syntax in swagger file",
			source: "api/swagger.json",
			data:   `{"swagger": "2.0", "paths": {`,
		},
		{
			name:   "unsupported openapi version",
			source: "old.yaml",
			data:   "openapi: \"2.0.0\"\npaths: {}\n",
		},
		{
			name:   "invalid paths type",
			source: "bad-paths.yaml",
			data:   "openapi: \"3.0.0\"\npaths: [1, 2, 3]\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := contracts.ParseSpecBytes([]byte(tc.data), tc.source)
			if err == nil {
				t.Fatalf("expected error for %s", tc.source)
			}
			if errors.Is(err, contracts.ErrNotContract) {
				t.Fatalf("expected ParseError, got ErrNotContract")
			}
			var parseErr *contracts.ParseError
			if !errors.As(err, &parseErr) {
				t.Fatalf("expected *ParseError, got %T: %v", err, err)
			}
			if !strings.Contains(err.Error(), tc.source) {
				t.Fatalf("expected error to reference %q, got %q", tc.source, err.Error())
			}
		})
	}
}

func TestDecodeSpecBytesAndHelpers(t *testing.T) {
	spec := `
openapi: "3.0.3"
components:
  schemas:
    Item:
      type: object
      properties:
        id:
          type: integer
          example: 7
        name:
          type: string
          default: widget
paths:
  /items:
    get:
      responses:
        200:
          description: OK
`
	raw, err := contracts.DecodeSpecBytes([]byte(spec), "items.yaml")
	if err != nil {
		t.Fatalf("DecodeSpecBytes failed: %v", err)
	}
	if raw.Version != contracts.SpecVersionOpenAPI3 {
		t.Fatalf("expected openapi3 version, got %q", raw.Version)
	}
	if raw.Source != "items.yaml" {
		t.Fatalf("expected source items.yaml, got %q", raw.Source)
	}

	resolved, err := raw.ResolveRef(map[string]any{"$ref": "#/components/schemas/Item"})
	if err != nil {
		t.Fatalf("ResolveRef failed: %v", err)
	}
	if resolved["type"] != "object" {
		t.Fatalf("expected object schema, got %#v", resolved)
	}

	sample := raw.SynthesizeSchema(map[string]any{"$ref": "#/components/schemas/Item"})
	wantSample := map[string]any{"id": 7, "name": "widget"}
	if !reflect.DeepEqual(sample, wantSample) {
		t.Fatalf("SynthesizeSchema mismatch: got %#v want %#v", sample, wantSample)
	}

	if got := contracts.FormatScalar(42); got != "42" {
		t.Fatalf("FormatScalar(42) = %q, want 42", got)
	}
	if got := contracts.FormatScalar(true); got != "true" {
		t.Fatalf("FormatScalar(true) = %q, want true", got)
	}
}

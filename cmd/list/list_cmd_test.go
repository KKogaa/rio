package list_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/list"
	"github.com/KKogaa/rio/internal/cli"
)

const usersOpenAPIYAML = `openapi: 3.0.3
info:
  title: Users
  version: "1.0"
servers:
  - url: http://localhost:8080
paths:
  /users:
    post:
      operationId: createUser
      summary: Create a user
      requestBody:
        content:
          application/json:
            examples:
              admin:
                value:
                  name: Ada
              guest:
                value:
                  name: Guest
      responses:
        "201":
          description: Created
  /health:
    get:
      summary: Health check
      responses:
        "200":
          description: OK
`

const petsSwaggerJSON = `{
  "swagger": "2.0",
  "info": {"title": "Pets", "version": "1.0"},
  "host": "localhost:8080",
  "schemes": ["http"],
  "paths": {
    "/pets/{id}": {
      "get": {
        "operationId": "getPet",
        "summary": "Get pet",
        "parameters": [
          {"name": "id", "in": "path", "required": true, "type": "string", "x-example": "1"}
        ],
        "responses": {"200": {"description": "OK"}}
      }
    }
  }
}`

func TestListJSONIncludesOpenAPIOperationsAndSkipsInvalid(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "api.yaml"), usersOpenAPIYAML)
	writeFile(t, filepath.Join(dir, "nested", "pets.json"), petsSwaggerJSON)
	writeFile(t, filepath.Join(dir, "package.json"), `{"name":"not-an-openapi-doc"}`)
	writeFile(t, filepath.Join(dir, "legacy.json"), `{"name":"Old","method":"GET","url":"http://localhost:8080"}`)
	writeFile(t, filepath.Join(dir, "nested", "broken.yml"), `openapi: [bad`)

	cmd := list.NewCommand(list.Options{WorkDir: dir})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	raw := out.String()
	if strings.Contains(raw, "\x1b") {
		t.Fatalf("expected zero ANSI escape sequences, got %q", raw)
	}

	var got []cli.OperationSummary
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\noutput: %s", err, raw)
	}

	if len(got) != 3 {
		t.Fatalf("expected 3 operations, got %d: %+v", len(got), got)
	}

	if got[0].Document != "api.yaml" || got[0].OperationID != "" || got[0].Method != "GET" || got[0].Path != "/health" || got[0].Summary != "Health check" {
		t.Fatalf("unexpected first operation: %+v", got[0])
	}
	if got[1].Document != "api.yaml" || got[1].OperationID != "createUser" || got[1].Method != "POST" || got[1].Path != "/users" || got[1].Summary != "Create a user" {
		t.Fatalf("unexpected second operation: %+v", got[1])
	}
	if !slices.Equal(got[1].Examples, []string{"admin", "guest"}) {
		t.Fatalf("expected examples [admin guest], got %v", got[1].Examples)
	}
	if got[2].Document != "nested/pets.json" || got[2].OperationID != "getPet" || got[2].Method != "GET" || got[2].Path != "/pets/{id}" || got[2].Summary != "Get pet" {
		t.Fatalf("unexpected third operation: %+v", got[2])
	}
}

func TestListJSONEmptyDirOutputsEmptyArray(t *testing.T) {
	dir := t.TempDir()
	cmd := list.NewCommand(list.Options{WorkDir: dir})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	if strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("expected [], got %q", out.String())
	}
}

func TestListNonTTYDisablesANSIWithoutJSON(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "api.yml"), usersOpenAPIYAML)

	cmd := list.NewCommand(list.Options{WorkDir: dir})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	rendered := out.String()
	if strings.Contains(rendered, "\x1b") {
		t.Fatalf("expected no ANSI escape sequences on non-TTY, got %q", rendered)
	}
	for _, want := range []string{"api.yml", "createUser", "POST", "/users", "admin, guest"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected %q in output, got %q", want, rendered)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/fatih/color"
)

const sampleOpenAPIYAML = `openapi: 3.0.3
info:
  title: Users API
  version: "1.0"
servers:
  - url: https://api.example.com
paths:
  /users/{id}:
    get:
      operationId: getUser
      summary: Fetch one user
      parameters:
        - name: id
          in: path
          required: true
          examples:
            ada:
              value: "42"
            grace:
              value: "7"
      responses:
        "200":
          description: OK
`

const sampleSwaggerJSON = `{
  "swagger": "2.0",
  "info": {"title": "Pets", "version": "1.0"},
  "host": "pets.example.com",
  "schemes": ["https"],
  "paths": {
    "/pets": {
      "get": {
        "operationId": "listPets",
        "summary": "List pets",
        "responses": {"200": {"description": "OK"}}
      }
    }
  }
}`

func TestDiscoverOperationsWalksNestedOpenAPIAndSkipsInvalid(t *testing.T) {
	dir := t.TempDir()

	writeFile(t, filepath.Join(dir, "api.yaml"), sampleOpenAPIYAML)
	writeFile(t, filepath.Join(dir, "nested", "pets.json"), sampleSwaggerJSON)
	writeFile(t, filepath.Join(dir, "nested", "broken.yml"), "openapi: [not valid")
	writeFile(t, filepath.Join(dir, "nested", "package.json"), `{"name":"pkg","version":"1.0.0"}`)
	writeFile(t, filepath.Join(dir, "nested", "legacy.json"), `{"name":"Old","method":"GET","url":"http://localhost/old"}`)
	writeFile(t, filepath.Join(dir, "notes.txt"), "not openapi")
	writeFile(t, filepath.Join(dir, "node_modules", "ignored.yaml"), sampleOpenAPIYAML)
	writeFile(t, filepath.Join(dir, ".git", "ignored.yaml"), sampleOpenAPIYAML)

	ops, err := cli.DiscoverOperations(context.Background(), dir)
	if err != nil {
		t.Fatalf("DiscoverOperations returned error: %v", err)
	}

	if len(ops) != 2 {
		t.Fatalf("expected 2 operations, got %d: %+v", len(ops), ops)
	}

	if ops[0].Document != "api.yaml" || ops[0].OperationID != "getUser" || ops[0].Method != "GET" || ops[0].Path != "/users/{id}" || ops[0].Summary != "Fetch one user" {
		t.Fatalf("unexpected first operation: %+v", ops[0])
	}
	if !slices.Equal(ops[0].Examples, []string{"ada", "grace"}) {
		t.Fatalf("expected examples [ada grace], got %v", ops[0].Examples)
	}

	if ops[1].Document != "nested/pets.json" || ops[1].OperationID != "listPets" || ops[1].Method != "GET" || ops[1].Path != "/pets" {
		t.Fatalf("unexpected second operation: %+v", ops[1])
	}
}

func TestDiscoverOperationsRespectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := cli.DiscoverOperations(ctx, t.TempDir())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestLoadDocumentOpenAPIAndLegacyDetection(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "api", "users.yaml"), sampleOpenAPIYAML)
	writeFile(t, filepath.Join(dir, "legacy.json"), `{"name":"Create User","method":"POST","url":"http://localhost/users"}`)
	writeFile(t, filepath.Join(dir, "other.json"), `{"hello":"world"}`)

	doc, rel, err := cli.LoadDocument(context.Background(), dir, filepath.Join("api", "users.yaml"))
	if err != nil {
		t.Fatalf("LoadDocument failed: %v", err)
	}
	if rel != "api/users.yaml" {
		t.Fatalf("expected rel path api/users.yaml, got %q", rel)
	}
	if len(doc.Operations()) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(doc.Operations()))
	}

	_, _, err = cli.LoadDocument(context.Background(), dir, "legacy.json")
	if !errors.Is(err, cli.ErrLegacySpecFormat) {
		t.Fatalf("expected ErrLegacySpecFormat, got %v", err)
	}
	if !strings.Contains(err.Error(), "rio convert") {
		t.Fatalf("expected legacy error to mention rio convert, got %q", err.Error())
	}

	_, _, err = cli.LoadDocument(context.Background(), dir, "other.json")
	if !errors.Is(err, openapi.ErrNotOpenAPI) {
		t.Fatalf("expected ErrNotOpenAPI, got %v", err)
	}

	_, _, err = cli.LoadDocument(context.Background(), dir, "missing.yaml")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestCommandErrorJSONAndPlainFormatting(t *testing.T) {
	plain := cli.NewCommandError(false, cli.ErrKindOperationNotFound, "operation not found: foo", openapi.ErrOperationNotFound)
	if plain.Error() != "operation not found: foo" {
		t.Fatalf("unexpected plain error: %q", plain.Error())
	}

	jsonErr := &cli.CommandError{
		JSONMode: true,
		Detail: cli.ErrorDetail{
			Kind:      cli.ErrKindOperationNotFound,
			Message:   "operation not found: foo",
			Target:    "foo",
			Available: []string{"getUser", "createUser"},
		},
		Err: openapi.ErrOperationNotFound,
	}
	var payload cli.ErrorPayload
	if err := json.Unmarshal([]byte(jsonErr.Error()), &payload); err != nil {
		t.Fatalf("expected valid json error, got %q: %v", jsonErr.Error(), err)
	}
	if payload.Error.Kind != cli.ErrKindOperationNotFound || !slices.Equal(payload.Error.Available, []string{"getUser", "createUser"}) {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

func TestColorAndPrettyJSONDisableANSIWhenNonTTY(t *testing.T) {
	var buf bytes.Buffer
	if cli.IsTTY(&buf) {
		t.Fatal("expected bytes.Buffer not to be a TTY")
	}

	c := cli.NewColor(false, color.FgGreen)
	rendered := c.Sprint("hello")
	if strings.Contains(rendered, "\x1b") {
		t.Fatalf("expected no ANSI codes when color disabled, got %q", rendered)
	}

	if err := cli.WritePrettyJSON(&buf, map[string]string{"k": "v"}, false); err != nil {
		t.Fatalf("WritePrettyJSON failed: %v", err)
	}
	if strings.Contains(buf.String(), "\x1b") {
		t.Fatalf("expected no ANSI codes in pretty json when color disabled, got %q", buf.String())
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

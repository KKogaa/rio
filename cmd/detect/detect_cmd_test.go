package detect_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/detect"
	"github.com/KKogaa/rio/internal/contracts"
)

func writeFile(t *testing.T, root, relPath, content string) string {
	t.Helper()
	full := filepath.Join(root, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestDetectCmdFilesJSONMultipleSpecsAndSkipsIgnored(t *testing.T) {
	dir := t.TempDir()

	writeFile(t, dir, "openapi.yaml", `
openapi: "3.0.3"
servers:
  - url: https://api.example.com
paths:
  /users:
    post:
      summary: Create user
      parameters:
        - name: X-Trace-ID
          in: header
          schema:
            type: string
            example: trace-1
        - name: dryRun
          in: query
          schema:
            type: boolean
            default: false
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                name:
                  type: string
                  example: Ada
`)
	writeFile(t, dir, "docs/legacy/swagger.json", `{
  "swagger": "2.0",
  "host": "legacy.example.com",
  "basePath": "/v1",
  "paths": {
    "/status": {
      "get": {
        "summary": "Legacy status"
      }
    }
  }
}`)
	writeFile(t, dir, ".git/openapi.yaml", "openapi: \"3.0.0\"\npaths:\n  /git:\n    get: {}\n")
	writeFile(t, dir, "node_modules/lib/openapi.yaml", "openapi: \"3.0.0\"\npaths:\n  /nm:\n    get: {}\n")
	writeFile(t, dir, "vendor/dep/swagger.json", `{"swagger":"2.0","paths":{"/v":{"get":{}}}}`)
	writeFile(t, dir, "package.json", `{"name":"app","version":"1.0.0"}`)
	writeFile(t, dir, ".github/workflows/ci.yml", "name: CI\non: [push]\n")
	writeFile(t, dir, "examples/get_users.json", `{"name":"Get Users","method":"GET","url":"https://api.example.com/users"}`)

	cmd := detect.NewCommand(detect.Options{WorkDir: dir})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--source", "files", "--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	var result contracts.DetectResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON output: %v\nraw: %s", err, stdout.String())
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("expected 0 warnings, got %+v", result.Warnings)
	}
	if len(result.Endpoints) != 2 {
		t.Fatalf("expected 2 endpoints, got %d: %+v", len(result.Endpoints), result.Endpoints)
	}

	byRef := map[string]contracts.Endpoint{}
	for _, ep := range result.Endpoints {
		byRef[ep.SourceRef] = ep
	}

	usersEp, ok := byRef["openapi.yaml"]
	if !ok {
		t.Fatalf("missing endpoint from openapi.yaml: %+v", result.Endpoints)
	}
	if usersEp.Method != "POST" || usersEp.Path != "/users?dryRun=false" || usersEp.Summary != "Create user" {
		t.Fatalf("unexpected users endpoint: %+v", usersEp)
	}
	if usersEp.Headers["X-Trace-ID"] != "trace-1" || usersEp.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected headers: %+v", usersEp.Headers)
	}

	statusEp, ok := byRef["docs/legacy/swagger.json"]
	if !ok {
		t.Fatalf("missing endpoint from docs/legacy/swagger.json: %+v", result.Endpoints)
	}
	if statusEp.Method != "GET" || statusEp.Path != "/status" || statusEp.BaseURL != "https://legacy.example.com/v1" {
		t.Fatalf("unexpected status endpoint: %+v", statusEp)
	}
}

func TestDetectCmdMalformedSpecWarnsInDirAndFailsWithExplicitFile(t *testing.T) {
	dir := t.TempDir()

	writeFile(t, dir, "good.yaml", "openapi: \"3.0.3\"\npaths:\n  /ok:\n    get:\n      summary: OK\n")
	brokenFile := writeFile(t, dir, "broken/openapi.yaml", "openapi: 3.0.3\npaths:\n  /bad: [unclosed\n")

	t.Run("directory scan surfaces warning and returns valid endpoints", func(t *testing.T) {
		cmd := detect.NewCommand(detect.Options{WorkDir: dir})
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{"--source", "files", "--dir", dir, "--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("expected directory scan to succeed with warnings, got %v", err)
		}

		var result contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if len(result.Endpoints) != 1 || result.Endpoints[0].Path != "/ok" {
			t.Fatalf("expected 1 valid endpoint, got %+v", result.Endpoints)
		}
		if len(result.Warnings) != 1 || result.Warnings[0].File != "broken/openapi.yaml" {
			t.Fatalf("expected warning for broken/openapi.yaml, got %+v", result.Warnings)
		}
	})

	t.Run("explicit --file exits non-zero with JSON error on malformed spec", func(t *testing.T) {
		cmd := detect.NewCommand(detect.Options{WorkDir: dir})
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{"--source", "files", "--file", brokenFile, "--json"})

		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected non-zero error for malformed explicit --file")
		}
		if !strings.Contains(err.Error(), "invalid_spec") || !strings.Contains(err.Error(), "broken/openapi.yaml") {
			t.Fatalf("expected structured JSON error referencing file, got %q", err.Error())
		}
	})
}

func TestDetectCmdHumanOutputAndNonContractDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "package.json", `{"name":"demo"}`)
	writeFile(t, dir, ".github/workflows/test.yml", "name: test\non: [push]\n")

	cmd := detect.NewCommand(detect.Options{WorkDir: dir})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--source", "files"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected no error for non-contract directory, got %v", err)
	}
	if !strings.Contains(stdout.String(), "No endpoints detected.") {
		t.Fatalf("expected empty detection message, got %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected empty stderr, got %q", stderr.String())
	}
}

func TestDetectCmdUnknownSourceReturnsError(t *testing.T) {
	cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
	cmd.SetArgs([]string{"--source", "bogus", "--json"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for unknown source")
	}
	if !strings.Contains(err.Error(), "invalid_argument") {
		t.Fatalf("expected invalid_argument error, got %q", err.Error())
	}
}

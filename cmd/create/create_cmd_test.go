package create_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/create"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/openapi"
)

func TestCreateScaffoldOpenAPIAndResolve(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "api.yaml")

	cmd := create.NewCommand(create.Options{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{
		"--output", outPath,
		"--requestName", "Create User",
		"--method", "POST",
		"--url", "https://api.example.com/users",
		"--json",
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("expected no ANSI codes in json output, got %q", out.String())
	}

	var got create.CreateOutput
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("invalid json output: %v\nraw: %s", err, out.String())
	}

	wantDoc := filepath.ToSlash(filepath.Clean(outPath))
	if got.Document != wantDoc {
		t.Errorf("document = %q, want %q", got.Document, wantDoc)
	}
	if got.Server != "https://api.example.com" {
		t.Errorf("server = %q, want %q", got.Server, "https://api.example.com")
	}
	if got.Operation.OperationID != "create-user" || got.Operation.Method != "POST" || got.Operation.Path != "/users" || got.Operation.Summary != "Create User" {
		t.Errorf("unexpected operation output: %+v", got.Operation)
	}

	owned, err := openapi.IsOwned(context.Background(), outPath)
	if err != nil {
		t.Fatalf("IsOwned returned error: %v", err)
	}
	if !owned {
		t.Fatalf("expected scaffolded document %s to be rio-owned", outPath)
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("openapi.Load returned error: %v", err)
	}
	ops := doc.Operations()
	if len(ops) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(ops))
	}
	if ops[0].OperationID != "create-user" || ops[0].Summary != "Create User" || ops[0].Method != "POST" || ops[0].Path != "/users" {
		t.Fatalf("unexpected loaded operation: %+v", ops[0])
	}

	req, err := doc.Resolve("create-user", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if req.Method != "POST" || req.URL != "https://api.example.com/users" {
		t.Fatalf("resolved request = (%s %s), want (POST https://api.example.com/users)", req.Method, req.URL)
	}
}

func TestCreateNonTTYDisablesANSIAndSupportsPositionalPath(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "users.json")

	cmd := create.NewCommand(create.Options{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{outPath, "-r", "Get Users", "-m", "get", "-u", "http://localhost:8080/users"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("expected no ANSI codes on non-TTY stdout, got %q", out.String())
	}
	if !strings.Contains(out.String(), filepath.ToSlash(outPath)) {
		t.Fatalf("expected output path in stdout, got %q", out.String())
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("openapi.Load returned error: %v", err)
	}
	req, err := doc.Resolve("get-users", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if req.Method != "GET" || req.URL != "http://localhost:8080/users" {
		t.Fatalf("resolved request = (%s %s), want (GET http://localhost:8080/users)", req.Method, req.URL)
	}
}

func TestCreateAppendsToExistingOwnedDocumentPreservingOperationsAndCases(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "api.yaml")
	ctx := context.Background()

	err := openapi.Scaffold(ctx, outPath, openapi.ScaffoldSpec{
		Title:     "Users API",
		ServerURL: "https://api.example.com",
		Operation: openapi.OperationSpec{
			OperationID: "list-users",
			Method:      "GET",
			Path:        "/users",
			Summary:     "List Users",
		},
	})
	if err != nil {
		t.Fatalf("Scaffold returned error: %v", err)
	}

	err = openapi.SaveCase(ctx, outPath, "list-users", openapi.CaseSpec{
		Name:    "admins",
		Headers: map[string]string{"X-Role": "admin"},
		Params:  map[string]string{"role": "admin"},
	})
	if err != nil {
		t.Fatalf("SaveCase returned error: %v", err)
	}

	cmd := create.NewCommand(create.Options{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{
		"--output", outPath,
		"--requestName", "Create User",
		"--method", "POST",
		"--url", "https://api.example.com/users",
		"--json",
	})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	doc, err := openapi.Load(ctx, outPath)
	if err != nil {
		t.Fatalf("openapi.Load returned error: %v", err)
	}
	if len(doc.Operations()) != 2 {
		t.Fatalf("expected 2 operations, got %d", len(doc.Operations()))
	}

	existingReq, err := doc.Resolve("list-users", openapi.ResolveOptions{Example: "admins"})
	if err != nil {
		t.Fatalf("Resolve existing operation with saved case failed: %v", err)
	}
	if existingReq.Method != "GET" || existingReq.URL != "https://api.example.com/users?role=admin" {
		t.Fatalf("unexpected existing request: %+v", existingReq)
	}
	if existingReq.Headers["X-Role"] != "admin" {
		t.Fatalf("expected preserved case header X-Role=admin, got %+v", existingReq.Headers)
	}

	newReq, err := doc.Resolve("create-user", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve new operation failed: %v", err)
	}
	if newReq.Method != "POST" || newReq.URL != "https://api.example.com/users" {
		t.Fatalf("unexpected new request: %+v", newReq)
	}
}

func TestCreateRefusesNonOwnedFileWithoutModifyingBytes(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		content  string
	}{
		{
			name:     "handwritten openapi without x-rio-owned",
			filename: "contract.yaml",
			content:  "openapi: 3.1.0\ninfo:\n  title: External\n  version: 1.0.0\npaths:\n  /ping:\n    get:\n      responses:\n        '200':\n          description: ok\n",
		},
		{
			name:     "arbitrary non-openapi file",
			filename: "notes.yaml",
			content:  "hello: world\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			outPath := filepath.Join(dir, tc.filename)
			original := []byte(tc.content)
			if err := os.WriteFile(outPath, original, 0o644); err != nil {
				t.Fatalf("write fixture: %v", err)
			}

			cmd := create.NewCommand(create.Options{})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{
				"--output", outPath,
				"--requestName", "Create User",
				"--method", "POST",
				"--url", "https://api.example.com/users",
				"--json",
			})

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error for non-owned file, got nil")
			}

			var payload cli.ErrorPayload
			if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
				t.Fatalf("expected structured JSON error, got %q (%v)", err.Error(), unmarshalErr)
			}
			if payload.Error.Kind != "not_owned" {
				t.Errorf("error kind = %q, want %q", payload.Error.Kind, "not_owned")
			}
			if payload.Error.Message == "" {
				t.Errorf("expected non-empty error message")
			}

			after, readErr := os.ReadFile(outPath)
			if readErr != nil {
				t.Fatalf("read file after failed create: %v", readErr)
			}
			if !bytes.Equal(after, original) {
				t.Fatalf("file bytes were modified:\ngot:  %q\nwant: %q", after, original)
			}
		})
	}
}

func TestCreateRejectsInvalidURLOrMethodWithJSONErrorAndNoFile(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{
			name: "missing url",
			args: []string{"--requestName", "Create User", "--method", "POST", "--json"},
		},
		{
			name: "relative url",
			args: []string{"--requestName", "Create User", "--method", "POST", "--url", "/users", "--json"},
		},
		{
			name: "non-http scheme",
			args: []string{"--requestName", "Create User", "--method", "POST", "--url", "ftp://api.example.com/users", "--json"},
		},
		{
			name: "missing host",
			args: []string{"--requestName", "Create User", "--method", "POST", "--url", "https:///users", "--json"},
		},
		{
			name: "unsupported method",
			args: []string{"--requestName", "Create User", "--method", "BREW", "--url", "https://api.example.com/users", "--json"},
		},
		{
			name: "empty method",
			args: []string{"--requestName", "Create User", "--method", "", "--url", "https://api.example.com/users", "--json"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			outPath := filepath.Join(dir, "api.yaml")

			cmd := create.NewCommand(create.Options{})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs(append([]string{"--output", outPath}, tc.args...))

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if out.Len() != 0 {
				t.Fatalf("expected empty stdout on error, got %q", out.String())
			}

			var payload cli.ErrorPayload
			if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
				t.Fatalf("expected structured JSON error, got %q (%v)", err.Error(), unmarshalErr)
			}
			if payload.Error.Kind != cli.ErrKindInvalidArgument {
				t.Errorf("error kind = %q, want %q", payload.Error.Kind, cli.ErrKindInvalidArgument)
			}
			if payload.Error.Message == "" {
				t.Errorf("expected non-empty error message")
			}

			if _, statErr := os.Stat(outPath); !os.IsNotExist(statErr) {
				t.Fatalf("expected no file to be written at %s, statErr=%v", outPath, statErr)
			}
		})
	}
}

func TestCreateRejectsDuplicateOperationWithoutModifyingBytes(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "api.yaml")

	run := func() error {
		cmd := create.NewCommand(create.Options{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{
			"--output", outPath,
			"--requestName", "Create User",
			"--method", "POST",
			"--url", "https://api.example.com/users",
			"--json",
		})
		return cmd.Execute()
	}

	if err := run(); err != nil {
		t.Fatalf("first create failed: %v", err)
	}
	before, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}

	err = run()
	if err == nil {
		t.Fatalf("expected error on duplicate operation, got nil")
	}
	var payload cli.ErrorPayload
	if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
		t.Fatalf("expected structured JSON error, got %q (%v)", err.Error(), unmarshalErr)
	}
	if payload.Error.Kind != "operation_exists" {
		t.Errorf("error kind = %q, want %q", payload.Error.Kind, "operation_exists")
	}

	after, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read file after duplicate: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("file bytes changed on duplicate operation error")
	}
}

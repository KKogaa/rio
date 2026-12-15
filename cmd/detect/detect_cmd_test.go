package detect_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/KKogaa/rio/cmd/detect"
	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/config"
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

func TestDetectCmdLiveURLProbeAndDirectFetch(t *testing.T) {
	t.Run("probes standard path from base URL and attaches base URL", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v3/api-docs" {
				_, _ = w.Write([]byte(`{"openapi":"3.0.3","paths":{"/books":{"get":{"summary":"List books"}}}}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{"--url", srv.URL, "--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}

		var result contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("invalid JSON output: %v\nraw: %s", err, stdout.String())
		}
		if len(result.Endpoints) != 1 {
			t.Fatalf("expected 1 endpoint, got %+v", result.Endpoints)
		}
		ep := result.Endpoints[0]
		if ep.Method != "GET" || ep.Path != "/books" || ep.BaseURL != srv.URL || ep.Source != contracts.SourceLiveDoc {
			t.Fatalf("unexpected endpoint: %+v", ep)
		}
	})

	t.Run("fetches direct doc URL without fallback probes", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Path == "/custom/schema.yaml" {
				_, _ = w.Write([]byte("openapi: \"3.0.3\"\npaths:\n  /ping:\n    get:\n      summary: Ping\n"))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetArgs([]string{"--url", srv.URL + "/custom/schema.yaml", "--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected 1 request for direct URL, got %d", calls.Load())
		}

		var result contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("invalid JSON output: %v", err)
		}
		if len(result.Endpoints) != 1 || result.Endpoints[0].Path != "/ping" || result.Endpoints[0].BaseURL != srv.URL {
			t.Fatalf("unexpected endpoints: %+v", result.Endpoints)
		}
	})
}

func TestDetectCmdLiveURLHeadersAndErrors(t *testing.T) {
	t.Run("forwards repeatable --header flags including commas", func(t *testing.T) {
		var gotAuth, gotAccept string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotAccept = r.Header.Get("Accept")
			if r.URL.Path == "/openapi.json" && gotAuth == "Bearer tok-123" {
				_, _ = w.Write([]byte(`{"openapi":"3.0.3","paths":{"/me":{"get":{"summary":"Current user"}}}}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetArgs([]string{
			"--url", srv.URL,
			"--header", "Authorization: Bearer tok-123",
			"--header", "Accept: application/json, application/yaml",
			"--json",
		})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}
		if gotAuth != "Bearer tok-123" || gotAccept != "application/json, application/yaml" {
			t.Fatalf("unexpected headers: auth=%q accept=%q", gotAuth, gotAccept)
		}
	})

	t.Run("404 on all known paths returns non-zero JSON error listing attempted paths", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
		cmd.SetArgs([]string{"--url", srv.URL, "--json"})

		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected non-zero error when all doc paths return 404")
		}
		msg := err.Error()
		if !strings.Contains(msg, "/openapi.json") || !strings.Contains(msg, "/swagger/v1/swagger.json") {
			t.Fatalf("expected error to list attempted paths, got %q", msg)
		}
	})

	t.Run("unreachable host returns non-zero JSON error", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
		cmd.SetArgs([]string{"--url", "http://" + addr, "--json"})

		err = cmd.Execute()
		if err == nil {
			t.Fatal("expected error for unreachable host")
		}
		if !strings.Contains(err.Error(), "io_error") {
			t.Fatalf("expected io_error JSON payload, got %q", err.Error())
		}
	})

	t.Run("invalid live flag combinations return invalid_argument", func(t *testing.T) {
		cases := [][]string{
			{"--source", "live", "--json"},
			{"--source", "files", "--url", "http://localhost:8080", "--json"},
			{"--url", "http://localhost:8080", "--file", "openapi.yaml", "--json"},
			{"--url", "http://localhost:8080", "--header", "MalformedHeader", "--json"},
			{"--url", "ftp://localhost:8080/openapi.json", "--json"},
		}
		for _, args := range cases {
			cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
			cmd.SetArgs(args)
			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error for args %v", args)
			}
			if !strings.Contains(err.Error(), "invalid_argument") {
				t.Fatalf("expected invalid_argument for args %v, got %q", args, err.Error())
			}
		}
	})
}

type stubAgentRunner struct {
	result agent.RunResult
	err    error
	calls  int
}

func (s *stubAgentRunner) Run(_ context.Context, _ string) (agent.RunResult, error) {
	s.calls++
	return s.result, s.err
}

func TestDetectCmdSourceCodeAndAgentWiring(t *testing.T) {
	t.Run("source code with prose-wrapped JSON outputs validated endpoints", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "routes.go", `package main`)

		runner := &stubAgentRunner{
			result: agent.RunResult{
				Output: "Found these endpoints:\n```json\n" +
					`[{"method":"POST","path":"/orders","summary":"Create order","headers":{"Content-Type":"application/json"},"body_sample":{"sku":"abc"},"source_ref":"routes.go:15"}]` +
					"\n```\n",
			},
		}

		cmd := detect.NewCommand(detect.Options{
			WorkDir:     dir,
			AgentRunner: runner,
		})
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{"--source", "code", "--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}

		var result contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("invalid JSON output: %v\nraw: %s", err, stdout.String())
		}
		if len(result.Endpoints) != 1 {
			t.Fatalf("expected 1 endpoint, got %+v", result.Endpoints)
		}
		ep := result.Endpoints[0]
		if ep.Method != "POST" || ep.Path != "/orders" || ep.Source != contracts.SourceAgent || ep.SourceRef != "routes.go:15" {
			t.Fatalf("unexpected endpoint: %+v", ep)
		}
	})

	t.Run("selects explicit --agent harness via config and exec runner", func(t *testing.T) {
		dir := t.TempDir()
		var gotBinary string
		var gotDir string

		cmd := detect.NewCommand(detect.Options{
			WorkDir: dir,
			LoadConfig: func(string) (config.Config, error) {
				return config.DefaultConfig(), nil
			},
			LookPath: func(file string) (string, error) {
				return "/fake/bin/" + file, nil
			},
			ExecFunc: func(_ context.Context, spec agent.CommandSpec) (agent.CommandOutput, error) {
				gotBinary = spec.Binary
				gotDir = spec.Dir
				return agent.CommandOutput{
					Stdout:   `[{"method":"GET","path":"/health","summary":"Health","source_ref":"main.go:5"}]`,
					ExitCode: 0,
				}, nil
			},
		})
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetArgs([]string{"--source", "code", "--agent", "opencode", "--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}
		if gotBinary != "/fake/bin/opencode" || gotDir != dir {
			t.Fatalf("unexpected exec spec: binary=%q dir=%q", gotBinary, gotDir)
		}

		var result contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("invalid JSON output: %v", err)
		}
		if len(result.Endpoints) != 1 || result.Endpoints[0].Path != "/health" {
			t.Fatalf("unexpected endpoints: %+v", result.Endpoints)
		}
	})

	t.Run("prints agent progress on stderr without changing stdout", func(t *testing.T) {
		dir := t.TempDir()
		result, _ := json.Marshal(`[{"method":"GET","path":"/health","summary":"Health","source_ref":"main.go:5"}]`)
		stream := `{"type":"assistant","message":{"content":[{"type":"text","text":"scanning routes"}]}}` + "\n" +
			`{"type":"result","is_error":false,"result":` + string(result) + `,"session_id":"s9"}` + "\n"
		cmd := detect.NewCommand(detect.Options{
			WorkDir:    dir,
			LoadConfig: func(string) (config.Config, error) { return config.DefaultConfig(), nil },
			LookPath:   func(file string) (string, error) { return file, nil },
			ExecFunc: func(context.Context, agent.CommandSpec) (agent.CommandOutput, error) {
				return agent.CommandOutput{Stdout: stream}, nil
			},
		})
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{"--source", "code", "--json"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}
		var res contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil || len(res.Endpoints) != 1 {
			t.Fatalf("stdout = %q (%v)", stdout.String(), err)
		}
		want := "agent: scanning routes\nagent: done (session s9)\n"
		if stderr.String() != want {
			t.Fatalf("stderr = %q, want %q", stderr.String(), want)
		}
	})

	t.Run("default auto mode falls back to code detection when no OpenAPI files exist", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "server.go", `package main`)

		runner := &stubAgentRunner{
			result: agent.RunResult{
				Output: `[{"method":"GET","path":"/items","summary":"List items","source_ref":"server.go:9"}]`,
			},
		}

		cmd := detect.NewCommand(detect.Options{
			WorkDir:     dir,
			AgentRunner: runner,
		})
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetArgs([]string{"--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}

		var result contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("invalid JSON output: %v", err)
		}
		if len(result.Endpoints) != 1 || result.Endpoints[0].Path != "/items" || result.Endpoints[0].Source != contracts.SourceAgent {
			t.Fatalf("unexpected endpoints: %+v", result.Endpoints)
		}
	})

	t.Run("default auto mode warns when no OpenAPI files and no agent harness installed", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "server.go", `package main`)

		cmd := detect.NewCommand(detect.Options{
			WorkDir: dir,
			LoadConfig: func(string) (config.Config, error) {
				return config.DefaultConfig(), nil
			},
			LookPath: func(string) (string, error) {
				return "", errors.New("executable file not found in $PATH")
			},
		})
		var stdout bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetArgs([]string{"--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("expected warning in auto mode, got error: %v", err)
		}

		var result contracts.DetectResult
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("invalid JSON output: %v", err)
		}
		if len(result.Endpoints) != 0 {
			t.Fatalf("expected 0 endpoints, got %+v", result.Endpoints)
		}
		if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0].Message, "--source code") {
			t.Fatalf("expected warning mentioning --source code, got %+v", result.Warnings)
		}
	})
}

func TestDetectCmdSourceCodeErrors(t *testing.T) {
	t.Run("missing binary returns binary_not_found JSON error", func(t *testing.T) {
		cmd := detect.NewCommand(detect.Options{
			WorkDir: t.TempDir(),
			LoadConfig: func(string) (config.Config, error) {
				return config.DefaultConfig(), nil
			},
			LookPath: func(string) (string, error) {
				return "", errors.New("not found")
			},
		})
		cmd.SetArgs([]string{"--source", "code", "--json"})

		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected error when agent binary is missing")
		}
		if !strings.Contains(err.Error(), "binary_not_found") {
			t.Fatalf("expected binary_not_found error, got %q", err.Error())
		}
	})

	t.Run("unknown agent returns invalid_argument JSON error", func(t *testing.T) {
		cmd := detect.NewCommand(detect.Options{
			WorkDir: t.TempDir(),
			LoadConfig: func(string) (config.Config, error) {
				return config.DefaultConfig(), nil
			},
		})
		cmd.SetArgs([]string{"--source", "code", "--agent", "does-not-exist", "--json"})

		err := cmd.Execute()
		if err == nil {
			t.Fatal("expected error for unknown agent")
		}
		if !strings.Contains(err.Error(), "invalid_argument") {
			t.Fatalf("expected invalid_argument error, got %q", err.Error())
		}
	})

	t.Run("timeout returns timeout JSON error", func(t *testing.T) {
		cmd := detect.NewCommand(detect.Options{
			WorkDir: t.TempDir(),
			AgentRunner: &stubAgentRunner{
				err: &agent.AgentError{
					Kind:    agent.ErrKindTimeout,
					Harness: "claude",
					Message: `agent harness "claude" (claude) timed out`,
				},
			},
		})
		cmd.SetArgs([]string{"--source", "code", "--json"})

		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "timeout") {
			t.Fatalf("expected timeout error, got %v", err)
		}
	})

	t.Run("non-zero agent exit returns execution_failed JSON error", func(t *testing.T) {
		cmd := detect.NewCommand(detect.Options{
			WorkDir: t.TempDir(),
			AgentRunner: &stubAgentRunner{
				err: &agent.AgentError{
					Kind:     agent.ErrKindExecutionFailed,
					Harness:  "claude",
					ExitCode: 1,
					Message:  `agent harness "claude" (claude) exited with status 1`,
				},
			},
		})
		cmd.SetArgs([]string{"--source", "code", "--json"})

		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "execution_failed") {
			t.Fatalf("expected execution_failed error, got %v", err)
		}
	})

	t.Run("invalid or empty agent output returns invalid_spec JSON error", func(t *testing.T) {
		for _, output := range []string{"", "not json at all", `[{"method":"BAD","path":"/x"}]`} {
			cmd := detect.NewCommand(detect.Options{
				WorkDir: t.TempDir(),
				AgentRunner: &stubAgentRunner{
					result: agent.RunResult{Output: output},
				},
			})
			cmd.SetArgs([]string{"--source", "code", "--json"})

			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "invalid_spec") {
				t.Fatalf("expected invalid_spec error for output %q, got %v", output, err)
			}
		}
	})

	t.Run("invalid code flag combinations return invalid_argument", func(t *testing.T) {
		cases := [][]string{
			{"--source", "code", "--file", "openapi.yaml", "--json"},
			{"--source", "files", "--agent", "claude", "--json"},
			{"--source", "live", "--url", "http://localhost:8080", "--agent", "claude", "--json"},
		}
		for _, args := range cases {
			cmd := detect.NewCommand(detect.Options{WorkDir: t.TempDir()})
			cmd.SetArgs(args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "invalid_argument") {
				t.Fatalf("expected invalid_argument for args %v, got %v", args, err)
			}
		}
	})
}

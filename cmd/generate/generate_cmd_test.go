package generate_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/generate"
	"github.com/KKogaa/rio/cmd/send"
	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/generator"
)

type stubRunner struct {
	output   string
	exitCode int
	err      error
}

func (s *stubRunner) Run(_ context.Context, _ string) (agent.RunResult, error) {
	return agent.RunResult{Output: s.output, ExitCode: s.exitCode}, s.err
}

const testContractYAML = `openapi: 3.0.3
info:
  title: Petstore
  version: 1.0.0
paths:
  /pets/{petId}:
    get:
      operationId: getPet
      summary: Get pet by ID
      parameters:
        - name: petId
          in: path
          required: true
          schema:
            type: string
      responses:
        "200":
          description: OK
  /pets:
    post:
      operationId: createPet
      summary: Create pet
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

func TestGenerateJSONAndRunWithRioSend(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/pets/42":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"42","name":"Milo"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/pets":
			bodyBytes, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(bodyBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	contractPath := filepath.Join(dir, "petstore.yaml")
	originalBytes := []byte(testContractYAML)
	if err := os.WriteFile(contractPath, originalBytes, 0o644); err != nil {
		t.Fatalf("write contract: %v", err)
	}

	runner := &stubRunner{
		output: `[
  {"operation": "getPet", "name": "happy-path", "params": {"petId": "42"}},
  {"operation": "createPet", "name": "new-pet", "headers": {"Content-Type": "application/json"}, "body": {"name": "Luna"}}
]`,
	}

	var genOut bytes.Buffer
	genCmd := generate.NewCommand(generate.Options{
		WorkDir:     dir,
		AgentRunner: runner,
	})
	genCmd.SetOut(&genOut)
	genCmd.SetErr(io.Discard)
	genCmd.SetArgs([]string{"--file", "petstore.yaml", "--base-url", server.URL, "--json"})

	if err := genCmd.Execute(); err != nil {
		t.Fatalf("rio generate failed: %v", err)
	}

	var genResult generator.GenerateResult
	if err := json.Unmarshal(genOut.Bytes(), &genResult); err != nil {
		t.Fatalf("unmarshal generate JSON output: %v\nraw: %s", err, genOut.String())
	}

	wantDoc := filepath.Join(dir, "petstore.rio.yaml")
	if genResult.Document != wantDoc {
		t.Fatalf("Document = %q, want %q", genResult.Document, wantDoc)
	}
	if len(genResult.Cases) != 2 {
		t.Fatalf("len(Cases) = %d, want 2", len(genResult.Cases))
	}

	afterBytes, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatalf("read contract: %v", err)
	}
	if !bytes.Equal(afterBytes, originalBytes) {
		t.Fatalf("user contract file bytes were modified")
	}

	for _, c := range genResult.Cases {
		var sendOut bytes.Buffer
		sendCmd := send.NewCommand(send.Options{
			WorkDir:  dir,
			Executor: core.NewHTTPExecutorWithClient(server.Client()),
		})
		sendCmd.SetOut(&sendOut)
		sendCmd.SetErr(io.Discard)
		sendCmd.SetArgs([]string{genResult.Document, c.Operation, "--example", c.Name, "--json"})

		if err := sendCmd.Execute(); err != nil {
			t.Fatalf("rio send %s %s --example %s failed: %v", genResult.Document, c.Operation, c.Name, err)
		}

		var sendResult cli.SendOutput
		if err := json.Unmarshal(sendOut.Bytes(), &sendResult); err != nil {
			t.Fatalf("unmarshal send JSON output: %v\nraw: %s", err, sendOut.String())
		}
		if sendResult.Response.StatusCode < 200 || sendResult.Response.StatusCode >= 300 {
			t.Fatalf("case %s (%s) returned status %d", c.Name, c.Operation, sendResult.Response.StatusCode)
		}
	}
}

func TestGenerateOutputOverrideAndOverwriteFlags(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "petstore.yaml"), []byte(testContractYAML), 0o644); err != nil {
		t.Fatalf("write contract: %v", err)
	}

	runner := &stubRunner{
		output: `[{"operation": "getPet", "name": "happy-path", "params": {"petId": "1"}}]`,
	}

	runGen := func(extraArgs ...string) generator.GenerateResult {
		t.Helper()
		var out bytes.Buffer
		cmd := generate.NewCommand(generate.Options{WorkDir: dir, AgentRunner: runner})
		cmd.SetOut(&out)
		cmd.SetErr(io.Discard)
		args := append([]string{"--file", "petstore.yaml", "--base-url", "http://127.0.0.1:8080", "--output", "custom/cases.rio.json", "--json"}, extraArgs...)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("generate %v failed: %v", extraArgs, err)
		}
		var res generator.GenerateResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal output: %v", err)
		}
		return res
	}

	first := runGen("--operation", "getPet")
	if !strings.HasSuffix(first.Document, filepath.Join("custom", "cases.rio.json")) {
		t.Fatalf("Document = %q, want suffix custom/cases.rio.json", first.Document)
	}
	if len(first.Cases) != 1 || first.Cases[0].Name != "happy-path" {
		t.Fatalf("first Cases = %+v, want [happy-path]", first.Cases)
	}

	second := runGen("--operation", "getPet")
	if len(second.Cases) != 1 || second.Cases[0].Name != "happy-path-2" {
		t.Fatalf("second Cases without --overwrite = %+v, want [happy-path-2]", second.Cases)
	}

	third := runGen("--operation", "getPet", "--overwrite")
	if len(third.Cases) != 1 || third.Cases[0].Name != "happy-path" {
		t.Fatalf("third Cases with --overwrite = %+v, want [happy-path]", third.Cases)
	}
}

func TestGenerateValidationFailureReturnsJSONErrorAndPreservesExistingDoc(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "petstore.yaml"), []byte(testContractYAML), 0o644); err != nil {
		t.Fatalf("write contract: %v", err)
	}

	validRunner := &stubRunner{
		output: `[{"operation": "getPet", "name": "happy-path", "params": {"petId": "1"}}]`,
	}
	cmd1 := generate.NewCommand(generate.Options{WorkDir: dir, AgentRunner: validRunner})
	cmd1.SetOut(io.Discard)
	cmd1.SetErr(io.Discard)
	cmd1.SetArgs([]string{"--file", "petstore.yaml", "--base-url", "http://127.0.0.1:8080", "--json"})
	if err := cmd1.Execute(); err != nil {
		t.Fatalf("initial generate failed: %v", err)
	}

	companionPath := filepath.Join(dir, "petstore.rio.yaml")
	beforeBytes, err := os.ReadFile(companionPath)
	if err != nil {
		t.Fatalf("read companion before invalid run: %v", err)
	}

	invalidRunner := &stubRunner{
		output: `[{"operation": "getPet", "name": "missing-id"}]`,
	}
	cmd2 := generate.NewCommand(generate.Options{WorkDir: dir, AgentRunner: invalidRunner})
	cmd2.SetOut(io.Discard)
	cmd2.SetErr(io.Discard)
	cmd2.SetArgs([]string{"--file", "petstore.yaml", "--base-url", "http://127.0.0.1:8080", "--json"})

	err = cmd2.Execute()
	if err == nil {
		t.Fatalf("expected validation error, got nil")
	}

	var payload cli.ErrorPayload
	if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
		t.Fatalf("expected JSON error payload, got %q (err: %v)", err.Error(), unmarshalErr)
	}
	if payload.Error.Kind != "validation_error" {
		t.Fatalf("error kind = %q, want validation_error", payload.Error.Kind)
	}

	afterBytes, err := os.ReadFile(companionPath)
	if err != nil {
		t.Fatalf("read companion after invalid run: %v", err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("existing rio-owned document was modified after validation failure")
	}
}

func TestGenerateFromLiveURLProducesRunnableSelfContainedDoc(t *testing.T) {
	var serverURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/openapi.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "openapi": "3.0.3",
  "info": {"title": "Live API", "version": "1.0.0"},
  "servers": [{"url": "` + serverURL + `"}],
  "paths": {
    "/items/{id}": {
      "get": {
        "operationId": "getItem",
        "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
        "responses": {"200": {"description": "OK"}}
      }
    }
  }
}`))
		case r.Method == http.MethodGet && r.URL.Path == "/items/99":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"99"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	serverURL = server.URL

	dir := t.TempDir()
	runner := &stubRunner{
		output: `[{"operation": "getItem", "name": "item-99", "params": {"id": "99"}}]`,
	}

	var out bytes.Buffer
	cmd := generate.NewCommand(generate.Options{WorkDir: dir, AgentRunner: runner})
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--url", server.URL + "/openapi.json", "--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("generate from live URL failed: %v", err)
	}

	var res generator.GenerateResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal generate output: %v", err)
	}
	if len(res.Cases) != 1 || res.Cases[0].Name != "item-99" {
		t.Fatalf("unexpected cases: %+v", res.Cases)
	}

	var sendOut bytes.Buffer
	sendCmd := send.NewCommand(send.Options{
		WorkDir:  dir,
		Executor: core.NewHTTPExecutorWithClient(server.Client()),
	})
	sendCmd.SetOut(&sendOut)
	sendCmd.SetErr(io.Discard)
	sendCmd.SetArgs([]string{res.Document, "getItem", "--example", "item-99", "--json"})
	if err := sendCmd.Execute(); err != nil {
		t.Fatalf("rio send on live-generated doc failed: %v", err)
	}
}

func TestGenerateAgentProgressOnStderr(t *testing.T) {
	dir := t.TempDir()
	contract := "openapi: 3.0.3\ninfo:\n  title: T\n  version: 1.0.0\npaths:\n  /pets:\n    get:\n      operationId: listPets\n      responses:\n        \"200\":\n          description: OK\n"
	if err := os.WriteFile(filepath.Join(dir, "pets.yaml"), []byte(contract), 0o644); err != nil {
		t.Fatal(err)
	}
	result, _ := json.Marshal(`[{"operation": "listPets", "name": "ok"}]`)
	stream := `{"type":"system","session_id":"s1"}` + "\n" +
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t","name":"Read","input":{"path":"pets.yaml"}}]}}` + "\n" +
		`{"type":"result","is_error":false,"result":` + string(result) + `,"session_id":"s1"}` + "\n"

	run := func(exec agent.ExecFunc) (string, string, error) {
		var stdout, stderr bytes.Buffer
		cmd := generate.NewCommand(generate.Options{
			WorkDir:    dir,
			LoadConfig: func(string) (config.Config, error) { return config.DefaultConfig(), nil },
			LookPath:   func(f string) (string, error) { return f, nil },
			ExecFunc:   exec,
		})
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs([]string{"--file", "pets.yaml", "--base-url", "http://localhost:1", "--json"})
		err := cmd.Execute()
		return stdout.String(), stderr.String(), err
	}

	stdout, stderr, err := run(func(context.Context, agent.CommandSpec) (agent.CommandOutput, error) {
		return agent.CommandOutput{Stdout: stream}, nil
	})
	if err != nil {
		t.Fatalf("generate failed: %v\n%s", err, stderr)
	}
	var res generator.GenerateResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil || len(res.Cases) != 1 {
		t.Fatalf("stdout = %q (%v)", stdout, err)
	}
	if !strings.Contains(stderr, "agent: tool Read: ") || !strings.HasSuffix(strings.TrimSpace(stderr), "agent: done (session s1)") {
		t.Fatalf("stderr = %q", stderr)
	}

	_, stderr, err = run(func(context.Context, agent.CommandSpec) (agent.CommandOutput, error) {
		return agent.CommandOutput{ExitCode: 1, Stderr: "auth"}, errors.New("exit status 1")
	})
	if err == nil || !strings.Contains(stderr, "agent: error: ") {
		t.Fatalf("err=%v stderr=%q", err, stderr)
	}
}

package mcp_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/KKogaa/rio/cmd"
)

const cmdDoc = `openapi: 3.0.3
info: {title: T, version: "1"}
servers:
  - url: %s
paths:
  /ping:
    get:
      operationId: ping
      responses:
        "200": {description: ok}
`

type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

func runMCP(t *testing.T, args []string, requests []string, wantIDs ...string) ([]frame, string, string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := cmd.NewRootCmd(func() bool { return false }, func() error { return nil })
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var stderr bytes.Buffer
	root.SetIn(inR)
	root.SetOut(outW)
	root.SetErr(&stderr)
	root.SetArgs(append([]string{"mcp"}, args...))

	done := make(chan error, 1)
	go func() {
		err := root.Execute()
		_ = outW.Close()
		done <- err
	}()
	for _, r := range requests {
		if _, err := io.WriteString(inW, r+"\n"); err != nil {
			t.Fatalf("write request: %v", err)
		}
	}

	var frames []frame
	var raw strings.Builder
	sc := bufio.NewScanner(outR)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	closed := false
	seen := map[string]bool{}
	for sc.Scan() {
		raw.WriteString(sc.Text() + "\n")
		var f frame
		if err := json.Unmarshal(sc.Bytes(), &f); err != nil || f.JSONRPC != "2.0" {
			t.Fatalf("stdout line is not a JSON-RPC 2.0 frame: %q (%v)", sc.Text(), err)
		}
		frames = append(frames, f)
		seen[string(f.ID)] = true
		if !closed && allSeen(seen, wantIDs) {
			closed = true
			_ = inW.Close()
		}
	}
	if err := <-done; err != nil {
		t.Fatalf("Execute: %v (stderr %q)", err, stderr.String())
	}
	return frames, raw.String(), stderr.String()
}

func allSeen(seen map[string]bool, ids []string) bool {
	for _, id := range ids {
		if !seen[id] {
			return false
		}
	}
	return true
}

func sessionRequests(callArgs string) []string {
	return []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"send_operation","arguments":` + callArgs + `}}`,
	}
}

func frameByID(t *testing.T, frames []frame, id string) frame {
	t.Helper()
	for _, f := range frames {
		if string(f.ID) == id {
			return f
		}
	}
	t.Fatalf("no response frame with id %s", id)
	return frame{}
}

func setupHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("RIO_NO_AUTO_SKILLS", "")
	t.Chdir(t.TempDir())
}

func TestMCPStdoutCarriesOnlyFrames(t *testing.T) {
	setupHome(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "api.yaml"), []byte(fmt.Sprintf(cmdDoc, "http://127.0.0.1:1")), 0o600); err != nil {
		t.Fatal(err)
	}

	frames, _, _ := runMCP(t, []string{"--dir", dir}, sessionRequests(`{"document":"api.yaml","operation":"missing"}`), "2", "3")

	var list struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	if err := json.Unmarshal(frameByID(t, frames, "2").Result, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 8 {
		t.Fatalf("tools = %v, want 8", list.Tools)
	}
	var call struct {
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(frameByID(t, frames, "3").Result, &call); err != nil || !call.IsError {
		t.Fatalf("tools/call result = %s (%v), want isError", frameByID(t, frames, "3").Result, err)
	}
}

func TestMCPAllowHostFlagReachesGuard(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("hi"))
	}))
	t.Cleanup(other.Close)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "api.yaml"), []byte(fmt.Sprintf(cmdDoc, "http://127.0.0.1:1")), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := fmt.Sprintf(`{"document":"api.yaml","operation":"ping","server":%q}`, other.URL)
	isError := func(frames []frame) bool {
		var call struct {
			IsError bool `json:"isError"`
		}
		if err := json.Unmarshal(frameByID(t, frames, "3").Result, &call); err != nil {
			t.Fatal(err)
		}
		return call.IsError
	}

	setupHome(t)
	frames, _, _ := runMCP(t, []string{"--dir", dir, "--config", cfg}, sessionRequests(args), "2", "3")
	if !isError(frames) || hits.Load() != 0 {
		t.Fatalf("without --allow-host: isError=%v hits=%d", isError(frames), hits.Load())
	}

	host := strings.TrimPrefix(other.URL, "http://")
	frames, _, _ = runMCP(t, []string{"--dir", dir, "--config", cfg, "--allow-host", host}, sessionRequests(args), "2", "3")
	if isError(frames) || hits.Load() != 1 {
		t.Fatalf("with --allow-host: isError=%v hits=%d", isError(frames), hits.Load())
	}
}

func TestMCPListsWorkflowsFromTheConfiguredDir(t *testing.T) {
	setupHome(t)
	flows := t.TempDir()
	workflowYAML := "name: smoke\nsteps:\n  - {name: ping, project: api, operation: ping}\n"
	if err := os.WriteFile(filepath.Join(flows, "smoke.yaml"), []byte(workflowYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(fmt.Sprintf(`{"workflows_dir":%q}`, flows)), 0o600); err != nil {
		t.Fatal(err)
	}
	requests := append(sessionRequests("{}")[:2],
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_workflows","arguments":{}}}`)

	frames, _, _ := runMCP(t, []string{"--dir", t.TempDir(), "--config", cfg}, requests, "2")

	if got := string(frameByID(t, frames, "2").Result); !strings.Contains(got, `"name":"smoke"`) {
		t.Fatalf("list_workflows = %s", got)
	}
}

func TestMCPAutoInstallStaysOffStdout(t *testing.T) {
	setupHome(t)
	dir := t.TempDir()
	_, stdout, _ := runMCP(t, []string{"--dir", dir}, sessionRequests(`{"operation":"x"}`)[:3], "2")
	if strings.Contains(strings.ToLower(stdout), "installed") {
		t.Fatalf("stdout leaked auto-install output: %q", stdout)
	}
}

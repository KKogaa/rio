package list_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/list"
	"github.com/KKogaa/rio/internal/cli"
)

func TestListJSONIncludesNestedSpecsWithZeroANSI(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, filepath.Join(dir, "health.json"), `{"name":"Health","method":"GET","url":"http://localhost:8080/health"}`)
	writeSpec(t, filepath.Join(dir, "users", "create.json"), `{"name":"Create User","method":"POST","url":"http://localhost:8080/users"}`)
	writeSpec(t, filepath.Join(dir, "package.json"), `{"name":"not-a-rio-spec"}`)
	writeSpec(t, filepath.Join(dir, "users", "broken.json"), `{bad json`)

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

	var got []cli.SpecSummary
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("stdout is not valid JSON: %v\noutput: %s", err, raw)
	}

	if len(got) != 2 {
		t.Fatalf("expected 2 specs, got %d: %+v", len(got), got)
	}

	if got[0].Name != "Health" || got[0].Path != "health.json" || got[0].Method != "GET" || got[0].URL != "http://localhost:8080/health" || len(got[0].Hash) != 64 {
		t.Fatalf("unexpected first spec summary: %+v", got[0])
	}
	if got[1].Name != "Create User" || got[1].Path != "users/create.json" || got[1].Method != "POST" || got[1].URL != "http://localhost:8080/users" || len(got[1].Hash) != 64 {
		t.Fatalf("unexpected second spec summary: %+v", got[1])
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
	writeSpec(t, filepath.Join(dir, "health.json"), `{"name":"Health","method":"GET","url":"http://localhost:8080/health"}`)

	cmd := list.NewCommand(list.Options{WorkDir: dir})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("expected no ANSI escape sequences on non-TTY, got %q", out.String())
	}
	if !strings.Contains(out.String(), "Health") || !strings.Contains(out.String(), "health.json") {
		t.Fatalf("expected spec details in output, got %q", out.String())
	}
}

func writeSpec(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

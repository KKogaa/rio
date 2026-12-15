package create_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/create"
	"github.com/KKogaa/rio/internal/core"
)

func TestCreateNonTTYDisablesANSI(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "get_users.json")

	cmd := create.NewCommand(create.Options{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-o", outPath, "-r", "Get Users", "-m", "GET", "-u", "http://localhost:8080/users"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("expected no ANSI codes on non-TTY stdout, got %q", out.String())
	}
	if !strings.Contains(out.String(), outPath) {
		t.Fatalf("expected output path in stdout, got %q", out.String())
	}

	req, err := core.NewFileStore().Load(outPath)
	if err != nil {
		t.Fatalf("created spec failed to load: %v", err)
	}
	if req.Name != "Get Users" || req.Method != "GET" || req.URL != "http://localhost:8080/users" {
		t.Fatalf("unexpected created spec: %+v", req)
	}
}

func TestCreateJSONOutput(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "post_item")

	cmd := create.NewCommand(create.Options{})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{outPath, "-r", "Create Item", "-m", "POST", "-u", "http://localhost:8080/items", "--json"})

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
	if got.Path != outPath+".json" || got.Name != "Create Item" || got.Method != "POST" {
		t.Fatalf("unexpected create output: %+v", got)
	}
	if _, err := os.Stat(got.Path); err != nil {
		t.Fatalf("expected file to exist at %s: %v", got.Path, err)
	}
}

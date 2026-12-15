package cli_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/fatih/color"
)

func TestDiscoverSpecsWalksNestedFoldersAndSkipsInvalid(t *testing.T) {
	dir := t.TempDir()

	writeFile(t, filepath.Join(dir, "root.json"), `{"name":"Root Spec","method":"GET","url":"http://localhost/root"}`)
	writeFile(t, filepath.Join(dir, "nested", "users", "create.json"), `{"name":"Create User","method":"POST","url":"http://localhost/users"}`)
	writeFile(t, filepath.Join(dir, "nested", "broken.json"), `{invalid`)
	writeFile(t, filepath.Join(dir, "nested", "package.json"), `{"name":"pkg","version":"1.0.0"}`)
	writeFile(t, filepath.Join(dir, "node_modules", "ignored.json"), `{"name":"Ignored","method":"GET","url":"http://localhost/ignored"}`)
	writeFile(t, filepath.Join(dir, ".git", "ignored.json"), `{"name":"GitIgnored","method":"GET","url":"http://localhost/git"}`)

	specs, err := cli.DiscoverSpecs(dir, core.NewFileStore())
	if err != nil {
		t.Fatalf("DiscoverSpecs returned error: %v", err)
	}

	if len(specs) != 2 {
		t.Fatalf("expected 2 specs, got %d: %+v", len(specs), specs)
	}

	if specs[0].Filename != "nested/users/create.json" || specs[0].SpecName != "Create User" {
		t.Fatalf("unexpected first spec: %+v", specs[0])
	}
	if specs[1].Filename != "root.json" || specs[1].SpecName != "Root Spec" {
		t.Fatalf("unexpected second spec: %+v", specs[1])
	}
}

func TestResolveSpecByPathAndName(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "api", "create_user.json"), `{"name":"Create User","method":"POST","url":"http://localhost/users"}`)
	writeFile(t, filepath.Join(dir, "broken.json"), `{not-json`)

	store := core.NewFileStore()

	byPositionalName, err := cli.ResolveSpec(dir, "Create User", false, store)
	if err != nil {
		t.Fatalf("ResolveSpec by positional name failed: %v", err)
	}
	if byPositionalName.SpecName != "Create User" || byPositionalName.Filename != "api/create_user.json" {
		t.Fatalf("unexpected spec: %+v", byPositionalName)
	}

	byFlagName, err := cli.ResolveSpec(dir, "Create User", true, store)
	if err != nil {
		t.Fatalf("ResolveSpec by --name failed: %v", err)
	}
	if byFlagName.SpecName != "Create User" {
		t.Fatalf("unexpected spec: %+v", byFlagName)
	}

	byPath, err := cli.ResolveSpec(dir, filepath.Join("api", "create_user.json"), false, store)
	if err != nil {
		t.Fatalf("ResolveSpec by path failed: %v", err)
	}
	if byPath.SpecName != "Create User" {
		t.Fatalf("unexpected spec: %+v", byPath)
	}

	_, err = cli.ResolveSpec(dir, "broken.json", false, store)
	if !errors.Is(err, core.ErrInvalidSpec) {
		t.Fatalf("expected ErrInvalidSpec for malformed file, got %v", err)
	}

	_, err = cli.ResolveSpec(dir, "Unknown Spec", false, store)
	if !errors.Is(err, core.ErrSpecNotFound) {
		t.Fatalf("expected ErrSpecNotFound for unknown spec, got %v", err)
	}
}

func TestCommandErrorJSONAndPlainFormatting(t *testing.T) {
	plain := cli.NewCommandError(false, cli.ErrKindSpecNotFound, "spec not found: foo", core.ErrSpecNotFound)
	if plain.Error() != "spec not found: foo" {
		t.Fatalf("unexpected plain error: %q", plain.Error())
	}

	jsonErr := cli.NewCommandError(true, cli.ErrKindSpecNotFound, "spec not found: foo", core.ErrSpecNotFound)
	var payload cli.ErrorPayload
	if err := json.Unmarshal([]byte(jsonErr.Error()), &payload); err != nil {
		t.Fatalf("expected valid json error, got %q: %v", jsonErr.Error(), err)
	}
	if payload.Error.Kind != cli.ErrKindSpecNotFound || payload.Error.Message != "spec not found: foo" {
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

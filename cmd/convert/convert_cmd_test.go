package convert_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	convertcmd "github.com/KKogaa/rio/cmd/convert"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/convert"
	"github.com/KKogaa/rio/internal/openapi"
)

func TestConvertCommandJSONOutput(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	specsDir := filepath.Join(workDir, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		t.Fatalf("mkdir specs: %v", err)
	}
	writeTestFile(t, filepath.Join(specsDir, "get_users.json"), `{
  "name": "Get Users",
  "method": "GET",
  "url": "https://api.example.com/users",
  "headers": {"Authorization": "Bearer secret"}
}`)
	writeTestFile(t, filepath.Join(specsDir, "readme.txt"), "ignore me")

	cmd := convertcmd.NewCommand(convertcmd.Options{WorkDir: workDir})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"specs", "--output", "api.rio.yaml", "--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	var res convert.Result
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal stdout JSON: %v\noutput: %s", err, stdout.String())
	}

	if len(res.Converted) != 1 {
		t.Fatalf("expected 1 converted, got %d: %+v", len(res.Converted), res.Converted)
	}
	if res.Converted[0].OperationID != "get-users" || res.Converted[0].Method != "GET" || res.Converted[0].Path != "/users" {
		t.Errorf("unexpected converted entry: %+v", res.Converted[0])
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Reason != convert.SkipUnrelated {
		t.Errorf("unexpected skipped entries: %+v", res.Skipped)
	}

	outPath := filepath.Join(workDir, "api.rio.yaml")
	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Load converted doc: %v", err)
	}
	req, err := doc.Resolve("get-users", openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve get-users: %v", err)
	}
	if req.URL != "https://api.example.com/users" || req.Headers["Authorization"] != "Bearer secret" {
		t.Errorf("unexpected resolved request: %+v", req)
	}
}

func TestConvertCommandHumanOutput(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	specFile := filepath.Join(workDir, "post.json")
	writeTestFile(t, specFile, `{
  "name": "Create Item",
  "method": "POST",
  "url": "https://api.example.com/items",
  "body": {"title": "book"}
}`)

	cmd := convertcmd.NewCommand(convertcmd.Options{WorkDir: workDir})
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"post.json", "-o", "items.rio.yaml"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	out := stdout.String()
	if !strings.Contains(out, "Converted:") || !strings.Contains(out, "create-item") {
		t.Errorf("unexpected human output:\n%s", out)
	}
}

func TestConvertCommandOutputConflictWithoutOverwrite(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	writeTestFile(t, filepath.Join(workDir, "ping.json"), `{
  "name": "Ping",
  "method": "GET",
  "url": "https://api.example.com/ping"
}`)
	outPath := filepath.Join(workDir, "api.rio.yaml")
	writeTestFile(t, outPath, "keep-me")

	cmd := convertcmd.NewCommand(convertcmd.Options{WorkDir: workDir})
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"ping.json", "--output", "api.rio.yaml", "--json"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when output exists without --overwrite")
	}

	var payload cli.ErrorPayload
	if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
		t.Fatalf("expected JSON error payload, got %q: %v", err.Error(), unmarshalErr)
	}
	if payload.Error.Kind != "output_exists" {
		t.Errorf("error kind = %q, want output_exists", payload.Error.Kind)
	}

	after, readErr := os.ReadFile(outPath)
	if readErr != nil {
		t.Fatalf("read output: %v", readErr)
	}
	if string(after) != "keep-me" {
		t.Fatalf("existing output was overwritten: %q", string(after))
	}

	overwriteCmd := convertcmd.NewCommand(convertcmd.Options{WorkDir: workDir})
	var overwriteOut bytes.Buffer
	overwriteCmd.SetOut(&overwriteOut)
	overwriteCmd.SetArgs([]string{"ping.json", "--output", "api.rio.yaml", "--overwrite", "--json"})

	if err := overwriteCmd.Execute(); err != nil {
		t.Fatalf("Execute with --overwrite failed: %v", err)
	}
}

func TestConvertCommandNoValidSpecsExitsNonZeroAndReportsSkipped(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	writeTestFile(t, filepath.Join(workDir, "broken.json"), `{not-json`)

	cmd := convertcmd.NewCommand(convertcmd.Options{WorkDir: workDir})
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"broken.json", "--output", "out.rio.yaml", "--json"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected non-zero error when no valid specs exist")
	}

	var payload cli.ErrorPayload
	if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
		t.Fatalf("expected JSON error payload, got %q: %v", err.Error(), unmarshalErr)
	}
	if payload.Error.Kind != "no_valid_specs" {
		t.Errorf("error kind = %q, want no_valid_specs", payload.Error.Kind)
	}

	var res convert.Result
	if unmarshalErr := json.Unmarshal(stdout.Bytes(), &res); unmarshalErr != nil {
		t.Fatalf("expected JSON result with skipped list on stdout, got %q: %v", stdout.String(), unmarshalErr)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Reason != convert.SkipMalformed {
		t.Errorf("expected 1 malformed skipped entry, got %+v", res.Skipped)
	}

	if _, statErr := os.Stat(filepath.Join(workDir, "out.rio.yaml")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected output not to be created, statErr=%v", statErr)
	}
}

func TestConvertCommandMissingArgsOrOutputFlag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
	}{
		{name: "no inputs", args: []string{"--output", "out.yaml", "--json"}},
		{name: "no output flag", args: []string{"spec.json", "--json"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cmd := convertcmd.NewCommand(convertcmd.Options{WorkDir: t.TempDir()})
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected error")
			}
			var payload cli.ErrorPayload
			if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
				t.Fatalf("expected JSON error, got %q", err.Error())
			}
			if payload.Error.Kind != cli.ErrKindInvalidArgument {
				t.Errorf("error kind = %q, want %q", payload.Error.Kind, cli.ErrKindInvalidArgument)
			}
		})
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

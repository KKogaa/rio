package send_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/cmd/send"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
)

func TestSendJSONByNameFlagPositionalNameAndPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Test", "ok")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":42,"created":true}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	specRel := filepath.Join("nested", "create_user.json")
	specContent := fmt.Sprintf(`{"name":"Create User","method":"POST","url":%q,"headers":{"Content-Type":"application/json"},"body":{"name":"Ada"}}`, srv.URL)
	writeFile(t, filepath.Join(dir, specRel), specContent)

	cases := []struct {
		name string
		args []string
	}{
		{name: "positional spec name", args: []string{"Create User", "--json"}},
		{name: "flag --name", args: []string{"--name", "Create User", "--json"}},
		{name: "positional file path", args: []string{specRel, "--json"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := send.NewCommand(send.Options{
				WorkDir:  dir,
				Executor: core.NewHTTPExecutorWithClient(srv.Client()),
			})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(tc.args)

			if err := cmd.Execute(); err != nil {
				t.Fatalf("Execute returned error: %v", err)
			}

			raw := out.String()
			if strings.Contains(raw, "\x1b") {
				t.Fatalf("expected zero ANSI codes, got %q", raw)
			}

			var got send.SendOutput
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatalf("invalid JSON output: %v\nraw: %s", err, raw)
			}

			if got.Request.Name != "Create User" || got.Request.Method != "POST" || got.Request.URL != srv.URL {
				t.Fatalf("unexpected request summary: %+v", got.Request)
			}
			if got.Response.StatusCode != http.StatusCreated || got.Response.Status != "201 Created" {
				t.Fatalf("unexpected response status: %+v", got.Response)
			}
			if got.Response.Headers.Get("X-Test") != "ok" {
				t.Fatalf("missing X-Test header: %+v", got.Response.Headers)
			}
			bodyMap, ok := got.Response.Body.(map[string]any)
			if !ok || bodyMap["id"] != float64(42) {
				t.Fatalf("unexpected decoded body: %#v", got.Response.Body)
			}
			if got.Response.DurationMS < 0 {
				t.Fatalf("expected non-negative duration_ms, got %d", got.Response.DurationMS)
			}
		})
	}
}

func TestSendJSONStructuredErrors(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "broken.json"), `{invalid json`)

	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	unreachableURL := closedSrv.URL
	closedSrv.Close()
	writeFile(t, filepath.Join(dir, "unreachable.json"), fmt.Sprintf(`{"name":"Unreachable","method":"GET","url":%q}`, unreachableURL))

	cases := []struct {
		name         string
		args         []string
		expectedKind string
	}{
		{name: "missing spec path", args: []string{"missing.json", "--json"}, expectedKind: cli.ErrKindSpecNotFound},
		{name: "unknown spec name", args: []string{"--name", "Does Not Exist", "--json"}, expectedKind: cli.ErrKindSpecNotFound},
		{name: "malformed json spec", args: []string{"broken.json", "--json"}, expectedKind: cli.ErrKindInvalidSpec},
		{name: "unreachable url", args: []string{"unreachable.json", "--json"}, expectedKind: string(core.ErrKindNetwork)},
		{name: "missing arguments", args: []string{"--json"}, expectedKind: cli.ErrKindInvalidArgument},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := send.NewCommand(send.Options{
				WorkDir:  dir,
				Executor: core.NewHTTPExecutor(2 * time.Second),
			})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(tc.args)

			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if out.Len() != 0 {
				t.Fatalf("expected empty stdout on error, got %q", out.String())
			}

			var payload cli.ErrorPayload
			if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
				t.Fatalf("expected structured JSON error, got %q: %v", err.Error(), unmarshalErr)
			}
			if payload.Error.Kind != tc.expectedKind {
				t.Fatalf("expected error kind %q, got %q (full: %+v)", tc.expectedKind, payload.Error.Kind, payload)
			}
			if payload.Error.Message == "" {
				t.Fatalf("expected non-empty error message: %+v", payload)
			}
		})
	}
}

func TestSendFailFlagOn4xxAnd5xxOutputsPayloadAndErrors(t *testing.T) {
	statuses := []int{http.StatusNotFound, http.StatusInternalServerError}
	for _, code := range statuses {
		t.Run(fmt.Sprintf("HTTP_%d", code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(code)
				_, _ = w.Write([]byte(`{"error":"boom"}`))
			}))
			defer srv.Close()

			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "spec.json"), fmt.Sprintf(`{"name":"FailSpec","method":"GET","url":%q}`, srv.URL))

			cmd := send.NewCommand(send.Options{
				WorkDir:  dir,
				Executor: core.NewHTTPExecutorWithClient(srv.Client()),
			})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{"FailSpec", "--json", "--fail"})

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected non-nil error for HTTP %d with --fail", code)
			}

			var got send.SendOutput
			if unmarshalErr := json.Unmarshal(out.Bytes(), &got); unmarshalErr != nil {
				t.Fatalf("expected valid JSON response payload on stdout, got %q: %v", out.String(), unmarshalErr)
			}
			if got.Response.StatusCode != code {
				t.Fatalf("expected status_code %d, got %d", code, got.Response.StatusCode)
			}

			var cmdErr *cli.CommandError
			if !errors.As(err, &cmdErr) || cmdErr.Detail.Kind != cli.ErrKindHTTPStatus || cmdErr.Detail.StatusCode != code {
				t.Fatalf("expected CommandError with http_status %d, got %v", code, err)
			}
		})
	}
}

func TestSendNonTTYDisablesANSIWithoutJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hello":"world"}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "spec.json"), fmt.Sprintf(`{"name":"Hello","method":"GET","url":%q}`, srv.URL))

	cmd := send.NewCommand(send.Options{
		WorkDir:  dir,
		Executor: core.NewHTTPExecutorWithClient(srv.Client()),
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"Hello", "--verbose"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("expected no ANSI codes on non-TTY stdout, got %q", out.String())
	}
	if !strings.Contains(out.String(), "Request:") || !strings.Contains(out.String(), "Response:") {
		t.Fatalf("expected verbose sections in output, got %q", out.String())
	}
}

func TestSendBackwardCompatibleWithV0Examples(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	store := core.NewFileStore()
	for _, example := range []string{"../../examples/send_get_request.json", "../../examples/send_post_request.json"} {
		req, err := store.Load(example)
		if err != nil {
			t.Fatalf("failed to load v0 example %s: %v", example, err)
		}
		req.URL = srv.URL

		dir := t.TempDir()
		saved, err := store.Save(filepath.Join(dir, "spec.json"), req)
		if err != nil {
			t.Fatalf("save spec: %v", err)
		}

		cmd := send.NewCommand(send.Options{
			WorkDir:  dir,
			Executor: core.NewHTTPExecutorWithClient(srv.Client()),
		})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{saved, "--json"})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute failed for %s: %v", example, err)
		}
		var got send.SendOutput
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("invalid json for %s: %v", example, err)
		}
		if got.Response.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for %s, got %d", example, got.Response.StatusCode)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

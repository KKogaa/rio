package send_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KKogaa/rio/cmd/send"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
)

func openAPIDocWithServer(serverURL string) string {
	return fmt.Sprintf(`openapi: 3.0.3
info:
  title: Users API
  version: "1.0"
servers:
  - url: %s
paths:
  /users/{id}:
    get:
      operationId: getUser
      summary: Get user by id
      parameters:
        - name: id
          in: path
          required: true
          examples:
            ada:
              value: "42"
            grace:
              value: "99"
        - name: expand
          in: query
          example: profile
        - name: X-Trace
          in: header
          example: trace-1
      responses:
        "200":
          description: OK
  /users:
    post:
      operationId: createUser
      summary: Create user
      requestBody:
        content:
          application/json:
            examples:
              ada:
                value:
                  name: Ada
                  role: admin
              grace:
                value:
                  name: Grace
                  role: engineer
      responses:
        "201":
          description: Created
  /missing-param/{slug}:
    get:
      operationId: getBySlug
      parameters:
        - name: slug
          in: path
          required: true
      responses:
        "200":
          description: OK
`, serverURL)
}

func TestSendByOperationIDAndMethodPathJSON(t *testing.T) {
	var lastPath, lastQuery, lastHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastPath = r.URL.Path
		lastQuery = r.URL.RawQuery
		lastHeader = r.Header.Get("X-Trace")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Test", "ok")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":42,"name":"Ada"}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	docRel := filepath.Join("api", "users.yaml")
	writeFile(t, filepath.Join(dir, docRel), openAPIDocWithServer(srv.URL))

	cases := []struct {
		name     string
		selector string
	}{
		{name: "by operationId", selector: "getUser"},
		{name: "by METHOD /path", selector: "GET /users/{id}"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := send.NewCommand(send.Options{
				WorkDir:  dir,
				Executor: core.NewHTTPExecutorWithClient(srv.Client()),
			})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{docRel, tc.selector, "--json"})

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

			if lastPath != "/users/42" || lastQuery != "expand=profile" || lastHeader != "trace-1" {
				t.Fatalf("unexpected server request: path=%q query=%q header=%q", lastPath, lastQuery, lastHeader)
			}
			if got.Request.Document != "api/users.yaml" || got.Request.OperationID != "getUser" || got.Request.Method != "GET" {
				t.Fatalf("unexpected request summary: %+v", got.Request)
			}
			if got.Request.URL != srv.URL+"/users/42?expand=profile" {
				t.Fatalf("unexpected request url: %q", got.Request.URL)
			}
			if got.Response.StatusCode != http.StatusOK || got.Response.Status != "200 OK" {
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

func TestSendOverridesReflectInSentRequest(t *testing.T) {
	var (
		gotPath        string
		gotQuery       string
		gotAccept      string
		gotAuth        string
		gotContentType string
		gotBody        string
	)
	overrideSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAccept = r.Header.Get("Accept")
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer overrideSrv.Close()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "users.yaml"), openAPIDocWithServer("http://127.0.0.1:1"))

	t.Run("server param header and body overrides", func(t *testing.T) {
		cmd := send.NewCommand(send.Options{
			WorkDir:  dir,
			Executor: core.NewHTTPExecutorWithClient(overrideSrv.Client()),
		})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{
			"users.yaml", "createUser", "--json",
			"--server", overrideSrv.URL,
			"--param", "dry_run=true",
			"--header", "Authorization: Bearer secret",
			"--header", "Accept: application/json, text/plain",
			"--body", `{"name":"Linus","role":"maintainer"}`,
		})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}

		if gotPath != "/users" || gotQuery != "dry_run=true" {
			t.Fatalf("unexpected path/query: %q %q", gotPath, gotQuery)
		}
		if gotAuth != "Bearer secret" || gotAccept != "application/json, text/plain" {
			t.Fatalf("unexpected headers: auth=%q accept=%q", gotAuth, gotAccept)
		}
		if gotContentType != "application/json" {
			t.Fatalf("expected default content-type application/json, got %q", gotContentType)
		}
		var sentBody map[string]any
		if err := json.Unmarshal([]byte(gotBody), &sentBody); err != nil {
			t.Fatalf("invalid sent body %q: %v", gotBody, err)
		}
		if sentBody["name"] != "Linus" {
			t.Fatalf("unexpected sent body: %+v", sentBody)
		}
	})

	t.Run("named example override", func(t *testing.T) {
		cmd := send.NewCommand(send.Options{
			WorkDir:  dir,
			Executor: core.NewHTTPExecutorWithClient(overrideSrv.Client()),
		})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{
			"users.yaml", "getUser", "--json",
			"--server", overrideSrv.URL,
			"--example", "grace",
		})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}
		if gotPath != "/users/99" {
			t.Fatalf("expected /users/99 from example grace, got %q", gotPath)
		}
	})

	t.Run("param overrides example value", func(t *testing.T) {
		cmd := send.NewCommand(send.Options{
			WorkDir:  dir,
			Executor: core.NewHTTPExecutorWithClient(overrideSrv.Client()),
		})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{
			"users.yaml", "getUser", "--json",
			"--server", overrideSrv.URL,
			"--example", "grace",
			"--param", "id=123",
			"--param", "expand=full",
		})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}
		if gotPath != "/users/123" || gotQuery != "expand=full" {
			t.Fatalf("expected /users/123?expand=full, got %s?%s", gotPath, gotQuery)
		}
	})

	t.Run("raw string body override", func(t *testing.T) {
		cmd := send.NewCommand(send.Options{
			WorkDir:  dir,
			Executor: core.NewHTTPExecutorWithClient(overrideSrv.Client()),
		})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{
			"users.yaml", "createUser", "--json",
			"--server", overrideSrv.URL,
			"--header", "Content-Type: text/plain",
			"--body", "plain-text-payload",
		})

		if err := cmd.Execute(); err != nil {
			t.Fatalf("Execute returned error: %v", err)
		}
		if gotBody != "plain-text-payload" || gotContentType != "text/plain" {
			t.Fatalf("expected plain-text-payload with text/plain, got body=%q content-type=%q", gotBody, gotContentType)
		}
	})
}

func TestSendStructuredErrorsSendNothing(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	unreachableURL := closedSrv.URL
	closedSrv.Close()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "users.yaml"), openAPIDocWithServer(srv.URL))
	writeFile(t, filepath.Join(dir, "no_server.yaml"), `openapi: 3.0.3
info:
  title: No Server
  version: "1.0"
paths:
  /ping:
    get:
      operationId: ping
      responses:
        "200":
          description: OK
`)
	writeFile(t, filepath.Join(dir, "broken.yaml"), "openapi: [invalid")
	writeFile(t, filepath.Join(dir, "unreachable.yaml"), openAPIDocWithServer(unreachableURL))

	cases := []struct {
		name              string
		args              []string
		expectedKind      string
		expectedParam     string
		expectedAvailable []string
	}{
		{
			name:              "unknown operation includes available operations",
			args:              []string{"users.yaml", "doesNotExist", "--json"},
			expectedKind:      cli.ErrKindOperationNotFound,
			expectedAvailable: []string{"getBySlug", "createUser", "getUser"},
		},
		{
			name:              "unknown example includes available examples",
			args:              []string{"users.yaml", "getUser", "--example", "nope", "--json"},
			expectedKind:      cli.ErrKindExampleNotFound,
			expectedAvailable: []string{"ada", "grace"},
		},
		{
			name:          "missing required parameter",
			args:          []string{"users.yaml", "getBySlug", "--json"},
			expectedKind:  cli.ErrKindMissingParameter,
			expectedParam: "slug",
		},
		{
			name:         "missing server URL",
			args:         []string{"no_server.yaml", "ping", "--json"},
			expectedKind: cli.ErrKindMissingServerURL,
		},
		{
			name:         "missing document",
			args:         []string{"missing.yaml", "getUser", "--json"},
			expectedKind: cli.ErrKindSpecNotFound,
		},
		{
			name:         "malformed document",
			args:         []string{"broken.yaml", "getUser", "--json"},
			expectedKind: cli.ErrKindInvalidSpec,
		},
		{
			name:         "missing arguments",
			args:         []string{"users.yaml", "--json"},
			expectedKind: cli.ErrKindInvalidArgument,
		},
		{
			name:         "invalid param format",
			args:         []string{"users.yaml", "getUser", "--param", "badparam", "--json"},
			expectedKind: cli.ErrKindInvalidArgument,
		},
		{
			name:         "invalid header format",
			args:         []string{"users.yaml", "getUser", "--header", "BadHeader", "--json"},
			expectedKind: cli.ErrKindInvalidArgument,
		},
		{
			name:         "unreachable server",
			args:         []string{"unreachable.yaml", "getUser", "--json"},
			expectedKind: string(core.ErrKindNetwork),
		},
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
			if tc.expectedParam != "" && payload.Error.Parameter != tc.expectedParam {
				t.Fatalf("expected parameter %q, got %q", tc.expectedParam, payload.Error.Parameter)
			}
			if len(tc.expectedAvailable) > 0 && !slices.Equal(payload.Error.Available, tc.expectedAvailable) {
				t.Fatalf("expected available %v, got %v", tc.expectedAvailable, payload.Error.Available)
			}
		})
	}

	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests sent on error cases, got %d", hits.Load())
	}
}

func TestSendRejectsLegacyRioSpecWithConvertHint(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "old.json"), fmt.Sprintf(`{"name":"Old Spec","method":"GET","url":%q}`, srv.URL))

	cases := []struct {
		name     string
		args     []string
		jsonMode bool
	}{
		{name: "single arg plain", args: []string{"old.json"}, jsonMode: false},
		{name: "single arg json", args: []string{"old.json", "--json"}, jsonMode: true},
		{name: "two args plain", args: []string{"old.json", "Old Spec"}, jsonMode: false},
		{name: "two args json", args: []string{"old.json", "Old Spec", "--json"}, jsonMode: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := send.NewCommand(send.Options{
				WorkDir:  dir,
				Executor: core.NewHTTPExecutorWithClient(srv.Client()),
			})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(tc.args)

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error for legacy rio JSON spec")
			}
			if !strings.Contains(err.Error(), "rio convert") {
				t.Fatalf("expected error to point to rio convert, got %q", err.Error())
			}
			if tc.jsonMode {
				var payload cli.ErrorPayload
				if unmarshalErr := json.Unmarshal([]byte(err.Error()), &payload); unmarshalErr != nil {
					t.Fatalf("expected valid JSON error, got %q: %v", err.Error(), unmarshalErr)
				}
				if payload.Error.Kind != cli.ErrKindLegacySpecFormat {
					t.Fatalf("expected kind %q, got %q", cli.ErrKindLegacySpecFormat, payload.Error.Kind)
				}
			}
		})
	}

	if hits.Load() != 0 {
		t.Fatalf("expected 0 requests sent for legacy spec, got %d", hits.Load())
	}
}

func TestSendRemovedNameFlagRejected(t *testing.T) {
	cmd := send.NewCommand(send.Options{WorkDir: t.TempDir()})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--name", "getUser"})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for removed --name flag")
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
			writeFile(t, filepath.Join(dir, "api.yaml"), openAPIDocWithServer(srv.URL))

			cmd := send.NewCommand(send.Options{
				WorkDir:  dir,
				Executor: core.NewHTTPExecutorWithClient(srv.Client()),
			})
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{"api.yaml", "getUser", "--json", "--fail"})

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
	writeFile(t, filepath.Join(dir, "api.yaml"), openAPIDocWithServer(srv.URL))

	cmd := send.NewCommand(send.Options{
		WorkDir:  dir,
		Executor: core.NewHTTPExecutorWithClient(srv.Client()),
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"api.yaml", "getUser", "--verbose"})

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

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

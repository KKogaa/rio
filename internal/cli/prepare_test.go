package cli_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
)

const usersDoc = `openapi: 3.0.3
info: {title: T, version: "1"}
servers:
  - url: "{{base}}"
paths:
  /users/{id}:
    get:
      operationId: getUser
      parameters:
        - {name: id, in: path, required: true, example: "{{id}}"}
        - {name: X-Trace, in: header, example: from-case}
      responses:
        "200": {description: ok}
`

func newProject(t *testing.T) (*store.Store, string) {
	t.Helper()
	ctx := context.Background()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path, err := store.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	dir := t.TempDir()
	writeDoc(t, dir, "users.yaml")
	for name, id := range map[string]string{"dev": "dev-id", "prod": "prod-id"} {
		err := st.PutEnvironment(ctx, dir, env.Environment{Name: name, Vars: []env.Var{
			{Key: "base", Value: "http://" + name + ".invalid"},
			{Key: "id", Value: id},
			{Key: "api_token", Value: "fake-" + name + "-token-value"},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetActiveEnvironment(ctx, dir, "dev"); err != nil {
		t.Fatal(err)
	}
	return st, dir
}

func writeDoc(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(usersDoc), 0o600); err != nil {
		t.Fatal(err)
	}
}

func values(vars []env.Var) []string {
	var out []string
	for _, v := range vars {
		out = append(out, v.Value)
	}
	return out
}

func header(headers map[string]string, name string) string {
	for key, value := range headers {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

func TestPrepareProjectSendEnvironmentsAndVars(t *testing.T) {
	st, dir := newProject(t)
	tests := []struct {
		name    string
		env     string
		extra   map[string]string
		wantEnv string
		wantURL string
		secrets []string
	}{
		{name: "active by default", wantEnv: "dev", wantURL: "http://dev.invalid/users/dev-id", secrets: []string{"fake-dev-token-value"}},
		{name: "explicit", env: "prod", wantEnv: "prod", wantURL: "http://prod.invalid/users/prod-id", secrets: []string{"fake-prod-token-value"}},
		{
			name: "none", env: cli.NoEnvironment, extra: map[string]string{"base": "http://x.invalid", "id": "1"},
			wantURL: "http://x.invalid/users/1",
		},
		{
			name: "extra vars win", extra: map[string]string{"id": "extra-id", "api_token": "fake-extra-token-value"},
			wantEnv: "dev", wantURL: "http://dev.invalid/users/extra-id",
			secrets: []string{"fake-dev-token-value", "fake-extra-token-value"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := cli.PrepareProjectSend(context.Background(), st, cli.ProjectSendInput{
				Dir: dir, Selector: "getUser", Env: tt.env, ExtraVars: tt.extra,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Env != tt.wantEnv || got.Request.URL != tt.wantURL || got.RelPath != "users.yaml" {
				t.Errorf("env %q url %q document %q", got.Env, got.Request.URL, got.RelPath)
			}
			if secrets := values(got.Secrets); !slices.Equal(secrets, tt.secrets) {
				t.Errorf("secrets = %q, want %q", secrets, tt.secrets)
			}
		})
	}
}

func TestPrepareProjectSendKeepsReplacedSecretMasked(t *testing.T) {
	st, dir := newProject(t)
	ctx := context.Background()
	err := st.PutEnvironment(ctx, dir, env.Environment{Name: "dev", Vars: []env.Var{
		{Key: "base", Value: "http://dev.invalid"},
		{Key: "id", Value: "fake-hidden-value", Secret: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := cli.PrepareProjectSend(ctx, st, cli.ProjectSendInput{
		Dir: dir, Selector: "getUser", ExtraVars: map[string]string{"id": "fake-replacing-value"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if secrets := values(got.Secrets); !slices.Equal(secrets, []string{"fake-hidden-value", "fake-replacing-value"}) {
		t.Errorf("secrets = %q", secrets)
	}
}

func TestPrepareProjectSendSavedEditAndOverlay(t *testing.T) {
	st, dir := newProject(t)
	err := st.PutOverride(context.Background(), dir, store.Override{
		OpKey:   store.OpKey("users.yaml", "GET", "/users/{id}"),
		Params:  map[string]string{"id": "saved-id"},
		Headers: map[string]string{"X-Trace": "from-saved", "Authorization": "fake-saved-value"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		saved     bool
		overlay   openapi.ResolveOptions
		wantURL   string
		wantTrace string
	}{
		{name: "applied", saved: true, wantURL: "http://dev.invalid/users/saved-id", wantTrace: "from-saved"},
		{name: "skipped", wantURL: "http://dev.invalid/users/dev-id", wantTrace: "from-case"},
		{
			name: "overlay wins", saved: true,
			overlay: openapi.ResolveOptions{Params: map[string]string{"id": "step-id"}, Headers: map[string]string{"x-trace": "from-step"}},
			wantURL: "http://dev.invalid/users/step-id", wantTrace: "from-step",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := cli.PrepareProjectSend(context.Background(), st, cli.ProjectSendInput{
				Dir: dir, Document: "users.yaml", Selector: "GET /users/{id}", SavedEdits: tt.saved, Overlay: tt.overlay,
			})
			if err != nil {
				t.Fatal(err)
			}
			trace := header(got.Request.Headers, "x-trace")
			if got.Request.URL != tt.wantURL || trace != tt.wantTrace {
				t.Errorf("url %q trace %q", got.Request.URL, trace)
			}
			hasSaved := slices.ContainsFunc(got.Secrets, func(v env.Var) bool { return v.Value == "fake-saved-value" })
			if hasSaved != tt.saved {
				t.Errorf("saved secret listed = %v, want %v", hasSaved, tt.saved)
			}
		})
	}
}

func TestPrepareProjectSendErrors(t *testing.T) {
	st, dir := newProject(t)
	ctx := context.Background()

	got, err := cli.PrepareProjectSend(ctx, st, cli.ProjectSendInput{
		Dir: dir, Selector: "getUser", Overlay: openapi.ResolveOptions{Headers: map[string]string{"X-A": "{{nope}} {{api_token}}"}},
	})
	var unknownVars *cli.UnknownVarsError
	if !errors.As(err, &unknownVars) || !slices.Equal(unknownVars.Names, []string{"nope"}) || unknownVars.Env != "dev" {
		t.Fatalf("unknown vars error = %v", err)
	}
	if strings.Contains(err.Error(), "token-value") || got.Env != "dev" || len(got.Secrets) != 1 {
		t.Errorf("error %q env %q secrets %d", err, got.Env, len(got.Secrets))
	}

	var unknownEnv *cli.UnknownEnvironmentError
	if _, err := cli.PrepareProjectSend(ctx, st, cli.ProjectSendInput{Dir: dir, Selector: "getUser", Env: "qa"}); !errors.As(err, &unknownEnv) {
		t.Errorf("unknown env error = %v", err)
	}
	var cmdErr *cli.CommandError
	_, err = cli.PrepareProjectSend(ctx, st, cli.ProjectSendInput{Dir: dir, Selector: "missing"})
	if !errors.As(err, &cmdErr) || cmdErr.Detail.Kind != cli.ErrKindOperationNotFound {
		t.Errorf("missing operation error = %v", err)
	}

	writeDoc(t, dir, "copy.yaml")
	_, err = cli.PrepareProjectSend(ctx, st, cli.ProjectSendInput{Dir: dir, Selector: "getUser"})
	if err == nil || !strings.Contains(err.Error(), "copy.yaml, users.yaml") {
		t.Errorf("ambiguous error = %v", err)
	}
}

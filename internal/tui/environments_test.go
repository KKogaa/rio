package tui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

const secretValue = "fake-secret-value"

func envSpecYAML(serverURL string) string {
	return `openapi: "3.1.0"
info:
  title: Env
  version: "1"
servers:
  - url: "` + serverURL + `"
paths:
  /items/{id}:
    post:
      operationId: putItem
      parameters:
        - name: id
          in: path
          required: true
          example: "{{itemId}}"
        - name: q
          in: query
          example: "{{term}}"
        - name: Authorization
          in: header
          example: "Bearer {{token}}"
        - name: X-Trace
          in: header
          example: "{{trace}}"
      requestBody:
        content:
          application/json:
            example:
              name: "{{term}}"
              nested: ["{{token}}"]
      responses:
        "200":
          description: ok
`
}

func newEnv(m tui.Model, name, vars string) tui.Model {
	m = pressR(m, 'E')
	m = pressR(m, 'n')
	m = typeText(m, name)
	m = pressDrain(m, tea.KeyEnter)
	m = pressR(m, 'e')
	m = typeVarLines(m, vars)
	m = pressDrain(m, tea.KeyCtrlS)
	m = pressDrain(m, tea.KeyEnter)
	return pressType(m, tea.KeyEsc)
}

func typeVarLines(m tui.Model, vars string) tui.Model {
	for i, line := range strings.Split(vars, "\n") {
		if i > 0 {
			m = pressType(m, tea.KeyEnter)
		}
		m = typeText(m, line)
	}
	return m
}

func devVars(serverURL string) string {
	return "baseUrl=" + serverURL + "\nitemId=42\nterm=blue\ntrace=t-1\ntoken=" + secretValue
}

func envModel(t *testing.T, serverURL string) (tui.Model, string, string) {
	t.Helper()
	dir, db := t.TempDir(), filepath.Join(t.TempDir(), "rio.db")
	writeTestFile(t, dir, "env.yaml", envSpecYAML(serverURL))
	m, quit := startRio(t, dir, db)
	t.Cleanup(quit)
	return m, dir, db
}

func TestSendSubstitutesEverywhere(t *testing.T) {
	rec := newRecorder(t)
	m, _, _ := envModel(t, "{{baseUrl}}")
	m = newEnv(m, "dev", devVars(rec.srv.URL))

	sendSelected(m)
	got := rec.last(t)
	if got.Query != "q=blue" {
		t.Fatalf("query = %q", got.Query)
	}
	if got.Headers.Get("Authorization") != "Bearer "+secretValue || got.Headers.Get("X-Trace") != "t-1" {
		t.Fatalf("headers = %v", got.Headers)
	}
	if want := `{"name":"blue","nested":["` + secretValue + `"]}`; got.Body != want {
		t.Fatalf("body = %q, want %q", got.Body, want)
	}
}

func TestSecretIsMaskedEverywhereItIsShown(t *testing.T) {
	rec := newRecorder(t)
	m, _, _ := envModel(t, "{{baseUrl}}")
	m = newEnv(m, "dev", devVars(rec.srv.URL))

	for name, view := range map[string]string{"request pane": m.View(), "env list": pressR(m, 'E').View()} {
		if strings.Contains(view, secretValue) || !strings.Contains(view, "****") {
			t.Fatalf("%s must mask the secret:\n%s", name, view)
		}
	}
	editor := pressR(m, 'e').View()
	if strings.Contains(editor, secretValue) || !strings.Contains(editor, "{{token}}") {
		t.Fatalf("editor must keep the template:\n%s", editor)
	}
}

func TestSecretInURLIsMaskedInTransportError(t *testing.T) {
	dir := t.TempDir()
	// Port 1 on loopback refuses the connection, and the error repeats the URL.
	writeTestFile(t, dir, "env.yaml", strings.Replace(envSpecYAML("http://127.0.0.1:1"), `"{{term}}"`, `"{{token}}"`, 1))
	m, quit := startRio(t, dir, filepath.Join(t.TempDir(), "rio.db"))
	defer quit()
	m = newEnv(m, "dev", devVars("unused"))

	m = sendSelected(m)
	if view := m.View(); !strings.Contains(view, "ERROR") || !strings.Contains(view, "q=****") || strings.Contains(view, secretValue) {
		t.Fatalf("error must not show the secret:\n%s", view)
	}
}

func TestUnknownVariableBlocksSend(t *testing.T) {
	rec := newRecorder(t)
	m, _, _ := envModel(t, rec.srv.URL)
	m = newEnv(m, "dev", "itemId=1\nterm=x")

	if !strings.Contains(m.View(), "unknown variables: token, trace") {
		t.Fatalf("preview must name unknown variables:\n%s", m.View())
	}
	m = sendSelected(m)
	if n := len(rec.all()); n != 0 {
		t.Fatalf("server got %d requests", n)
	}
	view := m.View()
	if !strings.Contains(view, "(env dev)") || !strings.Contains(view, "to add them") {
		t.Fatalf("expected blocking error:\n%s", view)
	}
}

func TestUnknownServerVariableBlocksSendWithoutPrompt(t *testing.T) {
	m, _, _ := envModel(t, "{{baseUrl}}")

	m = sendSelected(m)
	view := m.View()
	if !strings.Contains(view, "baseUrl") || !strings.Contains(view, "(env none)") {
		t.Fatalf("expected unknown baseUrl error:\n%s", view)
	}
	if strings.Contains(view, "Saved for this document") {
		t.Fatalf("server prompt must not open:\n%s", view)
	}
}

func TestSwitchingEnvChangesPreviewAndDeleteFallsBackToNone(t *testing.T) {
	m, _, _ := envModel(t, "{{baseUrl}}")
	m = newEnv(m, "dev", devVars("http://dev.localhost"))
	m = newEnv(m, "qa", strings.Replace(devVars("http://qa.localhost"), "term=blue", "term=green", 1))

	if view := m.View(); !strings.Contains(view, "env: qa") || !strings.Contains(view, "qa.localhost") || !strings.Contains(view, "green") {
		t.Fatalf("expected qa preview:\n%s", view)
	}
	m = pressR(m, 'E')
	m = pressType(m, tea.KeyUp)
	m = pressDrain(m, tea.KeyEnter)
	if view := pressType(m, tea.KeyEsc).View(); !strings.Contains(view, "env: dev") || !strings.Contains(view, "dev.localhost") || !strings.Contains(view, "blue") {
		t.Fatalf("expected dev preview:\n%s", view)
	}

	m = pressR(m, 'd')
	if !strings.Contains(m.View(), "delete dev? y/n") {
		t.Fatalf("expected confirmation:\n%s", m.View())
	}
	m = pressR(m, 'y')
	if view := pressType(m, tea.KeyEsc).View(); !strings.Contains(view, "env: none") || !strings.Contains(view, "unknown variables") {
		t.Fatalf("expected no env:\n%s", view)
	}
}

func TestEnvironmentsPersistAcrossRestart(t *testing.T) {
	rec := newRecorder(t)
	m, dir, db := envModel(t, "{{baseUrl}}")
	newEnv(m, "dev", devVars(rec.srv.URL))

	m, quit := startRio(t, dir, db)
	defer quit()
	if !strings.Contains(m.View(), "env: dev") {
		t.Fatalf("active env not restored:\n%s", m.View())
	}
	sendSelected(m)
	rec.last(t)
}

func TestVarEditorRejectsBadLinesAndDuplicateNames(t *testing.T) {
	m, _, _ := envModel(t, "{{baseUrl}}")
	m = newEnv(m, "dev", "a=1")

	m = pressR(m, 'E')
	m = pressR(m, 'e')
	m = pressType(m, tea.KeyEnter)
	m = typeText(m, "oops")
	m = pressDrain(m, tea.KeyCtrlS)
	if !strings.Contains(m.View(), "line 2: expected KEY=value") {
		t.Fatalf("expected line error:\n%s", m.View())
	}
	m = pressType(m, tea.KeyEsc)
	m = pressR(m, 'n')
	m = typeText(m, "dev")
	m = pressDrain(m, tea.KeyEnter)
	if !strings.Contains(m.View(), "already exists") {
		t.Fatalf("expected duplicate error:\n%s", m.View())
	}
}

func TestEditedTemplateRequestSendsExpandedValues(t *testing.T) {
	rec := newRecorder(t)
	m, _, _ := envModel(t, "{{baseUrl}}")
	m = newEnv(m, "dev", devVars(rec.srv.URL))

	m = pressR(m, 'e')
	m = pressDrain(m, tea.KeyCtrlS)
	if m.EditorOpen() {
		t.Fatalf("apply failed:\n%s", m.View())
	}
	sendSelected(m)
	got := rec.last(t)
	if got.Headers.Get("Authorization") != "Bearer "+secretValue || !strings.Contains(got.Body, secretValue) {
		t.Fatalf("got %v %q", got.Headers, got.Body)
	}
}

func TestHandoffContextKeepsSecretPlaceholder(t *testing.T) {
	rec := newRecorder(t)
	dir, runtime := t.TempDir(), t.TempDir()
	writeTestFile(t, dir, "env.yaml", envSpecYAML("{{baseUrl}}"))
	f := &fakeHandoff{env: map[string]string{"TMUX": "1"}, runtimeDir: runtime}
	m := tui.NewModelWith(tui.WithSpecsDir(dir), tui.WithHandoffDeps(f.deps()))
	m = initLoadedModel(t, m, 140, 40)
	m = newEnv(m, "dev", devVars(rec.srv.URL))
	// The echoed body carries the secret back into the latest response.
	rec.echo = true
	m = sendSelected(m)

	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	drainCmds(m, cmd)

	files, err := filepath.Glob(filepath.Join(runtime, "rio-context-*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("context files = %v, %v; status %q", files, err, m.StatusMessage())
	}
	content, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), secretValue) {
		t.Fatalf("context leaks the secret:\n%s", content)
	}
	if !strings.Contains(string(content), "{{token}}") || !strings.Contains(string(content), "blue") {
		t.Fatalf("expected placeholder and plain values:\n%s", content)
	}
}

func handoffContext(t *testing.T, secret string, change func(tui.Model) tui.Model) string {
	t.Helper()
	rec := newRecorder(t)
	rec.echo = true
	dir, runtime := t.TempDir(), t.TempDir()
	writeTestFile(t, dir, "env.yaml", envSpecYAML("{{baseUrl}}"))
	f := &fakeHandoff{env: map[string]string{"TMUX": "1"}, runtimeDir: runtime}
	m := tui.NewModelWith(tui.WithSpecsDir(dir), tui.WithHandoffDeps(f.deps()))
	m = initLoadedModel(t, m, 140, 40)
	m = newEnv(m, "dev", strings.Replace(devVars(rec.srv.URL), secretValue, secret, 1))
	m = change(sendSelected(m))

	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	drainCmds(m, cmd)
	files, err := filepath.Glob(filepath.Join(runtime, "rio-context-*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("context files = %v, %v; status %q", files, err, m.StatusMessage())
	}
	content, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestHandoffScrubsSecretsWithQuotesAndHTMLCharacters(t *testing.T) {
	content := handoffContext(t, `fa"ke&<word>9`, func(m tui.Model) tui.Model { return m })
	if strings.Contains(content, "word") {
		t.Fatalf("context leaks the secret:\n%s", content)
	}
}

func TestHandoffScrubsSecretsDeletedAfterSend(t *testing.T) {
	content := handoffContext(t, secretValue, func(m tui.Model) tui.Model {
		m = pressR(m, 'E')
		m = pressR(m, 'd')
		m = pressR(m, 'y')
		return pressType(m, tea.KeyEsc)
	})
	if strings.Contains(content, secretValue) {
		t.Fatalf("context leaks the deleted secret:\n%s", content)
	}
}

func TestParamVariablesAreEscapedInTheURL(t *testing.T) {
	rec := newRecorder(t)
	m, _, _ := envModel(t, "{{baseUrl}}")
	m = newEnv(m, "dev", strings.Replace(devVars(rec.srv.URL), "term=blue", "term=a&admin=1#x", 1))

	sendSelected(m)
	if got, want := rec.last(t).Query, "q=a%26admin%3D1%23x"; got != want {
		t.Fatalf("query = %q, want %q", got, want)
	}
}

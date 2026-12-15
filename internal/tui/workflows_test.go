package tui_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
	"github.com/KKogaa/rio/internal/tui"
	"github.com/KKogaa/rio/internal/workflow"
	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

func drainWorkflowCmds(m tui.Model, cmd tea.Cmd) tui.Model {
	if cmd == nil {
		return m
	}
	queue := []tea.Cmd{cmd}
	for range 100 {
		if len(queue) == 0 {
			return m
		}
		cur := queue[0]
		queue = queue[1:]
		var next []tea.Cmd
		m, next = applyWorkflowBatch(m, cur)
		queue = append(queue, next...)
	}
	return m
}

func applyWorkflowBatch(m tui.Model, cmd tea.Cmd) (tui.Model, []tea.Cmd) {
	if cmd == nil {
		return m, nil
	}
	var nextCmds []tea.Cmd
	for _, msg := range runBatchCmds(cmd) {
		if isIgnoredWorkflowTestMsg(msg) {
			continue
		}
		next, nextCmd := m.Update(msg)
		m = next.(tui.Model)
		if nextCmd != nil {
			nextCmds = append(nextCmds, nextCmd)
		}
	}
	return m, nextCmds
}

func isIgnoredWorkflowTestMsg(msg tea.Msg) bool {
	if msg == nil {
		return true
	}
	switch msg.(type) {
	case spinner.TickMsg, cursor.BlinkMsg:
		return true
	default:
		return false
	}
}

func pressWorkflowKey(m tui.Model, msg tea.KeyMsg) tui.Model {
	next, cmd := m.Update(msg)
	return drainWorkflowCmds(next.(tui.Model), cmd)
}

func pressWorkflowRune(m tui.Model, r rune) tui.Model {
	return pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
}

func newWorkflowTestModel(t *testing.T, specsDir string, opts ...tui.Option) tui.Model {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	allOpts := append([]tui.Option{
		tui.WithSpecsDir(specsDir),
		tui.WithTimeout(5 * time.Second),
	}, opts...)
	m := tui.NewModelWith(allOpts...)
	return initLoadedModel(t, m, 120, 32)
}

func writeWorkflowFile(t *testing.T, w workflow.Workflow) string {
	t.Helper()
	dir, err := workflow.DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir: %v", err)
	}
	path, err := workflow.Save(context.Background(), dir, w)
	if err != nil {
		t.Fatalf("Save workflow %s: %v", w.Name, err)
	}
	return path
}

func TestWorkflowsListEmptyAndOpenViaKeyAndFinder(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	m := newWorkflowTestModel(t, specsDir)

	m = pressWorkflowRune(m, 'W')
	v := m.View()
	if !strings.Contains(v, "No workflows · n to create one") {
		t.Fatalf("expected empty state:\n%s", v)
	}
	if !strings.Contains(v, "n new") || !strings.Contains(v, "esc close") {
		t.Fatalf("expected list contextual help:\n%s", v)
	}

	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if strings.Contains(m.View(), "No workflows · n to create one") {
		t.Fatalf("expected esc to return to workbench")
	}

	m = openFinder(t, m, "workflows")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "No workflows · n to create one") {
		t.Fatalf("finder action should open workflows list:\n%s", m.View())
	}
}

func TestWorkflowCreateScaffoldAndDelete(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	m := newWorkflowTestModel(t, specsDir)

	m = pressWorkflowRune(m, 'W')
	m = pressWorkflowRune(m, 'n')
	if !strings.Contains(m.View(), "enter create") {
		t.Fatalf("expected naming contextual help:\n%s", m.View())
	}
	m = typeText(m, "pet-flow")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	v := m.View()
	if !strings.Contains(v, "pet-flow") || !strings.Contains(v, "1 step") {
		t.Fatalf("expected created workflow in list:\n%s", v)
	}

	dir, err := workflow.DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir: %v", err)
	}
	loaded, err := workflow.Load(context.Background(), dir, "pet-flow")
	if err != nil {
		t.Fatalf("Load created workflow: %v", err)
	}
	if len(loaded.Steps) != 1 || loaded.Steps[0].Operation != "createPet" {
		t.Fatalf("scaffold step = %+v, want createPet", loaded.Steps)
	}

	// Delete cancelled with n
	m = pressWorkflowRune(m, 'd')
	if !strings.Contains(m.View(), "delete pet-flow? y/n") || !strings.Contains(m.View(), "y delete") {
		t.Fatalf("expected delete confirmation and help:\n%s", m.View())
	}
	m = pressWorkflowRune(m, 'n')
	if !strings.Contains(m.View(), "pet-flow") {
		t.Fatalf("workflow should remain after cancelling delete")
	}

	// Delete confirmed with y
	m = pressWorkflowRune(m, 'd')
	m = pressWorkflowRune(m, 'y')
	if !strings.Contains(m.View(), "No workflows · n to create one") {
		t.Fatalf("expected empty list after delete:\n%s", m.View())
	}
}

func TestWorkflowOpenInExternalEditorReloads(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	path := writeWorkflowFile(t, workflow.Scaffold("edit-me", specsDir, "createPet", ""))

	var editedPath string
	deps := tui.ExternalEditorDeps{
		Getenv: func(k string) string {
			if k == "EDITOR" {
				return "fake-editor"
			}
			return ""
		},
		ExecProcess: func(cmd *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			return func() tea.Msg {
				editedPath = cmd.Args[len(cmd.Args)-1]
				w, err := workflow.Load(context.Background(), filepath.Dir(editedPath), editedPath)
				if err != nil {
					return cb(err)
				}
				w.Description = "updated in editor"
				_, err = workflow.Save(context.Background(), filepath.Dir(editedPath), w)
				return cb(err)
			}
		},
	}

	m := tui.NewModelWith(
		tui.WithSpecsDir(specsDir),
		tui.WithTimeout(5*time.Second),
		tui.WithExternalEditorDeps(deps),
	)
	m = initLoadedModel(t, m, 120, 32)
	m = pressWorkflowRune(m, 'W')
	m = pressWorkflowRune(m, 'o')

	if editedPath != path {
		t.Fatalf("editor path = %q, want %q", editedPath, path)
	}
	if !strings.Contains(m.View(), "updated in editor") {
		t.Fatalf("expected reloaded description after editor:\n%s", m.View())
	}
}

func TestWorkflowRunShowsIconsDetailsAndScrubsSecrets(t *testing.T) {
	const envSecret = "fake-token-value-123"
	const extractedSecret = "fake-session-cookie-456"

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login":
			w.Header().Set("Set-Cookie", extractedSecret)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"echo":   r.Header.Get("Authorization"),
				"userId": "u-99",
			})
		case "/users/u-99":
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "bad " + extractedSecret})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	specsDir := t.TempDir()
	doc := `openapi: "3.1.0"
info:
  title: Auth
  version: "1"
servers:
  - url: "` + srv.URL + `"
paths:
  /login:
    post:
      operationId: login
      parameters:
        - name: Authorization
          in: header
          example: "Bearer {{api_token}}"
      responses:
        "200":
          description: ok
  /users/{id}:
    get:
      operationId: getUser
      parameters:
        - name: id
          in: path
          required: true
          example: "1"
      responses:
        "200":
          description: ok
`
	writeTestFile(t, specsDir, "auth.yaml", doc)

	t.Setenv("XDG_DATA_HOME", t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "rio.db")
	st, err := store.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	projectKey, err := filepath.Abs(specsDir)
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	if err := st.PutEnvironment(context.Background(), projectKey, env.Environment{
		Name: "dev",
		Vars: []env.Var{{Key: "api_token", Value: envSecret}},
	}); err != nil {
		t.Fatalf("PutEnvironment: %v", err)
	}
	if err := st.SetActiveEnvironment(context.Background(), projectKey, "dev"); err != nil {
		t.Fatalf("SetActiveEnvironment: %v", err)
	}

	writeWorkflowFile(t, workflow.Workflow{
		Name: "auth-flow",
		Steps: []workflow.Step{
			{
				Name:      "login",
				Project:   projectKey,
				Operation: "login",
				Extract: map[string]workflow.Extract{
					"user_id": {From: "$.userId"},
					"session": {From: "header:Set-Cookie", Secret: true},
				},
			},
			{
				Name:      "get-user",
				Project:   projectKey,
				Operation: "getUser",
				Params:    map[string]string{"id": "{{user_id}}"},
				Headers:   map[string]string{"X-Session": "{{session}}"},
			},
			{
				Name:      "after-fail",
				Project:   projectKey,
				Operation: "getUser",
				Params:    map[string]string{"id": "{{user_id}}"},
			},
		},
	})

	m := tui.NewModelWith(
		tui.WithSpecsDir(specsDir),
		tui.WithTimeout(5*time.Second),
		tui.WithStore(st, nil),
	)
	m = initLoadedModel(t, m, 120, 32)
	m = pressWorkflowRune(m, 'W')
	m = pressWorkflowRune(m, 'r')

	if got := hits.Load(); got != 2 {
		t.Fatalf("server hits = %d, want 2 (step 3 skipped)", got)
	}

	// Step 1 selected: passed, extracted user_id and masked session
	view1 := m.View()
	for _, want := range []string{"Run: auth-flow", "✓", "✗", "–", "user_id = u-99", "session = ***", "r rerun", "esc back"} {
		if !strings.Contains(view1, want) {
			t.Fatalf("run view step 1 missing %q:\n%s", want, view1)
		}
	}
	assertNoSecretsInView(t, view1, envSecret, extractedSecret)

	// Move down to step 2 (failed)
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyDown})
	view2 := m.View()
	if !strings.Contains(view2, "status: 400") || !strings.Contains(view2, "GET "+srv.URL+"/users/u-99") {
		t.Fatalf("run view step 2 missing detail:\n%s", view2)
	}
	assertNoSecretsInView(t, view2, envSecret, extractedSecret)

	// Move down to step 3 (skipped)
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyDown})
	view3 := m.View()
	if !strings.Contains(view3, "skipped") {
		t.Fatalf("run view step 3 missing skipped detail:\n%s", view3)
	}
	assertNoSecretsInView(t, view3, envSecret, extractedSecret)

	// Esc back to list shows last run failure icon
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	listView := m.View()
	if !strings.Contains(listView, "auth-flow") || !strings.Contains(listView, "✗") {
		t.Fatalf("list view should show last run failure icon:\n%s", listView)
	}
}

func assertNoSecretsInView(t *testing.T, view string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(view, s) || strings.Contains(view, url.QueryEscape(s)) {
			t.Fatalf("rendered view leaked secret %q:\n%s", s, view)
		}
	}
}

func TestWorkflowRunCancelWithEsc(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML(srv.URL))
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	writeWorkflowFile(t, workflow.Workflow{
		Name: "slow-flow",
		Steps: []workflow.Step{
			{Name: "first", Project: specsDir, Operation: "createPet"},
			{Name: "second", Project: specsDir, Operation: "createPet"},
		},
	})

	m := tui.NewModelWith(tui.WithSpecsDir(specsDir), tui.WithTimeout(5*time.Second))
	m = initLoadedModel(t, m, 120, 32)
	m = pressWorkflowRune(m, 'W')

	// Load workflow for run (first cmd loads the YAML, then handleWorkflowLoaded starts the run).
	next, loadCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = next.(tui.Model)
	var startCmd tea.Cmd
	for _, msg := range runBatchCmds(loadCmd) {
		next, startCmd = m.Update(msg)
		m = next.(tui.Model)
	}

	// Verify running help shows "esc cancel".
	if !strings.Contains(m.View(), "esc cancel") {
		t.Fatalf("expected running help with esc cancel:\n%s", m.View())
	}

	// Run the batch sub-commands concurrently so we can cancel mid-flight.
	batchMsg, ok := startCmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("expected BatchMsg from startWorkflowRun")
	}
	doneCh := make(chan tea.Msg, len(batchMsg))
	for _, sub := range batchMsg {
		if sub == nil {
			continue
		}
		go func(fn tea.Cmd) {
			doneCh <- fn()
		}(sub)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first step to hit server")
	}

	// Press esc to cancel the in-flight run.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(tui.Model)

	// Collect workflowDoneMsg.
	m = waitWorkflowCancelDone(t, m, doneCh, len(batchMsg))

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected only 1 request before cancel, got %d", got)
	}
}

func waitWorkflowCancelDone(t *testing.T, m tui.Model, doneCh <-chan tea.Msg, limit int) tui.Model {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for range limit {
		select {
		case msg := <-doneCh:
			if isIgnoredWorkflowTestMsg(msg) {
				continue
			}
			next, _ := m.Update(msg)
			m = next.(tui.Model)
			if strings.Contains(m.View(), "– cancelled") || strings.Contains(m.View(), "r rerun") {
				return m
			}
		case <-deadline:
			t.Fatalf("timed out waiting for cancelled run to finish:\n%s", m.View())
		}
	}
	t.Fatalf("cancelled run did not finish:\n%s", m.View())
	return m
}

func TestFinderListsWorkflowsAndOpensSteps(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	writeWorkflowFile(t, workflow.Scaffold("nightly-smoke", specsDir, "createPet", ""))

	m := tui.NewModelWith(tui.WithSpecsDir(specsDir), tui.WithTimeout(5*time.Second))
	m = initLoadedModel(t, m, 120, 32)

	m = openFinder(t, m, "nightly-smoke")
	finderView := m.View()
	if !strings.Contains(finderView, "flow") || !strings.Contains(finderView, "nightly-smoke") {
		t.Fatalf("finder should list workflow with flow kind:\n%s", finderView)
	}

	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	stepsView := m.View()
	if !strings.Contains(stepsView, "Workflow: nightly-smoke") || !strings.Contains(stepsView, "createPet") {
		t.Fatalf("enter on workflow in finder should open steps view:\n%s", stepsView)
	}
	if !strings.Contains(stepsView, "r run") || !strings.Contains(stepsView, "esc back") {
		t.Fatalf("expected steps contextual help:\n%s", stepsView)
	}
}

func TestBrokenWorkflowFileShowsInlineError(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	dir, err := workflow.DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.yaml"), []byte("name: wrong\nsteps: []\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	m := tui.NewModelWith(tui.WithSpecsDir(specsDir), tui.WithTimeout(5*time.Second))
	m = initLoadedModel(t, m, 120, 32)
	m = pressWorkflowRune(m, 'W')

	v := m.View()
	if !strings.Contains(v, "broken") || !strings.Contains(v, "invalid") {
		t.Fatalf("expected broken workflow row:\n%s", v)
	}
	m = pressWorkflowRune(m, 'r')
	if !strings.Contains(m.View(), "!") {
		t.Fatalf("expected inline error when trying to run broken workflow:\n%s", m.View())
	}
}

func TestWorkflowScaffoldValidationAndNarrowWidth(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())

	writeWorkflowFile(t, workflow.Scaffold("existing", specsDir, "createPet", ""))

	m := tui.NewModelWith(tui.WithSpecsDir(specsDir), tui.WithTimeout(5*time.Second))
	m = initLoadedModel(t, m, 60, 24)
	m = pressWorkflowRune(m, 'W')

	if !strings.Contains(m.View(), "existing") {
		t.Fatalf("expected workflow at 60x24:\n%s", m.View())
	}

	// Empty name shows error
	m = pressWorkflowRune(m, 'n')
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "name is required") {
		t.Fatalf("expected empty name error:\n%s", m.View())
	}

	// Duplicate name shows error
	m = typeText(m, "existing")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "already exists") {
		t.Fatalf("expected duplicate name error:\n%s", m.View())
	}

	// Esc cancels naming
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "enter steps") {
		t.Fatalf("expected list help after esc:\n%s", m.View())
	}
}

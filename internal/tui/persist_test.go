package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/store"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

// startRio runs one rio session against the specs in dir and the database at dbPath.
func startRio(t *testing.T, dir, dbPath string) (tui.Model, func()) {
	t.Helper()
	st, err := store.OpenOrMemory(context.Background(), dbPath)
	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(core.NewHTTPExecutor(5*time.Second)),
		tui.WithTimeout(5*time.Second),
		tui.WithStore(st, err),
	)
	return initLoadedModel(t, m, 140, 40), func() { _ = st.Close() }
}

func pressDrain(m tui.Model, k tea.KeyType) tui.Model {
	m, cmd := sendKey(m, tea.KeyMsg{Type: k})
	return drainCmds(m, cmd)
}

func editBody(m tui.Model, body string) tui.Model {
	m = pressR(m, 'b')
	m = typeText(m, body)
	return pressDrain(m, tea.KeyCtrlS)
}

func TestEditedRequestPersistsAcrossRestart(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	spec := echoSpecYAML(rec.srv.URL, false)
	specPath := writeTestFile(t, dir, "echo.yaml", spec)
	db := filepath.Join(t.TempDir(), "rio.db")
	const body = `{"z": 1.50, "a": "kept"}`

	m, quit := startRio(t, dir, db)
	m = editBody(m, body)
	quit()

	m, quit = startRio(t, dir, db)
	defer quit()
	if !strings.Contains(m.View(), "[edited]") {
		t.Fatalf("expected restored edit badge, got:\n%s", m.View())
	}
	sendSelected(m)
	// The executor compacts JSON; key order and number text must survive the restart.
	if got, want := rec.last(t).Body, `{"z":1.50,"a":"kept"}`; got != want {
		t.Fatalf("server received %q, want %q", got, want)
	}
	if after, err := os.ReadFile(specPath); err != nil || string(after) != spec {
		t.Fatalf("spec file changed: %v\n%s", err, after)
	}
}

func TestResetDeletesPersistedEdit(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "echo.yaml", echoSpecYAML(rec.srv.URL, false))
	db := filepath.Join(t.TempDir(), "rio.db")

	m, quit := startRio(t, dir, db)
	m = editBody(m, `{"n": 9}`)
	m = pressR(m, 'e')
	m = pressType(m, tea.KeyCtrlR)
	pressDrain(m, tea.KeyCtrlS)
	quit()

	m, quit = startRio(t, dir, db)
	defer quit()
	if strings.Contains(m.View(), "[edited]") {
		t.Fatalf("reset edit came back:\n%s", m.View())
	}
}

func TestServerOverridePersistsAcrossRestart(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "api.yaml", noServerDoc)
	db := filepath.Join(t.TempDir(), "rio.db")

	m, quit := startRio(t, dir, db)
	m = pressR(m, 's')
	m = typeText(m, rec.srv.URL)
	pressDrain(m, tea.KeyEnter)
	quit()

	m, quit = startRio(t, dir, db)
	defer quit()
	sendSelected(m)
	rec.last(t)
}

func TestEmptyServerRemovesPersistedOverride(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "api.yaml", noServerDoc)
	db := filepath.Join(t.TempDir(), "rio.db")

	m, quit := startRio(t, dir, db)
	m = pressR(m, 's')
	m = typeText(m, rec.srv.URL)
	m = pressDrain(m, tea.KeyEnter)
	m = pressR(m, 's')
	m = clearSingleInput(m)
	pressDrain(m, tea.KeyEnter)
	quit()

	m, quit = startRio(t, dir, db)
	defer quit()
	if strings.Contains(m.View(), "server override") {
		t.Fatalf("removed override came back:\n%s", m.View())
	}
}

func TestUnopenableStoreKeepsRunningAndSaysEditsWontPersist(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "echo.yaml", echoSpecYAML(rec.srv.URL, false))
	blocker := writeTestFile(t, t.TempDir(), "file", "")

	m, quit := startRio(t, dir, filepath.Join(blocker, "rio.db"))
	defer quit()
	if !strings.Contains(m.StatusMessage(), "edits won't persist: ") {
		t.Fatalf("status = %q", m.StatusMessage())
	}
	m = editBody(m, `{"n": 7}`)
	if view := m.View(); !strings.Contains(view, "edits not saved") {
		t.Fatalf("expected lasting header warning, got:\n%s", view)
	}
	sendSelected(m)
	if got := rec.last(t).Body; got != `{"n":7}` {
		t.Fatalf("server received %q", got)
	}
}

func TestFailedSaveIsReported(t *testing.T) {
	rec := newRecorder(t)
	dir := t.TempDir()
	writeTestFile(t, dir, "echo.yaml", echoSpecYAML(rec.srv.URL, false))

	m, quit := startRio(t, dir, filepath.Join(t.TempDir(), "rio.db"))
	quit()
	m = editBody(m, `{"n": 1}`)
	if !strings.Contains(m.StatusMessage(), "could not save edit: ") {
		t.Fatalf("status = %q", m.StatusMessage())
	}
}

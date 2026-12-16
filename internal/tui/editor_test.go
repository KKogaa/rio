package tui_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

func sendKey(m tui.Model, msg tea.KeyMsg) (tui.Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(tui.Model), cmd
}

func typeText(m tui.Model, s string) tui.Model {
	for _, r := range s {
		m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return m
}

func clearSingleInput(m tui.Model) tui.Model {
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlE})
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	return m
}

func clearTextArea(m tui.Model, chars int) tui.Model {
	for range chars {
		m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyBackspace})
	}
	return m
}

const maxDrainSteps = 16

func drainCmds(m tui.Model, cmd tea.Cmd) tui.Model {
	for range maxDrainSteps {
		if cmd == nil {
			return m
		}
		m, cmd = applyBatchMsgs(m, runBatchCmds(cmd))
	}
	return m
}

func applyBatchMsgs(m tui.Model, msgs []tea.Msg) (tui.Model, tea.Cmd) {
	followUps := make([]tea.Cmd, 0, len(msgs))
	for _, msg := range msgs {
		next, nextCmd := m.Update(msg)
		m = next.(tui.Model)
		if nextCmd != nil {
			followUps = append(followUps, nextCmd)
		}
	}
	if len(followUps) == 0 {
		return m, nil
	}
	if len(followUps) == 1 {
		return m, followUps[0]
	}
	return m, tea.Batch(followUps...)
}

func ownedPetstoreYAML(serverURL string) string {
	return fmt.Sprintf(`openapi: "3.1.0"
x-rio-owned: true
info:
  title: Owned Petstore
  version: "1.0.0"
servers:
  - url: %s
paths:
  /pets/{id}:
    post:
      operationId: updatePet
      summary: Update a pet
      parameters:
        - name: id
          in: path
          required: true
          example: "10"
        - name: tag
          in: query
          required: false
          example: "cute"
        - name: X-Trace
          in: header
          required: false
          example: "orig-trace"
      requestBody:
        required: true
        content:
          application/json:
            example:
              name: Mochi
`, serverURL)
}

func TestEditCaseSavesToOwnedDocUpdatesListAndReexecutes(t *testing.T) {
	var gotPath, gotQuery, gotHeader string
	var gotBody map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("tag")
		gotHeader = r.Header.Get("X-Trace")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	dir := t.TempDir()
	docPath := writeTestFile(t, dir, "pets.rio.yaml", ownedPetstoreYAML("https://initial.example.com"))

	m := tui.NewModelWith(
		tui.WithSpecsDir(dir),
		tui.WithExecutor(core.NewHTTPExecutor(5*time.Second)),
		tui.WithTimeout(5*time.Second),
	)
	m = initLoadedModel(t, m, 140, 40)

	// Open case editor with 'e'
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if !m.EditorOpen() {
		t.Fatalf("expected editor to open on 'e'")
	}

	// Field 0: Server URL -> change to httptest server
	m = pressR(m, 'i')
	m = clearSingleInput(m)
	m = typeText(m, server.URL)

	// Field 1: Param id (path, required)
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	m = clearSingleInput(m)
	m = typeText(m, "99")

	// Field 2: Param tag (query)
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	m = clearSingleInput(m)
	m = typeText(m, "vip")

	// Field 3: Extra Params (skip)
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})

	// Field 4: Headers
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	m = clearTextArea(m, 80)
	m = typeText(m, "Content-Type: application/json")
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = typeText(m, "X-Trace: edited-trace")

	// Field 5: Body
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	m = clearTextArea(m, 80)
	m = typeText(m, `{"name":"Nori","vip":true}`)

	// Field 6: Case Name
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	m = typeText(m, "vip-update")

	m = pressType(m, tea.KeyEsc)
	m = typeText(m, ":wspec")
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected save cmd, got nil; view:\n%s", m.View())
	}
	m = drainCmds(m, cmd)

	if m.EditorOpen() {
		t.Fatalf("expected editor to close after successful save, view:\n%s", m.View())
	}

	// Verify written to the rio-owned document itself (no separate companion created)
	if _, err := os.Stat(docPath); err != nil {
		t.Fatalf("expected owned doc to exist: %v", err)
	}
	loadedDoc, err := openapi.Load(t.Context(), docPath)
	if err != nil {
		t.Fatalf("reload owned doc: %v", err)
	}
	op, err := loadedDoc.Operation("updatePet")
	if err != nil {
		t.Fatalf("find operation: %v", err)
	}
	if len(op.Examples) == 0 || op.Examples[0] != "vip-update" {
		t.Fatalf("expected saved case vip-update in owned doc, got %v", op.Examples)
	}

	// Verify case appears under operation in the list and in request pane
	if m.SelectedExample() != "vip-update" {
		t.Fatalf("expected active example vip-update, got %q", m.SelectedExample())
	}
	view := m.View()
	for _, want := range []string{"vip-update", server.URL + "/pets/99?tag=vip", "edited-trace", "Nori"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected view to contain %q, got:\n%s", want, view)
		}
	}

	// Re-execute immediately with enter and verify HTTP request
	m, sendCmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if sendCmd == nil {
		t.Fatalf("expected send cmd after saving case")
	}
	m = drainCmds(m, sendCmd)

	if gotPath != "/pets/99" {
		t.Fatalf("expected path /pets/99, got %q", gotPath)
	}
	if gotQuery != "vip" {
		t.Fatalf("expected query tag=vip, got %q", gotQuery)
	}
	if gotHeader != "edited-trace" {
		t.Fatalf("expected X-Trace edited-trace, got %q", gotHeader)
	}
	if gotBody["name"] != "Nori" || gotBody["vip"] != true {
		t.Fatalf("expected edited JSON body, got %+v", gotBody)
	}
}

func TestEditCaseOnUnownedContractWritesCompanionAndPreservesContractBytes(t *testing.T) {
	dir := t.TempDir()
	contractContent := petstoreYAML("https://api.example.com")
	contractPath := writeTestFile(t, dir, "petstore.yaml", contractContent)
	originalBytes, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatalf("read contract: %v", err)
	}

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 140, 40)

	// Select createPet (index 0 in petstore.yaml)
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if !m.EditorOpen() {
		t.Fatalf("expected editor open")
	}
	if !strings.Contains(m.View(), "petstore.rio.yaml (companion)") {
		t.Fatalf("expected companion target hint in editor view, got:\n%s", m.View())
	}

	// Move to Body (ExtraParams -> Headers -> Body = 3 tabs)
	m = pressR(m, 'i')
	for range 3 {
		m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	}
	m = clearTextArea(m, 120)
	m = typeText(m, `{"name":"Kiwi","species":"bird"}`)

	// Change Case Name to "bird"
	m = pressType(m, tea.KeyTab)
	m = clearSingleInput(m)
	m = typeText(m, "bird")

	// Save
	m = pressType(m, tea.KeyEsc)
	m = typeText(m, ":wspec")
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected save cmd, view:\n%s", m.View())
	}
	m = drainCmds(m, cmd)

	// Contract file bytes MUST be unchanged
	afterBytes, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatalf("read contract after save: %v", err)
	}
	if !bytes.Equal(originalBytes, afterBytes) {
		t.Fatalf("expected unowned contract bytes to be unchanged")
	}

	// Companion file must exist, be rio-owned, and contain the case
	companionPath := openapi.CompanionPath(contractPath)
	owned, err := openapi.IsOwned(t.Context(), companionPath)
	if err != nil || !owned {
		t.Fatalf("expected rio-owned companion at %s, owned=%v err=%v", companionPath, owned, err)
	}

	selected, ok := m.SelectedOperation()
	if !ok {
		t.Fatalf("expected operation selected after companion save")
	}
	if selected.DocLabel != "petstore.rio.yaml" {
		t.Fatalf("expected companion doc selected, got %q", selected.DocLabel)
	}
	if m.SelectedExample() != "bird" {
		t.Fatalf("expected active example 'bird', got %q", m.SelectedExample())
	}
	if !strings.Contains(m.View(), "Kiwi") || !strings.Contains(m.View(), "bird") {
		t.Fatalf("expected saved case reflected in view, got:\n%s", m.View())
	}
}

func TestNewOperationActionCreatesOwnedDocAddsAndSelectsOperation(t *testing.T) {
	dir := t.TempDir()

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 140, 40)

	// Press 'n' on empty directory
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if !m.EditorOpen() {
		t.Fatalf("expected new-operation editor to open on 'n'")
	}

	// Name
	m = pressR(m, 'i')
	m = typeText(m, "createOrder")
	// Method
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	m = clearSingleInput(m)
	m = typeText(m, "POST")
	// URL
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	m = typeText(m, "https://orders.example.com/v1/orders")

	// Save with enter on last field
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected save cmd for new operation, view:\n%s", m.View())
	}
	m = drainCmds(m, cmd)

	if m.EditorOpen() {
		t.Fatalf("expected editor closed after creating operation, view:\n%s", m.View())
	}

	// Verify rio.yaml created and owned
	docPath := filepath.Join(dir, "rio.yaml")
	owned, err := openapi.IsOwned(t.Context(), docPath)
	if err != nil || !owned {
		t.Fatalf("expected rio-owned document at %s, owned=%v err=%v", docPath, owned, err)
	}

	// Verify operation added to list and selected
	selected, ok := m.SelectedOperation()
	if !ok {
		t.Fatalf("expected new operation to be selected")
	}
	if selected.Operation.OperationID != "createOrder" || selected.Operation.Method != "POST" || selected.Operation.Path != "/v1/orders" {
		t.Fatalf("unexpected selected operation: %+v", selected.Operation)
	}
	if !strings.Contains(m.View(), "https://orders.example.com/v1/orders") {
		t.Fatalf("expected new operation URL in request pane, got:\n%s", m.View())
	}
}

func TestValidationErrorsPreserveDraftAndWriteNothing(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(m tui.Model) tui.Model
		wantErr   string
		wantDraft string
	}{
		{
			name: "invalid JSON body for JSON content type",
			mutate: func(m tui.Model) tui.Model {
				// Tab to Body: id(1), tag(2), Extra(3), Headers(4), Body(5)
				for range 5 {
					m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
				}
				m = clearTextArea(m, 80)
				m = typeText(m, `{"broken":`)
				m = pressType(m, tea.KeyTab) // case name
				return typeText(m, "bad-json-case")
			},
			wantErr:   "invalid JSON at",
			wantDraft: "bad-json-case",
		},
		{
			name: "empty server URL",
			mutate: func(m tui.Model) tui.Model {
				m = pressType(m, tea.KeyShiftTab) // case name
				m = typeText(m, "no-server-case")
				m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab}) // server
				return clearSingleInput(m)
			},
			wantErr:   "server URL is required",
			wantDraft: "no-server-case",
		},
		{
			name: "required parameter left empty",
			mutate: func(m tui.Model) tui.Model {
				m = pressType(m, tea.KeyShiftTab) // case name
				m = typeText(m, "missing-id-case")
				m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab}) // server
				m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab}) // id (required path param)
				return clearSingleInput(m)
			},
			wantErr:   `required parameter "id" is empty`,
			wantDraft: "missing-id-case",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			docPath := writeTestFile(t, dir, "pets.rio.yaml", ownedPetstoreYAML("https://api.example.com"))
			beforeBytes, err := os.ReadFile(docPath)
			if err != nil {
				t.Fatalf("read doc: %v", err)
			}

			m := tui.NewModelWith(tui.WithSpecsDir(dir))
			m = initLoadedModel(t, m, 140, 40)

			m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
			m = tc.mutate(pressR(m, 'i'))

			m = pressType(m, tea.KeyEsc)
			m = typeText(m, ":wspec")
			m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
			if cmd != nil {
				t.Fatalf("expected nil cmd on validation error, got non-nil cmd")
			}
			if !m.EditorOpen() {
				t.Fatalf("expected editor to remain open on validation error")
			}

			view := m.View()
			if !strings.Contains(view, tc.wantErr) {
				t.Fatalf("expected inline error %q in view, got:\n%s", tc.wantErr, view)
			}
			if !strings.Contains(view, tc.wantDraft) {
				t.Fatalf("expected draft %q to be preserved in view, got:\n%s", tc.wantDraft, view)
			}

			afterBytes, err := os.ReadFile(docPath)
			if err != nil {
				t.Fatalf("read doc after failed save: %v", err)
			}
			if !bytes.Equal(beforeBytes, afterBytes) {
				t.Fatalf("expected file on disk to be untouched after validation error")
			}
		})
	}
}

func TestEscDiscardsUnsavedEditsAndLeavesDiskUntouched(t *testing.T) {
	dir := t.TempDir()
	docPath := writeTestFile(t, dir, "pets.rio.yaml", ownedPetstoreYAML("https://api.example.com"))
	beforeBytes, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read doc: %v", err)
	}

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 140, 40)

	// Open case editor, modify case name and server, then discard with :q!
	m = openInsert(m, 'e')
	m = clearSingleInput(m)
	m = typeText(m, "https://changed.example.com")
	m = pressType(m, tea.KeyShiftTab)
	m = typeText(m, "discard-me")

	m = pressType(m, tea.KeyEsc)
	m = typeText(m, ":q!")
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Fatalf("expected nil cmd on esc discard")
	}
	if m.EditorOpen() {
		t.Fatalf("expected editor closed after esc")
	}

	afterBytes, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read doc after esc: %v", err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("expected file on disk to be untouched after esc")
	}
	if strings.Contains(m.View(), "discard-me") || strings.Contains(m.View(), "changed.example.com") {
		t.Fatalf("expected discarded edits not to appear in view, got:\n%s", m.View())
	}

	// Also verify esc discards new-operation editor without creating rio.yaml
	m = openInsert(m, 'n')
	m = typeText(m, "tempOp")
	m = leaveAndRun(m, ":q!")
	if m.EditorOpen() {
		t.Fatalf("expected new-op editor closed after esc")
	}
	if _, err := os.Stat(filepath.Join(dir, "rio.yaml")); !os.IsNotExist(err) {
		t.Fatalf("expected rio.yaml not to be created after esc, err=%v", err)
	}
}

func TestNewOperationAddsToExistingOwnedDocAndValidatesInput(t *testing.T) {
	dir := t.TempDir()
	docPath := writeTestFile(t, dir, "pets.rio.yaml", ownedPetstoreYAML("https://api.example.com"))

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 140, 40)

	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	// Attempt to save with empty fields -> validation error, draft stays open
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlS})
	if cmd != nil || !m.EditorOpen() {
		t.Fatalf("expected validation error with empty new-op fields")
	}
	if !strings.Contains(m.View(), "operation name is required") {
		t.Fatalf("expected inline validation error, got:\n%s", m.View())
	}

	// Fill valid fields
	m = pressR(m, 'i')
	m = typeText(m, "listPets")
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab}) // method (defaults to GET)
	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab}) // URL
	m = typeText(m, "https://api.example.com/pets")

	m, cmd = sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlS})
	if cmd == nil {
		t.Fatalf("expected save cmd, view:\n%s", m.View())
	}
	m = drainCmds(m, cmd)

	if m.EditorOpen() {
		t.Fatalf("expected editor closed after adding to existing owned doc")
	}

	selected, ok := m.SelectedOperation()
	if !ok || selected.Operation.OperationID != "listPets" || selected.DocLabel != "pets.rio.yaml" {
		t.Fatalf("expected listPets in pets.rio.yaml selected, got %+v (ok=%v)", selected, ok)
	}

	loaded, err := openapi.Load(t.Context(), docPath)
	if err != nil {
		t.Fatalf("reload owned doc: %v", err)
	}
	if len(loaded.Operations()) != 2 {
		t.Fatalf("expected 2 operations in owned doc, got %d", len(loaded.Operations()))
	}
}

func TestEditCaseAllowsPlainTextBodyForNonJSONContentType(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "notes.rio.yaml", `openapi: "3.1.0"
x-rio-owned: true
info:
  title: Notes
  version: "1.0.0"
servers:
  - url: https://api.example.com
paths:
  /notes:
    post:
      operationId: createNote
      requestBody:
        content:
          text/plain:
            example: initial note
`)

	m := tui.NewModelWith(tui.WithSpecsDir(dir))
	m = initLoadedModel(t, m, 140, 40)

	m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	// Tab to Body (Extra=1, Headers=2, Body=3)
	m = pressR(m, 'i')
	for range 3 {
		m, _ = sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	}
	m = clearTextArea(m, 40)
	m = typeText(m, "hello plain text body")

	m = pressType(m, tea.KeyTab) // case name
	m = typeText(m, "plain-note")
	m = pressType(m, tea.KeyEsc)
	m = typeText(m, ":wspec")
	m, cmd := sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("expected plain text body to pass validation, view:\n%s", m.View())
	}
	m = drainCmds(m, cmd)
	if m.EditorOpen() {
		t.Fatalf("expected editor closed after saving plain text case")
	}
	if !strings.Contains(m.View(), "hello plain text body") {
		t.Fatalf("expected plain text body in request pane, got:\n%s", m.View())
	}
}

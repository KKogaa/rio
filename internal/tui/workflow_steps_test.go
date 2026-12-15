package tui_test

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/tui"
	"github.com/KKogaa/rio/internal/workflow"
	tea "github.com/charmbracelet/bubbletea"
)

func loadWorkflow(t *testing.T, name string) workflow.Workflow {
	t.Helper()
	dir, err := workflow.DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir: %v", err)
	}
	w, err := workflow.Load(context.Background(), dir, name)
	if err != nil {
		t.Fatalf("Load %s: %v", name, err)
	}
	return w
}

func stepNames(w workflow.Workflow) []string {
	names := make([]string, len(w.Steps))
	for i, s := range w.Steps {
		names[i] = s.Name
	}
	return names
}

func newStepsModel(t *testing.T, steps ...workflow.Step) tui.Model {
	t.Helper()
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	m := newWorkflowTestModel(t, specsDir)
	for i := range steps {
		steps[i].Project = specsDir
	}
	writeWorkflowFile(t, workflow.Workflow{Name: "flow", Steps: steps})
	m = pressWorkflowRune(m, 'W')
	return pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
}

func wantInView(t *testing.T, m tui.Model, wants ...string) {
	t.Helper()
	view := m.View()
	for _, want := range wants {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}
}

func TestStepEditorSavesOnlyValidYAML(t *testing.T) {
	m := newStepsModel(t, workflow.Step{Name: "create", Operation: "createPet"})
	wantInView(t, m, "e edit", "K/J reorder", "d delete")

	m = pressWorkflowRune(m, 'e')
	wantInView(t, m, "Step 1 of flow", "name: create", "operation: createPet", "ctrl+s save", "esc discard")

	invalid := []struct{ typed, want string }{
		{"bogus: 1", "bogus"},
		{"expect: {status: 7}", "between 100 and 599"},
		{`body: {"<<": x}`, "stored as YAML"},
	}
	for _, c := range invalid {
		m = pressWorkflowKey(typeText(m, c.typed), tea.KeyMsg{Type: tea.KeyCtrlS})
		wantInView(t, m, "Step 1 of flow", c.want)
		if got := loadWorkflow(t, "flow").Steps[0]; got.HasBody || len(got.Expect.Status.Codes) != 0 {
			t.Fatalf("invalid %q was saved: %+v", c.typed, got)
		}
		m = pressWorkflowRune(pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEsc}), 'e')
	}

	m = pressWorkflowKey(typeText(m, "continue_on_failure: true"), tea.KeyMsg{Type: tea.KeyEsc})
	wantInView(t, m, "Workflow: flow")
	if loadWorkflow(t, "flow").Steps[0].ContinueOnFailure {
		t.Fatal("esc saved the edit")
	}

	m = pressWorkflowRune(m, 'e')
	m = pressWorkflowKey(typeText(m, "continue_on_failure: true"), tea.KeyMsg{Type: tea.KeyCtrlS})
	wantInView(t, m, "Workflow: flow", "K/J reorder")
	if !loadWorkflow(t, "flow").Steps[0].ContinueOnFailure {
		t.Fatal("ctrl+s did not save the edit")
	}
}

func TestStepReorderAndDeletePersist(t *testing.T) {
	m := newStepsModel(t,
		workflow.Step{Name: "one", Operation: "createPet"},
		workflow.Step{Name: "two", Operation: "createPet"},
	)

	m = pressWorkflowRune(m, 'J')
	if got := stepNames(loadWorkflow(t, "flow")); !slices.Equal(got, []string{"two", "one"}) {
		t.Fatalf("after J: %v", got)
	}
	m = pressWorkflowRune(m, 'K')
	if got := stepNames(loadWorkflow(t, "flow")); !slices.Equal(got, []string{"one", "two"}) {
		t.Fatalf("after K: %v", got)
	}

	m = pressWorkflowRune(m, 'd')
	wantInView(t, m, "delete step one? y/n", "y delete")
	m = pressWorkflowRune(m, 'n')
	m = pressWorkflowRune(m, 'd')
	m = pressWorkflowRune(m, 'y')
	if got := stepNames(loadWorkflow(t, "flow")); !slices.Equal(got, []string{"two"}) {
		t.Fatalf("after delete: %v", got)
	}

	m = pressWorkflowRune(m, 'd')
	m = pressWorkflowRune(m, 'y')
	wantInView(t, m, "at least one step", "two")
	if got := stepNames(loadWorkflow(t, "flow")); len(got) != 1 {
		t.Fatalf("last step was deleted: %v", got)
	}
}

func TestAddOperationToNewAndExistingWorkflow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	specsDir := home + "/api"
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	m := newWorkflowTestModel(t, specsDir)

	m = pressWorkflowRune(m, 'w')
	wantInView(t, m, "Add createPet to workflow", "new…", "enter add", "esc cancel")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	wantInView(t, m, "Add createPet to workflow")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = typeText(m, "smoke")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if got := m.StatusMessage(); !strings.Contains(got, "added createPet to smoke") {
		t.Fatalf("status = %q", got)
	}

	m = openFinder(t, m, "add to workflow")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	wantInView(t, m, "smoke  1 step")
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	w := loadWorkflow(t, "smoke")
	if got := stepNames(w); !slices.Equal(got, []string{"createPet", "createPet-2"}) {
		t.Fatalf("steps = %v", got)
	}
	step := w.Steps[1]
	if step.Project != "~/api" || step.Case != "cat" || step.Operation != "createPet" || step.Document != "" {
		t.Fatalf("step = %+v", step)
	}
	data, err := os.ReadFile(w.Path)
	if err != nil || strings.Contains(string(data), home) {
		t.Fatalf("file holds the home path: %v\n%s", err, data)
	}
}

func TestAddOperationNamesDocumentWhenAmbiguous(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "a.yaml", petstoreYAML("https://api.example.com"))
	writeTestFile(t, specsDir, "b.yaml", petstoreYAML("https://api.example.com"))
	m := newWorkflowTestModel(t, specsDir)

	m = pressWorkflowRune(m, 'w')
	m = pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = typeText(m, "smoke")
	pressWorkflowKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	if got := loadWorkflow(t, "smoke").Steps[0].Document; got != "a.yaml" {
		t.Fatalf("document = %q, want a.yaml", got)
	}
}

func TestBrokenExternalEditIsNotOverwritten(t *testing.T) {
	specsDir := t.TempDir()
	writeTestFile(t, specsDir, "pets.yaml", petstoreYAML("https://api.example.com"))
	const broken = "name: flow\nsteps: [\n"
	deps := tui.ExternalEditorDeps{
		Getenv: func(string) string { return "fake-editor" },
		ExecProcess: func(cmd *exec.Cmd, cb tea.ExecCallback) tea.Cmd {
			return func() tea.Msg {
				return cb(os.WriteFile(cmd.Args[len(cmd.Args)-1], []byte(broken), 0o600))
			}
		},
	}
	m := newWorkflowTestModel(t, specsDir, tui.WithExternalEditorDeps(deps))
	path := writeWorkflowFile(t, workflow.Scaffold("flow", specsDir, "createPet", ""))
	m = pressWorkflowKey(pressWorkflowRune(m, 'W'), tea.KeyMsg{Type: tea.KeyEnter})

	m = pressWorkflowRune(m, 'o')
	wantInView(t, m, "Workflows", "invalid")
	pressWorkflowRune(pressWorkflowRune(m, 'd'), 'n')

	data, err := os.ReadFile(path)
	if err != nil || string(data) != broken {
		t.Fatalf("hand edit was overwritten: %v\n%s", err, data)
	}
}

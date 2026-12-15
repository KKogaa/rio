package workflow_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/workflow"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolveDir(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	cases := []struct{ cfg, flag, want string }{
		{want: filepath.Join(data, "rio", "workflows")},
		{cfg: "/cfg", want: "/cfg"},
		{cfg: "/cfg", flag: "/flag", want: "/flag"},
	}
	for _, tc := range cases {
		got, err := workflow.ResolveDir(tc.cfg, tc.flag)
		if err != nil || got != tc.want {
			t.Errorf("ResolveDir(%q, %q) = %q, %v; want %q", tc.cfg, tc.flag, got, err, tc.want)
		}
	}
}

func TestListReportsBrokenFilesAndIgnoresTheRest(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "good.yaml"), `
name: good
description: fine
steps:
  - {name: a, project: /p/one, operation: o}
  - {name: b, project: /p/two, operation: o}
  - {name: c, project: /p/one, operation: o}
`)
	writeFile(t, filepath.Join(dir, "broken.yaml"), "steps: [")
	writeFile(t, filepath.Join(dir, "notes.json"), "{")
	writeFile(t, filepath.Join(dir, "readme.txt"), "hi")
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := workflow.List(t.Context(), dir)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Name != "broken" || !strings.Contains(got[0].Error, "parse workflow") {
		t.Errorf("broken = %+v", got[0])
	}
	want := workflow.Summary{
		Name: "good", Description: "fine", Path: filepath.Join(dir, "good.yaml"),
		Steps: 3, Projects: []string{"/p/one", "/p/two"},
	}
	if !reflect.DeepEqual(got[1], want) {
		t.Errorf("good = %+v", got[1])
	}

	missing, err := workflow.List(t.Context(), filepath.Join(dir, "nope"))
	if err != nil || len(missing) != 0 {
		t.Errorf("missing dir = %v, %v", missing, err)
	}
}

func TestLoadByPathAndByName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flow.yml")
	writeFile(t, path, "name: flow\nsteps: [{name: a, project: api, operation: o}]")

	w, err := workflow.Load(t.Context(), t.TempDir(), path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	project, err := w.ProjectDir(w.Steps[0])
	if err != nil || project != filepath.Join(dir, "api") {
		t.Errorf("ProjectDir = %q, %v", project, err)
	}
	for _, name := range []string{"../flow", "missing"} {
		if _, err := workflow.Load(t.Context(), dir, name); err == nil {
			t.Errorf("Load(%q) succeeded", name)
		}
	}
}

func TestSaveIsPrivateAtomicAndValidates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "flows")
	w := workflow.Scaffold("demo", "/p", "", "")
	for range 2 {
		if _, err := workflow.Save(t.Context(), dir, w); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}
	info, err := os.Stat(filepath.Join(dir, "demo.yaml"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("stat = %v, %v", info, err)
	}
	if _, err := workflow.Save(t.Context(), dir, workflow.Workflow{Name: "../escape"}); err == nil {
		t.Error("Save accepted an invalid workflow")
	}
	if err := os.Mkdir(filepath.Join(dir, "taken.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := workflow.Save(t.Context(), dir, workflow.Scaffold("taken", "/p", "op", "c")); err == nil {
		t.Error("Save replaced a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Errorf("temp files left behind: %v, %v", entries, err)
	}
}

func TestDelete(t *testing.T) {
	dir := t.TempDir()
	if _, err := workflow.Save(t.Context(), dir, workflow.Scaffold("demo", "/p", "op", "")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := workflow.Delete(t.Context(), dir, "demo"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for _, name := range []string{"demo", "../demo"} {
		if err := workflow.Delete(t.Context(), dir, name); err == nil {
			t.Errorf("Delete(%q) succeeded", name)
		}
	}
}

func TestSaveNeverChangesAValue(t *testing.T) {
	cases := map[string]struct {
		body  any
		saves bool
	}{
		"multiline":       {body: "{\n  \"a\": 1\n}\n", saves: true},
		"only newline":    {body: "\n"},
		"leading newline": {body: "\n  x\ny"},
		"merge key":       {body: map[string]any{"<<": "x"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			w := workflow.Scaffold("demo", "/p", "op", "")
			w.Steps[0].Body, w.Steps[0].HasBody = tc.body, true
			_, err := workflow.Save(t.Context(), dir, w)
			got, loadErr := workflow.Load(t.Context(), dir, "demo")
			if !tc.saves {
				if err == nil || loadErr == nil {
					t.Fatalf("Save = %v, file written = %v", err, loadErr == nil)
				}
				return
			}
			if err != nil || loadErr != nil || !reflect.DeepEqual(got.Steps[0].Body, tc.body) {
				t.Fatalf("Save = %v, Load = %v, body %q", err, loadErr, got.Steps[0].Body)
			}
		})
	}
}

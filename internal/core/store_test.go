package core_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/KKogaa/rio/internal/core"
)

func TestFileStoreLoadV0Spec(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "legacy.json")
	content := `{
  "name": "Example Request 1",
  "method": "POST",
  "body": {
    "key1": "value1",
    "key2": "value2"
  },
  "headers": {
    "Content-Type": "application/json"
  },
  "url": "http://localhost:8080/items"
}`
	if err := os.WriteFile(specPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	store := core.NewFileStore()
	req, err := store.Load(specPath)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if req.Name != "Example Request 1" || req.Method != "POST" || req.URL != "http://localhost:8080/items" {
		t.Fatalf("unexpected request metadata: %+v", req)
	}
	if req.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected headers: %+v", req.Headers)
	}
	bodyMap, ok := req.Body.(map[string]any)
	if !ok || bodyMap["key1"] != "value1" {
		t.Fatalf("unexpected body: %#v", req.Body)
	}
}

func TestFileStoreListSkipsNonRioAndInvalidJSON(t *testing.T) {
	dir := t.TempDir()

	files := map[string]string{
		"get_users.json": `{"name":"get-users","method":"GET","url":"http://localhost/users"}`,
		"package.json":   `{"name":"web-app","version":"1.0.0","dependencies":{}}`,
		"broken.json":    `{not valid json`,
		"array.json":     `[1, 2, 3]`,
		"notes.txt":      `plain text`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "nested.json"), 0o755); err != nil {
		t.Fatalf("mkdir nested.json: %v", err)
	}

	store := core.NewFileStore()
	specs, err := store.List(dir)
	if err != nil {
		t.Fatalf("List returned error: %v", err)
	}

	if len(specs) != 1 {
		t.Fatalf("expected 1 valid spec, got %d: %+v", len(specs), specs)
	}
	if specs[0].SpecName != "get-users" || specs[0].Filename != "get_users.json" {
		t.Fatalf("unexpected spec: %+v", specs[0])
	}
}

func TestFileStoreSaveAndFindByName(t *testing.T) {
	dir := t.TempDir()
	store := core.NewFileStore()

	savedPath, err := store.Save(filepath.Join(dir, "health"), core.Request{
		Name:   "health-check",
		Method: "GET",
		URL:    "http://localhost:8080/health",
	})
	if err != nil {
		t.Fatalf("Save returned error: %v", err)
	}
	if filepath.Ext(savedPath) != ".json" {
		t.Fatalf("expected .json extension, got %s", savedPath)
	}

	spec, err := store.FindByName(dir, "health-check")
	if err != nil {
		t.Fatalf("FindByName returned error: %v", err)
	}
	if spec.Request.URL != "http://localhost:8080/health" {
		t.Fatalf("unexpected spec request: %+v", spec.Request)
	}

	_, err = store.FindByName(dir, "missing")
	if !errors.Is(err, core.ErrSpecNotFound) {
		t.Fatalf("expected ErrSpecNotFound, got %v", err)
	}
}

func TestFileStoreLoadErrors(t *testing.T) {
	dir := t.TempDir()
	store := core.NewFileStore()

	if _, err := store.Load(filepath.Join(dir, "does-not-exist.json")); err == nil {
		t.Fatal("expected error for missing file")
	}

	pkgPath := filepath.Join(dir, "package.json")
	if err := os.WriteFile(pkgPath, []byte(`{"name":"demo"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}

	_, err := store.Load(pkgPath)
	if !errors.Is(err, core.ErrInvalidSpec) {
		t.Fatalf("expected ErrInvalidSpec, got %v", err)
	}
}

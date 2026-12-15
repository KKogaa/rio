package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
)

const (
	fileExt  = ".yaml"
	dirPerm  = 0o700
	filePerm = 0o600
)

// DefaultDir is the workflows directory next to the local store.
func DefaultDir() (string, error) {
	db, err := store.DefaultPath()
	if err != nil {
		return "", fmt.Errorf("locate workflows directory: %w", err)
	}
	return filepath.Join(filepath.Dir(db), "workflows"), nil
}

// ResolveDir picks the flag directory, then the configured one, then the default.
func ResolveDir(cfgDir, flagDir string) (string, error) {
	for _, dir := range []string{flagDir, cfgDir} {
		if dir != "" {
			return expandHome(dir)
		}
	}
	return DefaultDir()
}

// Summary describes one workflow file; Error is set when the file is broken.
type Summary struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Path        string   `json:"path"`
	Steps       int      `json:"steps"`
	Projects    []string `json:"projects"`
	Error       string   `json:"error,omitempty"`
}

// List summarizes the *.yaml files of dir in name order. A missing dir is empty.
func List(ctx context.Context, dir string) ([]Summary, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Summary{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list workflows: %w", err)
	}
	summaries := []Summary{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("list workflows: %w", err)
		}
		if !entry.IsDir() && filepath.Ext(entry.Name()) == fileExt {
			summaries = append(summaries, summarize(filepath.Join(dir, entry.Name())))
		}
	}
	return summaries, nil
}

func summarize(path string) Summary {
	w, err := readFile(path)
	if err != nil {
		name := strings.TrimSuffix(filepath.Base(path), fileExt)
		return Summary{Name: name, Path: path, Projects: []string{}, Error: err.Error()}
	}
	projects := []string{}
	for _, step := range w.Steps {
		if !slices.Contains(projects, step.Project) {
			projects = append(projects, step.Project)
		}
	}
	return Summary{Name: w.Name, Description: w.Description, Path: w.Path, Steps: len(w.Steps), Projects: projects}
}

// Load reads the workflow with that name in dir, or the file when nameOrPath
// ends in .yaml or .yml.
func Load(ctx context.Context, dir, nameOrPath string) (Workflow, error) {
	if err := ctx.Err(); err != nil {
		return Workflow{}, fmt.Errorf("load workflow: %w", err)
	}
	if isYAMLExt(filepath.Ext(nameOrPath)) {
		return readFile(nameOrPath)
	}
	path, err := namedPath(dir, nameOrPath)
	if err != nil {
		return Workflow{}, err
	}
	return readFile(path)
}

func namedPath(dir, name string) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	return filepath.Join(dir, name+fileExt), nil
}

func readFile(path string) (Workflow, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Workflow{}, fmt.Errorf("resolve workflow path %s: %w", path, err)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return Workflow{}, fmt.Errorf("read workflow: %w", err)
	}
	w, err := Parse(data, abs)
	if err != nil {
		return Workflow{}, err
	}
	w.Path = abs
	return w, nil
}

// Save validates w and atomically writes it to <dir>/<name>.yaml, private to the user.
func Save(ctx context.Context, dir string, w Workflow) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("save workflow: %w", err)
	}
	if err := w.Validate(); err != nil {
		return "", fmt.Errorf("save workflow %q: %w", w.Name, err)
	}
	data, err := encodeFaithfully(w)
	if err != nil {
		return "", fmt.Errorf("save workflow %q: %w", w.Name, err)
	}
	path := filepath.Join(dir, w.Name+fileExt)
	if err := writePrivate(path, data); err != nil {
		return "", fmt.Errorf("save workflow %q: %w", w.Name, err)
	}
	return path, nil
}

// encodeFaithfully refuses values that yaml.v3 writes but reads back differently,
// such as a string with a leading newline or a "<<" map key.
func encodeFaithfully(w Workflow) ([]byte, error) {
	data, err := encode(w)
	if err != nil {
		return nil, err
	}
	reread, err := decode(data)
	if err != nil {
		return nil, fmt.Errorf("a value cannot be stored as YAML: %w", err)
	}
	same, err := sameContent(w, reread)
	if err != nil {
		return nil, err
	}
	if !same {
		return nil, errors.New("a value cannot be stored as YAML without changing it")
	}
	return data, nil
}

// sameContent compares as JSON, which treats nil and empty collections alike.
func sameContent(a, b Workflow) (bool, error) {
	a.Path, b.Path = "", ""
	left, err := env.EncodeJSON(a)
	if err != nil {
		return false, fmt.Errorf("compare workflows: %w", err)
	}
	right, err := env.EncodeJSON(b)
	if err != nil {
		return false, fmt.Errorf("compare workflows: %w", err)
	}
	return left == right, nil
}

func encode(w Workflow) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(w); err != nil {
		return nil, fmt.Errorf("encode yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close yaml encoder: %w", err)
	}
	return buf.Bytes(), nil
}

func writePrivate(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".workflow-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp.Name()))
		}
	}()
	if err := fill(tmp, data); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// fill writes data to f and closes it.
func fill(f *os.File, data []byte) (err error) {
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := f.Chmod(filePerm); err != nil {
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync temp file: %w", err)
	}
	return nil
}

// Delete removes the named workflow from dir.
func Delete(ctx context.Context, dir, name string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("delete workflow: %w", err)
	}
	path, err := namedPath(dir, name)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("delete workflow %q: %w", name, err)
	}
	return nil
}

// Scaffold is a valid one-step workflow to start editing from. An empty
// operation becomes the placeholder "GET /".
func Scaffold(name, project, operation, caseName string) Workflow {
	if operation == "" {
		operation = "GET /"
	}
	return Workflow{
		Name:  name,
		Steps: []Step{{Name: "step-1", Project: project, Operation: operation, Case: caseName}},
	}
}

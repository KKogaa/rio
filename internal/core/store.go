package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tidwall/pretty"
)

type FileStore struct{}

func NewFileStore() *FileStore {
	return &FileStore{}
}

func (s *FileStore) Load(path string) (Request, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Request{}, fmt.Errorf("read spec %s: %w", path, err)
	}

	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		return Request{}, fmt.Errorf("unmarshal spec %s: %w", path, err)
	}

	if !isValidRequest(req) {
		return Request{}, fmt.Errorf("%w: %s missing required fields (name, method, url)", ErrInvalidSpec, path)
	}

	return req, nil
}

func (s *FileStore) Save(path string, req Request) (string, error) {
	cleaned := filepath.Clean(path)
	if filepath.Ext(cleaned) == "" {
		cleaned += ".json"
	}

	if req.Headers == nil {
		req.Headers = map[string]string{}
	}

	jsonData, err := json.Marshal(req)
	if err != nil {
		return cleaned, fmt.Errorf("marshal request: %w", err)
	}

	prettyData := pretty.Pretty(jsonData)
	if err := os.WriteFile(cleaned, prettyData, 0o644); err != nil {
		return cleaned, fmt.Errorf("write spec %s: %w", cleaned, err)
	}

	return cleaned, nil
}

func (s *FileStore) List(dir string) ([]Spec, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read dir %s: %w", dir, err)
	}

	specs := []Spec{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			continue
		}

		fullPath := filepath.Join(dir, entry.Name())
		req, err := s.Load(fullPath)
		if err != nil {
			continue
		}

		spec, err := CreateSpec(req, entry.Name())
		if err != nil {
			continue
		}

		specs = append(specs, spec)
	}

	return specs, nil
}

func (s *FileStore) FindByName(dir, name string) (Spec, error) {
	specs, err := s.List(dir)
	if err != nil {
		return Spec{}, err
	}

	for _, spec := range specs {
		if spec.SpecName == name {
			return spec, nil
		}
	}

	return Spec{}, fmt.Errorf("%w: %s", ErrSpecNotFound, name)
}

func isValidRequest(req Request) bool {
	return strings.TrimSpace(req.Name) != "" &&
		strings.TrimSpace(req.Method) != "" &&
		strings.TrimSpace(req.URL) != ""
}

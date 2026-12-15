package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/core"
)

type SpecSummary struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Method string `json:"method"`
	URL    string `json:"url"`
	Hash   string `json:"hash"`
}

func NewSpecSummary(spec core.Spec) SpecSummary {
	return SpecSummary{
		Name:   spec.SpecName,
		Path:   filepath.ToSlash(spec.Filename),
		Method: spec.Request.Method,
		URL:    spec.Request.URL,
		Hash:   fmt.Sprintf("%x", spec.Hash),
	}
}

func DiscoverSpecs(dir string, store core.Store) ([]core.Spec, error) {
	if store == nil {
		store = core.NewFileStore()
	}
	if dir == "" {
		dir = "."
	}

	specs := []core.Spec{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == dir {
				return walkErr
			}
			return nil
		}

		if entry.IsDir() {
			if path != dir && shouldSkipDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}

		if !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			return nil
		}

		req, err := store.Load(path)
		if err != nil {
			return nil
		}

		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			relPath = path
		}

		spec, err := core.CreateSpec(req, filepath.ToSlash(relPath))
		if err != nil {
			return nil
		}

		specs = append(specs, spec)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("discover specs in %s: %w", dir, err)
	}

	slices.SortFunc(specs, func(a, b core.Spec) int {
		if cmp := strings.Compare(a.Filename, b.Filename); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.SpecName, b.SpecName)
	})

	return specs, nil
}

func ResolveSpec(dir, target string, byName bool, store core.Store) (core.Spec, error) {
	if store == nil {
		store = core.NewFileStore()
	}
	if dir == "" {
		dir = "."
	}

	if byName {
		return findSpecByName(dir, target, store)
	}

	candidatePath := target
	if !filepath.IsAbs(candidatePath) {
		candidatePath = filepath.Join(dir, target)
	}

	if info, err := os.Stat(candidatePath); err == nil && !info.IsDir() {
		req, loadErr := store.Load(candidatePath)
		if loadErr != nil {
			return core.Spec{}, fmt.Errorf("%w: %v", core.ErrInvalidSpec, loadErr)
		}
		relPath := target
		if r, relErr := filepath.Rel(dir, candidatePath); relErr == nil {
			relPath = filepath.ToSlash(r)
		}
		return core.CreateSpec(req, relPath)
	}

	spec, err := findSpecByName(dir, target, store)
	if err == nil {
		return spec, nil
	}
	if errors.Is(err, core.ErrSpecNotFound) {
		return core.Spec{}, fmt.Errorf("%w: %s", core.ErrSpecNotFound, target)
	}
	return core.Spec{}, err
}

func findSpecByName(dir, name string, store core.Store) (core.Spec, error) {
	specs, err := DiscoverSpecs(dir, store)
	if err != nil {
		return core.Spec{}, err
	}
	for _, spec := range specs {
		if spec.SpecName == name {
			return spec, nil
		}
	}
	return core.Spec{}, fmt.Errorf("%w: %s", core.ErrSpecNotFound, name)
}

func shouldSkipDir(name string) bool {
	return name == ".git" || name == "node_modules" || name == "vendor"
}

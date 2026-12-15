package tui

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
)

const maxOpenAPIFileSize = 10 * 1024 * 1024

var ignoredWalkDirs = map[string]bool{
	".git":         true,
	".hg":          true,
	".svn":         true,
	"node_modules": true,
	"vendor":       true,
}

type DocumentGroup struct {
	Label      string
	Path       string
	Owned      bool
	Document   *openapi.Document
	Operations []openapi.Operation
}

type OperationEntry struct {
	DocLabel  string
	DocPath   string
	Owned     bool
	Operation openapi.Operation
}

func (e OperationEntry) Key() string {
	return store.OpKey(e.DocLabel, e.Operation.Method, e.Operation.Path)
}

func (e OperationEntry) Label() string {
	if e.Operation.OperationID != "" {
		return e.Operation.OperationID
	}
	return e.Operation.Summary
}

func loadDocuments(ctx context.Context, dir string) ([]DocumentGroup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}

	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []DocumentGroup{}, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return []DocumentGroup{}, nil
	}

	groups := make([]DocumentGroup, 0)
	walkErr := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() {
			if path != dir && ignoredWalkDirs[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !isOpenAPICandidate(entry.Name()) {
			return nil
		}
		group, ok, err := loadCandidateDocument(ctx, dir, path, entry)
		if err != nil {
			return err
		}
		if ok {
			groups = append(groups, group)
		}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	return groups, nil
}

func loadCandidateDocument(ctx context.Context, rootDir, path string, entry fs.DirEntry) (DocumentGroup, bool, error) {
	info, err := entry.Info()
	if err != nil || info.Size() > maxOpenAPIFileSize {
		return DocumentGroup{}, false, nil
	}

	doc, err := openapi.Load(ctx, path)
	if err != nil {
		if ctx.Err() != nil {
			return DocumentGroup{}, false, ctx.Err()
		}
		return DocumentGroup{}, false, nil
	}

	ops := doc.Operations()
	if len(ops) == 0 {
		return DocumentGroup{}, false, nil
	}

	owned, _ := openapi.IsOwned(ctx, path)

	return DocumentGroup{
		Label:      relativeDocLabel(rootDir, path),
		Path:       path,
		Owned:      owned,
		Document:   doc,
		Operations: ops,
	}, true, nil
}

func isOpenAPICandidate(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".yaml", ".yml", ".json":
		return true
	default:
		return false
	}
}

func relativeDocLabel(rootDir, fullPath string) string {
	rel, err := filepath.Rel(rootDir, fullPath)
	if err != nil {
		return filepath.ToSlash(fullPath)
	}
	return filepath.ToSlash(rel)
}

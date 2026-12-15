package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/openapi"
)

var ErrLegacySpecFormat = errors.New("legacy rio JSON spec format is no longer supported")

type LegacySpecError struct {
	Path string
}

func (e *LegacySpecError) Error() string {
	return fmt.Sprintf("%s: legacy rio JSON spec format is no longer supported; run `rio convert` to migrate it to OpenAPI", e.Path)
}

func (e *LegacySpecError) Unwrap() error {
	return ErrLegacySpecFormat
}

type OperationSummary struct {
	Document    string   `json:"document"`
	OperationID string   `json:"operation_id,omitempty"`
	Method      string   `json:"method"`
	Path        string   `json:"path"`
	Summary     string   `json:"summary,omitempty"`
	Examples    []string `json:"examples,omitempty"`
}

func DiscoverOperations(ctx context.Context, dir string) ([]OperationSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir == "" {
		dir = "."
	}

	summaries := []OperationSummary{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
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
		if !isOpenAPIExtension(entry.Name()) {
			return nil
		}

		doc, loadErr := openapi.Load(ctx, path)
		if loadErr != nil {
			if errors.Is(loadErr, context.Canceled) || errors.Is(loadErr, context.DeadlineExceeded) {
				return loadErr
			}
			return nil
		}

		relPath := relativeSlashPath(dir, path)
		for _, op := range doc.Operations() {
			summaries = append(summaries, OperationSummary{
				Document:    relPath,
				OperationID: op.OperationID,
				Method:      op.Method,
				Path:        op.Path,
				Summary:     op.Summary,
				Examples:    slices.Clone(op.Examples),
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("discover operations in %s: %w", dir, err)
	}

	slices.SortFunc(summaries, compareOperationSummaries)
	return summaries, nil
}

func LoadDocument(ctx context.Context, dir, docPath string) (*openapi.Document, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if dir == "" {
		dir = "."
	}

	candidatePath := docPath
	if !filepath.IsAbs(candidatePath) {
		candidatePath = filepath.Join(dir, docPath)
	}

	data, err := os.ReadFile(candidatePath)
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", docPath, err)
	}

	relPath := relativeSlashPath(dir, candidatePath)
	doc, err := openapi.LoadBytes(data, relPath)
	if err != nil {
		if errors.Is(err, openapi.ErrNotOpenAPI) && isLegacyRioSpec(data) {
			return nil, relPath, &LegacySpecError{Path: relPath}
		}
		return nil, relPath, err
	}

	return doc, relPath, nil
}

func isLegacyRioSpec(data []byte) bool {
	var raw struct {
		Name   string `json:"name"`
		Method string `json:"method"`
		URL    string `json:"url"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return false
	}
	return strings.TrimSpace(raw.Name) != "" &&
		strings.TrimSpace(raw.Method) != "" &&
		strings.TrimSpace(raw.URL) != ""
}

func compareOperationSummaries(a, b OperationSummary) int {
	if c := strings.Compare(a.Document, b.Document); c != 0 {
		return c
	}
	if c := strings.Compare(a.Path, b.Path); c != 0 {
		return c
	}
	if c := strings.Compare(a.Method, b.Method); c != 0 {
		return c
	}
	return strings.Compare(a.OperationID, b.OperationID)
}

func relativeSlashPath(dir, path string) string {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

func isOpenAPIExtension(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json", ".yaml", ".yml":
		return true
	default:
		return false
	}
}

func shouldSkipDir(name string) bool {
	return name == ".git" || name == ".hg" || name == ".svn" || name == "node_modules" || name == "vendor"
}

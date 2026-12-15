package contracts

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const defaultMaxFileSize = 10 * 1024 * 1024

var defaultSkipDirs = map[string]bool{
	".git":         true,
	".hg":          true,
	".svn":         true,
	"node_modules": true,
	"vendor":       true,
}

type Warning struct {
	File    string `json:"file"`
	Message string `json:"message"`
}

type DetectResult struct {
	Endpoints []Endpoint `json:"endpoints"`
	Warnings  []Warning  `json:"warnings,omitempty"`
}

type WarningDetector interface {
	Detector
	DetectWithWarnings(ctx context.Context, target string) (DetectResult, error)
}

type FileDetector struct {
	SkipDirs    map[string]bool
	MaxFileSize int64
}

func NewFileDetector() *FileDetector {
	return &FileDetector{}
}

func (d *FileDetector) Detect(ctx context.Context, target string) ([]Endpoint, error) {
	res, err := d.DetectWithWarnings(ctx, target)
	if err != nil {
		return nil, err
	}
	return res.Endpoints, nil
}

func (d *FileDetector) DetectWithWarnings(ctx context.Context, target string) (DetectResult, error) {
	if err := ctx.Err(); err != nil {
		return DetectResult{}, err
	}
	if target == "" {
		target = "."
	}

	info, err := os.Stat(target)
	if err != nil {
		return DetectResult{}, fmt.Errorf("stat %s: %w", target, err)
	}
	if !info.IsDir() {
		return d.detectSingleFile(ctx, target, info.Size())
	}
	return d.detectDirectory(ctx, target)
}

func (d *FileDetector) detectSingleFile(ctx context.Context, filePath string, size int64) (DetectResult, error) {
	if err := ctx.Err(); err != nil {
		return DetectResult{}, err
	}
	if size > d.maxFileSize() {
		return DetectResult{}, &ParseError{
			Source:  filePath,
			Message: fmt.Sprintf("file exceeds maximum size of %d bytes", d.maxFileSize()),
		}
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return DetectResult{}, fmt.Errorf("read %s: %w", filePath, err)
	}
	endpoints, err := ParseSpecBytes(data, filepath.ToSlash(filePath))
	if err != nil {
		if errors.Is(err, ErrNotContract) {
			return DetectResult{}, &ParseError{
				Source:  filepath.ToSlash(filePath),
				Message: "file is not an OpenAPI 3.x or Swagger 2.0 specification",
				Err:     err,
			}
		}
		return DetectResult{}, err
	}
	return DetectResult{Endpoints: nonNilEndpoints(endpoints)}, nil
}

func (d *FileDetector) detectDirectory(ctx context.Context, rootDir string) (DetectResult, error) {
	result := DetectResult{
		Endpoints: make([]Endpoint, 0),
	}

	walkErr := filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			result.Warnings = append(result.Warnings, Warning{
				File:    relativeSourcePath(rootDir, path),
				Message: err.Error(),
			})
			return nil
		}
		if entry.IsDir() {
			if path != rootDir && d.shouldSkipDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isCandidateSpecFile(entry.Name()) {
			return nil
		}
		d.processCandidateFile(rootDir, path, entry, &result)
		return nil
	})
	if walkErr != nil {
		return DetectResult{}, walkErr
	}

	return result, nil
}

func (d *FileDetector) processCandidateFile(rootDir, path string, entry fs.DirEntry, result *DetectResult) {
	sourceRef := relativeSourcePath(rootDir, path)
	info, err := entry.Info()
	if err != nil {
		result.Warnings = append(result.Warnings, Warning{File: sourceRef, Message: err.Error()})
		return
	}
	if info.Size() > d.maxFileSize() {
		return
	}

	data, err := os.ReadFile(path)
	if err != nil {
		result.Warnings = append(result.Warnings, Warning{File: sourceRef, Message: err.Error()})
		return
	}

	endpoints, err := ParseSpecBytes(data, sourceRef)
	if err != nil {
		if errors.Is(err, ErrNotContract) {
			return
		}
		result.Warnings = append(result.Warnings, Warning{File: sourceRef, Message: err.Error()})
		return
	}
	result.Endpoints = append(result.Endpoints, endpoints...)
}

func (d *FileDetector) shouldSkipDir(name string) bool {
	if d.SkipDirs != nil {
		return d.SkipDirs[name]
	}
	return defaultSkipDirs[name]
}

func (d *FileDetector) maxFileSize() int64 {
	if d.MaxFileSize > 0 {
		return d.MaxFileSize
	}
	return defaultMaxFileSize
}

func isCandidateSpecFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".yaml", ".yml", ".json":
		return true
	default:
		return false
	}
}

func relativeSourcePath(rootDir, fullPath string) string {
	rel, err := filepath.Rel(rootDir, fullPath)
	if err != nil {
		return filepath.ToSlash(fullPath)
	}
	return filepath.ToSlash(rel)
}

func nonNilEndpoints(endpoints []Endpoint) []Endpoint {
	if endpoints == nil {
		return []Endpoint{}
	}
	return endpoints
}

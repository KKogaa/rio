package mcp

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/openapi"
)

var errDocumentRequired = errors.New("document is required (see list_operations)")

func (s *service) resolveDocument(arg string) (string, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		arg = s.opts.Document
	}
	if arg == "" {
		return "", errDocumentRequired
	}
	if filepath.IsAbs(arg) {
		return "", fmt.Errorf("document must be inside %s", s.opts.Root)
	}
	rel := filepath.Clean(arg)
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("document must be inside %s", s.opts.Root)
	}
	if d := s.opts.Document; d != "" {
		if rel != filepath.Clean(d) && rel != openapi.CompanionPath(filepath.Clean(d)) {
			return "", fmt.Errorf("document must be %s or its companion %s", d, openapi.CompanionPath(d))
		}
	}
	return filepath.ToSlash(rel), nil
}

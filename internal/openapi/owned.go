package openapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
)

const (
	OwnedMarker           = "x-rio-owned"
	CompanionSuffix       = ".rio.yaml"
	DefaultOpenAPIVersion = "3.1.0"
)

func IsOwned(ctx context.Context, path string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	return IsOwnedBytes(data, filepath.ToSlash(path))
}

func IsOwnedBytes(data []byte, source string) (bool, error) {
	raw, err := contracts.DecodeSpecBytes(data, source)
	if err != nil {
		if errors.Is(err, contracts.ErrNotContract) {
			return false, &NotOpenAPIError{Source: source, Err: err}
		}
		return false, err
	}
	return isOwnedDoc(raw.Doc), nil
}

func CompanionPath(contractPath string) string {
	cleaned := filepath.Clean(contractPath)
	dir := filepath.Dir(cleaned)
	base := filepath.Base(cleaned)

	if strings.HasSuffix(strings.ToLower(base), CompanionSuffix) {
		return cleaned
	}

	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = base
	}
	return filepath.Join(dir, stem+CompanionSuffix)
}

func isOwnedDoc(doc map[string]any) bool {
	owned, ok := doc[OwnedMarker].(bool)
	return ok && owned
}

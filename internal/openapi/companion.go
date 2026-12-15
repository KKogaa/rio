package openapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SaveCaseOwned saves the case into docPath when rio owns it; otherwise into
// CompanionPath(docPath), scaffolding the companion or adding the operation to
// it first. It returns the path written.
func SaveCaseOwned(ctx context.Context, docPath string, op Operation, c CaseSpec) (string, error) {
	owned, err := IsOwned(ctx, docPath)
	if err != nil {
		return "", fmt.Errorf("check ownership of %s: %w", docPath, err)
	}

	selector := op.DisplayName()
	if owned {
		if err := SaveCase(ctx, docPath, selector, c); err != nil {
			return "", err
		}
		return docPath, nil
	}

	companionPath := CompanionPath(docPath)
	if err := ensureCompanionHasOperation(ctx, companionPath, docPath, op, c.Server); err != nil {
		return "", err
	}
	if err := SaveCase(ctx, companionPath, selector, c); err != nil {
		return "", err
	}
	return companionPath, nil
}

func ensureCompanionHasOperation(ctx context.Context, companionPath, docPath string, op Operation, serverURL string) error {
	opSpec := OperationSpec{
		OperationID: op.OperationID,
		Method:      op.Method,
		Path:        op.Path,
		Summary:     op.Summary,
	}

	_, err := os.Stat(companionPath)
	if errors.Is(err, os.ErrNotExist) {
		title := strings.TrimSuffix(filepath.Base(docPath), filepath.Ext(docPath))
		if title == "" {
			title = "rio"
		}
		return Scaffold(ctx, companionPath, ScaffoldSpec{
			Title:     title,
			ServerURL: serverURL,
			Operation: opSpec,
		})
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", companionPath, err)
	}

	err = AddOperation(ctx, companionPath, opSpec)
	if err != nil && !errors.Is(err, ErrOperationExists) {
		return err
	}
	return nil
}

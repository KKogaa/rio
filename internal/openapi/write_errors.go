package openapi

import (
	"errors"
	"fmt"
)

var (
	ErrNotOwned        = errors.New("document is not owned by rio")
	ErrCaseExists      = errors.New("case already exists")
	ErrOperationExists = errors.New("operation already exists")
)

type NotOwnedError struct {
	Source string
}

func (e *NotOwnedError) Error() string {
	if e.Source != "" {
		return fmt.Sprintf("%s: document is not owned by rio (missing %s: true)", e.Source, OwnedMarker)
	}
	return fmt.Sprintf("document is not owned by rio (missing %s: true)", OwnedMarker)
}

func (e *NotOwnedError) Unwrap() error {
	return ErrNotOwned
}

type CaseExistsError struct {
	Operation string
	Case      string
}

func (e *CaseExistsError) Error() string {
	return fmt.Sprintf("case %q already exists for operation %s", e.Case, e.Operation)
}

func (e *CaseExistsError) Unwrap() error {
	return ErrCaseExists
}

type OperationExistsError struct {
	Method string
	Path   string
	Source string
}

func (e *OperationExistsError) Error() string {
	if e.Source != "" {
		return fmt.Sprintf("operation %s %s already exists in %s", e.Method, e.Path, e.Source)
	}
	return fmt.Sprintf("operation %s %s already exists", e.Method, e.Path)
}

func (e *OperationExistsError) Unwrap() error {
	return ErrOperationExists
}

package generator

import (
	"errors"
	"fmt"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
)

var (
	ErrInvalidRequest = errors.New("invalid generate request")
	ErrValidation     = errors.New("generated test case validation failed")
)

type GenerateRequest struct {
	Endpoints    []contracts.Endpoint
	BaseURL      string
	ContractPath string
	OutputPath   string
	Overwrite    bool
	Title        string
}

type GeneratedCase struct {
	Operation   string            `json:"operation"`
	OperationID string            `json:"operation_id,omitempty"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Name        string            `json:"name"`
	Params      map[string]string `json:"params,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        any               `json:"body,omitempty"`
}

type GenerateResult struct {
	Document string          `json:"document"`
	Cases    []GeneratedCase `json:"cases"`
}

type ValidationError struct {
	Message string
	Issues  []string
}

func (e *ValidationError) Error() string {
	if len(e.Issues) == 0 {
		if e.Message != "" {
			return fmt.Sprintf("%s: %s", ErrValidation.Error(), e.Message)
		}
		return ErrValidation.Error()
	}
	if e.Message != "" {
		return fmt.Sprintf("%s: %s: %s", ErrValidation.Error(), e.Message, strings.Join(e.Issues, "; "))
	}
	return fmt.Sprintf("%s: %s", ErrValidation.Error(), strings.Join(e.Issues, "; "))
}

func (e *ValidationError) Unwrap() error {
	return ErrValidation
}

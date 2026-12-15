package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/openapi"
)

// ClassifyLoadError maps a document load failure to a CommandError.
func ClassifyLoadError(jsonOutput bool, docPath string, err error) *CommandError {
	kind := ErrKindIO
	var parseErr *contracts.ParseError
	switch {
	case errors.Is(err, os.ErrNotExist):
		kind = ErrKindSpecNotFound
	case errors.Is(err, ErrLegacySpecFormat):
		kind = ErrKindLegacySpecFormat
	case errors.Is(err, openapi.ErrNotOpenAPI) || errors.As(err, &parseErr):
		kind = ErrKindInvalidSpec
	}
	return &CommandError{
		JSONMode: jsonOutput,
		Detail: ErrorDetail{
			Kind:    kind,
			Message: err.Error(),
			Target:  docPath,
		},
		Err: err,
	}
}

func classifyResolveError(jsonOutput bool, doc *openapi.Document, selector string, err error) *CommandError {
	var opNotFound *openapi.OperationNotFoundError
	if errors.As(err, &opNotFound) {
		available := availableOperations(doc)
		msg := opNotFound.Error()
		if len(available) > 0 {
			msg = fmt.Sprintf("%s (available: %s)", msg, strings.Join(available, ", "))
		}
		return &CommandError{
			JSONMode: jsonOutput,
			Detail: ErrorDetail{
				Kind:      ErrKindOperationNotFound,
				Message:   msg,
				Target:    selector,
				Available: available,
			},
			Err: err,
		}
	}

	var exNotFound *openapi.ExampleNotFoundError
	if errors.As(err, &exNotFound) {
		return &CommandError{
			JSONMode: jsonOutput,
			Detail: ErrorDetail{
				Kind:      ErrKindExampleNotFound,
				Message:   exNotFound.Error(),
				Target:    exNotFound.Example,
				Available: slices.Clone(exNotFound.Available),
			},
			Err: err,
		}
	}

	var missingParam *openapi.MissingParameterError
	if errors.As(err, &missingParam) {
		return &CommandError{
			JSONMode: jsonOutput,
			Detail: ErrorDetail{
				Kind:      ErrKindMissingParameter,
				Message:   missingParam.Error(),
				Target:    missingParam.Operation,
				Parameter: missingParam.Parameter,
				Location:  string(missingParam.Location),
			},
			Err: err,
		}
	}

	var missingServer *openapi.MissingServerURLError
	if errors.As(err, &missingServer) {
		return &CommandError{
			JSONMode: jsonOutput,
			Detail: ErrorDetail{
				Kind:      ErrKindMissingServerURL,
				Message:   missingServer.Error(),
				Target:    missingServer.Operation,
				Available: slices.Clone(missingServer.Servers),
			},
			Err: err,
		}
	}

	return &CommandError{
		JSONMode: jsonOutput,
		Detail: ErrorDetail{
			Kind:    ErrKindInvalidSpec,
			Message: err.Error(),
			Target:  selector,
		},
		Err: err,
	}
}

func availableOperations(doc *openapi.Document) []string {
	if doc == nil {
		return nil
	}
	ops := doc.Operations()
	if len(ops) == 0 {
		return nil
	}
	names := make([]string, 0, len(ops))
	for _, op := range ops {
		names = append(names, op.DisplayName())
	}
	return names
}

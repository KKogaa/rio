package openapi

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrNotOpenAPI        = errors.New("not an OpenAPI document")
	ErrOperationNotFound = errors.New("operation not found")
	ErrExampleNotFound   = errors.New("example not found")
	ErrMissingParameter  = errors.New("missing required parameter")
	ErrMissingServerURL  = errors.New("server URL is required")
)

type NotOpenAPIError struct {
	Source string
	Err    error
}

func (e *NotOpenAPIError) Error() string {
	if e.Source != "" {
		return fmt.Sprintf("%s: not an OpenAPI 3.x or Swagger 2.0 document", e.Source)
	}
	return "not an OpenAPI 3.x or Swagger 2.0 document"
}

func (e *NotOpenAPIError) Unwrap() error {
	return e.Err
}

func (e *NotOpenAPIError) Is(target error) bool {
	return target == ErrNotOpenAPI
}

type OperationNotFoundError struct {
	Selector string
	Source   string
}

func (e *OperationNotFoundError) Error() string {
	if e.Source != "" {
		return fmt.Sprintf("operation %q not found in %s", e.Selector, e.Source)
	}
	return fmt.Sprintf("operation %q not found", e.Selector)
}

func (e *OperationNotFoundError) Unwrap() error {
	return ErrOperationNotFound
}

type ExampleNotFoundError struct {
	Operation string
	Example   string
	Available []string
}

func (e *ExampleNotFoundError) Error() string {
	if len(e.Available) == 0 {
		return fmt.Sprintf("example %q not found for operation %s (no named examples available)", e.Example, e.Operation)
	}
	return fmt.Sprintf("example %q not found for operation %s (available: %s)", e.Example, e.Operation, strings.Join(e.Available, ", "))
}

func (e *ExampleNotFoundError) Unwrap() error {
	return ErrExampleNotFound
}

type MissingParameterError struct {
	Operation string
	Parameter string
	Location  ParameterLocation
}

func (e *MissingParameterError) Error() string {
	return fmt.Sprintf("missing required %s parameter %q for operation %s", e.Location, e.Parameter, e.Operation)
}

func (e *MissingParameterError) Unwrap() error {
	return ErrMissingParameter
}

type MissingServerURLError struct {
	Operation string
	Servers   []string
}

func (e *MissingServerURLError) Error() string {
	if len(e.Servers) > 0 {
		return fmt.Sprintf("server URL is required for operation %s (document defines only relative servers: %s)", e.Operation, strings.Join(e.Servers, ", "))
	}
	return fmt.Sprintf("server URL is required for operation %s", e.Operation)
}

func (e *MissingServerURLError) Unwrap() error {
	return ErrMissingServerURL
}

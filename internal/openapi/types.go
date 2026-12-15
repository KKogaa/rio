package openapi

import (
	"fmt"

	"github.com/KKogaa/rio/internal/contracts"
)

type ParameterLocation string

const (
	ParamInPath   ParameterLocation = "path"
	ParamInQuery  ParameterLocation = "query"
	ParamInHeader ParameterLocation = "header"
	ParamInCookie ParameterLocation = "cookie"
)

type Parameter struct {
	Name          string            `json:"name"`
	In            ParameterLocation `json:"in"`
	Required      bool              `json:"required"`
	Example       any               `json:"example,omitempty"`
	HasExample    bool              `json:"-"`
	NamedExamples map[string]any    `json:"-"`
}

type formParam struct {
	name       string
	example    any
	hasExample bool
}

type Operation struct {
	OperationID string      `json:"operation_id,omitempty"`
	Method      string      `json:"method"`
	Path        string      `json:"path"`
	Summary     string      `json:"summary,omitempty"`
	Servers     []string    `json:"servers,omitempty"`
	Parameters  []Parameter `json:"parameters,omitempty"`
	Examples    []string    `json:"examples,omitempty"`

	bodyContentType string
	bodyExample     any
	hasBodyExample  bool
	bodyNamed       map[string]any
	bodySynthesized any
	hasBodySchema   bool
	formParams      []formParam
}

func (op Operation) DisplayName() string {
	if op.OperationID != "" {
		return op.OperationID
	}
	return fmt.Sprintf("%s %s", op.Method, op.Path)
}

type Document struct {
	Source     string
	Version    contracts.SpecVersion
	Servers    []string
	operations []Operation
}

type ResolveOptions struct {
	Server  string
	Example string
	Params  map[string]string
	Headers map[string]string
	Body    any
	HasBody bool
}

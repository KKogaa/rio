package generator

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/openapi"
)

type promptOperation struct {
	Selector       string            `json:"operation"`
	OperationID    string            `json:"operation_id,omitempty"`
	Method         string            `json:"method"`
	Path           string            `json:"path"`
	Summary        string            `json:"summary,omitempty"`
	RequiredParams []promptParam     `json:"required_params,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	BodySample     any               `json:"body_sample,omitempty"`
}

type promptParam struct {
	Name string `json:"name"`
	In   string `json:"in"`
}

func buildGenerationPrompt(targets []targetOperation, baseURL string) (string, error) {
	ops := make([]promptOperation, 0, len(targets))
	for _, t := range targets {
		ops = append(ops, promptOperation{
			Selector:       t.selector(),
			OperationID:    t.endpoint.OperationID,
			Method:         t.method,
			Path:           t.path,
			Summary:        t.endpoint.Summary,
			RequiredParams: buildPromptParams(t),
			Headers:        t.endpoint.Headers,
			BodySample:     t.endpoint.BodySample,
		})
	}

	encoded, err := json.MarshalIndent(ops, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode operations for prompt: %w", err)
	}

	var b strings.Builder
	b.WriteString("Generate runnable HTTP API test cases (happy-path and edge-case scenarios) for the operations below.\n\n")
	if strings.TrimSpace(baseURL) != "" {
		fmt.Fprintf(&b, "Base URL: %s\n\n", strings.TrimSpace(baseURL))
	}
	b.WriteString("Target operations:\n")
	b.Write(encoded)
	b.WriteString(`

Return ONLY a valid JSON array (no markdown fences or commentary). Each item must match:
[
  {
    "operation": "<exact operation selector from target operations>",
    "name": "happy-path",
    "params": {"id": "123"},
    "headers": {"Content-Type": "application/json"},
    "body": {"field": "value"}
  }
]

Rules:
- "operation" MUST exactly match one of the target operations' "operation" values (operation_id or "METHOD /path").
- "name" must be a short, descriptive, non-empty kebab-case case name (e.g. "happy-path", "missing-required-field", "invalid-id").
- Include every required path and query parameter in "params" as string values.
- Include every required header parameter in "headers" as string values.
- When an operation expects a request body, include a valid "body" matching its Content-Type.
- Generate at least one happy-path and one edge-case scenario per operation.`)

	return b.String(), nil
}

func buildPromptParams(t targetOperation) []promptParam {
	params := make([]promptParam, 0, len(t.requiredParams)+len(t.requiredHeaders))
	for _, name := range slices.Sorted(maps.Keys(t.requiredParams)) {
		params = append(params, promptParam{Name: name, In: string(t.requiredParams[name])})
	}
	for _, name := range slices.Sorted(maps.Keys(t.requiredHeaders)) {
		params = append(params, promptParam{Name: name, In: string(openapi.ParamInHeader)})
	}
	return params
}

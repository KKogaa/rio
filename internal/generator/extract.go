package generator

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"maps"
	"mime"
	"net/url"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/openapi"
)

type rawGeneratedCase struct {
	Operation string            `json:"operation"`
	Name      string            `json:"name"`
	Params    map[string]string `json:"params,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Body      any               `json:"body,omitempty"`
}

type targetOperation struct {
	endpoint        contracts.Endpoint
	method          string
	path            string
	operationID     string
	requiredParams  map[string]openapi.ParameterLocation
	requiredHeaders map[string]string
	contentType     string
}

func (t targetOperation) selector() string {
	if t.operationID != "" {
		return t.operationID
	}
	return fmt.Sprintf("%s %s", t.method, t.path)
}

type operationIndex struct {
	byID         map[string]targetOperation
	byMethodPath map[string]targetOperation
}

func newOperationIndex(targets []targetOperation) operationIndex {
	idx := operationIndex{
		byID:         make(map[string]targetOperation, len(targets)),
		byMethodPath: make(map[string]targetOperation, len(targets)),
	}
	for _, t := range targets {
		if t.operationID != "" {
			idx.byID[t.operationID] = t
		}
		idx.byMethodPath[methodPathKey(t.method, t.path)] = t
	}
	return idx
}

func (idx operationIndex) lookup(selector string) (targetOperation, bool) {
	trimmed := strings.TrimSpace(selector)
	if trimmed == "" {
		return targetOperation{}, false
	}
	if op, ok := idx.byID[trimmed]; ok {
		return op, true
	}
	parts := strings.Fields(trimmed)
	if len(parts) != 2 {
		return targetOperation{}, false
	}
	op, ok := idx.byMethodPath[methodPathKey(parts[0], parts[1])]
	return op, ok
}

func methodPathKey(method, path string) string {
	return strings.ToUpper(strings.TrimSpace(method)) + " " + strings.TrimSpace(path)
}

func extractAndValidateCases(rawOutput string, targets []targetOperation) ([]GeneratedCase, error) {
	rawCases, err := parseRawCases(rawOutput)
	if err != nil {
		return nil, err
	}
	if len(rawCases) == 0 {
		return nil, &ValidationError{Message: "agent returned zero test cases"}
	}

	idx := newOperationIndex(targets)
	validated := make([]GeneratedCase, 0, len(rawCases))
	var issues []string

	for i, item := range rawCases {
		gc, itemIssues := validateCase(i, item, idx)
		if len(itemIssues) > 0 {
			issues = append(issues, itemIssues...)
			continue
		}
		validated = append(validated, gc)
	}

	if len(issues) > 0 {
		return nil, &ValidationError{
			Message: fmt.Sprintf("%d validation issue(s) found", len(issues)),
			Issues:  issues,
		}
	}
	return validated, nil
}

func validateCase(index int, item rawGeneratedCase, idx operationIndex) (GeneratedCase, []string) {
	var issues []string
	prefix := fmt.Sprintf("case[%d]", index)

	name := strings.TrimSpace(item.Name)
	if name == "" {
		issues = append(issues, fmt.Sprintf("%s: case name is required", prefix))
	}

	target, found := idx.lookup(item.Operation)
	if !found {
		issues = append(issues, fmt.Sprintf("%s: unknown operation %q", prefix, strings.TrimSpace(item.Operation)))
		return GeneratedCase{}, issues
	}

	params := normalizeStringMap(item.Params)
	headers := normalizeStringMap(item.Headers)

	issues = append(issues, validateRequiredParams(prefix, target, params, headers)...)

	contentType := resolveContentType(headers, target.contentType)
	body, bodyErr := validateAndNormalizeBody(item.Body, contentType)
	if bodyErr != nil {
		issues = append(issues, fmt.Sprintf("%s (%s): %v", prefix, name, bodyErr))
	}
	if body != nil && contentType != "" && !hasHeaderValue(headers, "Content-Type") {
		if headers == nil {
			headers = make(map[string]string, 1)
		}
		headers["Content-Type"] = contentType
	}

	if len(issues) > 0 {
		return GeneratedCase{}, issues
	}

	return GeneratedCase{
		Operation:   target.selector(),
		OperationID: target.operationID,
		Method:      target.method,
		Path:        target.path,
		Name:        name,
		Params:      params,
		Headers:     headers,
		Body:        body,
	}, nil
}

func validateRequiredParams(prefix string, target targetOperation, params, headers map[string]string) []string {
	var issues []string
	for _, name := range slices.Sorted(maps.Keys(target.requiredParams)) {
		loc := target.requiredParams[name]
		if !hasNonEmptyValue(params, name) {
			issues = append(issues, fmt.Sprintf("%s: missing required %s parameter %q for %s", prefix, loc, name, target.selector()))
		}
	}
	for _, lower := range slices.Sorted(maps.Keys(target.requiredHeaders)) {
		displayName := target.requiredHeaders[lower]
		if !hasHeaderValue(headers, displayName) {
			issues = append(issues, fmt.Sprintf("%s: missing required header %q for %s", prefix, displayName, target.selector()))
		}
	}
	return issues
}

func hasNonEmptyValue(m map[string]string, key string) bool {
	if len(m) == 0 {
		return false
	}
	val, ok := m[key]
	return ok && strings.TrimSpace(val) != ""
}

func hasHeaderValue(headers map[string]string, name string) bool {
	for k, v := range headers {
		if strings.EqualFold(k, name) && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func resolveContentType(headers map[string]string, fallback string) string {
	for k, v := range headers {
		if strings.EqualFold(k, "Content-Type") && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return strings.TrimSpace(fallback)
}

func validateAndNormalizeBody(body any, contentType string) (any, error) {
	if body == nil {
		return nil, nil
	}

	mediaType := normalizeMediaType(contentType)
	switch {
	case mediaType == "" || mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
		return validateJSONBody(body)
	case mediaType == "application/xml" || mediaType == "text/xml" || strings.HasSuffix(mediaType, "+xml"):
		return validateXMLBody(body)
	case mediaType == "application/x-www-form-urlencoded":
		return validateFormBody(body)
	case strings.HasPrefix(mediaType, "text/"):
		if _, ok := body.(string); !ok {
			return nil, fmt.Errorf("body for %s must be a string", mediaType)
		}
		return body, nil
	default:
		return body, nil
	}
}

func normalizeMediaType(contentType string) string {
	trimmed := strings.TrimSpace(contentType)
	if trimmed == "" {
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(trimmed)
	if err != nil {
		return strings.ToLower(trimmed)
	}
	return strings.ToLower(mediaType)
}

func validateJSONBody(body any) (any, error) {
	if rawStr, ok := body.(string); ok {
		var parsed any
		if err := json.Unmarshal([]byte(rawStr), &parsed); err != nil {
			return nil, fmt.Errorf("body is not valid JSON: %w", err)
		}
		return parsed, nil
	}
	if _, err := json.Marshal(body); err != nil {
		return nil, fmt.Errorf("body cannot be encoded as JSON: %w", err)
	}
	return body, nil
}

func validateXMLBody(body any) (any, error) {
	rawStr, ok := body.(string)
	if !ok {
		return nil, fmt.Errorf("body for XML content type must be a string")
	}
	if strings.TrimSpace(rawStr) == "" {
		return nil, fmt.Errorf("XML body must not be empty")
	}
	var root any
	if err := xml.Unmarshal([]byte(rawStr), &root); err != nil {
		return nil, fmt.Errorf("body is not valid XML: %w", err)
	}
	return rawStr, nil
}

func validateFormBody(body any) (any, error) {
	if rawStr, ok := body.(string); ok {
		if _, err := url.ParseQuery(rawStr); err != nil {
			return nil, fmt.Errorf("body is not valid form-urlencoded data: %w", err)
		}
		return rawStr, nil
	}
	if _, ok := body.(map[string]any); ok {
		return body, nil
	}
	return nil, fmt.Errorf("body for application/x-www-form-urlencoded must be a string or object")
}

func parseRawCases(raw string) ([]rawGeneratedCase, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, &ValidationError{Message: "agent returned empty output"}
	}

	if items, ok := tryUnmarshalCaseArray(trimmed); ok {
		return items, nil
	}

	blocks := extractFencedBlocks(trimmed)
	if items, ok, blockErr := parseFencedCaseBlocks(blocks); ok {
		return items, nil
	} else if inlineItems, inlineOK := parseInlineCaseArray(trimmed); inlineOK {
		return inlineItems, nil
	} else if blockErr != nil {
		return nil, &ValidationError{Message: fmt.Sprintf("malformed JSON in agent output: %v", blockErr)}
	}

	return nil, &ValidationError{Message: "no valid JSON test case array found in agent output"}
}

func tryUnmarshalCaseArray(candidate string) ([]rawGeneratedCase, bool) {
	trimmed := strings.TrimSpace(candidate)
	if !strings.HasPrefix(trimmed, "[") || !strings.HasSuffix(trimmed, "]") {
		return nil, false
	}
	var items []rawGeneratedCase
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return nil, false
	}
	return items, true
}

func extractFencedBlocks(text string) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var blocks []string
	var current []string
	inFence := false

	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			if inFence {
				blocks = append(blocks, strings.Join(current, "\n"))
				current = nil
				inFence = false
			} else {
				inFence = true
			}
			continue
		}
		if inFence {
			current = append(current, line)
		}
	}
	return blocks
}

func parseFencedCaseBlocks(blocks []string) ([]rawGeneratedCase, bool, error) {
	var lastErr error
	for _, block := range blocks {
		trimmed := strings.TrimSpace(block)
		if !strings.HasPrefix(trimmed, "[") {
			continue
		}
		var items []rawGeneratedCase
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			lastErr = err
			continue
		}
		return items, true, nil
	}
	return nil, false, lastErr
}

func parseInlineCaseArray(text string) ([]rawGeneratedCase, bool) {
	for i := 0; i < len(text); i++ {
		if text[i] != '[' {
			continue
		}
		candidate, ok := extractBalancedArray(text, i)
		if !ok {
			continue
		}
		var items []rawGeneratedCase
		if err := json.Unmarshal([]byte(candidate), &items); err == nil {
			return items, true
		}
	}
	return nil, false
}

func extractBalancedArray(s string, start int) (string, bool) {
	depth := 0
	inString := false
	escaped := false

	for i := start; i < len(s); i++ {
		ch := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return s[start : i+1], true
			}
		}
	}
	return "", false
}

func normalizeStringMap(raw map[string]string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	cleaned := make(map[string]string, len(raw))
	for k, v := range raw {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		cleaned[key] = strings.TrimSpace(v)
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

func extractPathPlaceholders(opPath string) []string {
	parts := strings.Split(opPath, "{")
	if len(parts) <= 1 {
		return nil
	}
	var names []string
	for _, part := range parts[1:] {
		closeIdx := strings.IndexByte(part, '}')
		if closeIdx < 0 {
			continue
		}
		name := strings.TrimSpace(part[:closeIdx])
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

package contracts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/config"
)

const SourceCode = "code"

var (
	ErrNoAgentRunner      = errors.New("no agent harness configured or available")
	ErrInvalidAgentOutput = errors.New("invalid agent route output")

	validAgentMethods = map[string]bool{
		"GET":     true,
		"POST":    true,
		"PUT":     true,
		"PATCH":   true,
		"DELETE":  true,
		"HEAD":    true,
		"OPTIONS": true,
		"TRACE":   true,
	}
)

type RunnerFactory func(ctx context.Context, targetDir string) (agent.Runner, error)

type SourceAgentDetector struct {
	Runner        agent.Runner
	RunnerFactory RunnerFactory
}

func NewSourceAgentDetector(runner agent.Runner) *SourceAgentDetector {
	return &SourceAgentDetector{Runner: runner}
}

func NewSourceAgentDetectorWithFactory(factory RunnerFactory) *SourceAgentDetector {
	return &SourceAgentDetector{RunnerFactory: factory}
}

func (d *SourceAgentDetector) Detect(ctx context.Context, target string) ([]Endpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	targetDir, err := resolveSourceTargetDir(target)
	if err != nil {
		return nil, err
	}

	runner, err := d.resolveRunner(ctx, targetDir)
	if err != nil {
		return nil, err
	}

	prompt := buildRouteDetectionPrompt(targetDir)
	result, err := runner.Run(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("run source-code route detection: %w", err)
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("agent harness exited with status %d", result.ExitCode)
	}

	return ParseAgentEndpoints(result.Output)
}

func (d *SourceAgentDetector) resolveRunner(ctx context.Context, targetDir string) (agent.Runner, error) {
	if d.Runner != nil {
		return d.Runner, nil
	}
	factory := d.RunnerFactory
	if factory == nil {
		factory = defaultRunnerFactory
	}
	runner, err := factory(ctx, targetDir)
	if err != nil {
		return nil, err
	}
	if runner == nil {
		return nil, ErrNoAgentRunner
	}
	return runner, nil
}

func defaultRunnerFactory(_ context.Context, targetDir string) (agent.Runner, error) {
	cfg := config.DefaultConfig()
	if defaultPath, err := config.DefaultPath(); err == nil {
		loaded, loadErr := config.Load(defaultPath)
		if loadErr != nil {
			return nil, loadErr
		}
		cfg = loaded
	}
	harness, err := agent.ResolveHarness(cfg, "")
	if err != nil {
		return nil, err
	}
	return agent.NewExecRunner(harness, agent.RunnerOptions{WorkDir: targetDir}), nil
}

func resolveSourceTargetDir(target string) (string, error) {
	trimmed := strings.TrimSpace(target)
	if trimmed == "" {
		trimmed = "."
	}
	info, err := os.Stat(trimmed)
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", trimmed, err)
	}
	if !info.IsDir() {
		return filepath.Dir(trimmed), nil
	}
	return trimmed, nil
}

func buildRouteDetectionPrompt(targetDir string) string {
	return fmt.Sprintf(`Inspect the repository source code in %q and extract all HTTP API routes/endpoints.

Return ONLY a valid JSON array (no markdown fences or commentary). Each item in the array must match this schema:
[
  {
    "method": "GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|TRACE",
    "path": "/example/{id}",
    "base_url": "",
    "summary": "Short description of the route",
    "operation_id": "handlerName",
    "headers": {"Content-Type": "application/json"},
    "body_sample": {"field": "example"},
    "source_ref": "relative/path/to/file.ext:line"
  }
]

Rules:
- "method" must be an uppercase HTTP method.
- "path" must start with "/" and include any path or static query parameters.
- Include "headers" and "body_sample" when the route expects request headers or a request body schema.
- Set "source_ref" to the relative source file path (with optional :line) where the route is registered.
- If no HTTP routes exist in the repository, return [].`, targetDir)
}

type rawAgentEndpoint struct {
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	BaseURL     string            `json:"base_url,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	OperationID string            `json:"operation_id,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	BodySample  any               `json:"body_sample,omitempty"`
	SourceRef   string            `json:"source_ref,omitempty"`
	SourceFile  string            `json:"source_file,omitempty"`
}

func ParseAgentEndpoints(raw string) ([]Endpoint, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: agent returned empty output", ErrInvalidAgentOutput)
	}

	if items, ok := tryUnmarshalEndpointArray(trimmed); ok {
		return validateAndNormalizeEndpoints(items)
	}

	blocks := extractFencedBlocks(trimmed)
	if items, ok, blockErr := parseFencedEndpointBlocks(blocks); ok {
		return validateAndNormalizeEndpoints(items)
	} else if blockErr != nil {
		if inlineItems, inlineOK := parseInlineEndpointArray(trimmed); inlineOK {
			return validateAndNormalizeEndpoints(inlineItems)
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidAgentOutput, blockErr)
	}

	if items, ok := parseInlineEndpointArray(trimmed); ok {
		return validateAndNormalizeEndpoints(items)
	}

	return nil, fmt.Errorf("%w: no valid JSON endpoint array found in agent output", ErrInvalidAgentOutput)
}

func tryUnmarshalEndpointArray(candidate string) ([]rawAgentEndpoint, bool) {
	trimmed := strings.TrimSpace(candidate)
	if !strings.HasPrefix(trimmed, "[") || !strings.HasSuffix(trimmed, "]") {
		return nil, false
	}
	var items []rawAgentEndpoint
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
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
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

func parseFencedEndpointBlocks(blocks []string) ([]rawAgentEndpoint, bool, error) {
	var lastErr error
	for _, block := range blocks {
		trimmed := strings.TrimSpace(block)
		if !strings.HasPrefix(trimmed, "[") {
			continue
		}
		var items []rawAgentEndpoint
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			lastErr = err
			continue
		}
		return items, true, nil
	}
	return nil, false, lastErr
}

func parseInlineEndpointArray(text string) ([]rawAgentEndpoint, bool) {
	offset := 0
	for offset < len(text) {
		rel := strings.IndexByte(text[offset:], '[')
		if rel < 0 {
			return nil, false
		}
		start := offset + rel
		candidate, ok := extractBalancedArray(text, start)
		if ok {
			var items []rawAgentEndpoint
			if err := json.Unmarshal([]byte(candidate), &items); err == nil {
				return items, true
			}
		}
		offset = start + 1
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
		if ch == '"' {
			inString = true
			continue
		}
		if ch == '[' {
			depth++
			continue
		}
		if ch == ']' {
			depth--
			if depth == 0 {
				return s[start : i+1], true
			}
		}
	}
	return "", false
}

func validateAndNormalizeEndpoints(items []rawAgentEndpoint) ([]Endpoint, error) {
	endpoints := make([]Endpoint, 0, len(items))
	for i, item := range items {
		ep, err := normalizeAgentEndpoint(i, item)
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, ep)
	}
	return endpoints, nil
}

func normalizeAgentEndpoint(index int, item rawAgentEndpoint) (Endpoint, error) {
	method := strings.ToUpper(strings.TrimSpace(item.Method))
	if !validAgentMethods[method] {
		return Endpoint{}, fmt.Errorf("%w: endpoint[%d] has invalid HTTP method %q", ErrInvalidAgentOutput, index, item.Method)
	}

	path := strings.TrimSpace(item.Path)
	if path == "" || !strings.HasPrefix(path, "/") {
		return Endpoint{}, fmt.Errorf("%w: endpoint[%d] has invalid path %q (must start with /)", ErrInvalidAgentOutput, index, item.Path)
	}

	sourceRef := strings.TrimSpace(item.SourceRef)
	if sourceRef == "" {
		sourceRef = strings.TrimSpace(item.SourceFile)
	}

	return Endpoint{
		Method:      method,
		Path:        path,
		BaseURL:     strings.TrimSpace(item.BaseURL),
		Summary:     strings.TrimSpace(item.Summary),
		OperationID: strings.TrimSpace(item.OperationID),
		Headers:     normalizeAgentHeaders(item.Headers),
		BodySample:  item.BodySample,
		Source:      SourceAgent,
		SourceRef:   sourceRef,
	}, nil
}

func normalizeAgentHeaders(raw map[string]string) map[string]string {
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

func isAgentUnavailableError(err error) bool {
	if errors.Is(err, ErrNoAgentRunner) {
		return true
	}
	var agentErr *agent.AgentError
	return errors.As(err, &agentErr) && agentErr.Kind == agent.ErrKindBinaryNotFound
}

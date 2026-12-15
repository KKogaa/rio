package convert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
)

const (
	SkipAlreadyOpenAPI = "already_openapi"
	SkipMalformed      = "malformed"
	SkipUnrelated      = "unrelated"
)

var validHTTPMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE"}

type legacySpec struct {
	Name    string            `json:"name"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body"`
}

type parsedSpec struct {
	source  string
	name    string
	method  string
	origin  string
	path    string
	query   map[string]string
	headers map[string]string
	body    any
}

func readLegacyFile(ctx context.Context, path string) (parsedSpec, *SkippedEntry, error) {
	if err := ctx.Err(); err != nil {
		return parsedSpec{}, nil, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return parsedSpec{}, nil, fmt.Errorf("read %s: %w", path, err)
	}

	source := filepath.ToSlash(path)
	if _, err := contracts.DecodeSpecBytes(data, source); err == nil {
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipAlreadyOpenAPI,
			Message: "already an OpenAPI or Swagger document",
		}, nil
	}

	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipUnrelated,
			Message: "not a JSON file",
		}, nil
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipMalformed,
			Message: "empty JSON file",
		}, nil
	}

	var rawObj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &rawObj); err != nil {
		if json.Valid(trimmed) {
			return parsedSpec{}, &SkippedEntry{
				Source:  source,
				Reason:  SkipUnrelated,
				Message: "JSON document is not an object",
			}, nil
		}
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipMalformed,
			Message: fmt.Sprintf("malformed JSON: %v", err),
		}, nil
	}

	var spec legacySpec
	if err := json.Unmarshal(trimmed, &spec); err != nil {
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipMalformed,
			Message: fmt.Sprintf("invalid legacy spec structure: %v", err),
		}, nil
	}

	return parseLegacySpec(source, spec)
}

func parseLegacySpec(source string, spec legacySpec) (parsedSpec, *SkippedEntry, error) {
	name := strings.TrimSpace(spec.Name)
	method := strings.ToUpper(strings.TrimSpace(spec.Method))
	rawURL := strings.TrimSpace(spec.URL)

	if name == "" || method == "" || rawURL == "" {
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipUnrelated,
			Message: "missing required legacy spec fields (name, method, url)",
		}, nil
	}

	if !slices.Contains(validHTTPMethods, method) {
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipMalformed,
			Message: fmt.Sprintf("unsupported HTTP method %q", spec.Method),
		}, nil
	}

	origin, urlPath, query, err := splitLegacyURL(rawURL)
	if err != nil {
		return parsedSpec{}, &SkippedEntry{
			Source:  source,
			Reason:  SkipMalformed,
			Message: err.Error(),
		}, nil
	}

	var headers map[string]string
	if len(spec.Headers) > 0 {
		headers = make(map[string]string, len(spec.Headers))
		for k, v := range spec.Headers {
			headers[k] = v
		}
	}

	return parsedSpec{
		source:  source,
		name:    name,
		method:  method,
		origin:  origin,
		path:    urlPath,
		query:   query,
		headers: headers,
		body:    spec.Body,
	}, nil, nil
}

func splitLegacyURL(rawURL string) (string, string, map[string]string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", nil, fmt.Errorf("invalid url %q: %w", rawURL, err)
	}

	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", "", nil, fmt.Errorf("url %q must be an absolute http or https URL", rawURL)
	}

	origin := scheme + "://" + u.Host
	urlPath := u.EscapedPath()
	if urlPath == "" {
		urlPath = "/"
	}

	var query map[string]string
	if u.RawQuery != "" {
		values, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return "", "", nil, fmt.Errorf("invalid query string in %q: %w", rawURL, err)
		}
		query = make(map[string]string, len(values))
		for k, vals := range values {
			if len(vals) > 0 {
				query[k] = vals[0]
			}
		}
	}

	return origin, urlPath, query, nil
}

package contracts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	SourceLive         = "live"
	defaultLiveTimeout = 10 * time.Second
	defaultMaxBodySize = 10 * 1024 * 1024
)

var (
	ErrInvalidLiveURL       = errors.New("invalid live url")
	ErrLiveContractNotFound = errors.New("no OpenAPI or Swagger contract found")

	defaultLiveProbePaths = []string{
		"/openapi.json",
		"/openapi.yaml",
		"/v3/api-docs",
		"/swagger.json",
		"/swagger/v1/swagger.json",
		"/api-docs",
	}
)

type LiveDetector struct {
	Client      *http.Client
	Headers     map[string]string
	ProbePaths  []string
	Timeout     time.Duration
	MaxBodySize int64
}

func NewLiveDetector() *LiveDetector {
	return &LiveDetector{}
}

func (d *LiveDetector) WithHeaders(headers map[string]string) *LiveDetector {
	clone := *d
	if len(d.Headers) == 0 && len(headers) == 0 {
		clone.Headers = nil
		return &clone
	}
	merged := make(map[string]string, len(d.Headers)+len(headers))
	maps.Copy(merged, d.Headers)
	maps.Copy(merged, headers)
	clone.Headers = merged
	return &clone
}

type probeAttempt struct {
	path   string
	reason string
}

type probeOutcome struct {
	endpoints   []Endpoint
	found       bool
	reason      string
	terminalErr error
}

func (d *LiveDetector) Detect(ctx context.Context, target string) ([]Endpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	parsed, err := parseLiveTargetURL(target)
	if err != nil {
		return nil, err
	}

	origin := parsed.Scheme + "://" + parsed.Host
	trimmedPath := strings.TrimRight(parsed.Path, "/")
	if trimmedPath == "" {
		return d.probeCandidates(ctx, parsed, origin, origin)
	}

	if isDirectDocPath(trimmedPath, d.probePaths()) {
		return d.fetchDirect(ctx, parsed.String(), origin)
	}

	outcome := d.tryFetchSpec(ctx, parsed.String(), origin, origin)
	if outcome.terminalErr != nil {
		return nil, outcome.terminalErr
	}
	if outcome.found {
		return outcome.endpoints, nil
	}

	baseURL := origin + trimmedPath
	return d.probeCandidates(ctx, parsed, origin, baseURL)
}

func (d *LiveDetector) fetchDirect(ctx context.Context, docURL, origin string) ([]Endpoint, error) {
	outcome := d.tryFetchSpec(ctx, docURL, origin, origin)
	if outcome.terminalErr != nil {
		return nil, outcome.terminalErr
	}
	if outcome.found {
		return outcome.endpoints, nil
	}
	return nil, fmt.Errorf("%w at %s (%s)", ErrLiveContractNotFound, docURL, outcome.reason)
}

func (d *LiveDetector) probeCandidates(ctx context.Context, baseParsed *url.URL, origin, fallbackBaseURL string) ([]Endpoint, error) {
	paths := d.probePaths()
	attempts := make([]probeAttempt, 0, len(paths))
	basePath := strings.TrimRight(baseParsed.Path, "/")

	for _, candidate := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		candidatePath := joinURLPath(basePath, candidate)
		candidateURL := origin + candidatePath
		outcome := d.tryFetchSpec(ctx, candidateURL, origin, fallbackBaseURL)
		if outcome.terminalErr != nil {
			return nil, outcome.terminalErr
		}
		if outcome.found {
			return outcome.endpoints, nil
		}
		attempts = append(attempts, probeAttempt{path: candidatePath, reason: outcome.reason})
	}

	return nil, formatAttemptsError(fallbackBaseURL, attempts)
}

func (d *LiveDetector) tryFetchSpec(ctx context.Context, fetchURL, origin, fallbackBaseURL string) probeOutcome {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL, nil)
	if err != nil {
		return probeOutcome{terminalErr: fmt.Errorf("build request %s: %w", fetchURL, err)}
	}
	for k, v := range d.Headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json, application/yaml, */*")
	}

	resp, err := d.httpClient().Do(req)
	if err != nil {
		return probeOutcome{terminalErr: fmt.Errorf("fetch live contract %s: %w", fetchURL, err)}
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return probeOutcome{reason: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	if mediaType, ok := htmlContentType(resp.Header.Get("Content-Type")); ok {
		return probeOutcome{reason: fmt.Sprintf("unexpected content-type %s", mediaType)}
	}

	data, err := readLimitedBody(resp.Body, d.maxBodySize())
	if err != nil {
		return probeOutcome{terminalErr: fmt.Errorf("read live contract %s: %w", fetchURL, err)}
	}

	endpoints, err := ParseSpecBytes(data, fetchURL)
	if err != nil {
		if errors.Is(err, ErrNotContract) {
			return probeOutcome{reason: "not an OpenAPI/Swagger document"}
		}
		return probeOutcome{terminalErr: err}
	}

	return probeOutcome{
		endpoints: normalizeLiveEndpoints(endpoints, fetchURL, origin, fallbackBaseURL),
		found:     true,
	}
}

func normalizeLiveEndpoints(endpoints []Endpoint, sourceRef, origin, fallbackBaseURL string) []Endpoint {
	out := nonNilEndpoints(endpoints)
	for i := range out {
		out[i].Source = SourceLiveDoc
		out[i].SourceRef = sourceRef
		out[i].BaseURL = resolveEndpointBaseURL(out[i].BaseURL, origin, fallbackBaseURL)
	}
	return out
}

func resolveEndpointBaseURL(specBaseURL, origin, fallbackBaseURL string) string {
	trimmed := strings.TrimSpace(specBaseURL)
	if trimmed == "" {
		return fallbackBaseURL
	}
	if strings.HasPrefix(trimmed, "/") {
		return origin + trimTrailingSlash(trimmed)
	}
	return trimTrailingSlash(trimmed)
}

func (d *LiveDetector) httpClient() *http.Client {
	if d.Client != nil {
		return d.Client
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = defaultLiveTimeout
	}
	return &http.Client{Timeout: timeout}
}

func (d *LiveDetector) probePaths() []string {
	if len(d.ProbePaths) > 0 {
		return d.ProbePaths
	}
	return defaultLiveProbePaths
}

func (d *LiveDetector) maxBodySize() int64 {
	if d.MaxBodySize > 0 {
		return d.MaxBodySize
	}
	return defaultMaxBodySize
}

func parseLiveTargetURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: url must not be empty", ErrInvalidLiveURL)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w %q: %v", ErrInvalidLiveURL, raw, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w %q: must be an http or https URL with host", ErrInvalidLiveURL, raw)
	}
	parsed.Scheme = scheme
	parsed.Fragment = ""
	return parsed, nil
}

func isDirectDocPath(trimmedPath string, candidatePaths []string) bool {
	ext := strings.ToLower(path.Ext(trimmedPath))
	if ext == ".json" || ext == ".yaml" || ext == ".yml" {
		return true
	}
	for _, candidate := range candidatePaths {
		if trimmedPath == strings.TrimRight(candidate, "/") {
			return true
		}
	}
	return false
}

func joinURLPath(basePath, candidate string) string {
	if !strings.HasPrefix(candidate, "/") {
		candidate = "/" + candidate
	}
	if basePath == "" || basePath == "/" {
		return candidate
	}
	return strings.TrimRight(basePath, "/") + candidate
}

func readLimitedBody(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response body exceeds maximum size of %d bytes", limit)
	}
	return data, nil
}

func htmlContentType(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(strings.Split(raw, ";")[0]))
	}
	switch strings.ToLower(mediaType) {
	case "text/html", "application/xhtml+xml":
		return strings.ToLower(mediaType), true
	default:
		return "", false
	}
}

func formatAttemptsError(baseURL string, attempts []probeAttempt) error {
	parts := make([]string, 0, len(attempts))
	for _, a := range attempts {
		parts = append(parts, fmt.Sprintf("%s (%s)", a.path, a.reason))
	}
	return fmt.Errorf("%w at %s; tried: %s", ErrLiveContractNotFound, baseURL, strings.Join(parts, ", "))
}

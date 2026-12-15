package contracts

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

const (
	SourceAuto  = "auto"
	SourceFiles = "files"
)

var ErrUnknownSource = errors.New("unknown contract source")

type Registry struct {
	detectors map[string]Detector
}

func NewRegistry() *Registry {
	return &Registry{
		detectors: make(map[string]Detector),
	}
}

func NewDefaultRegistry() *Registry {
	r := NewRegistry()
	r.Register(SourceFiles, NewFileDetector())
	r.Register(SourceLive, NewLiveDetector())
	r.Register(SourceCode, NewSourceAgentDetector(nil))
	return r
}

func (r *Registry) Register(source string, detector Detector) {
	name := normalizeSourceName(source)
	if name == "" || detector == nil {
		return
	}
	if r.detectors == nil {
		r.detectors = make(map[string]Detector)
	}
	r.detectors[name] = detector
}

func (r *Registry) Get(source string) (Detector, bool) {
	if r == nil || r.detectors == nil {
		return nil, false
	}
	d, ok := r.detectors[normalizeSourceName(source)]
	return d, ok
}

func (r *Registry) Sources() []string {
	if r == nil || len(r.detectors) == 0 {
		return []string{}
	}
	sources := make([]string, 0, len(r.detectors))
	for k := range r.detectors {
		sources = append(sources, k)
	}
	sort.Strings(sources)
	return sources
}

func (r *Registry) Detect(ctx context.Context, source, target string) (DetectResult, error) {
	name := normalizeSourceName(source)
	if name == "" || name == SourceAuto {
		return r.detectAll(ctx, target)
	}
	detector, ok := r.Get(name)
	if !ok {
		return DetectResult{}, fmt.Errorf(
			"%w %q (available: %s)",
			ErrUnknownSource,
			source,
			strings.Join(r.Sources(), ", "),
		)
	}
	return runDetector(ctx, detector, target)
}

func (r *Registry) detectAll(ctx context.Context, target string) (DetectResult, error) {
	combined := DetectResult{
		Endpoints: make([]Endpoint, 0),
	}
	httpTarget := isHTTPTarget(target)
	for _, name := range r.Sources() {
		if name == SourceLive && !httpTarget {
			continue
		}
		if name == SourceFiles && httpTarget {
			continue
		}
		if name == SourceCode {
			continue
		}
		res, err := runDetector(ctx, r.detectors[name], target)
		if err != nil {
			return DetectResult{}, err
		}
		combined.Endpoints = append(combined.Endpoints, res.Endpoints...)
		combined.Warnings = append(combined.Warnings, res.Warnings...)
	}

	if !httpTarget && len(combined.Endpoints) == 0 {
		return r.detectCodeFallback(ctx, target, combined)
	}
	return combined, nil
}

func (r *Registry) detectCodeFallback(ctx context.Context, target string, combined DetectResult) (DetectResult, error) {
	codeDetector, ok := r.Get(SourceCode)
	if !ok {
		return combined, nil
	}
	res, err := runDetector(ctx, codeDetector, target)
	if err != nil {
		if isAgentUnavailableError(err) {
			combined.Warnings = append(combined.Warnings, Warning{
				Message: fmt.Sprintf("no OpenAPI/Swagger files found and no agent harness is available (%v); configure an agent harness or run `rio detect --source code`", err),
			})
			return combined, nil
		}
		return DetectResult{}, err
	}
	combined.Endpoints = append(combined.Endpoints, res.Endpoints...)
	combined.Warnings = append(combined.Warnings, res.Warnings...)
	return combined, nil
}

func isHTTPTarget(target string) bool {
	lower := strings.ToLower(strings.TrimSpace(target))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func runDetector(ctx context.Context, detector Detector, target string) (DetectResult, error) {
	if wd, ok := detector.(WarningDetector); ok {
		res, err := wd.DetectWithWarnings(ctx, target)
		if err != nil {
			return DetectResult{}, err
		}
		res.Endpoints = nonNilEndpoints(res.Endpoints)
		return res, nil
	}
	endpoints, err := detector.Detect(ctx, target)
	if err != nil {
		return DetectResult{}, err
	}
	return DetectResult{Endpoints: nonNilEndpoints(endpoints)}, nil
}

func normalizeSourceName(source string) string {
	return strings.ToLower(strings.TrimSpace(source))
}

package contracts_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/contracts"
)

type stubDetector struct {
	endpoints []contracts.Endpoint
}

func (s stubDetector) Detect(_ context.Context, _ string) ([]contracts.Endpoint, error) {
	return s.endpoints, nil
}

func TestRegistryRegisterLookupAndDispatch(t *testing.T) {
	reg := contracts.NewDefaultRegistry()

	if _, ok := reg.Get(contracts.SourceFiles); !ok {
		t.Fatal("expected default registry to include files detector")
	}
	if _, ok := reg.Get(contracts.SourceLive); !ok {
		t.Fatal("expected default registry to include live detector")
	}
	if _, ok := reg.Get(contracts.SourceCode); !ok {
		t.Fatal("expected default registry to include code detector")
	}

	reg.Register("url", stubDetector{
		endpoints: []contracts.Endpoint{
			{Method: "GET", Path: "/live", Source: contracts.SourceLiveDoc, SourceRef: "http://localhost/openapi.json"},
		},
	})

	sources := reg.Sources()
	if !slices.Contains(sources, "files") || !slices.Contains(sources, "live") || !slices.Contains(sources, "url") {
		t.Fatalf("unexpected sources list: %+v", sources)
	}

	res, err := reg.Detect(context.Background(), "url", "http://localhost")
	if err != nil {
		t.Fatalf("Detect(url) returned error: %v", err)
	}
	if len(res.Endpoints) != 1 || res.Endpoints[0].Path != "/live" {
		t.Fatalf("unexpected url detection result: %+v", res)
	}

	if _, err := reg.Detect(context.Background(), "nonexistent", "."); !errors.Is(err, contracts.ErrUnknownSource) {
		t.Fatalf("expected ErrUnknownSource, got %v", err)
	}
}

func TestRegistryAutoAggregatesRegisteredDetectors(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "openapi.yaml", "openapi: \"3.0.0\"\npaths:\n  /local:\n    get: {}\n")

	reg := contracts.NewDefaultRegistry()
	reg.Register("custom", stubDetector{
		endpoints: []contracts.Endpoint{
			{Method: "POST", Path: "/custom", Source: contracts.SourceAgent},
		},
	})

	res, err := reg.Detect(context.Background(), "auto", dir)
	if err != nil {
		t.Fatalf("Detect(auto) returned error: %v", err)
	}
	if len(res.Endpoints) != 2 {
		t.Fatalf("expected 2 combined endpoints, got %+v", res.Endpoints)
	}
}

func TestRegistryAutoFallsBackToCodeDetectorWhenNoFilesFound(t *testing.T) {
	t.Run("falls back to source-code detector when files yields nothing", func(t *testing.T) {
		dir := t.TempDir()
		runner := &fakeAgentRunner{
			result: agent.RunResult{
				Output: `[{"method":"GET","path":"/routes","summary":"List routes","source_ref":"server.go:10"}]`,
			},
		}

		reg := contracts.NewDefaultRegistry()
		reg.Register(contracts.SourceCode, contracts.NewSourceAgentDetector(runner))

		res, err := reg.Detect(context.Background(), contracts.SourceAuto, dir)
		if err != nil {
			t.Fatalf("Detect(auto) returned error: %v", err)
		}
		if runner.calls != 1 {
			t.Fatalf("expected fallback runner to be invoked once, got %d", runner.calls)
		}
		if len(res.Endpoints) != 1 || res.Endpoints[0].Path != "/routes" || res.Endpoints[0].Source != contracts.SourceAgent {
			t.Fatalf("unexpected fallback endpoints: %+v", res.Endpoints)
		}
	})

	t.Run("skips source-code fallback when local files already found endpoints", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "openapi.yaml", "openapi: \"3.0.0\"\npaths:\n  /local:\n    get: {}\n")
		runner := &fakeAgentRunner{
			result: agent.RunResult{
				Output: `[{"method":"GET","path":"/unused"}]`,
			},
		}

		reg := contracts.NewDefaultRegistry()
		reg.Register(contracts.SourceCode, contracts.NewSourceAgentDetector(runner))

		res, err := reg.Detect(context.Background(), contracts.SourceAuto, dir)
		if err != nil {
			t.Fatalf("Detect(auto) returned error: %v", err)
		}
		if runner.calls != 0 {
			t.Fatalf("expected fallback runner not to be called when files found endpoints, got %d calls", runner.calls)
		}
		if len(res.Endpoints) != 1 || res.Endpoints[0].Path != "/local" {
			t.Fatalf("unexpected endpoints: %+v", res.Endpoints)
		}
	})

	t.Run("emits actionable warning when agent binary is missing in auto mode", func(t *testing.T) {
		dir := t.TempDir()
		runner := &fakeAgentRunner{
			err: &agent.AgentError{
				Kind:    agent.ErrKindBinaryNotFound,
				Harness: "claude",
				Binary:  "claude",
				Message: `agent harness "claude" binary "claude" not found on PATH`,
			},
		}

		reg := contracts.NewDefaultRegistry()
		reg.Register(contracts.SourceCode, contracts.NewSourceAgentDetector(runner))

		res, err := reg.Detect(context.Background(), contracts.SourceAuto, dir)
		if err != nil {
			t.Fatalf("expected warning rather than fatal error in auto mode, got %v", err)
		}
		if len(res.Endpoints) != 0 {
			t.Fatalf("expected 0 endpoints, got %+v", res.Endpoints)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0].Message, "--source code") {
			t.Fatalf("expected actionable warning mentioning --source code, got %+v", res.Warnings)
		}
	})

	t.Run("propagates malformed output errors during auto fallback", func(t *testing.T) {
		dir := t.TempDir()
		runner := &fakeAgentRunner{
			result: agent.RunResult{Output: "not valid json"},
		}

		reg := contracts.NewDefaultRegistry()
		reg.Register(contracts.SourceCode, contracts.NewSourceAgentDetector(runner))

		_, err := reg.Detect(context.Background(), contracts.SourceAuto, dir)
		if !errors.Is(err, contracts.ErrInvalidAgentOutput) {
			t.Fatalf("expected ErrInvalidAgentOutput, got %v", err)
		}
	})
}

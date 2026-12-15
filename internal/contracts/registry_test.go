package contracts_test

import (
	"context"
	"errors"
	"slices"
	"testing"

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

	reg := contracts.NewRegistry()
	reg.Register(contracts.SourceFiles, contracts.NewFileDetector())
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

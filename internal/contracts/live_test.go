package contracts_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/contracts"
)

const sampleOpenAPIJSON = `{
  "openapi": "3.0.3",
  "paths": {
    "/users": {
      "get": {
        "summary": "List users",
        "operationId": "listUsers"
      }
    }
  }
}`

const sampleOpenAPIYAML = `openapi: "3.0.3"
paths:
  /pets:
    post:
      summary: Create pet
      operationId: createPet
`

func TestLiveDetectorProbesStandardPaths(t *testing.T) {
	tests := []struct {
		name        string
		servePath   string
		contentType string
		body        string
		wantMethod  string
		wantPath    string
	}{
		{
			name:        "openapi json",
			servePath:   "/openapi.json",
			contentType: "application/json",
			body:        sampleOpenAPIJSON,
			wantMethod:  "GET",
			wantPath:    "/users",
		},
		{
			name:        "openapi yaml",
			servePath:   "/openapi.yaml",
			contentType: "application/yaml",
			body:        sampleOpenAPIYAML,
			wantMethod:  "POST",
			wantPath:    "/pets",
		},
		{
			name:        "v3 api-docs",
			servePath:   "/v3/api-docs",
			contentType: "application/json",
			body:        sampleOpenAPIJSON,
			wantMethod:  "GET",
			wantPath:    "/users",
		},
		{
			name:        "swagger json",
			servePath:   "/swagger.json",
			contentType: "application/json",
			body:        `{"swagger":"2.0","paths":{"/items":{"get":{"summary":"List items"}}}}`,
			wantMethod:  "GET",
			wantPath:    "/items",
		},
		{
			name:        "swagger v1 json",
			servePath:   "/swagger/v1/swagger.json",
			contentType: "application/json",
			body:        `{"swagger":"2.0","paths":{"/orders":{"get":{"summary":"List orders"}}}}`,
			wantMethod:  "GET",
			wantPath:    "/orders",
		},
		{
			name:        "api-docs yaml",
			servePath:   "/api-docs",
			contentType: "text/yaml",
			body:        sampleOpenAPIYAML,
			wantMethod:  "POST",
			wantPath:    "/pets",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.servePath {
					w.Header().Set("Content-Type", tc.contentType)
					_, _ = w.Write([]byte(tc.body))
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()

			detector := contracts.NewLiveDetector()
			endpoints, err := detector.Detect(context.Background(), srv.URL)
			if err != nil {
				t.Fatalf("Detect(%s) returned error: %v", srv.URL, err)
			}
			if len(endpoints) != 1 {
				t.Fatalf("expected 1 endpoint, got %d: %+v", len(endpoints), endpoints)
			}

			ep := endpoints[0]
			if ep.Method != tc.wantMethod || ep.Path != tc.wantPath {
				t.Fatalf("unexpected endpoint: got %s %s, want %s %s", ep.Method, ep.Path, tc.wantMethod, tc.wantPath)
			}
			if ep.BaseURL != srv.URL {
				t.Fatalf("expected BaseURL %q, got %q", srv.URL, ep.BaseURL)
			}
			if ep.Source != contracts.SourceLiveDoc {
				t.Fatalf("expected Source %q, got %q", contracts.SourceLiveDoc, ep.Source)
			}
			wantRef := srv.URL + tc.servePath
			if ep.SourceRef != wantRef {
				t.Fatalf("expected SourceRef %q, got %q", wantRef, ep.SourceRef)
			}
		})
	}
}

func TestLiveDetectorBaseURLResolution(t *testing.T) {
	t.Run("relative server URL resolved against live server origin", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/openapi.yaml" {
				_, _ = w.Write([]byte("openapi: \"3.0.3\"\nservers:\n  - url: /api/v1/\npaths:\n  /health:\n    get: {}\n"))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		endpoints, err := contracts.NewLiveDetector().Detect(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("Detect error: %v", err)
		}
		if len(endpoints) != 1 || endpoints[0].BaseURL != srv.URL+"/api/v1" {
			t.Fatalf("expected BaseURL %q, got %+v", srv.URL+"/api/v1", endpoints)
		}
	})

	t.Run("absolute server URL from spec is preserved", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/openapi.json" {
				_, _ = w.Write([]byte(`{"openapi":"3.0.3","servers":[{"url":"https://api.example.com/v2/"}],"paths":{"/ping":{"get":{}}}}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		endpoints, err := contracts.NewLiveDetector().Detect(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("Detect error: %v", err)
		}
		if len(endpoints) != 1 || endpoints[0].BaseURL != "https://api.example.com/v2" {
			t.Fatalf("expected preserved BaseURL, got %+v", endpoints)
		}
	})

	t.Run("subpath base URL probes underneath prefix and attaches prefix", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/openapi.json" {
				_, _ = w.Write([]byte(sampleOpenAPIJSON))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		endpoints, err := contracts.NewLiveDetector().Detect(context.Background(), srv.URL+"/api")
		if err != nil {
			t.Fatalf("Detect error: %v", err)
		}
		if len(endpoints) != 1 || endpoints[0].BaseURL != srv.URL+"/api" {
			t.Fatalf("expected BaseURL %q, got %+v", srv.URL+"/api", endpoints)
		}
	})
}

func TestLiveDetectorDirectDocURLSkipsFallbackProbes(t *testing.T) {
	t.Run("direct yaml URL fetches once", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.URL.Path == "/custom/schema.yaml" {
				_, _ = w.Write([]byte(sampleOpenAPIYAML))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		directURL := srv.URL + "/custom/schema.yaml"
		endpoints, err := contracts.NewLiveDetector().Detect(context.Background(), directURL)
		if err != nil {
			t.Fatalf("Detect(%s) error: %v", directURL, err)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected exactly 1 HTTP request for direct doc URL, got %d", calls.Load())
		}
		if len(endpoints) != 1 || endpoints[0].Path != "/pets" {
			t.Fatalf("unexpected endpoints: %+v", endpoints)
		}
		if endpoints[0].BaseURL != srv.URL {
			t.Fatalf("expected origin BaseURL %q, got %q", srv.URL, endpoints[0].BaseURL)
		}
		if endpoints[0].SourceRef != directURL {
			t.Fatalf("expected SourceRef %q, got %q", directURL, endpoints[0].SourceRef)
		}
	})

	t.Run("direct URL returning 404 fails immediately without fallback probes", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			http.NotFound(w, r)
		}))
		defer srv.Close()

		_, err := contracts.NewLiveDetector().Detect(context.Background(), srv.URL+"/custom/missing.yaml")
		if !errors.Is(err, contracts.ErrLiveContractNotFound) {
			t.Fatalf("expected ErrLiveContractNotFound, got %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("expected 1 request with no fallback probes, got %d", calls.Load())
		}
	})

	t.Run("direct URL returning malformed spec returns ParseError", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("openapi: 3.0.3\npaths:\n  /bad: [unclosed\n"))
		}))
		defer srv.Close()

		_, err := contracts.NewLiveDetector().Detect(context.Background(), srv.URL+"/custom/broken.yaml")
		var parseErr *contracts.ParseError
		if !errors.As(err, &parseErr) {
			t.Fatalf("expected *ParseError, got %T: %v", err, err)
		}
	})
}

func TestLiveDetectorSkipsHTMLAndReportsAllAttemptedPathsOnFailure(t *testing.T) {
	t.Run("skips 200 HTML response and finds next valid path", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/openapi.json" {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte("<!doctype html>\n<html>\n<head><title>App: Home</title><style>body { color: red; }</style></head>\n<body><a href=\"https://example.com\">Not API docs</a></body>\n</html>"))
				return
			}
			if r.URL.Path == "/v3/api-docs" {
				_, _ = w.Write([]byte(sampleOpenAPIJSON))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		endpoints, err := contracts.NewLiveDetector().Detect(context.Background(), srv.URL)
		if err != nil {
			t.Fatalf("Detect error: %v", err)
		}
		if len(endpoints) != 1 || endpoints[0].SourceRef != srv.URL+"/v3/api-docs" {
			t.Fatalf("expected endpoint from /v3/api-docs, got %+v", endpoints)
		}
	})

	t.Run("all 404 returns error listing attempted paths", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		_, err := contracts.NewLiveDetector().Detect(context.Background(), srv.URL)
		if !errors.Is(err, contracts.ErrLiveContractNotFound) {
			t.Fatalf("expected ErrLiveContractNotFound, got %v", err)
		}
		msg := err.Error()
		for _, wantPath := range []string{
			"/openapi.json",
			"/openapi.yaml",
			"/v3/api-docs",
			"/swagger.json",
			"/swagger/v1/swagger.json",
			"/api-docs",
		} {
			if !strings.Contains(msg, wantPath) {
				t.Fatalf("expected error %q to list attempted path %q", msg, wantPath)
			}
		}
	})
}

func TestLiveDetectorForwardsCustomHeaders(t *testing.T) {
	var sawAuth, sawCustom string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		sawCustom = r.Header.Get("X-Tenant")
		if r.URL.Path == "/openapi.json" {
			if sawAuth != "Bearer secret-token" || sawCustom != "acme" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(sampleOpenAPIJSON))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	base := contracts.NewLiveDetector()
	withHeaders := base.WithHeaders(map[string]string{
		"Authorization": "Bearer secret-token",
		"X-Tenant":      "acme",
	})
	if len(base.Headers) != 0 {
		t.Fatal("WithHeaders must not mutate original detector")
	}

	endpoints, err := withHeaders.Detect(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Detect with headers error: %v", err)
	}
	if len(endpoints) != 1 {
		t.Fatalf("expected 1 endpoint, got %+v", endpoints)
	}
	if sawAuth != "Bearer secret-token" || sawCustom != "acme" {
		t.Fatalf("unexpected headers received: auth=%q tenant=%q", sawAuth, sawCustom)
	}
}

func TestLiveDetectorHonorsTimeoutsCancellationAndUnreachableHost(t *testing.T) {
	t.Run("unreachable host fails fast", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		_, err = contracts.NewLiveDetector().Detect(context.Background(), "http://"+addr)
		if err == nil {
			t.Fatal("expected error for unreachable host")
		}
		if !strings.Contains(err.Error(), "fetch live contract") {
			t.Fatalf("expected fetch error message, got %v", err)
		}
	})

	t.Run("timeout returns deadline error", func(t *testing.T) {
		unblock := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(unblock)
			srv.Close()
		}()

		detector := &contracts.LiveDetector{Timeout: 50 * time.Millisecond}
		_, err := detector.Detect(context.Background(), srv.URL)
		if err == nil {
			t.Fatal("expected timeout error")
		}
	})

	t.Run("canceled context stops immediately", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			http.NotFound(w, r)
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := contracts.NewLiveDetector().Detect(ctx, srv.URL)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("expected 0 requests on canceled context, got %d", calls.Load())
		}
	})

	t.Run("invalid URL returns ErrInvalidLiveURL", func(t *testing.T) {
		for _, bad := range []string{"", "not-a-url", "ftp://example.com/openapi.json", "http://"} {
			_, err := contracts.NewLiveDetector().Detect(context.Background(), bad)
			if !errors.Is(err, contracts.ErrInvalidLiveURL) {
				t.Fatalf("expected ErrInvalidLiveURL for %q, got %v", bad, err)
			}
		}
	})
}

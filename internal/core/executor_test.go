package core_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/core"
)

func TestHTTPExecutorResponseTypesAndMetadata(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		payload     string
		statusCode  int
		assertBody  func(t *testing.T, body any)
	}{
		{
			name:        "json object with charset",
			contentType: "application/json; charset=utf-8",
			payload:     `{"ok":true,"count":3}`,
			statusCode:  http.StatusOK,
			assertBody: func(t *testing.T, body any) {
				t.Helper()
				m, ok := body.(map[string]any)
				if !ok || m["ok"] != true {
					t.Fatalf("expected JSON object body, got %#v", body)
				}
			},
		},
		{
			name:        "json array",
			contentType: "application/json; charset=utf-8",
			payload:     `[{"id":1},{"id":2}]`,
			statusCode:  http.StatusOK,
			assertBody: func(t *testing.T, body any) {
				t.Helper()
				arr, ok := body.([]any)
				if !ok || len(arr) != 2 {
					t.Fatalf("expected JSON array of len 2, got %#v", body)
				}
			},
		},
		{
			name:        "raw plain text",
			contentType: "text/plain; charset=utf-8",
			payload:     "hello world",
			statusCode:  http.StatusCreated,
			assertBody: func(t *testing.T, body any) {
				t.Helper()
				s, ok := body.(string)
				if !ok || s != "hello world" {
					t.Fatalf("expected raw text body, got %#v", body)
				}
			},
		},
		{
			name:        "empty body with json content-type",
			contentType: "application/json",
			payload:     "",
			statusCode:  http.StatusNoContent,
			assertBody: func(t *testing.T, body any) {
				t.Helper()
				if body != nil {
					t.Fatalf("expected nil body, got %#v", body)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.Header().Set("X-Test-Header", "rio")
				w.WriteHeader(tc.statusCode)
				_, _ = io.WriteString(w, tc.payload)
			}))
			defer srv.Close()

			exec := core.NewHTTPExecutor(5 * time.Second)
			resp, err := exec.Execute(context.Background(), core.Request{
				Name:   tc.name,
				Method: http.MethodGet,
				URL:    srv.URL,
			})
			if err != nil {
				t.Fatalf("Execute returned error: %v", err)
			}

			if resp.StatusCode != tc.statusCode {
				t.Fatalf("expected status %d, got %d", tc.statusCode, resp.StatusCode)
			}
			if resp.Status == "" {
				t.Fatal("expected non-empty Status text")
			}
			if resp.Headers.Get("X-Test-Header") != "rio" {
				t.Fatalf("expected X-Test-Header=rio, got %q", resp.Headers.Get("X-Test-Header"))
			}
			if resp.ContentType != tc.contentType {
				t.Fatalf("expected ContentType %q, got %q", tc.contentType, resp.ContentType)
			}
			if resp.RawBody != tc.payload {
				t.Fatalf("expected RawBody %q, got %q", tc.payload, resp.RawBody)
			}
			if resp.Duration <= 0 {
				t.Fatalf("expected positive Duration, got %v", resp.Duration)
			}
			tc.assertBody(t, resp.Body)
		})
	}
}

func TestHTTPExecutorGETWithEmptyBodySendsNoPayload(t *testing.T) {
	bodies := []struct {
		name string
		body any
	}{
		{name: "nil body", body: nil},
		{name: "empty map body", body: map[string]any{}},
		{name: "empty string body", body: ""},
	}

	for _, tc := range bodies {
		t.Run(tc.name, func(t *testing.T) {
			var received []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var err error
				received, err = io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = io.WriteString(w, `{"status":"ok"}`)
			}))
			defer srv.Close()

			exec := core.NewHTTPExecutor(5 * time.Second)
			resp, err := exec.Execute(context.Background(), core.Request{
				Name:   tc.name,
				Method: http.MethodGet,
				URL:    srv.URL,
				Body:   tc.body,
			})
			if err != nil {
				t.Fatalf("Execute returned error: %v", err)
			}
			if len(received) != 0 {
				t.Fatalf("expected empty request body, server received %q", string(received))
			}
			m, ok := resp.Body.(map[string]any)
			if !ok || m["status"] != "ok" {
				t.Fatalf("expected decoded JSON response, got %#v", resp.Body)
			}
		})
	}
}

func TestHTTPExecutorPOSTSendsJSONBodyAndHeaders(t *testing.T) {
	var gotBody string
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		gotBody = string(data)
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"created":true}`)
	}))
	defer srv.Close()

	exec := core.NewHTTPExecutor(5 * time.Second)
	_, err := exec.Execute(context.Background(), core.Request{
		Name:   "create-item",
		Method: http.MethodPost,
		URL:    srv.URL,
		Headers: map[string]string{
			"Authorization": "Bearer test-token",
			"Content-Type":  "application/json",
		},
		Body: map[string]any{"name": "widget"},
	})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if gotAuth != "Bearer test-token" {
		t.Fatalf("expected Authorization header, got %q", gotAuth)
	}
	if gotBody != `{"name":"widget"}` {
		t.Fatalf("unexpected request body: %q", gotBody)
	}
}

func TestHTTPExecutorTimeoutAndUnreachableErrors(t *testing.T) {
	t.Run("context timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(2 * time.Second):
				w.WriteHeader(http.StatusOK)
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		exec := core.NewHTTPExecutor(5 * time.Second)
		_, err := exec.Execute(ctx, core.Request{
			Name:   "slow",
			Method: http.MethodGet,
			URL:    srv.URL,
		})
		if err == nil {
			t.Fatal("expected timeout error")
		}

		var reqErr *core.RequestError
		if !errors.As(err, &reqErr) {
			t.Fatalf("expected *core.RequestError, got %T: %v", err, err)
		}
		if reqErr.Kind != core.ErrKindTimeout {
			t.Fatalf("expected Kind=%s, got %s", core.ErrKindTimeout, reqErr.Kind)
		}
	})

	t.Run("unreachable server", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		closedURL := srv.URL
		srv.Close()

		exec := core.NewHTTPExecutor(2 * time.Second)
		_, err := exec.Execute(context.Background(), core.Request{
			Name:   "unreachable",
			Method: http.MethodGet,
			URL:    closedURL,
		})
		if err == nil {
			t.Fatal("expected network error")
		}

		var reqErr *core.RequestError
		if !errors.As(err, &reqErr) {
			t.Fatalf("expected *core.RequestError, got %T: %v", err, err)
		}
		if reqErr.Kind != core.ErrKindNetwork {
			t.Fatalf("expected Kind=%s, got %s", core.ErrKindNetwork, reqErr.Kind)
		}
	})
}

func TestHTTPExecutorInvalidRequestAndDecodeErrors(t *testing.T) {
	t.Run("missing method or url returns ErrKindInvalidRequest", func(t *testing.T) {
		cases := []core.Request{
			{Name: "no-method", Method: "", URL: "http://localhost/test"},
			{Name: "no-url", Method: http.MethodGet, URL: ""},
		}

		exec := core.NewHTTPExecutor(2 * time.Second)
		for _, req := range cases {
			_, err := exec.Execute(context.Background(), req)
			if err == nil {
				t.Fatalf("expected error for %s", req.Name)
			}

			var reqErr *core.RequestError
			if !errors.As(err, &reqErr) {
				t.Fatalf("expected *core.RequestError, got %T: %v", err, err)
			}
			if reqErr.Kind != core.ErrKindInvalidRequest {
				t.Fatalf("expected Kind=%s, got %s", core.ErrKindInvalidRequest, reqErr.Kind)
			}
		}
	})

	t.Run("malformed json returns ErrKindDecode with partial response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("X-Trace", "abc")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{broken json`)
		}))
		defer srv.Close()

		exec := core.NewHTTPExecutor(2 * time.Second)
		resp, err := exec.Execute(context.Background(), core.Request{
			Name:   "broken-json",
			Method: http.MethodGet,
			URL:    srv.URL,
		})
		if err == nil {
			t.Fatal("expected decode error")
		}

		var reqErr *core.RequestError
		if !errors.As(err, &reqErr) {
			t.Fatalf("expected *core.RequestError, got %T: %v", err, err)
		}
		if reqErr.Kind != core.ErrKindDecode {
			t.Fatalf("expected Kind=%s, got %s", core.ErrKindDecode, reqErr.Kind)
		}
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("expected partial response status 502, got %d", resp.StatusCode)
		}
		if resp.Headers.Get("X-Trace") != "abc" {
			t.Fatalf("expected partial response header X-Trace=abc, got %q", resp.Headers.Get("X-Trace"))
		}
		if resp.RawBody != `{broken json` {
			t.Fatalf("expected partial response RawBody, got %q", resp.RawBody)
		}
	})
}

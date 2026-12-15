package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/openapi"
)

func TestTruncateBodyCutsOnRuneBoundary(t *testing.T) {
	body, truncated := truncateBody("aé€", 2)
	if !truncated || body != "a" {
		t.Fatalf("got %q truncated=%v, want %q true", body, truncated, "a")
	}
	body, truncated = truncateBody("abc", 3)
	if truncated || body != "abc" {
		t.Fatalf("got %q truncated=%v, want abc false", body, truncated)
	}
}

func TestCheckHost(t *testing.T) {
	docHosts := []string{"API.test:8080"}
	tests := []struct {
		name      string
		url       string
		allowlist []string
		wantErr   bool
	}{
		{"document host case-insensitive", "http://api.test:8080/x", nil, false},
		{"document host other port", "http://api.test:9090/x", nil, true},
		{"allowlist host:port", "http://other.test:81/x", []string{"other.test:81"}, false},
		{"allowlist hostname any port", "http://other.test:81/x", []string{"OTHER.test"}, false},
		{"not allowed", "http://evil.test/x", []string{"other.test"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkHost(tt.url, docHosts, tt.allowlist, "/cfg.json")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			var hostErr *HostNotAllowedError
			if tt.wantErr {
				if !errors.As(err, &hostErr) || !strings.Contains(err.Error(), "--allow-host") || !strings.Contains(err.Error(), "mcp.allowed_hosts") {
					t.Fatalf("unexpected error text: %v", err)
				}
			}
		})
	}
}

func TestAllowedHostsSwagger2(t *testing.T) {
	doc, err := openapi.LoadBytes([]byte(`swagger: "2.0"
info: {title: T, version: "1"}
host: sw.test:8443
basePath: /v1
schemes: [https]
paths:
  /ping:
    get:
      operationId: ping
      responses:
        "200": {description: ok}
`), "sw.yaml")
	if err != nil {
		t.Fatal(err)
	}
	op, err := doc.Operation("ping")
	if err != nil {
		t.Fatal(err)
	}
	hosts := allowedHosts(doc, op, nil)
	if len(hosts) == 0 || hosts[0] != "sw.test:8443" {
		t.Fatalf("hosts = %v, want sw.test:8443", hosts)
	}
}

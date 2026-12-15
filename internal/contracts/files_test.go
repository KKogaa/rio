package contracts_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/contracts"
)

func writeFixture(t *testing.T, root, relPath, content string) string {
	t.Helper()
	full := filepath.Join(root, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestFileDetectorSkipsIgnoredDirsAndNonContracts(t *testing.T) {
	dir := t.TempDir()

	writeFixture(t, dir, "openapi.yaml", `
openapi: "3.0.3"
paths:
  /health:
    get:
      summary: Health check
`)
	writeFixture(t, dir, "services/billing/swagger.json", `{
  "swagger": "2.0",
  "paths": {
    "/invoices": {
      "post": {
        "summary": "Create invoice"
      }
    }
  }
}`)
	writeFixture(t, dir, ".git/openapi.yaml", `openapi: "3.0.0"
paths:
  /ignored-git:
    get: {}
`)
	writeFixture(t, dir, "node_modules/pkg/openapi.json", `{"openapi":"3.0.0","paths":{"/ignored-nm":{"get":{}}}}`)
	writeFixture(t, dir, "vendor/mod/swagger.yaml", "swagger: \"2.0\"\npaths:\n  /ignored-vendor:\n    get: {}\n")
	writeFixture(t, dir, "package.json", `{"name":"demo","version":"1.0.0"}`)
	writeFixture(t, dir, ".github/workflows/ci.yml", "name: CI\non: [push]\n")
	writeFixture(t, dir, "requests/get_users.json", `{"name":"get users","method":"GET","url":"https://example.com"}`)

	detector := contracts.NewFileDetector()
	res, err := detector.DetectWithWarnings(context.Background(), dir)
	if err != nil {
		t.Fatalf("DetectWithWarnings returned error: %v", err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("expected no warnings for non-contract files, got %+v", res.Warnings)
	}
	if len(res.Endpoints) != 2 {
		t.Fatalf("expected 2 endpoints from valid specs, got %d: %+v", len(res.Endpoints), res.Endpoints)
	}

	seen := map[string]string{}
	for _, ep := range res.Endpoints {
		seen[ep.Method+" "+ep.Path] = ep.SourceRef
	}
	if seen["GET /health"] != "openapi.yaml" {
		t.Fatalf("expected GET /health from openapi.yaml, got %+v", seen)
	}
	if seen["POST /invoices"] != "services/billing/swagger.json" {
		t.Fatalf("expected POST /invoices from services/billing/swagger.json, got %+v", seen)
	}
}

func TestFileDetectorWarnsOnMalformedSpecWithoutCrashingValidSpecs(t *testing.T) {
	dir := t.TempDir()

	writeFixture(t, dir, "valid.yaml", `
openapi: "3.0.3"
paths:
  /items:
    get:
      summary: List items
`)
	writeFixture(t, dir, "broken/openapi.yaml", "openapi: 3.0.3\npaths:\n  /bad: [unclosed\n")

	detector := contracts.NewFileDetector()
	res, err := detector.DetectWithWarnings(context.Background(), dir)
	if err != nil {
		t.Fatalf("expected directory scan not to fail on malformed file, got %v", err)
	}
	if len(res.Endpoints) != 1 || res.Endpoints[0].Path != "/items" {
		t.Fatalf("expected valid endpoint to be returned, got %+v", res.Endpoints)
	}
	if len(res.Warnings) != 1 {
		t.Fatalf("expected 1 warning, got %+v", res.Warnings)
	}
	if res.Warnings[0].File != "broken/openapi.yaml" || !strings.Contains(res.Warnings[0].Message, "broken/openapi.yaml") {
		t.Fatalf("expected warning referencing broken/openapi.yaml, got %+v", res.Warnings[0])
	}
}

func TestFileDetectorSingleFileModeErrorsOnMalformedOrNonContract(t *testing.T) {
	dir := t.TempDir()
	brokenPath := writeFixture(t, dir, "broken.yaml", "openapi: 3.0.0\npaths: [invalid\n")
	nonContractPath := writeFixture(t, dir, "package.json", `{"name":"demo"}`)

	detector := contracts.NewFileDetector()

	if _, err := detector.Detect(context.Background(), brokenPath); err == nil {
		t.Fatal("expected error for malformed explicit file")
	}
	if _, err := detector.Detect(context.Background(), nonContractPath); err == nil {
		t.Fatal("expected error for non-contract explicit file")
	}
}

func TestFileDetectorRespectsContextCancellation(t *testing.T) {
	dir := t.TempDir()
	writeFixture(t, dir, "openapi.yaml", "openapi: \"3.0.0\"\npaths:\n  /ping:\n    get: {}\n")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	detector := contracts.NewFileDetector()
	if _, err := detector.Detect(ctx, dir); err == nil {
		t.Fatal("expected error when context is canceled")
	}
}

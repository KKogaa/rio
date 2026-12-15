package convert_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/KKogaa/rio/internal/convert"
	"github.com/KKogaa/rio/internal/openapi"
)

func TestConvertDirectoryAndRoundTripResolve(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	spec1 := `{
  "name": "List Users",
  "method": "GET",
  "url": "https://api.example.com/v1/users",
  "headers": {
    "Authorization": "Bearer tok-1",
    "Accept": "application/json"
  }
}`
	spec2 := `{
  "name": "Create User",
  "method": "POST",
  "url": "https://api.example.com/v1/users",
  "headers": {
    "Content-Type": "application/json",
    "X-Trace-Id": "abc-123"
  },
  "body": {
    "name": "Ada",
    "role": "admin"
  }
}`
	writeFile(t, filepath.Join(dir, "01_list_users.json"), spec1)
	writeFile(t, filepath.Join(dir, "02_create_user.json"), spec2)

	outPath := filepath.Join(t.TempDir(), "api.rio.yaml")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{dir},
		Output: outPath,
	})
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	if len(res.Converted) != 2 {
		t.Fatalf("expected 2 converted entries, got %d: %+v", len(res.Converted), res.Converted)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("expected 0 skipped entries, got %d: %+v", len(res.Skipped), res.Skipped)
	}

	owned, err := openapi.IsOwned(context.Background(), outPath)
	if err != nil {
		t.Fatalf("IsOwned failed: %v", err)
	}
	if !owned {
		t.Fatalf("expected converted document to be rio-owned")
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Load converted document failed: %v", err)
	}
	if len(doc.Operations()) != 2 {
		t.Fatalf("expected 2 operations, got %d", len(doc.Operations()))
	}

	req1, err := doc.Resolve(res.Converted[0].OperationID, openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve op 0 failed: %v", err)
	}
	if req1.Method != "GET" || req1.URL != "https://api.example.com/v1/users" {
		t.Errorf("unexpected req1 method/url: %s %s", req1.Method, req1.URL)
	}
	wantHeaders1 := map[string]string{
		"Authorization": "Bearer tok-1",
		"Accept":        "application/json",
	}
	if !reflect.DeepEqual(req1.Headers, wantHeaders1) {
		t.Errorf("req1 headers = %#v, want %#v", req1.Headers, wantHeaders1)
	}
	if req1.Body != nil {
		t.Errorf("req1 body = %#v, want nil", req1.Body)
	}

	req2, err := doc.Resolve(res.Converted[1].OperationID, openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve op 1 failed: %v", err)
	}
	if req2.Method != "POST" || req2.URL != "https://api.example.com/v1/users" {
		t.Errorf("unexpected req2 method/url: %s %s", req2.Method, req2.URL)
	}
	wantHeaders2 := map[string]string{
		"Content-Type": "application/json",
		"X-Trace-Id":   "abc-123",
	}
	if !reflect.DeepEqual(req2.Headers, wantHeaders2) {
		t.Errorf("req2 headers = %#v, want %#v", req2.Headers, wantHeaders2)
	}
	wantBody2 := map[string]any{"name": "Ada", "role": "admin"}
	if !reflect.DeepEqual(req2.Body, wantBody2) {
		t.Errorf("req2 body = %#v, want %#v", req2.Body, wantBody2)
	}
}

func TestConvertSameMethodAndPathBecomesNamedCases(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	adminFile := filepath.Join(dir, "create_admin.json")
	guestFile := filepath.Join(dir, "create_guest.json")

	writeFile(t, adminFile, `{
  "name": "Create Admin",
  "method": "POST",
  "url": "https://api.example.com/users",
  "headers": {
    "Content-Type": "application/json",
    "X-Role": "admin",
    "Authorization": "Bearer admin-token"
  },
  "body": {"role": "admin"}
}`)
	writeFile(t, guestFile, `{
  "name": "Create Guest",
  "method": "POST",
  "url": "https://api.example.com/users",
  "headers": {
    "Content-Type": "application/json",
    "X-Role": "guest",
    "Authorization": "Bearer guest-token"
  },
  "body": {"role": "guest"}
}`)

	outPath := filepath.Join(t.TempDir(), "users.rio.yaml")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{adminFile, guestFile},
		Output: outPath,
	})
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	if len(res.Converted) != 2 {
		t.Fatalf("expected 2 converted entries, got %d", len(res.Converted))
	}
	if res.Converted[0].OperationID != res.Converted[1].OperationID {
		t.Fatalf("expected shared operationId, got %q and %q", res.Converted[0].OperationID, res.Converted[1].OperationID)
	}
	if res.Converted[0].Case == "" || res.Converted[1].Case == "" {
		t.Fatalf("expected named cases for both entries, got %+v", res.Converted)
	}
	if res.Converted[0].Case == res.Converted[1].Case {
		t.Fatalf("expected distinct case names, got %q", res.Converted[0].Case)
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(doc.Operations()) != 1 {
		t.Fatalf("expected 1 operation, got %d", len(doc.Operations()))
	}

	adminReq, err := doc.Resolve(res.Converted[0].OperationID, openapi.ResolveOptions{Example: res.Converted[0].Case})
	if err != nil {
		t.Fatalf("Resolve admin case failed: %v", err)
	}
	wantAdminHeaders := map[string]string{
		"Content-Type":  "application/json",
		"X-Role":        "admin",
		"Authorization": "Bearer admin-token",
	}
	if !reflect.DeepEqual(adminReq.Headers, wantAdminHeaders) {
		t.Errorf("admin headers = %#v, want %#v", adminReq.Headers, wantAdminHeaders)
	}
	if !reflect.DeepEqual(adminReq.Body, map[string]any{"role": "admin"}) {
		t.Errorf("admin body = %#v", adminReq.Body)
	}

	guestReq, err := doc.Resolve(res.Converted[1].OperationID, openapi.ResolveOptions{Example: res.Converted[1].Case})
	if err != nil {
		t.Fatalf("Resolve guest case failed: %v", err)
	}
	wantGuestHeaders := map[string]string{
		"Content-Type":  "application/json",
		"X-Role":        "guest",
		"Authorization": "Bearer guest-token",
	}
	if !reflect.DeepEqual(guestReq.Headers, wantGuestHeaders) {
		t.Errorf("guest headers = %#v, want %#v", guestReq.Headers, wantGuestHeaders)
	}
	if !reflect.DeepEqual(guestReq.Body, map[string]any{"role": "guest"}) {
		t.Errorf("guest body = %#v", guestReq.Body)
	}
}

func TestConvertDifferentOriginsResolveToOriginalURLs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "01_auth.json"), `{
  "name": "Get Token",
  "method": "POST",
  "url": "https://auth.example.com/oauth/token",
  "headers": {"Content-Type": "application/json"},
  "body": {"grant_type": "client_credentials"}
}`)
	writeFile(t, filepath.Join(dir, "02_billing.json"), `{
  "name": "List Invoices",
  "method": "GET",
  "url": "https://billing.example.org:8443/v2/invoices",
  "headers": {"X-Api-Key": "k1"}
}`)

	outPath := filepath.Join(t.TempDir(), "multi-origin.rio.yaml")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{dir},
		Output: outPath,
	})
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	req1, err := doc.Resolve(res.Converted[0].OperationID, openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve auth op failed: %v", err)
	}
	if req1.URL != "https://auth.example.com/oauth/token" {
		t.Errorf("req1.URL = %q, want https://auth.example.com/oauth/token", req1.URL)
	}

	req2, err := doc.Resolve(res.Converted[1].OperationID, openapi.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve billing op failed: %v", err)
	}
	if req2.URL != "https://billing.example.org:8443/v2/invoices" {
		t.Errorf("req2.URL = %q, want https://billing.example.org:8443/v2/invoices", req2.URL)
	}
}

func TestConvertQueryParametersRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "search.json"), `{
  "name": "Search Orders",
  "method": "GET",
  "url": "https://shop.example.com/orders?limit=10&status=open",
  "headers": {"Accept": "application/json"}
}`)

	outPath := filepath.Join(t.TempDir(), "shop.rio.yaml")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{dir},
		Output: outPath,
	})
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	if len(res.Converted) != 1 || res.Converted[0].Case == "" {
		t.Fatalf("expected 1 converted entry with case for query params, got %+v", res.Converted)
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	req, err := doc.Resolve(res.Converted[0].OperationID, openapi.ResolveOptions{Example: res.Converted[0].Case})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if req.URL != "https://shop.example.com/orders?limit=10&status=open" {
		t.Errorf("req.URL = %q, want https://shop.example.com/orders?limit=10&status=open", req.URL)
	}
}

func TestConvertSkipsInvalidUnrelatedAndOpenAPIFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "valid.json"), `{
  "name": "Ping",
  "method": "GET",
  "url": "https://api.example.com/ping"
}`)
	writeFile(t, filepath.Join(dir, "openapi.yaml"), `openapi: 3.1.0
info:
  title: Existing
  version: 1.0.0
paths: {}
`)
	writeFile(t, filepath.Join(dir, "swagger.json"), `{"swagger":"2.0","info":{"title":"Old","version":"1.0"},"paths":{}}`)
	writeFile(t, filepath.Join(dir, "malformed.json"), `{"name": "Broken",`)
	writeFile(t, filepath.Join(dir, "package.json"), `{"name":"my-app","version":"1.0.0"}`)
	writeFile(t, filepath.Join(dir, "notes.txt"), `just some notes`)

	outPath := filepath.Join(t.TempDir(), "out.rio.yaml")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{dir},
		Output: outPath,
	})
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	if len(res.Converted) != 1 {
		t.Fatalf("expected 1 converted entry, got %d: %+v", len(res.Converted), res.Converted)
	}
	if len(res.Skipped) != 5 {
		t.Fatalf("expected 5 skipped entries, got %d: %+v", len(res.Skipped), res.Skipped)
	}

	reasons := make(map[string]string, len(res.Skipped))
	for _, s := range res.Skipped {
		reasons[filepath.Base(s.Source)] = s.Reason
	}
	wantReasons := map[string]string{
		"openapi.yaml":   convert.SkipAlreadyOpenAPI,
		"swagger.json":   convert.SkipAlreadyOpenAPI,
		"malformed.json": convert.SkipMalformed,
		"package.json":   convert.SkipUnrelated,
		"notes.txt":      convert.SkipUnrelated,
	}
	if !reflect.DeepEqual(reasons, wantReasons) {
		t.Errorf("skip reasons = %#v, want %#v", reasons, wantReasons)
	}
}

func TestConvertNoValidSpecsWritesNothingAndErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "malformed.json"), `{bad`)
	writeFile(t, filepath.Join(dir, "package.json"), `{"name":"pkg"}`)

	outPath := filepath.Join(t.TempDir(), "nested", "out.rio.yaml")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{dir},
		Output: outPath,
	})
	if !errors.Is(err, convert.ErrNoValidSpecs) {
		t.Fatalf("expected ErrNoValidSpecs, got %v", err)
	}
	if len(res.Converted) != 0 {
		t.Errorf("expected 0 converted, got %d", len(res.Converted))
	}
	if len(res.Skipped) != 2 {
		t.Errorf("expected 2 skipped, got %d", len(res.Skipped))
	}
	if _, statErr := os.Stat(outPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected output file not to be written, stat err = %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Dir(outPath)); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected output parent dir not to be created, stat err = %v", statErr)
	}
}

func TestConvertOutputConflictAndOverwrite(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "ping.json"), `{
  "name": "Ping",
  "method": "GET",
  "url": "https://api.example.com/ping"
}`)

	outPath := filepath.Join(t.TempDir(), "existing.yaml")
	originalContent := "do not overwrite me\n"
	writeFile(t, outPath, originalContent)

	_, err := convert.Convert(context.Background(), convert.Options{
		Inputs:    []string{dir},
		Output:    outPath,
		Overwrite: false,
	})
	if !errors.Is(err, convert.ErrOutputExists) {
		t.Fatalf("expected ErrOutputExists, got %v", err)
	}
	got, readErr := os.ReadFile(outPath)
	if readErr != nil {
		t.Fatalf("read output: %v", readErr)
	}
	if string(got) != originalContent {
		t.Fatalf("output was modified without --overwrite: got %q", string(got))
	}

	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs:    []string{dir},
		Output:    outPath,
		Overwrite: true,
	})
	if err != nil {
		t.Fatalf("Convert with Overwrite failed: %v", err)
	}
	if len(res.Converted) != 1 {
		t.Fatalf("expected 1 converted entry, got %d", len(res.Converted))
	}
	owned, err := openapi.IsOwned(context.Background(), outPath)
	if err != nil || !owned {
		t.Fatalf("expected overwritten file to be rio-owned OpenAPI, owned=%v err=%v", owned, err)
	}
}

func TestConvertDoesNotModifyOrDeleteSourceFiles(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	srcPath := filepath.Join(dir, "get.json")
	srcContent := `{
  "name": "Get Health",
  "method": "GET",
  "url": "https://api.example.com/health"
}`
	writeFile(t, srcPath, srcContent)

	outPath := filepath.Join(t.TempDir(), "health.rio.yaml")
	if _, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{srcPath},
		Output: outPath,
	}); err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	after, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatalf("source file should still exist: %v", err)
	}
	if string(after) != srcContent {
		t.Fatalf("source file content changed: got %q, want %q", string(after), srcContent)
	}
}

func TestConvertJSONOutputAndDuplicateNames(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "01.json"), `{
  "name": "Same Name",
  "method": "GET",
  "url": "https://api.example.com/a"
}`)
	writeFile(t, filepath.Join(dir, "02.json"), `{
  "name": "Same Name",
  "method": "GET",
  "url": "https://api.example.com/b"
}`)
	writeFile(t, filepath.Join(dir, "03.json"), `{
  "name": "Dup Case",
  "method": "POST",
  "url": "https://api.example.com/c",
  "body": {"v": 1}
}`)
	writeFile(t, filepath.Join(dir, "04.json"), `{
  "name": "Dup Case",
  "method": "POST",
  "url": "https://api.example.com/c",
  "body": {"v": 2}
}`)

	outPath := filepath.Join(t.TempDir(), "out.openapi.json")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{dir},
		Output: outPath,
	})
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}

	if res.Converted[0].OperationID == res.Converted[1].OperationID {
		t.Fatalf("expected unique operation IDs, both got %q", res.Converted[0].OperationID)
	}
	if res.Converted[2].Case == res.Converted[3].Case {
		t.Fatalf("expected unique case names, both got %q", res.Converted[2].Case)
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Load JSON output failed: %v", err)
	}
	if len(doc.Operations()) != 3 {
		t.Fatalf("expected 3 operations, got %d", len(doc.Operations()))
	}
}

func TestConvertRespectsCancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := convert.Convert(ctx, convert.Options{
		Inputs: []string{t.TempDir()},
		Output: filepath.Join(t.TempDir(), "out.yaml"),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestConvertEmptyCaseSpecInMultiSpecGroupResolves(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "01_plain.json"), `{
  "name": "List Users",
  "method": "GET",
  "url": "https://api.example.com/users"
}`)
	writeFile(t, filepath.Join(dir, "02_filtered.json"), `{
  "name": "List Active Users",
  "method": "GET",
  "url": "https://api.example.com/users?active=true"
}`)

	outPath := filepath.Join(t.TempDir(), "users.rio.yaml")
	res, err := convert.Convert(context.Background(), convert.Options{
		Inputs: []string{dir},
		Output: outPath,
	})
	if err != nil {
		t.Fatalf("Convert failed: %v", err)
	}
	if len(res.Converted) != 2 {
		t.Fatalf("expected 2 converted entries, got %d", len(res.Converted))
	}
	if res.Converted[0].Case != "" {
		t.Errorf("expected empty Case for headerless/queryless/bodyless spec, got %q", res.Converted[0].Case)
	}
	if res.Converted[1].Case == "" {
		t.Errorf("expected non-empty Case for parameterized spec")
	}

	doc, err := openapi.Load(context.Background(), outPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	for _, entry := range res.Converted {
		if _, err := doc.Resolve(entry.OperationID, openapi.ResolveOptions{Example: entry.Case}); err != nil {
			t.Errorf("Resolve(%q, example=%q) failed: %v", entry.OperationID, entry.Case, err)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

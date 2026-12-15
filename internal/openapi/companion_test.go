package openapi_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/KKogaa/rio/internal/openapi"
)

const contractYAML = `openapi: 3.0.3
info:
  title: C
  version: "1"
servers:
  - url: https://api.test
paths:
  /a:
    get:
      operationId: getA
      responses:
        "200":
          description: ok
  /b:
    get:
      operationId: getB
      responses:
        "200":
          description: ok
`

func loadOp(t *testing.T, path, sel string) openapi.Operation {
	t.Helper()
	doc, err := openapi.Load(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	op, err := doc.Operation(sel)
	if err != nil {
		t.Fatal(err)
	}
	return op
}

func TestSaveCaseOwnedUnownedContractUsesCompanion(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	contract := filepath.Join(dir, "api.yaml")
	if err := os.WriteFile(contract, []byte(contractYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(contract)

	got, err := openapi.SaveCaseOwned(ctx, contract, loadOp(t, contract, "getA"), openapi.CaseSpec{Name: "one", Params: map[string]string{"q": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	companion := openapi.CompanionPath(contract)
	if got != companion {
		t.Fatalf("written = %s, want %s", got, companion)
	}

	if _, err := openapi.SaveCaseOwned(ctx, contract, loadOp(t, contract, "getA"), openapi.CaseSpec{Name: "two"}); err != nil {
		t.Fatalf("second case: %v", err)
	}
	if _, err := openapi.SaveCaseOwned(ctx, contract, loadOp(t, contract, "getB"), openapi.CaseSpec{Name: "one"}); err != nil {
		t.Fatalf("second operation: %v", err)
	}

	cdoc, err := openapi.Load(ctx, companion)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(cdoc.Operations()); n != 2 {
		t.Fatalf("companion operations = %d, want 2", n)
	}

	_, err = openapi.SaveCaseOwned(ctx, contract, loadOp(t, contract, "getA"), openapi.CaseSpec{Name: "one"})
	if !errors.Is(err, openapi.ErrCaseExists) {
		t.Fatalf("err = %v, want ErrCaseExists", err)
	}
	if _, err := openapi.SaveCaseOwned(ctx, contract, loadOp(t, contract, "getA"), openapi.CaseSpec{Name: "one", Overwrite: true}); err != nil {
		t.Fatalf("overwrite: %v", err)
	}

	after, _ := os.ReadFile(contract)
	if !bytes.Equal(before, after) {
		t.Fatal("contract file was modified")
	}
}

func TestSaveCaseOwnedOwnedDocumentWritesInPlace(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "mine.yaml")
	err := openapi.Scaffold(ctx, path, openapi.ScaffoldSpec{
		Title:     "Mine",
		ServerURL: "https://api.test",
		Operation: openapi.OperationSpec{OperationID: "ping", Method: "GET", Path: "/ping"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := openapi.SaveCaseOwned(ctx, path, loadOp(t, path, "ping"), openapi.CaseSpec{Name: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("written = %s, want %s", got, path)
	}
	if _, err := os.Stat(openapi.CompanionPath(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("companion should not exist, stat err = %v", err)
	}
}

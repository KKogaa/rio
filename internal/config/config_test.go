package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/config"
)

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	cfg, err := config.Load(filepath.Join(t.TempDir(), "nonexistent.json"))
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Timeout != 30*time.Second {
		t.Fatalf("expected 30s default timeout, got %v", cfg.Timeout)
	}
	if cfg.SpecsDir != "." {
		t.Fatalf("expected default specs_dir '.', got %q", cfg.SpecsDir)
	}
}

func TestLoadOverridesValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := `{"timeout": 5000000000, "specs_dir": "./specs", "default_harness": "opencode"}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Timeout != 5*time.Second || cfg.SpecsDir != "./specs" || cfg.DefaultHarness != "opencode" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadInvalidJSONReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte(`{invalid`), 0o644); err != nil {
		t.Fatalf("write bad config: %v", err)
	}

	if _, err := config.Load(path); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

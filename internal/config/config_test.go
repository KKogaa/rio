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

func TestAutoInstallSkillsDefaultsOnAndCanBeDisabled(t *testing.T) {
	cases := map[string]struct {
		content string
		want    bool
	}{
		"absent":   {content: `{"specs_dir": "./specs"}`, want: true},
		"disabled": {content: `{"auto_install_skills": false}`, want: false},
		"enabled":  {content: `{"auto_install_skills": true}`, want: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatalf("write config: %v", err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatalf("Load returned error: %v", err)
			}
			if cfg.AutoInstallSkills != tc.want {
				t.Fatalf("AutoInstallSkills = %v, want %v", cfg.AutoInstallSkills, tc.want)
			}
		})
	}
	if !config.DefaultConfig().AutoInstallSkills {
		t.Fatal("expected auto-install on by default")
	}
}

func TestLoadMCPConfig(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantHosts []string
		wantMax   int
	}{
		{"round trip", `{"mcp": {"allowed_hosts": ["api.test"], "max_body_bytes": 1024}}`, []string{"api.test"}, 1024},
		{"zero falls back", `{"mcp": {"max_body_bytes": 0}}`, nil, 65536},
		{"absent uses default", `{}`, nil, 65536},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.MCP.MaxBodyBytes != tt.wantMax {
				t.Fatalf("max_body_bytes = %d, want %d", cfg.MCP.MaxBodyBytes, tt.wantMax)
			}
			if len(cfg.MCP.AllowedHosts) != len(tt.wantHosts) || (len(tt.wantHosts) > 0 && cfg.MCP.AllowedHosts[0] != tt.wantHosts[0]) {
				t.Fatalf("allowed_hosts = %v, want %v", cfg.MCP.AllowedHosts, tt.wantHosts)
			}
		})
	}
}

func TestLoadInteractiveArgs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := `{"harnesses": {"a": {"command": "a", "interactive_args": ["-i", "{{prompt}}"]}, "b": {"command": "b", "interactive_args": []}, "c": {"command": "c"}}}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Harnesses["a"].InteractiveArgs; len(got) != 2 || got[0] != "-i" {
		t.Errorf("a = %v", got)
	}
	if got := cfg.Harnesses["b"].InteractiveArgs; got == nil || len(got) != 0 {
		t.Errorf("b should be explicit empty, got %#v", got)
	}
	if got := cfg.Harnesses["c"].InteractiveArgs; got != nil {
		t.Errorf("c should be nil, got %#v", got)
	}
}

func TestLoadWorkflowsDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"workflows_dir": "./flows"}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.WorkflowsDir != "./flows" {
		t.Fatalf("WorkflowsDir = %q", cfg.WorkflowsDir)
	}
}

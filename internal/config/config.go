package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type HarnessEntry struct {
	Command string        `json:"command"`
	Args    []string      `json:"args,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
	MCPArgs []string      `json:"mcp_args,omitempty"`

	StreamFormat string   `json:"stream_format,omitempty"`
	StreamArgs   []string `json:"stream_args,omitempty"`
	ResumeArgs   []string `json:"resume_args,omitempty"`

	InteractiveArgs []string `json:"interactive_args,omitempty"`
}

type MCPConfig struct {
	AllowedHosts []string `json:"allowed_hosts,omitempty"`
	MaxBodyBytes int      `json:"max_body_bytes,omitempty"`
}

type Config struct {
	Timeout           time.Duration           `json:"timeout"`
	SpecsDir          string                  `json:"specs_dir"`
	DefaultHarness    string                  `json:"default_harness"`
	Harnesses         map[string]HarnessEntry `json:"harnesses,omitempty"`
	SkillTargets      map[string]string       `json:"skill_targets,omitempty"`
	AutoInstallSkills bool                    `json:"auto_install_skills"`
	MCP               MCPConfig               `json:"mcp"`
	// MinScrubbedSecretLen is the shortest secret removed from errors and agent context.
	MinScrubbedSecretLen int `json:"min_scrubbed_secret_len"`
	// WorkflowsDir overrides where workflow files live.
	WorkflowsDir string `json:"workflows_dir,omitempty"`
	// AgentPreviewInterval and AgentPreviewInputInterval set how often the TUI polls a previewed agent window.
	AgentPreviewInterval      time.Duration `json:"agent_preview_interval"`
	AgentPreviewInputInterval time.Duration `json:"agent_preview_input_interval"`
	// AgentInputExitKey leaves the preview's input mode: "esc" or "ctrl+<letter>".
	AgentInputExitKey string `json:"agent_input_exit_key"`
}

func DefaultConfig() Config {
	return Config{
		Timeout:           30 * time.Second,
		SpecsDir:          ".",
		DefaultHarness:    "claude",
		Harnesses:         map[string]HarnessEntry{},
		SkillTargets:      map[string]string{},
		AutoInstallSkills: true,
		MCP:               MCPConfig{MaxBodyBytes: 65536},

		MinScrubbedSecretLen: 4,

		AgentPreviewInterval:      500 * time.Millisecond,
		AgentPreviewInputInterval: 100 * time.Millisecond,
		AgentInputExitKey:         "esc",
	}
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(dir, "rio", "config.json"), nil
}

// inputExitKey keeps "esc" or a ctrl+letter the terminal can report; ctrl+i and ctrl+m arrive as tab and enter.
func inputExitKey(key string) string {
	key = strings.ToLower(key)
	letter, isCtrl := strings.CutPrefix(key, "ctrl+")
	if isCtrl && len(letter) == 1 && strings.Contains("abcdefghjklnopqrstuvwxyz", letter) {
		return key
	}
	return DefaultConfig().AgentInputExitKey
}

func Load(path string) (Config, error) {
	cfg := DefaultConfig()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}

	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultConfig().Timeout
	}
	if cfg.SpecsDir == "" {
		cfg.SpecsDir = DefaultConfig().SpecsDir
	}
	if cfg.DefaultHarness == "" {
		cfg.DefaultHarness = DefaultConfig().DefaultHarness
	}
	if cfg.MCP.MaxBodyBytes <= 0 {
		cfg.MCP.MaxBodyBytes = DefaultConfig().MCP.MaxBodyBytes
	}
	if cfg.MinScrubbedSecretLen <= 0 {
		cfg.MinScrubbedSecretLen = DefaultConfig().MinScrubbedSecretLen
	}
	if cfg.AgentPreviewInterval <= 0 {
		cfg.AgentPreviewInterval = DefaultConfig().AgentPreviewInterval
	}
	if cfg.AgentPreviewInputInterval <= 0 {
		cfg.AgentPreviewInputInterval = DefaultConfig().AgentPreviewInputInterval
	}
	cfg.AgentInputExitKey = inputExitKey(cfg.AgentInputExitKey)
	if cfg.Harnesses == nil {
		cfg.Harnesses = map[string]HarnessEntry{}
	}
	if cfg.SkillTargets == nil {
		cfg.SkillTargets = map[string]string{}
	}

	return cfg, nil
}

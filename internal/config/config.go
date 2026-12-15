package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type HarnessEntry struct {
	Command string        `json:"command"`
	Args    []string      `json:"args,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
}

type Config struct {
	Timeout           time.Duration           `json:"timeout"`
	SpecsDir          string                  `json:"specs_dir"`
	DefaultHarness    string                  `json:"default_harness"`
	Harnesses         map[string]HarnessEntry `json:"harnesses,omitempty"`
	SkillTargets      map[string]string       `json:"skill_targets,omitempty"`
	AutoInstallSkills bool                    `json:"auto_install_skills"`
}

func DefaultConfig() Config {
	return Config{
		Timeout:           30 * time.Second,
		SpecsDir:          ".",
		DefaultHarness:    "claude",
		Harnesses:         map[string]HarnessEntry{},
		SkillTargets:      map[string]string{},
		AutoInstallSkills: true,
	}
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(dir, "rio", "config.json"), nil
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
	if cfg.Harnesses == nil {
		cfg.Harnesses = map[string]HarnessEntry{}
	}
	if cfg.SkillTargets == nil {
		cfg.SkillTargets = map[string]string{}
	}

	return cfg, nil
}

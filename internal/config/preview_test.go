package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/config"
)

func TestLoadAgentPreviewSettings(t *testing.T) {
	tests := []struct {
		name, content, exitKey string
		interval, input        time.Duration
	}{
		{"defaults", `{}`, "esc", 500 * time.Millisecond, 100 * time.Millisecond},
		{"overrides", `{"agent_preview_interval":1000000000,"agent_preview_input_interval":50000000,"agent_input_exit_key":"ctrl+q"}`, "ctrl+q", time.Second, 50 * time.Millisecond},
		{"upper case", `{"agent_input_exit_key":"Ctrl+Q"}`, "ctrl+q", 500 * time.Millisecond, 100 * time.Millisecond},
		{"tab alias", `{"agent_input_exit_key":"ctrl+i"}`, "esc", 500 * time.Millisecond, 100 * time.Millisecond},
		{"enter alias", `{"agent_input_exit_key":"ctrl+m"}`, "esc", 500 * time.Millisecond, 100 * time.Millisecond},
		{"invalid", `{"agent_preview_interval":-1,"agent_input_exit_key":"q"}`, "esc", 500 * time.Millisecond, 100 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}

			cfg, err := config.Load(path)

			if err != nil {
				t.Fatal(err)
			}
			if cfg.AgentPreviewInterval != tt.interval || cfg.AgentPreviewInputInterval != tt.input || cfg.AgentInputExitKey != tt.exitKey {
				t.Errorf("got %v %v %q", cfg.AgentPreviewInterval, cfg.AgentPreviewInputInterval, cfg.AgentInputExitKey)
			}
		})
	}
}

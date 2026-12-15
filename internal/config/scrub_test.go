package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/KKogaa/rio/internal/config"
)

func TestLoadMinScrubbedSecretLen(t *testing.T) {
	tests := map[string]int{
		`{}`:                             4,
		`{"min_scrubbed_secret_len": 0}`: 4,
		`{"min_scrubbed_secret_len": 8}`: 8,
	}
	for body, want := range tests {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path)
		if err != nil || cfg.MinScrubbedSecretLen != want {
			t.Errorf("Load(%s) = %d, %v; want %d", body, cfg.MinScrubbedSecretLen, err, want)
		}
	}
}

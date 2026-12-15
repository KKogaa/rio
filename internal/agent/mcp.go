package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const placeholderMCPConfig = "{{mcp_config}}"

type MCPServerSpec struct {
	Command string
	Args    []string
}

// WriteMCPConfig writes a 0600 MCP config file in dir registering spec as server "rio".
// The caller removes the file.
func WriteMCPConfig(dir string, spec MCPServerSpec) (string, error) {
	payload := map[string]any{
		"mcpServers": map[string]any{
			"rio": map[string]any{"command": spec.Command, "args": spec.Args},
		},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode mcp config: %w", err)
	}

	f, err := os.CreateTemp(dir, "rio-mcp-*.json")
	if err != nil {
		return "", fmt.Errorf("create mcp config: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write mcp config: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("close mcp config: %w", err)
	}
	return f.Name(), nil
}

// RenderMCPArgs returns the harness MCP arguments with the config path substituted.
func RenderMCPArgs(cfg HarnessConfig, configPath string) []string {
	if len(cfg.MCPArgs) == 0 {
		return nil
	}
	out := make([]string, len(cfg.MCPArgs))
	for i, arg := range cfg.MCPArgs {
		out[i] = strings.ReplaceAll(arg, placeholderMCPConfig, configPath)
	}
	return out
}

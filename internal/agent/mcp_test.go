package agent_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/config"
)

func TestWriteMCPConfig(t *testing.T) {
	path, err := agent.WriteMCPConfig(t.TempDir(), agent.MCPServerSpec{Command: "/bin/rio", Args: []string{"mcp", "--dir", "specs"}})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
	data, _ := os.ReadFile(path)
	var got struct {
		MCPServers map[string]struct {
			Command string
			Args    []string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	rio := got.MCPServers["rio"]
	if rio.Command != "/bin/rio" || !slices.Equal(rio.Args, []string{"mcp", "--dir", "specs"}) {
		t.Fatalf("config = %s", data)
	}
}

func TestRenderMCPArgs(t *testing.T) {
	cfg := agent.HarnessConfig{MCPArgs: []string{"--mcp-config", "{{mcp_config}}", "--allowedTools", "mcp__rio__*"}}
	got := agent.RenderMCPArgs(cfg, "/tmp/x.json")
	want := []string{"--mcp-config", "/tmp/x.json", "--allowedTools", "mcp__rio__*"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if agent.RenderMCPArgs(agent.HarnessConfig{}, "/tmp/x.json") != nil {
		t.Fatal("want nil when MCPArgs empty")
	}
}

func TestPresetsMCPArgs(t *testing.T) {
	for _, h := range agent.ResolveHarnesses(config.DefaultConfig()) {
		if (h.Name == "claude") != (len(h.MCPArgs) > 0) {
			t.Fatalf("harness %s MCPArgs = %v", h.Name, h.MCPArgs)
		}
	}
}

func TestResolveHarnessAppliesMCPArgsOverride(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Harnesses = map[string]config.HarnessEntry{"codex": {MCPArgs: []string{"-c", "x={{mcp_config}}"}}}
	h, err := agent.ResolveHarness(cfg, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.MCPArgs, []string{"-c", "x={{mcp_config}}"}) {
		t.Fatalf("MCPArgs = %v", h.MCPArgs)
	}
}

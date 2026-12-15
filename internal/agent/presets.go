package agent

import (
	"fmt"
	"slices"

	"github.com/KKogaa/rio/internal/config"
)

var builtinPresetOrder = []string{"claude", "copilot", "opencode", "codex", "agy"}

var builtinPresetMap = map[string]HarnessConfig{
	"claude": {
		Name:            "claude",
		Command:         "claude",
		Args:            []string{"-p", "{{prompt}}"},
		MCPArgs:         []string{"--mcp-config", "{{mcp_config}}", "--allowedTools", "mcp__rio__*"},
		InteractiveArgs: []string{"{{prompt}}"},

		StreamFormat: StreamFormatClaude,
		StreamArgs:   []string{"-p", "{{prompt}}", "--output-format", "stream-json", "--verbose"},
		ResumeArgs:   []string{"-p", "--resume", "{{session}}", "{{prompt}}", "--output-format", "stream-json", "--verbose"},
	},
	"copilot": {
		Name:            "copilot",
		Command:         "copilot",
		Args:            []string{"-p", "{{prompt}}"},
		InteractiveArgs: []string{"-i", "{{prompt}}"},
	},
	"opencode": {
		Name:            "opencode",
		Command:         "opencode",
		Args:            []string{"run", "{{prompt}}"},
		InteractiveArgs: []string{"--prompt", "{{prompt}}"},

		StreamFormat: StreamFormatOpenCode,
		StreamArgs:   []string{"run", "--format", "json", "{{prompt}}"},
		ResumeArgs:   []string{"run", "--format", "json", "--session", "{{session}}", "{{prompt}}"},
	},
	"codex": {
		Name:            "codex",
		Command:         "codex",
		Args:            []string{"exec", "{{prompt}}"},
		InteractiveArgs: []string{"{{prompt}}"},

		StreamFormat: StreamFormatCodex,
		StreamArgs:   []string{"exec", "--json", "{{prompt}}"},
		ResumeArgs:   []string{"exec", "--json", "resume", "{{session}}", "{{prompt}}"},
	},
	"agy": {
		Name:            "agy",
		Command:         "agy",
		Args:            []string{"-p", "{{prompt}}"},
		InteractiveArgs: []string{"-i", "{{prompt}}"},
	},
}

func BuiltinPresets() []HarnessConfig {
	presets := make([]HarnessConfig, 0, len(builtinPresetOrder))
	for _, name := range builtinPresetOrder {
		presets = append(presets, cloneHarnessConfig(builtinPresetMap[name]))
	}
	return presets
}

func IsBuiltin(name string) bool {
	_, ok := builtinPresetMap[name]
	return ok
}

func ResolveHarnesses(cfg config.Config) []HarnessConfig {
	merged := make(map[string]HarnessConfig, len(builtinPresetOrder)+len(cfg.Harnesses))
	for _, name := range builtinPresetOrder {
		merged[name] = cloneHarnessConfig(builtinPresetMap[name])
	}

	customNames := make([]string, 0, len(cfg.Harnesses))
	for name, entry := range cfg.Harnesses {
		if _, isBuiltin := merged[name]; !isBuiltin {
			customNames = append(customNames, name)
		}
		merged[name] = applyHarnessEntry(merged[name], name, entry)
	}
	slices.Sort(customNames)

	result := make([]HarnessConfig, 0, len(merged))
	for _, name := range builtinPresetOrder {
		result = append(result, merged[name])
	}
	for _, name := range customNames {
		result = append(result, merged[name])
	}
	return result
}

func ActiveHarnessName(cfg config.Config) string {
	if cfg.DefaultHarness != "" {
		return cfg.DefaultHarness
	}
	return config.DefaultConfig().DefaultHarness
}

func ResolveHarness(cfg config.Config, name string) (HarnessConfig, error) {
	target := name
	if target == "" {
		target = ActiveHarnessName(cfg)
	}

	for _, h := range ResolveHarnesses(cfg) {
		if h.Name == target {
			return h, nil
		}
	}

	return HarnessConfig{}, &AgentError{
		Kind:    ErrKindUnknownHarness,
		Harness: target,
		Message: fmt.Sprintf("unknown agent harness %q", target),
	}
}

func applyHarnessEntry(base HarnessConfig, name string, entry config.HarnessEntry) HarnessConfig {
	h := cloneHarnessConfig(base)
	h.Name = name
	setsStream := entry.StreamFormat != "" || entry.StreamArgs != nil || entry.ResumeArgs != nil
	if (entry.Command != "" || entry.Args != nil) && !setsStream {
		h.StreamFormat = ""
		h.StreamArgs = nil
		h.ResumeArgs = nil
	}
	if entry.Command != "" {
		h.Command = entry.Command
	}
	if entry.Args != nil {
		h.Args = slices.Clone(entry.Args)
	}
	if entry.StreamFormat != "" {
		h.StreamFormat = StreamFormat(entry.StreamFormat)
	}
	if entry.StreamArgs != nil {
		h.StreamArgs = slices.Clone(entry.StreamArgs)
	}
	if entry.ResumeArgs != nil {
		h.ResumeArgs = slices.Clone(entry.ResumeArgs)
	}
	if entry.Timeout > 0 {
		h.Timeout = entry.Timeout
	}
	if entry.MCPArgs != nil {
		h.MCPArgs = slices.Clone(entry.MCPArgs)
	}
	if entry.InteractiveArgs != nil {
		h.InteractiveArgs = slices.Clone(entry.InteractiveArgs)
	}
	return h
}

func cloneHarnessConfig(h HarnessConfig) HarnessConfig {
	cloned := h
	if h.Args != nil {
		cloned.Args = slices.Clone(h.Args)
	}
	if h.MCPArgs != nil {
		cloned.MCPArgs = slices.Clone(h.MCPArgs)
	}
	if h.StreamArgs != nil {
		cloned.StreamArgs = slices.Clone(h.StreamArgs)
	}
	if h.ResumeArgs != nil {
		cloned.ResumeArgs = slices.Clone(h.ResumeArgs)
	}
	if h.InteractiveArgs != nil {
		cloned.InteractiveArgs = slices.Clone(h.InteractiveArgs)
	}
	return cloned
}

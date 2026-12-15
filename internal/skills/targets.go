package skills

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

type resolvedTarget struct {
	Name string
	Path string
}

var defaultTargetOrder = []string{
	"claude",
	"copilot",
	"opencode",
	"agy",
	"codex",
}

func defaultTargetPaths(homeDir string) map[string]string {
	shared := filepath.Join(homeDir, ".agents", "skills", "rio")
	return map[string]string{
		"claude":   filepath.Join(homeDir, ".claude", "skills", "rio"),
		"copilot":  shared,
		"opencode": shared,
		"agy":      shared,
		"codex":    shared,
	}
}

func expandPath(raw, homeDir string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "~" {
		return filepath.Clean(homeDir)
	}
	if strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		return filepath.Clean(filepath.Join(homeDir, trimmed[2:]))
	}
	return filepath.Clean(trimmed)
}

func buildTargetRegistry(homeDir string, configured map[string]string) (map[string]string, []string) {
	registry := defaultTargetPaths(homeDir)
	extra := []string{}

	for name, pathVal := range configured {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" || strings.TrimSpace(pathVal) == "" {
			continue
		}
		_, isDefault := registry[key]
		registry[key] = expandPath(pathVal, homeDir)
		if !isDefault {
			extra = append(extra, key)
		}
	}

	sort.Strings(extra)
	order := make([]string, 0, len(defaultTargetOrder)+len(extra))
	order = append(order, defaultTargetOrder...)
	order = append(order, extra...)
	return registry, order
}

func resolveTargets(homeDir string, configured map[string]string, requested []string) ([]resolvedTarget, error) {
	if strings.TrimSpace(homeDir) == "" {
		return nil, errors.New("home directory must not be empty")
	}

	registry, order := buildTargetRegistry(homeDir, configured)
	if len(requested) == 0 {
		out := make([]resolvedTarget, 0, len(order))
		for _, name := range order {
			out = append(out, resolvedTarget{
				Name: name,
				Path: registry[name],
			})
		}
		return out, nil
	}

	return resolveRequestedTargets(homeDir, registry, requested)
}

func resolveRequestedTargets(homeDir string, registry map[string]string, requested []string) ([]resolvedTarget, error) {
	out := make([]resolvedTarget, 0, len(requested))
	seen := map[string]struct{}{}

	for _, raw := range requested {
		item := strings.TrimSpace(raw)
		if item == "" {
			return nil, fmt.Errorf("empty target specified")
		}

		resolved := resolveSingleTarget(item, homeDir, registry)
		dedupKey := resolved.Name + "\x00" + resolved.Path
		if _, exists := seen[dedupKey]; exists {
			continue
		}
		seen[dedupKey] = struct{}{}
		out = append(out, resolved)
	}

	return out, nil
}

func resolveSingleTarget(item, homeDir string, registry map[string]string) resolvedTarget {
	lower := strings.ToLower(item)
	if targetPath, ok := registry[lower]; ok {
		return resolvedTarget{Name: lower, Path: targetPath}
	}
	if lower == "agents" {
		return resolvedTarget{
			Name: "agents",
			Path: filepath.Join(homeDir, ".agents", "skills", "rio"),
		}
	}
	expanded := expandPath(item, homeDir)
	return resolvedTarget{
		Name: expanded,
		Path: expanded,
	}
}

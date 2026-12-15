package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/KKogaa/rio/internal/config"
)

const (
	AutoInstallDisableEnv = "RIO_NO_AUTO_SKILLS"
	autoInstallStateFile  = "skills-state.json"
)

type harnessDir struct {
	Dir    string
	Target string
}

var harnessDirs = []harnessDir{
	{Dir: ".claude", Target: "claude"},
	{Dir: ".agents", Target: "agents"},
	{Dir: ".copilot", Target: "copilot"},
	{Dir: filepath.Join(".config", "opencode"), Target: "opencode"},
	{Dir: ".gemini", Target: "agy"},
	{Dir: ".codex", Target: "codex"},
}

type AutoInstallOptions struct {
	HomeDir   string
	StatePath string
	Targets   map[string]string
}

type AutoInstallReport struct {
	Installed []string
}

type autoInstallState struct {
	BundleHash string   `json:"bundle_hash"`
	Targets    []string `json:"targets"`
}

func AutoInstall(ctx context.Context, opts AutoInstallOptions) (AutoInstallReport, error) {
	manager, err := NewFileManager(Options{HomeDir: opts.HomeDir, Targets: opts.Targets})
	if err != nil {
		return AutoInstallReport{}, err
	}
	if stateRecords(opts.StatePath, manager.bundleHash) {
		return AutoInstallReport{}, nil
	}

	targets := detectHarnessTargets(manager.homeDir)
	if len(targets) == 0 {
		return AutoInstallReport{}, nil
	}

	results, installErr := installDetectedTargets(ctx, manager, targets)
	if installErr != nil && !errors.Is(installErr, ErrLocalModification) {
		return AutoInstallReport{}, installErr
	}

	state := autoInstallState{BundleHash: manager.bundleHash, Targets: targets}
	if err := writeAutoInstallState(opts.StatePath, state); err != nil {
		return AutoInstallReport{}, errors.Join(installErr, err)
	}
	return AutoInstallReport{Installed: changedTargets(results)}, installErr
}

func installDetectedTargets(ctx context.Context, manager *FileManager, targets []string) ([]OperationResult, error) {
	var results []OperationResult
	var conflicts []error
	for _, target := range targets {
		res, err := manager.InstallWithReport(ctx, InstallOptions{Targets: []string{target}})
		if err != nil {
			if errors.Is(err, ErrLocalModification) {
				conflicts = append(conflicts, err)
				continue
			}
			return nil, fmt.Errorf("install skills: %w", err)
		}
		results = append(results, res...)
	}
	return results, errors.Join(conflicts...)
}

func StartupAutoInstall(ctx context.Context, stderr io.Writer, interactive bool) {
	if disabled, err := strconv.ParseBool(os.Getenv(AutoInstallDisableEnv)); err == nil && disabled {
		return
	}

	report, err := autoInstallFromConfig(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "rio: warning: skill auto-install skipped: %v\n", err)
		return
	}
	if !interactive || len(report.Installed) == 0 {
		return
	}
	fmt.Fprintf(stderr, "rio: installed skills for %s (set %s=1 to disable)\n",
		strings.Join(report.Installed, ", "), AutoInstallDisableEnv)
}

func autoInstallFromConfig(ctx context.Context) (AutoInstallReport, error) {
	cfgPath, err := config.DefaultPath()
	if err != nil {
		return AutoInstallReport{}, err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return AutoInstallReport{}, err
	}
	if !cfg.AutoInstallSkills {
		return AutoInstallReport{}, nil
	}
	return AutoInstall(ctx, AutoInstallOptions{
		StatePath: filepath.Join(filepath.Dir(cfgPath), autoInstallStateFile),
		Targets:   cfg.SkillTargets,
	})
}

func stateRecords(statePath, bundleHash string) bool {
	data, err := os.ReadFile(statePath)
	if err != nil {
		return false
	}
	var state autoInstallState
	if err := json.Unmarshal(data, &state); err != nil {
		return false
	}
	return state.BundleHash == bundleHash
}

func writeAutoInstallState(statePath string, state autoInstallState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal skill state: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		return fmt.Errorf("create skill state dir: %w", err)
	}
	if err := os.WriteFile(statePath, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write skill state %s: %w", statePath, err)
	}
	return nil
}

func detectHarnessTargets(homeDir string) []string {
	targets := []string{}
	for _, h := range harnessDirs {
		info, err := os.Stat(filepath.Join(homeDir, h.Dir))
		if err == nil && info.IsDir() {
			targets = append(targets, h.Target)
		}
	}
	return targets
}

func changedTargets(results []OperationResult) []string {
	changed := []string{}
	for _, r := range results {
		if r.Action == ActionInstall || r.Action == ActionUpdate {
			changed = append(changed, r.Target)
		}
	}
	return changed
}

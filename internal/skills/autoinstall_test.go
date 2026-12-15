package skills_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/KKogaa/rio/internal/skills"
)

func autoInstallOpts(t *testing.T, home string) skills.AutoInstallOptions {
	t.Helper()
	return skills.AutoInstallOptions{
		HomeDir:   home,
		StatePath: filepath.Join(t.TempDir(), "rio", "skills-state.json"),
	}
}

func mkdirs(t *testing.T, root string, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
}

func TestAutoInstallFirstLaunchInstallsDetectedHarnessesAndWritesMarker(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".claude")
	opts := autoInstallOpts(t, home)

	report, err := skills.AutoInstall(context.Background(), opts)
	if err != nil {
		t.Fatalf("AutoInstall: %v", err)
	}

	if !slices.Equal(report.Installed, []string{"claude"}) {
		t.Fatalf("expected claude installed, got %v", report.Installed)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")); err != nil {
		t.Fatalf("expected claude skill installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected undetected harness untouched, stat err=%v", err)
	}

	data, err := os.ReadFile(opts.StatePath)
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	var state struct {
		BundleHash string   `json:"bundle_hash"`
		Targets    []string `json:"targets"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("parse marker: %v", err)
	}
	if state.BundleHash == "" || !slices.Equal(state.Targets, []string{"claude"}) {
		t.Fatalf("unexpected marker: %+v", state)
	}
}

func TestAutoInstallSharedHarnessesInstallOnce(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".agents", ".codex")

	report, err := skills.AutoInstall(context.Background(), autoInstallOpts(t, home))
	if err != nil {
		t.Fatalf("AutoInstall: %v", err)
	}
	if len(report.Installed) == 0 {
		t.Fatal("expected shared target installed")
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "rio", "SKILL.md")); err != nil {
		t.Fatalf("expected shared skill installed: %v", err)
	}
}

func TestAutoInstallSecondLaunchIsNoOp(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".claude")
	opts := autoInstallOpts(t, home)
	if _, err := skills.AutoInstall(context.Background(), opts); err != nil {
		t.Fatalf("first AutoInstall: %v", err)
	}

	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	watched := []string{opts.StatePath, filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")}
	for _, p := range watched {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatalf("chtimes %s: %v", p, err)
		}
	}

	report, err := skills.AutoInstall(context.Background(), opts)
	if err != nil {
		t.Fatalf("second AutoInstall: %v", err)
	}
	if len(report.Installed) != 0 {
		t.Fatalf("expected no-op, installed %v", report.Installed)
	}
	for _, p := range watched {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if !info.ModTime().Equal(past) {
			t.Fatalf("expected %s not rewritten", p)
		}
	}
}

func TestAutoInstallWithoutHarnessTouchesNothing(t *testing.T) {
	home := t.TempDir()
	opts := autoInstallOpts(t, home)

	report, err := skills.AutoInstall(context.Background(), opts)
	if err != nil {
		t.Fatalf("AutoInstall: %v", err)
	}
	if len(report.Installed) != 0 {
		t.Fatalf("expected nothing installed, got %v", report.Installed)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("read home: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty home, got %d entries", len(entries))
	}
	if _, err := os.Stat(opts.StatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no marker without harness, stat err=%v", err)
	}
}

func TestAutoInstallKeepsLocalModificationsAndRecordsMarker(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, filepath.Join(".claude", "skills", "rio"))
	skillPath := filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")
	if err := os.WriteFile(skillPath, []byte("my own skill\n"), 0o644); err != nil {
		t.Fatalf("write local skill: %v", err)
	}
	opts := autoInstallOpts(t, home)

	_, err := skills.AutoInstall(context.Background(), opts)
	if !errors.Is(err, skills.ErrLocalModification) {
		t.Fatalf("expected local modification error, got %v", err)
	}
	got, readErr := os.ReadFile(skillPath)
	if readErr != nil || string(got) != "my own skill\n" {
		t.Fatalf("expected local skill kept, got %q (%v)", got, readErr)
	}
	if _, err := os.Stat(opts.StatePath); err != nil {
		t.Fatalf("expected marker so the warning is not repeated: %v", err)
	}

	if _, err := skills.AutoInstall(context.Background(), opts); err != nil {
		t.Fatalf("expected later launch to be a quiet no-op, got %v", err)
	}
}

func TestAutoInstallUnwritableHomeFailsWithError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	home := t.TempDir()
	mkdirs(t, home, ".claude")
	claudeDir := filepath.Join(home, ".claude")
	if err := os.Chmod(claudeDir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(claudeDir, 0o755); err != nil {
			t.Errorf("restore permissions: %v", err)
		}
	})
	opts := autoInstallOpts(t, home)

	if _, err := skills.AutoInstall(context.Background(), opts); err == nil {
		t.Fatal("expected error for unwritable harness dir")
	}
	if _, err := os.Stat(opts.StatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no marker after failed install, stat err=%v", err)
	}
}

func TestAutoInstallLocalModificationContinuesRemainingHarnesses(t *testing.T) {
	home := t.TempDir()
	mkdirs(t, home, ".claude/skills/rio", ".agents")
	customSkill := filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")
	const customContent = "user edited skill\n"
	if err := os.WriteFile(customSkill, []byte(customContent), 0o644); err != nil {
		t.Fatalf("write custom skill: %v", err)
	}
	opts := autoInstallOpts(t, home)

	report, err := skills.AutoInstall(context.Background(), opts)
	if !errors.Is(err, skills.ErrLocalModification) {
		t.Fatalf("expected ErrLocalModification, got %v", err)
	}
	if !slices.Equal(report.Installed, []string{"agents"}) {
		t.Fatalf("expected agents installed, got %v", report.Installed)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "rio", "SKILL.md")); err != nil {
		t.Fatalf("expected agents skill installed: %v", err)
	}
	got, err := os.ReadFile(customSkill)
	if err != nil {
		t.Fatalf("read custom skill: %v", err)
	}
	if string(got) != customContent {
		t.Fatalf("expected custom skill preserved, got %q", string(got))
	}
	if _, err := os.Stat(opts.StatePath); err != nil {
		t.Fatalf("expected state marker written after partial conflict: %v", err)
	}
}

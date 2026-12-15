package skills_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd"
	skillscmd "github.com/KKogaa/rio/cmd/skills"
	internalskills "github.com/KKogaa/rio/internal/skills"
)

func newTestSkillsCmd(t *testing.T, home string) func(args ...string) (string, error) {
	t.Helper()
	factory := func() (*internalskills.FileManager, error) {
		return internalskills.NewFileManager(internalskills.Options{HomeDir: home})
	}
	return func(args ...string) (string, error) {
		c := skillscmd.NewSkillsCmdWithManager(factory)
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetErr(&out)
		c.SetArgs(args)
		err := c.Execute()
		return out.String(), err
	}
}

func TestSkillsCLIInstallStatusAndUninstall(t *testing.T) {
	home := t.TempDir()
	run := newTestSkillsCmd(t, home)

	out, err := run("install")
	if err != nil {
		t.Fatalf("install failed: %v\noutput: %s", err, out)
	}
	if !strings.Contains(out, "claude") {
		t.Fatalf("expected claude in install output, got %q", out)
	}

	statusOut, err := run("status", "--json")
	if err != nil {
		t.Fatalf("status --json failed: %v", err)
	}
	var statuses []internalskills.DetailedTargetStatus
	if err := json.Unmarshal([]byte(statusOut), &statuses); err != nil {
		t.Fatalf("status --json invalid JSON: %v\nraw: %s", err, statusOut)
	}
	if len(statuses) != 5 {
		t.Fatalf("expected 5 harness statuses, got %d", len(statuses))
	}
	for _, s := range statuses {
		if !s.Installed || s.Modified || !s.HashMatch || s.UpdateAvailable || s.EmbeddedHash == "" {
			t.Fatalf("unexpected status entry for %s: %+v", s.Target, s)
		}
	}

	unrelatedPath := filepath.Join(home, ".claude", "skills", "custom", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(unrelatedPath), 0o755); err != nil {
		t.Fatalf("mkdir unrelated: %v", err)
	}
	if err := os.WriteFile(unrelatedPath, []byte("# unrelated\n"), 0o644); err != nil {
		t.Fatalf("write unrelated: %v", err)
	}

	if _, err := run("uninstall"); err != nil {
		t.Fatalf("uninstall failed: %v", err)
	}
	if _, err := os.Stat(unrelatedPath); err != nil {
		t.Fatalf("unrelated skill should remain intact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "rio")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected rio skill dir removed, got err=%v", err)
	}
}

func TestSkillsCLILocalModificationConflictAndForce(t *testing.T) {
	home := t.TempDir()
	run := newTestSkillsCmd(t, home)

	if _, err := run("install", "--target", "claude"); err != nil {
		t.Fatalf("initial install: %v", err)
	}

	skillFile := filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")
	if err := os.WriteFile(skillFile, []byte("locally edited\n"), 0o644); err != nil {
		t.Fatalf("modify skill file: %v", err)
	}

	_, err := run("install", "--target", "claude")
	if err == nil {
		t.Fatal("expected error when overwriting locally modified skill without --force")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected actionable --force message, got %q", err.Error())
	}

	if _, err := run("install", "--target", "claude", "--force"); err != nil {
		t.Fatalf("install --force failed: %v", err)
	}
}

func TestSkillsCLIDryRunJSON(t *testing.T) {
	home := t.TempDir()
	run := newTestSkillsCmd(t, home)

	installDryOut, err := run("install", "--target", "claude", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("install --dry-run --json failed: %v", err)
	}
	var planned []internalskills.OperationResult
	if err := json.Unmarshal([]byte(installDryOut), &planned); err != nil {
		t.Fatalf("invalid dry-run install JSON: %v\nraw: %s", err, installDryOut)
	}
	if len(planned) != 1 || !planned[0].DryRun || planned[0].Action != internalskills.ActionInstall || len(planned[0].Files) == 0 {
		t.Fatalf("unexpected dry-run install output: %+v", planned)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "rio")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run install must not create directory")
	}

	if _, err := run("install", "--target", "claude"); err != nil {
		t.Fatalf("real install: %v", err)
	}

	uninstallDryOut, err := run("uninstall", "--target", "claude", "--dry-run", "--json")
	if err != nil {
		t.Fatalf("uninstall --dry-run --json failed: %v", err)
	}
	var uninstallPlan []internalskills.OperationResult
	if err := json.Unmarshal([]byte(uninstallDryOut), &uninstallPlan); err != nil {
		t.Fatalf("invalid dry-run uninstall JSON: %v\nraw: %s", err, uninstallDryOut)
	}
	if len(uninstallPlan) != 1 || !uninstallPlan[0].DryRun || uninstallPlan[0].Action != internalskills.ActionUninstall {
		t.Fatalf("unexpected dry-run uninstall output: %+v", uninstallPlan)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")); err != nil {
		t.Fatalf("dry-run uninstall must not delete files: %v", err)
	}
}

func TestRootCommandRegistersSkillsSubcommand(t *testing.T) {
	explicitTarget := filepath.Join(t.TempDir(), "rio-skill")

	root := cmd.NewRootCmd(
		func() bool { return false },
		func() error { return nil },
	)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"skills", "install", "--target", explicitTarget, "--dry-run", "--json"})

	if err := root.Execute(); err != nil {
		t.Fatalf("root skills command failed: %v\noutput: %s", err, out.String())
	}

	var planned []internalskills.OperationResult
	if err := json.Unmarshal(out.Bytes(), &planned); err != nil {
		t.Fatalf("expected valid JSON from root skills command: %v\nraw: %s", err, out.String())
	}
	if len(planned) != 1 || planned[0].Path != explicitTarget {
		t.Fatalf("unexpected result from root skills command: %+v", planned)
	}
}

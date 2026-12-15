package skills_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/KKogaa/rio/internal/skills"
)

func TestFileManagerInstallIdempotentAndStatus(t *testing.T) {
	home := t.TempDir()
	mgr, err := skills.NewFileManager(skills.Options{HomeDir: home})
	if err != nil {
		t.Fatalf("NewFileManager: %v", err)
	}

	ctx := context.Background()

	before, err := mgr.DetailedStatus(ctx, nil)
	if err != nil {
		t.Fatalf("DetailedStatus before install: %v", err)
	}
	if len(before) != 5 {
		t.Fatalf("expected 5 default targets, got %d", len(before))
	}
	for _, st := range before {
		if st.Installed || st.HashMatch || st.UpdateAvailable || st.EmbeddedHash == "" {
			t.Fatalf("unexpected pre-install status for %s: %+v", st.Target, st)
		}
	}

	results, err := mgr.InstallWithReport(ctx, skills.InstallOptions{})
	if err != nil {
		t.Fatalf("InstallWithReport: %v", err)
	}
	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}
	for _, r := range results {
		if r.Action != skills.ActionInstall || !r.Installed || r.Modified {
			t.Fatalf("unexpected install result for %s: %+v", r.Target, r)
		}
	}

	assertFileExists(t, filepath.Join(home, ".claude", "skills", "rio", "SKILL.md"))
	assertFileExists(t, filepath.Join(home, ".claude", "skills", "rio", "references", "spec-format.md"))
	assertFileExists(t, filepath.Join(home, ".agents", "skills", "rio", "SKILL.md"))
	assertFileExists(t, filepath.Join(home, ".agents", "skills", "rio", "references", "spec-format.md"))

	again, err := mgr.InstallWithReport(ctx, skills.InstallOptions{})
	if err != nil {
		t.Fatalf("second InstallWithReport: %v", err)
	}
	for _, r := range again {
		if r.Action != skills.ActionUnchanged {
			t.Fatalf("expected unchanged on idempotent install for %s, got %s", r.Target, r.Action)
		}
	}

	after, err := mgr.DetailedStatus(ctx, nil)
	if err != nil {
		t.Fatalf("DetailedStatus after install: %v", err)
	}
	for _, st := range after {
		if !st.Installed || st.Modified || !st.HashMatch || st.UpdateAvailable {
			t.Fatalf("unexpected post-install status for %s: %+v", st.Target, st)
		}
		if st.InstalledHash != st.EmbeddedHash {
			t.Fatalf("expected matching hashes for %s: installed=%s embedded=%s", st.Target, st.InstalledHash, st.EmbeddedHash)
		}
	}
}

func TestFileManagerLocalModificationRequiresForce(t *testing.T) {
	home := t.TempDir()
	mgr, err := skills.NewFileManager(skills.Options{HomeDir: home})
	if err != nil {
		t.Fatalf("NewFileManager: %v", err)
	}

	ctx := context.Background()
	if _, err := mgr.Install(ctx, skills.InstallOptions{Targets: []string{"claude"}}); err != nil {
		t.Fatalf("initial install: %v", err)
	}

	skillPath := filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")
	customContent := []byte("# user customized skill\n")
	if err := os.WriteFile(skillPath, customContent, 0o644); err != nil {
		t.Fatalf("modify skill file: %v", err)
	}

	statuses, err := mgr.DetailedStatus(ctx, []string{"claude"})
	if err != nil {
		t.Fatalf("DetailedStatus: %v", err)
	}
	if len(statuses) != 1 || !statuses[0].Modified || statuses[0].HashMatch {
		t.Fatalf("expected modified status, got %+v", statuses)
	}

	_, err = mgr.Install(ctx, skills.InstallOptions{Targets: []string{"claude"}})
	if !errors.Is(err, skills.ErrLocalModification) {
		t.Fatalf("expected ErrLocalModification without --force, got %v", err)
	}
	var conflictErr *skills.ConflictError
	if !errors.As(err, &conflictErr) {
		t.Fatalf("expected *ConflictError, got %T", err)
	}
	if !slices.Contains(conflictErr.Files, "SKILL.md") {
		t.Fatalf("expected SKILL.md in conflict files, got %v", conflictErr.Files)
	}

	gotBytes, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read modified file: %v", err)
	}
	if string(gotBytes) != string(customContent) {
		t.Fatalf("file should not be overwritten without --force")
	}

	if _, err := mgr.Install(ctx, skills.InstallOptions{Targets: []string{"claude"}, Force: true}); err != nil {
		t.Fatalf("force install: %v", err)
	}

	afterForce, err := mgr.DetailedStatus(ctx, []string{"claude"})
	if err != nil {
		t.Fatalf("DetailedStatus after force: %v", err)
	}
	if len(afterForce) != 1 || afterForce[0].Modified || !afterForce[0].HashMatch {
		t.Fatalf("expected clean hash match after --force, got %+v", afterForce)
	}
}

func TestFileManagerUpdateAvailableAndUpgrade(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()

	v1 := fstest.MapFS{
		"SKILL.md":           &fstest.MapFile{Data: []byte("# rio v1\n")},
		"references/old.md":  &fstest.MapFile{Data: []byte("old reference\n")},
	}
	v2 := fstest.MapFS{
		"SKILL.md":           &fstest.MapFile{Data: []byte("# rio v2\n")},
		"references/new.md":  &fstest.MapFile{Data: []byte("new reference\n")},
	}

	mgrV1, err := skills.NewFileManager(skills.Options{HomeDir: home, Source: v1})
	if err != nil {
		t.Fatalf("NewFileManager v1: %v", err)
	}
	if _, err := mgrV1.Install(ctx, skills.InstallOptions{Targets: []string{"claude"}}); err != nil {
		t.Fatalf("install v1: %v", err)
	}

	mgrV2, err := skills.NewFileManager(skills.Options{HomeDir: home, Source: v2})
	if err != nil {
		t.Fatalf("NewFileManager v2: %v", err)
	}

	st, err := mgrV2.DetailedStatus(ctx, []string{"claude"})
	if err != nil {
		t.Fatalf("DetailedStatus v2: %v", err)
	}
	if len(st) != 1 || !st[0].Installed || st[0].Modified || st[0].HashMatch || !st[0].UpdateAvailable {
		t.Fatalf("expected update_available=true, got %+v", st)
	}

	res, err := mgrV2.InstallWithReport(ctx, skills.InstallOptions{Targets: []string{"claude"}})
	if err != nil {
		t.Fatalf("upgrade without force: %v", err)
	}
	if len(res) != 1 || res[0].Action != skills.ActionUpdate {
		t.Fatalf("expected ActionUpdate, got %+v", res)
	}

	targetDir := filepath.Join(home, ".claude", "skills", "rio")
	assertFileExists(t, filepath.Join(targetDir, "references", "new.md"))
	assertPathNotExists(t, filepath.Join(targetDir, "references", "old.md"))
}

func TestFileManagerUninstallPreservesUnrelatedSkills(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()

	unrelatedDir := filepath.Join(home, ".claude", "skills", "other-skill")
	if err := os.MkdirAll(unrelatedDir, 0o755); err != nil {
		t.Fatalf("mkdir unrelated: %v", err)
	}
	unrelatedFile := filepath.Join(unrelatedDir, "SKILL.md")
	if err := os.WriteFile(unrelatedFile, []byte("# keep me\n"), 0o644); err != nil {
		t.Fatalf("write unrelated file: %v", err)
	}

	mgr, err := skills.NewFileManager(skills.Options{HomeDir: home})
	if err != nil {
		t.Fatalf("NewFileManager: %v", err)
	}
	if _, err := mgr.Install(ctx, skills.InstallOptions{}); err != nil {
		t.Fatalf("Install: %v", err)
	}

	extraUserFile := filepath.Join(home, ".agents", "skills", "rio", "notes.txt")
	if err := os.WriteFile(extraUserFile, []byte("personal note\n"), 0o644); err != nil {
		t.Fatalf("write extra user file: %v", err)
	}

	results, err := mgr.UninstallWithReport(ctx, nil, false)
	if err != nil {
		t.Fatalf("UninstallWithReport: %v", err)
	}
	for _, r := range results {
		if r.Action != skills.ActionUninstall || r.Installed {
			t.Fatalf("expected uninstall action for %s, got %+v", r.Target, r)
		}
	}

	assertPathNotExists(t, filepath.Join(home, ".claude", "skills", "rio"))
	assertFileExists(t, unrelatedFile)
	assertPathNotExists(t, filepath.Join(home, ".agents", "skills", "rio", "SKILL.md"))
	assertFileExists(t, extraUserFile)
}

func TestFileManagerDryRunCreatesAndDeletesNothing(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()

	mgr, err := skills.NewFileManager(skills.Options{HomeDir: home})
	if err != nil {
		t.Fatalf("NewFileManager: %v", err)
	}

	installPlan, err := mgr.InstallWithReport(ctx, skills.InstallOptions{
		Targets: []string{"claude"},
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("dry-run install: %v", err)
	}
	if len(installPlan) != 1 || installPlan[0].Action != skills.ActionInstall || !installPlan[0].DryRun || len(installPlan[0].Files) == 0 {
		t.Fatalf("unexpected dry-run install plan: %+v", installPlan)
	}
	assertPathNotExists(t, filepath.Join(home, ".claude", "skills", "rio"))

	if _, err := mgr.Install(ctx, skills.InstallOptions{Targets: []string{"claude"}}); err != nil {
		t.Fatalf("real install: %v", err)
	}

	uninstallPlan, err := mgr.UninstallWithReport(ctx, []string{"claude"}, true)
	if err != nil {
		t.Fatalf("dry-run uninstall: %v", err)
	}
	if len(uninstallPlan) != 1 || uninstallPlan[0].Action != skills.ActionUninstall || !uninstallPlan[0].DryRun || len(uninstallPlan[0].Files) == 0 {
		t.Fatalf("unexpected dry-run uninstall plan: %+v", uninstallPlan)
	}
	assertFileExists(t, filepath.Join(home, ".claude", "skills", "rio", "SKILL.md"))
}

func TestFileManagerConfigTargetsAndExplicitPath(t *testing.T) {
	home := t.TempDir()
	customPath := filepath.Join(t.TempDir(), "custom-rio-skill")
	ctx := context.Background()

	mgr, err := skills.NewFileManager(skills.Options{
		HomeDir: home,
		Targets: map[string]string{
			"opencode": "~/custom-opencode/rio",
		},
	})
	if err != nil {
		t.Fatalf("NewFileManager: %v", err)
	}

	if _, err := mgr.Install(ctx, skills.InstallOptions{Targets: []string{"opencode", customPath}}); err != nil {
		t.Fatalf("Install custom targets: %v", err)
	}

	assertFileExists(t, filepath.Join(home, "custom-opencode", "rio", "SKILL.md"))
	assertFileExists(t, filepath.Join(customPath, "SKILL.md"))
}

func TestFileManagerRespectsContextCancellation(t *testing.T) {
	home := t.TempDir()
	mgr, err := skills.NewFileManager(skills.Options{HomeDir: home})
	if err != nil {
		t.Fatalf("NewFileManager: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := mgr.Status(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from Status, got %v", err)
	}
	if _, err := mgr.Install(ctx, skills.InstallOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from Install, got %v", err)
	}
	if _, err := mgr.Uninstall(ctx, nil, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from Uninstall, got %v", err)
	}
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("expected %s to exist: %v", path, err)
	}
	if info.IsDir() {
		t.Fatalf("expected %s to be a file, got directory", path)
	}
}

func assertPathNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s not to exist, got err=%v", path, err)
	}
}

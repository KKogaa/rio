package skills

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	skillsassets "github.com/KKogaa/rio/skills"
)

var ErrLocalModification = errors.New("local modification detected")

type ConflictError struct {
	Target string
	Path   string
	Files  []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf(
		"local modification detected in %s (%s): %s; re-run with --force to overwrite",
		e.Target,
		e.Path,
		strings.Join(e.Files, ", "),
	)
}

func (e *ConflictError) Unwrap() error {
	return ErrLocalModification
}

type Action string

const (
	ActionInstall   Action = "install"
	ActionUpdate    Action = "update"
	ActionUnchanged Action = "unchanged"
	ActionUninstall Action = "uninstall"
	ActionSkip      Action = "skip"
)

type DetailedTargetStatus struct {
	Target          string `json:"target"`
	Path            string `json:"path"`
	Installed       bool   `json:"installed"`
	Modified        bool   `json:"modified"`
	HashMatch       bool   `json:"hash_match"`
	EmbeddedHash    string `json:"embedded_hash"`
	InstalledHash   string `json:"installed_hash,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
}

type OperationResult struct {
	Target    string   `json:"target"`
	Path      string   `json:"path"`
	Action    Action   `json:"action"`
	DryRun    bool     `json:"dry_run"`
	Installed bool     `json:"installed"`
	Modified  bool     `json:"modified"`
	Files     []string `json:"files"`
}

type Options struct {
	HomeDir string
	Targets map[string]string
	Source  fs.FS
}

type FileManager struct {
	homeDir    string
	targets    map[string]string
	files      []embeddedFile
	bundleHash string
}

var _ Manager = (*FileManager)(nil)

func NewFileManager(opts Options) (*FileManager, error) {
	homeDir := strings.TrimSpace(opts.HomeDir)
	if homeDir == "" {
		resolvedHome, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve user home dir: %w", err)
		}
		homeDir = resolvedHome
	}

	source := opts.Source
	if source == nil {
		source = skillsassets.FS
	}

	files, bundleHash, err := loadBundle(source)
	if err != nil {
		return nil, err
	}

	copiedTargets := make(map[string]string, len(opts.Targets))
	for k, v := range opts.Targets {
		copiedTargets[k] = v
	}

	return &FileManager{
		homeDir:    filepath.Clean(homeDir),
		targets:    copiedTargets,
		files:      files,
		bundleHash: bundleHash,
	}, nil
}

func (m *FileManager) Install(ctx context.Context, opts InstallOptions) ([]TargetStatus, error) {
	results, err := m.InstallWithReport(ctx, opts)
	if err != nil {
		return nil, err
	}
	return operationsToStatuses(results), nil
}

func (m *FileManager) Uninstall(ctx context.Context, targets []string, dryRun bool) ([]TargetStatus, error) {
	results, err := m.UninstallWithReport(ctx, targets, dryRun)
	if err != nil {
		return nil, err
	}
	return operationsToStatuses(results), nil
}

func (m *FileManager) Status(ctx context.Context) ([]TargetStatus, error) {
	detailed, err := m.DetailedStatus(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := make([]TargetStatus, 0, len(detailed))
	for _, item := range detailed {
		out = append(out, TargetStatus{
			Target:    item.Target,
			Path:      item.Path,
			Installed: item.Installed,
			Modified:  item.Modified,
		})
	}
	return out, nil
}

func (m *FileManager) DetailedStatus(ctx context.Context, targets []string) ([]DetailedTargetStatus, error) {
	resolved, err := resolveTargets(m.homeDir, m.targets, targets)
	if err != nil {
		return nil, err
	}

	out := make([]DetailedTargetStatus, 0, len(resolved))
	for _, target := range resolved {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		status, err := m.inspectTarget(ctx, target)
		if err != nil {
			return nil, err
		}
		out = append(out, status)
	}
	return out, nil
}

func (m *FileManager) InstallWithReport(ctx context.Context, opts InstallOptions) ([]OperationResult, error) {
	resolved, err := resolveTargets(m.homeDir, m.targets, opts.Targets)
	if err != nil {
		return nil, err
	}

	results := make([]OperationResult, 0, len(resolved))
	byPath := map[string]OperationResult{}

	for _, target := range resolved {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if prev, done := byPath[target.Path]; done {
			cloned := prev
			cloned.Target = target.Name
			results = append(results, cloned)
			continue
		}

		res, err := m.installTarget(ctx, target, opts.DryRun, opts.Force)
		if err != nil {
			return nil, err
		}
		byPath[target.Path] = res
		results = append(results, res)
	}

	return results, nil
}

func (m *FileManager) UninstallWithReport(ctx context.Context, targets []string, dryRun bool) ([]OperationResult, error) {
	resolved, err := resolveTargets(m.homeDir, m.targets, targets)
	if err != nil {
		return nil, err
	}

	results := make([]OperationResult, 0, len(resolved))
	byPath := map[string]OperationResult{}

	for _, target := range resolved {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if prev, done := byPath[target.Path]; done {
			cloned := prev
			cloned.Target = target.Name
			results = append(results, cloned)
			continue
		}

		res, err := m.uninstallTarget(ctx, target, dryRun)
		if err != nil {
			return nil, err
		}
		byPath[target.Path] = res
		results = append(results, res)
	}

	return results, nil
}

func (m *FileManager) inspectTarget(ctx context.Context, target resolvedTarget) (DetailedTargetStatus, error) {
	status := DetailedTargetStatus{
		Target:       target.Name,
		Path:         target.Path,
		EmbeddedHash: m.bundleHash,
	}

	manifest, exists, err := readManifest(ctx, target.Path)
	if err != nil {
		return DetailedTargetStatus{}, err
	}
	if !exists {
		return status, nil
	}

	status.Installed = true
	status.InstalledHash = manifest.BundleHash
	status.UpdateAvailable = manifest.BundleHash != m.bundleHash

	modified, err := detectManifestModifications(ctx, target.Path, manifest)
	if err != nil {
		return DetailedTargetStatus{}, err
	}
	status.Modified = len(modified) > 0
	status.HashMatch = !status.Modified && !status.UpdateAvailable
	return status, nil
}

func (m *FileManager) installTarget(ctx context.Context, target resolvedTarget, dryRun, force bool) (OperationResult, error) {
	manifest, hasManifest, err := readManifest(ctx, target.Path)
	if err != nil {
		return OperationResult{}, err
	}

	conflicts, err := m.findInstallConflicts(ctx, target.Path, manifest, hasManifest)
	if err != nil {
		return OperationResult{}, err
	}
	if len(conflicts) > 0 && !force {
		return OperationResult{}, &ConflictError{
			Target: target.Name,
			Path:   target.Path,
			Files:  conflicts,
		}
	}

	plannedFiles := m.bundleRelPaths()
	if hasManifest && manifest.BundleHash == m.bundleHash && len(conflicts) == 0 {
		return OperationResult{
			Target:    target.Name,
			Path:      target.Path,
			Action:    ActionUnchanged,
			DryRun:    dryRun,
			Installed: true,
			Modified:  false,
			Files:     []string{},
		}, nil
	}

	action := ActionInstall
	if hasManifest {
		action = ActionUpdate
	}

	if dryRun {
		return OperationResult{
			Target:    target.Name,
			Path:      target.Path,
			Action:    action,
			DryRun:    true,
			Installed: hasManifest,
			Modified:  len(conflicts) > 0,
			Files:     plannedFiles,
		}, nil
	}

	if err := m.writeBundleToTarget(ctx, target.Path, manifest, hasManifest); err != nil {
		return OperationResult{}, err
	}

	return OperationResult{
		Target:    target.Name,
		Path:      target.Path,
		Action:    action,
		DryRun:    false,
		Installed: true,
		Modified:  false,
		Files:     plannedFiles,
	}, nil
}

func (m *FileManager) findInstallConflicts(ctx context.Context, targetDir string, mft manifest, hasManifest bool) ([]string, error) {
	if hasManifest {
		return detectManifestModifications(ctx, targetDir, mft)
	}
	return m.detectUnmanagedConflicts(ctx, targetDir)
}

func (m *FileManager) detectUnmanagedConflicts(ctx context.Context, targetDir string) ([]string, error) {
	conflicts := []string{}
	for _, f := range m.files {
		fullPath, err := safeTargetFilePath(targetDir, f.RelPath)
		if err != nil {
			return nil, err
		}
		diskHash, exists, err := hashDiskFile(ctx, fullPath)
		if err != nil {
			return nil, err
		}
		if exists && diskHash != f.Hash {
			conflicts = append(conflicts, f.RelPath)
		}
	}
	sort.Strings(conflicts)
	return conflicts, nil
}

func detectManifestModifications(ctx context.Context, targetDir string, mft manifest) ([]string, error) {
	modified := []string{}
	for relPath, expectedHash := range mft.Files {
		fullPath, err := safeTargetFilePath(targetDir, relPath)
		if err != nil {
			return nil, err
		}
		diskHash, exists, err := hashDiskFile(ctx, fullPath)
		if err != nil {
			return nil, err
		}
		if !exists || diskHash != expectedHash {
			modified = append(modified, relPath)
		}
	}
	sort.Strings(modified)
	return modified, nil
}

func (m *FileManager) writeBundleToTarget(ctx context.Context, targetDir string, oldManifest manifest, hasOldManifest bool) error {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("create target directory %s: %w", targetDir, err)
	}

	newFiles := make(map[string]string, len(m.files))
	for _, f := range m.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		fullPath, err := safeTargetFilePath(targetDir, f.RelPath)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return fmt.Errorf("create directory for %s: %w", fullPath, err)
		}
		if err := os.WriteFile(fullPath, f.Content, 0o644); err != nil {
			return fmt.Errorf("write skill file %s: %w", fullPath, err)
		}
		newFiles[f.RelPath] = f.Hash
	}

	if hasOldManifest {
		if err := removeObsoleteFiles(ctx, targetDir, oldManifest.Files, newFiles); err != nil {
			return err
		}
	}

	return writeManifest(ctx, targetDir, manifest{
		SchemaVersion: manifestSchemaVersion,
		BundleHash:    m.bundleHash,
		Files:         newFiles,
	})
}

func removeObsoleteFiles(ctx context.Context, targetDir string, oldFiles, newFiles map[string]string) error {
	for relPath := range oldFiles {
		if _, keep := newFiles[relPath]; keep {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fullPath, err := safeTargetFilePath(targetDir, relPath)
		if err != nil {
			return err
		}
		if err := removeFileIfExists(fullPath); err != nil {
			return err
		}
		pruneEmptyDirs(filepath.Dir(fullPath), targetDir)
	}
	return nil
}

func (m *FileManager) uninstallTarget(ctx context.Context, target resolvedTarget, dryRun bool) (OperationResult, error) {
	manifest, exists, err := readManifest(ctx, target.Path)
	if err != nil {
		return OperationResult{}, err
	}
	if !exists {
		return OperationResult{
			Target:    target.Name,
			Path:      target.Path,
			Action:    ActionSkip,
			DryRun:    dryRun,
			Installed: false,
			Modified:  false,
			Files:     []string{},
		}, nil
	}

	managedFiles := sortedMapKeys(manifest.Files)
	planned := make([]string, 0, len(managedFiles)+1)
	planned = append(planned, managedFiles...)
	planned = append(planned, manifestFilename)

	if dryRun {
		return OperationResult{
			Target:    target.Name,
			Path:      target.Path,
			Action:    ActionUninstall,
			DryRun:    true,
			Installed: true,
			Modified:  false,
			Files:     planned,
		}, nil
	}

	if err := removeManagedFiles(ctx, target.Path, managedFiles); err != nil {
		return OperationResult{}, err
	}

	return OperationResult{
		Target:    target.Name,
		Path:      target.Path,
		Action:    ActionUninstall,
		DryRun:    false,
		Installed: false,
		Modified:  false,
		Files:     planned,
	}, nil
}

func removeManagedFiles(ctx context.Context, targetDir string, relPaths []string) error {
	for _, relPath := range relPaths {
		if err := ctx.Err(); err != nil {
			return err
		}
		fullPath, err := safeTargetFilePath(targetDir, relPath)
		if err != nil {
			return err
		}
		if err := removeFileIfExists(fullPath); err != nil {
			return err
		}
		pruneEmptyDirs(filepath.Dir(fullPath), targetDir)
	}

	if err := removeFileIfExists(filepath.Join(targetDir, manifestFilename)); err != nil {
		return err
	}
	pruneEmptyDirs(targetDir, targetDir)
	return nil
}

func removeFileIfExists(path string) error {
	err := os.Remove(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

func pruneEmptyDirs(dir, stopAt string) {
	cleanStop := filepath.Clean(stopAt)
	for cur := filepath.Clean(dir); cur != "" && isWithinOrEqual(cur, cleanStop); cur = filepath.Dir(cur) {
		if err := os.Remove(cur); err != nil {
			return
		}
		if cur == cleanStop {
			return
		}
	}
}

func isWithinOrEqual(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (m *FileManager) bundleRelPaths() []string {
	out := make([]string, 0, len(m.files))
	for _, f := range m.files {
		out = append(out, f.RelPath)
	}
	return out
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func operationsToStatuses(results []OperationResult) []TargetStatus {
	out := make([]TargetStatus, 0, len(results))
	for _, r := range results {
		out = append(out, TargetStatus{
			Target:    r.Target,
			Path:      r.Path,
			Installed: r.Installed,
			Modified:  r.Modified,
		})
	}
	return out
}

package skills

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	manifestFilename      = ".rio-manifest.json"
	manifestSchemaVersion = 1
)

type manifest struct {
	SchemaVersion int               `json:"schema_version"`
	BundleHash    string            `json:"bundle_hash"`
	Files         map[string]string `json:"files"`
}

type embeddedFile struct {
	RelPath string
	Content []byte
	Hash    string
}

func loadBundle(src fs.FS) ([]embeddedFile, string, error) {
	if src == nil {
		return nil, "", errors.New("embedded skill filesystem is nil")
	}

	files := []embeddedFile{}
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		content, readErr := fs.ReadFile(src, p)
		if readErr != nil {
			return fmt.Errorf("read embedded file %s: %w", p, readErr)
		}
		cleanRel := path.Clean(p)
		files = append(files, embeddedFile{
			RelPath: cleanRel,
			Content: content,
			Hash:    sha256Hex(content),
		})
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("walk embedded skills: %w", err)
	}
	if len(files) == 0 {
		return nil, "", errors.New("embedded skill filesystem contains no files")
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].RelPath < files[j].RelPath
	})

	return files, computeBundleHash(files), nil
}

func computeBundleHash(files []embeddedFile) string {
	h := sha256.New()
	for _, f := range files {
		h.Write([]byte(f.RelPath))
		h.Write([]byte(":"))
		h.Write([]byte(f.Hash))
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readManifest(ctx context.Context, targetDir string) (manifest, bool, error) {
	if err := ctx.Err(); err != nil {
		return manifest{}, false, err
	}

	manifestPath := filepath.Join(targetDir, manifestFilename)
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return manifest{}, false, nil
		}
		return manifest{}, false, fmt.Errorf("read manifest %s: %w", manifestPath, err)
	}

	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return manifest{}, false, fmt.Errorf("parse manifest %s: %w", manifestPath, err)
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	return m, true, nil
}

func writeManifest(ctx context.Context, targetDir string, m manifest) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	data = append(data, '\n')

	manifestPath := filepath.Join(targetDir, manifestFilename)
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		return fmt.Errorf("write manifest %s: %w", manifestPath, err)
	}
	return nil
}

func hashDiskFile(ctx context.Context, fullPath string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	data, err := os.ReadFile(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read file %s: %w", fullPath, err)
	}
	return sha256Hex(data), true, nil
}

func safeTargetFilePath(targetDir, relPath string) (string, error) {
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if filepath.IsAbs(cleanRel) || cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid relative skill file path %q", relPath)
	}
	return filepath.Join(targetDir, cleanRel), nil
}

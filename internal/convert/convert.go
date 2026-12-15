package convert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/KKogaa/rio/internal/openapi"
)

var (
	ErrNoValidSpecs = errors.New("no valid legacy rio specs found")
	ErrOutputExists = errors.New("output document already exists")
)

type OutputExistsError struct {
	Path string
}

func (e *OutputExistsError) Error() string {
	return fmt.Sprintf("output document %s already exists (use --overwrite to replace)", e.Path)
}

func (e *OutputExistsError) Unwrap() error {
	return ErrOutputExists
}

type Options struct {
	Inputs    []string
	Output    string
	Overwrite bool
}

type ConvertedEntry struct {
	Source      string `json:"source"`
	OperationID string `json:"operation_id"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Case        string `json:"case,omitempty"`
}

type SkippedEntry struct {
	Source  string `json:"source"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type Result struct {
	Output    string           `json:"output"`
	Converted []ConvertedEntry `json:"converted"`
	Skipped   []SkippedEntry   `json:"skipped"`
}

type operationKey struct {
	method string
	path   string
}

type operationGroup struct {
	method string
	path   string
	specs  []parsedSpec
}

func Convert(ctx context.Context, opts Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	outputPath := strings.TrimSpace(opts.Output)
	if outputPath == "" {
		return Result{}, errors.New("output path is required")
	}
	if len(opts.Inputs) == 0 {
		return Result{}, errors.New("at least one input file or directory is required")
	}

	result := Result{
		Output:    filepath.ToSlash(filepath.Clean(outputPath)),
		Converted: []ConvertedEntry{},
		Skipped:   []SkippedEntry{},
	}

	if err := checkOutputPath(outputPath, opts.Overwrite); err != nil {
		return result, err
	}

	files, err := collectInputFiles(ctx, opts.Inputs)
	if err != nil {
		return result, err
	}

	specs, skipped, err := parseInputFiles(ctx, files)
	if err != nil {
		return result, err
	}
	result.Skipped = skipped

	if len(specs) == 0 {
		return result, ErrNoValidSpecs
	}

	groups := groupSpecs(specs)
	converted, err := writeConvertedDocument(ctx, outputPath, groups)
	if err != nil {
		return result, err
	}
	result.Converted = converted
	return result, nil
}

func checkOutputPath(outputPath string, overwrite bool) error {
	info, err := os.Stat(outputPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat output %s: %w", outputPath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("output path %s is a directory", outputPath)
	}
	if !overwrite {
		return &OutputExistsError{Path: filepath.ToSlash(filepath.Clean(outputPath))}
	}
	return nil
}

func collectInputFiles(ctx context.Context, inputs []string) ([]string, error) {
	files := make([]string, 0)
	seen := make(map[string]bool)

	for _, rawInput := range inputs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		input := strings.TrimSpace(rawInput)
		if input == "" {
			continue
		}
		info, err := os.Stat(input)
		if err != nil {
			return nil, fmt.Errorf("stat input %s: %w", input, err)
		}
		if !info.IsDir() {
			cleaned := filepath.Clean(input)
			if !seen[cleaned] {
				seen[cleaned] = true
				files = append(files, cleaned)
			}
			continue
		}
		dirFiles, err := readDirFiles(input, seen)
		if err != nil {
			return nil, err
		}
		files = append(files, dirFiles...)
	}

	return files, nil
}

func readDirFiles(dir string, seen map[string]bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read directory %s: %w", dir, err)
	}

	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		fullPath := filepath.Clean(filepath.Join(dir, entry.Name()))
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			continue
		}
		if seen[fullPath] {
			continue
		}
		seen[fullPath] = true
		files = append(files, fullPath)
	}
	return files, nil
}

func parseInputFiles(ctx context.Context, files []string) ([]parsedSpec, []SkippedEntry, error) {
	specs := make([]parsedSpec, 0, len(files))
	skipped := make([]SkippedEntry, 0)

	for _, path := range files {
		spec, skip, err := readLegacyFile(ctx, path)
		if err != nil {
			return nil, nil, err
		}
		if skip != nil {
			skipped = append(skipped, *skip)
			continue
		}
		specs = append(specs, spec)
	}

	return specs, skipped, nil
}

func groupSpecs(specs []parsedSpec) []operationGroup {
	groups := make([]operationGroup, 0)
	indexByKey := make(map[operationKey]int)

	for _, spec := range specs {
		key := operationKey{method: spec.method, path: spec.path}
		idx, exists := indexByKey[key]
		if !exists {
			idx = len(groups)
			indexByKey[key] = idx
			groups = append(groups, operationGroup{
				method: spec.method,
				path:   spec.path,
			})
		}
		groups[idx].specs = append(groups[idx].specs, spec)
	}

	return groups
}

func writeConvertedDocument(ctx context.Context, outputPath string, groups []operationGroup) ([]ConvertedEntry, error) {
	outDir := filepath.Dir(outputPath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create output directory %s: %w", outDir, err)
	}

	tmpDir, err := os.MkdirTemp(outDir, ".rio-convert-*")
	if err != nil {
		return nil, fmt.Errorf("create temp directory in %s: %w", outDir, err)
	}
	defer func() {
		_ = os.RemoveAll(tmpDir)
	}()

	ext := filepath.Ext(outputPath)
	if ext == "" {
		ext = ".yaml"
	}
	tmpPath := filepath.Join(tmpDir, "doc"+ext)

	docOrigin := groups[0].specs[0].origin
	title := deriveTitle(outputPath)
	usedOpIDs := make(map[string]int, len(groups))
	converted := make([]ConvertedEntry, 0)

	for i, group := range groups {
		entries, err := writeOperationGroup(ctx, tmpPath, i == 0, title, docOrigin, group, usedOpIDs)
		if err != nil {
			return nil, err
		}
		converted = append(converted, entries...)
	}

	if err := os.Rename(tmpPath, outputPath); err != nil {
		return nil, fmt.Errorf("write output %s: %w", outputPath, err)
	}
	return converted, nil
}

func writeOperationGroup(
	ctx context.Context,
	docPath string,
	isFirst bool,
	title string,
	docOrigin string,
	group operationGroup,
	usedOpIDs map[string]int,
) ([]ConvertedEntry, error) {
	fallback := strings.ToLower(group.method) + "-" + slugify(group.path)
	opID := uniqueIdentifier(deriveIdentifier(group.specs[0].name, fallback), usedOpIDs)

	if len(group.specs) == 1 && len(group.specs[0].query) == 0 {
		return writeSingleSpecOperation(ctx, docPath, isFirst, title, docOrigin, opID, group.specs[0])
	}
	return writeCaseBasedOperation(ctx, docPath, isFirst, title, docOrigin, opID, group)
}

func writeSingleSpecOperation(
	ctx context.Context,
	docPath string,
	isFirst bool,
	title string,
	docOrigin string,
	opID string,
	spec parsedSpec,
) ([]ConvertedEntry, error) {
	opSpec := openapi.OperationSpec{
		OperationID: opID,
		Method:      spec.method,
		Path:        spec.path,
		Summary:     spec.name,
		Headers:     spec.headers,
		Body:        spec.body,
	}

	if err := addOrScaffold(ctx, docPath, isFirst, title, docOrigin, opSpec); err != nil {
		return nil, err
	}

	if spec.origin != docOrigin {
		err := openapi.SaveCase(ctx, docPath, opID, openapi.CaseSpec{
			Name:   "origin",
			Server: spec.origin,
		})
		if err != nil {
			return nil, fmt.Errorf("set operation server for %s: %w", opID, err)
		}
	}

	return []ConvertedEntry{
		{
			Source:      spec.source,
			OperationID: opID,
			Method:      spec.method,
			Path:        spec.path,
		},
	}, nil
}

func writeCaseBasedOperation(
	ctx context.Context,
	docPath string,
	isFirst bool,
	title string,
	docOrigin string,
	opID string,
	group operationGroup,
) ([]ConvertedEntry, error) {
	opSpec := openapi.OperationSpec{
		OperationID: opID,
		Method:      group.method,
		Path:        group.path,
		Summary:     group.specs[0].name,
	}

	if err := addOrScaffold(ctx, docPath, isFirst, title, docOrigin, opSpec); err != nil {
		return nil, err
	}

	usedCases := make(map[string]int, len(group.specs))
	entries := make([]ConvertedEntry, 0, len(group.specs))

	for _, spec := range group.specs {
		caseName := uniqueIdentifier(deriveIdentifier(spec.name, "case"), usedCases)
		hasCaseData := len(spec.query) > 0 || len(spec.headers) > 0 || spec.body != nil
		hasServerOverride := spec.origin != docOrigin
		if hasCaseData || hasServerOverride {
			caseSpec := openapi.CaseSpec{
				Name:    caseName,
				Params:  spec.query,
				Headers: spec.headers,
				Body:    spec.body,
			}
			if hasServerOverride {
				caseSpec.Server = spec.origin
			}
			if err := openapi.SaveCase(ctx, docPath, opID, caseSpec); err != nil {
				return nil, fmt.Errorf("save case %s for %s: %w", caseName, opID, err)
			}
		}
		reportedCase := ""
		if hasCaseData {
			reportedCase = caseName
		}
		entries = append(entries, ConvertedEntry{
			Source:      spec.source,
			OperationID: opID,
			Method:      spec.method,
			Path:        spec.path,
			Case:        reportedCase,
		})
	}

	return entries, nil
}

func addOrScaffold(
	ctx context.Context,
	docPath string,
	isFirst bool,
	title string,
	docOrigin string,
	opSpec openapi.OperationSpec,
) error {
	if isFirst {
		err := openapi.Scaffold(ctx, docPath, openapi.ScaffoldSpec{
			Title:     title,
			ServerURL: docOrigin,
			Operation: opSpec,
		})
		if err != nil {
			return fmt.Errorf("scaffold openapi document: %w", err)
		}
		return nil
	}
	if err := openapi.AddOperation(ctx, docPath, opSpec); err != nil {
		return fmt.Errorf("add operation %s: %w", opSpec.OperationID, err)
	}
	return nil
}

func deriveTitle(outputPath string) string {
	base := filepath.Base(outputPath)
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, openapi.CompanionSuffix) {
		base = base[:len(base)-len(openapi.CompanionSuffix)]
	} else {
		base = strings.TrimSuffix(base, filepath.Ext(base))
	}
	base = strings.TrimSpace(base)
	if base == "" || base == "." {
		return "Converted Rio Specs"
	}
	return base
}

func deriveIdentifier(name, fallback string) string {
	if s := slugify(name); s != "" {
		return s
	}
	if s := slugify(fallback); s != "" {
		return s
	}
	return "operation"
}

func slugify(raw string) string {
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func uniqueIdentifier(base string, used map[string]int) string {
	count := used[base]
	used[base] = count + 1
	if count == 0 {
		return base
	}
	limit := count + len(used) + 1
	for suffix := count + 1; suffix <= limit; suffix++ {
		candidate := fmt.Sprintf("%s-%d", base, suffix)
		if used[candidate] == 0 {
			used[candidate] = 1
			return candidate
		}
	}
	return fmt.Sprintf("%s-%d", base, limit+1)
}

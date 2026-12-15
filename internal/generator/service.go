package generator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/openapi"
)

const defaultOutputFilename = "rio-cases.rio.yaml"

type Service struct {
	runner agent.Runner
}

func NewService(runner agent.Runner) *Service {
	return &Service{runner: runner}
}

func (s *Service) Generate(ctx context.Context, req GenerateRequest) (GenerateResult, error) {
	if err := ctx.Err(); err != nil {
		return GenerateResult{}, err
	}
	if s == nil || s.runner == nil {
		return GenerateResult{}, fmt.Errorf("%w: agent runner is required", ErrInvalidRequest)
	}
	if len(req.Endpoints) == 0 {
		return GenerateResult{}, fmt.Errorf("%w: at least one endpoint is required", ErrInvalidRequest)
	}

	outputPath := resolveOutputPath(req)
	if err := ensureOutputWritable(ctx, outputPath); err != nil {
		return GenerateResult{}, err
	}

	targets, err := buildTargetOperations(ctx, req)
	if err != nil {
		return GenerateResult{}, err
	}

	prompt, err := buildGenerationPrompt(targets, req.BaseURL)
	if err != nil {
		return GenerateResult{}, err
	}

	runResult, err := s.runner.Run(ctx, prompt)
	if err != nil {
		return GenerateResult{}, fmt.Errorf("run agent harness: %w", err)
	}
	if runResult.ExitCode != 0 {
		return GenerateResult{}, fmt.Errorf("agent harness exited with status %d", runResult.ExitCode)
	}

	cases, err := extractAndValidateCases(runResult.Output, targets)
	if err != nil {
		return GenerateResult{}, err
	}

	saved, err := persistCasesAtomic(ctx, outputPath, req, targets, cases)
	if err != nil {
		return GenerateResult{}, err
	}

	return GenerateResult{
		Document: outputPath,
		Cases:    saved,
	}, nil
}

func resolveOutputPath(req GenerateRequest) string {
	if out := strings.TrimSpace(req.OutputPath); out != "" {
		return filepath.Clean(out)
	}
	if contractPath := strings.TrimSpace(req.ContractPath); contractPath != "" {
		return openapi.CompanionPath(contractPath)
	}
	for _, ep := range req.Endpoints {
		if ep.Source == contracts.SourceOpenAPI && strings.TrimSpace(ep.SourceRef) != "" {
			return openapi.CompanionPath(ep.SourceRef)
		}
	}
	return defaultOutputFilename
}

func ensureOutputWritable(ctx context.Context, path string) error {
	_, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", path, err)
	}

	owned, err := openapi.IsOwned(ctx, path)
	if err != nil || !owned {
		return &openapi.NotOwnedError{Source: filepath.ToSlash(path)}
	}
	return nil
}

func buildTargetOperations(ctx context.Context, req GenerateRequest) ([]targetOperation, error) {
	contractDoc := loadContractMetadata(ctx, req)

	targets := make([]targetOperation, 0, len(req.Endpoints))
	for i, ep := range req.Endpoints {
		method := strings.ToUpper(strings.TrimSpace(ep.Method))
		opPath := strings.TrimSpace(ep.Path)
		if method == "" || opPath == "" {
			return nil, fmt.Errorf("%w: endpoint[%d] must have non-empty method and path", ErrInvalidRequest, i)
		}
		if !strings.HasPrefix(opPath, "/") {
			opPath = "/" + opPath
		}
		target := newTargetOperation(ep, method, opPath, contractDoc)
		targets = append(targets, target)
	}
	return targets, nil
}

func newTargetOperation(ep contracts.Endpoint, method, opPath string, contractDoc *openapi.Document) targetOperation {
	reqParams := make(map[string]openapi.ParameterLocation)
	reqHeaders := make(map[string]string)

	for _, placeholder := range extractPathPlaceholders(opPath) {
		reqParams[placeholder] = openapi.ParamInPath
	}

	if contractDoc != nil {
		if docOp, ok := matchDocumentOperation(contractDoc, ep.OperationID, method, opPath); ok {
			mergeRequiredParamsFromDoc(docOp, reqParams, reqHeaders)
		}
	}

	return targetOperation{
		endpoint:        ep,
		method:          method,
		path:            opPath,
		operationID:     strings.TrimSpace(ep.OperationID),
		requiredParams:  reqParams,
		requiredHeaders: reqHeaders,
		contentType:     resolveContentType(ep.Headers, ""),
	}
}

func loadContractMetadata(ctx context.Context, req GenerateRequest) *openapi.Document {
	candidate := strings.TrimSpace(req.ContractPath)
	if candidate == "" {
		for _, ep := range req.Endpoints {
			if ep.Source == contracts.SourceOpenAPI && strings.TrimSpace(ep.SourceRef) != "" {
				candidate = ep.SourceRef
				break
			}
		}
	}
	if candidate == "" {
		return nil
	}
	doc, err := openapi.Load(ctx, candidate)
	if err != nil {
		return nil
	}
	return doc
}

func matchDocumentOperation(doc *openapi.Document, opID, method, opPath string) (openapi.Operation, bool) {
	if trimmedID := strings.TrimSpace(opID); trimmedID != "" {
		if op, err := doc.Operation(trimmedID); err == nil {
			return op, true
		}
	}
	op, err := doc.Operation(fmt.Sprintf("%s %s", method, opPath))
	if err != nil {
		return openapi.Operation{}, false
	}
	return op, true
}

func mergeRequiredParamsFromDoc(op openapi.Operation, reqParams map[string]openapi.ParameterLocation, reqHeaders map[string]string) {
	for _, p := range op.Parameters {
		if !p.Required {
			continue
		}
		if p.In == openapi.ParamInHeader {
			reqHeaders[strings.ToLower(p.Name)] = p.Name
			continue
		}
		reqParams[p.Name] = p.In
	}
}

func persistCasesAtomic(
	ctx context.Context,
	outputPath string,
	req GenerateRequest,
	targets []targetOperation,
	cases []GeneratedCase,
) ([]GeneratedCase, error) {
	dir := filepath.Dir(outputPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create output directory %s: %w", dir, err)
	}

	existingData, fileMode, existed, err := readExistingOutput(outputPath)
	if err != nil {
		return nil, err
	}

	ext := filepath.Ext(outputPath)
	if ext == "" {
		ext = ".yaml"
	}
	stageFile, err := os.CreateTemp(dir, ".rio-generate-*"+ext)
	if err != nil {
		return nil, fmt.Errorf("create staging file: %w", err)
	}
	stagePath := stageFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(stagePath)
		}
	}()

	if existed {
		if _, err := stageFile.Write(existingData); err != nil {
			_ = stageFile.Close()
			return nil, fmt.Errorf("seed staging file: %w", err)
		}
	}
	if err := stageFile.Close(); err != nil {
		return nil, fmt.Errorf("close staging file: %w", err)
	}
	if !existed {
		if err := os.Remove(stagePath); err != nil {
			return nil, fmt.Errorf("prepare staging path: %w", err)
		}
	}

	saved, err := applyCasesToDocument(ctx, stagePath, existed, req, targets, cases)
	if err != nil {
		return nil, err
	}

	if err := os.Chmod(stagePath, fileMode); err != nil {
		return nil, fmt.Errorf("chmod staged document: %w", err)
	}
	if err := os.Rename(stagePath, outputPath); err != nil {
		return nil, fmt.Errorf("replace output document %s: %w", outputPath, err)
	}
	cleanup = false
	return saved, nil
}

func readExistingOutput(path string) ([]byte, os.FileMode, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0o644, false, nil
		}
		return nil, 0, false, fmt.Errorf("stat %s: %w", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, false, fmt.Errorf("read %s: %w", path, err)
	}
	return data, info.Mode().Perm(), true, nil
}

func applyCasesToDocument(
	ctx context.Context,
	docPath string,
	existed bool,
	req GenerateRequest,
	targets []targetOperation,
	cases []GeneratedCase,
) ([]GeneratedCase, error) {
	existingOps, existingCases, err := loadExistingState(ctx, docPath, existed)
	if err != nil {
		return nil, err
	}

	targetByKey := indexTargetsByMethodPath(targets)
	orderedOps := collectReferencedTargets(cases, targetByKey)

	if err := ensureOperationsPresent(ctx, docPath, existed, req, orderedOps, existingOps); err != nil {
		return nil, err
	}

	batchUsed := make(map[string]map[string]bool)
	saved := make([]GeneratedCase, 0, len(cases))

	for _, c := range cases {
		opKey := methodPathKey(c.Method, c.Path)
		target := targetByKey[opKey]
		finalName := chooseCaseName(c.Name, req.Overwrite, existingCases[opKey], batchUsed[opKey])
		if batchUsed[opKey] == nil {
			batchUsed[opKey] = make(map[string]bool)
		}
		batchUsed[opKey][finalName] = true
		if existingCases[opKey] == nil {
			existingCases[opKey] = make(map[string]bool)
		}
		existingCases[opKey][finalName] = true

		headers := ensureExampleCarrier(c.Params, c.Headers, c.Body)
		serverURL := effectiveServerURL(req.BaseURL, target.endpoint.BaseURL)

		caseSpec := openapi.CaseSpec{
			Name:      finalName,
			Server:    serverURL,
			Params:    c.Params,
			Headers:   headers,
			Body:      c.Body,
			Overwrite: req.Overwrite,
		}
		saveSelector := fmt.Sprintf("%s %s", c.Method, c.Path)
		if err := openapi.SaveCase(ctx, docPath, saveSelector, caseSpec); err != nil {
			return nil, fmt.Errorf("save case %q for %s: %w", finalName, c.Operation, err)
		}

		c.Name = finalName
		c.Headers = headers
		saved = append(saved, c)
	}

	return saved, nil
}

func loadExistingState(ctx context.Context, docPath string, existed bool) (map[string]bool, map[string]map[string]bool, error) {
	ops := make(map[string]bool)
	cases := make(map[string]map[string]bool)
	if !existed {
		return ops, cases, nil
	}

	doc, err := openapi.Load(ctx, docPath)
	if err != nil {
		return nil, nil, fmt.Errorf("load existing rio document: %w", err)
	}
	for _, op := range doc.Operations() {
		key := methodPathKey(op.Method, op.Path)
		ops[key] = true
		cases[key] = stringSet(op.Examples)
	}
	return ops, cases, nil
}

func stringSet(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, item := range items {
		set[item] = true
	}
	return set
}

func indexTargetsByMethodPath(targets []targetOperation) map[string]targetOperation {
	out := make(map[string]targetOperation, len(targets))
	for _, t := range targets {
		out[methodPathKey(t.method, t.path)] = t
	}
	return out
}

func collectReferencedTargets(cases []GeneratedCase, targetByKey map[string]targetOperation) []targetOperation {
	seen := make(map[string]bool, len(cases))
	ordered := make([]targetOperation, 0, len(cases))
	for _, c := range cases {
		key := methodPathKey(c.Method, c.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		ordered = append(ordered, targetByKey[key])
	}
	return ordered
}

func ensureOperationsPresent(
	ctx context.Context,
	docPath string,
	existed bool,
	req GenerateRequest,
	orderedOps []targetOperation,
	existingOps map[string]bool,
) error {
	docCreated := existed
	for _, t := range orderedOps {
		key := methodPathKey(t.method, t.path)
		if existingOps[key] {
			continue
		}
		opSpec := openapi.OperationSpec{
			OperationID: t.operationID,
			Method:      t.method,
			Path:        t.path,
			Summary:     t.endpoint.Summary,
		}
		if !docCreated {
			title := strings.TrimSpace(req.Title)
			if title == "" {
				title = deriveTitle(req)
			}
			scaffoldSpec := openapi.ScaffoldSpec{
				Title:     title,
				ServerURL: effectiveServerURL(req.BaseURL, t.endpoint.BaseURL),
				Operation: opSpec,
			}
			if err := openapi.Scaffold(ctx, docPath, scaffoldSpec); err != nil {
				return fmt.Errorf("scaffold rio document: %w", err)
			}
			docCreated = true
			existingOps[key] = true
			continue
		}
		if err := openapi.AddOperation(ctx, docPath, opSpec); err != nil {
			return fmt.Errorf("add operation %s: %w", t.selector(), err)
		}
		existingOps[key] = true
	}
	return nil
}

func deriveTitle(req GenerateRequest) string {
	if contractPath := strings.TrimSpace(req.ContractPath); contractPath != "" {
		base := filepath.Base(contractPath)
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		if stem != "" {
			return stem + " test cases"
		}
	}
	return "Rio Generated Test Cases"
}

func effectiveServerURL(reqBaseURL, epBaseURL string) string {
	if trimmed := strings.TrimSpace(reqBaseURL); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(epBaseURL)
}

func chooseCaseName(desired string, overwrite bool, existing, batchUsed map[string]bool) string {
	if !batchUsed[desired] && (overwrite || !existing[desired]) {
		return desired
	}
	maxSuffix := len(existing) + len(batchUsed) + 2
	for suffix := 2; suffix <= maxSuffix; suffix++ {
		candidate := fmt.Sprintf("%s-%d", desired, suffix)
		if !batchUsed[candidate] && (overwrite || !existing[candidate]) {
			return candidate
		}
	}
	return fmt.Sprintf("%s-%d", desired, maxSuffix+1)
}

func ensureExampleCarrier(params, headers map[string]string, body any) map[string]string {
	if len(params) > 0 || len(headers) > 0 || body != nil {
		if len(headers) == 0 {
			return nil
		}
		return maps.Clone(headers)
	}
	return map[string]string{"Accept": "*/*"}
}

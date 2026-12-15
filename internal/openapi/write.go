package openapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
	"gopkg.in/yaml.v3"
)

type OperationSpec struct {
	OperationID string
	Method      string
	Path        string
	Summary     string
	Headers     map[string]string
	Body        any
}

type ScaffoldSpec struct {
	Title     string
	ServerURL string
	Operation OperationSpec
}

type CaseSpec struct {
	Name      string
	Server    string
	Params    map[string]string
	Headers   map[string]string
	Body      any
	Overwrite bool
}

func Scaffold(ctx context.Context, path string, spec ScaffoldSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	methodLower, opPath, err := normalizeOperationSpec(spec.Operation)
	if err != nil {
		return err
	}
	if err := ensurePathWritableByRio(path); err != nil {
		return err
	}

	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = "Untitled API"
	}

	doc := map[string]any{
		"openapi":   DefaultOpenAPIVersion,
		OwnedMarker: true,
		"info": map[string]any{
			"title":   title,
			"version": "1.0.0",
		},
		"paths": map[string]any{
			opPath: map[string]any{
				methodLower: buildOperationMap(spec.Operation),
			},
		},
	}

	if serverURL := strings.TrimSpace(spec.ServerURL); serverURL != "" {
		doc["servers"] = []any{
			map[string]any{"url": normalizeServerURL(serverURL)},
		}
	}

	return writeDocumentAtomic(path, doc)
}

func AddOperation(ctx context.Context, path string, op OperationSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	methodLower, opPath, err := normalizeOperationSpec(op)
	if err != nil {
		return err
	}

	doc, err := readOwnedDoc(path)
	if err != nil {
		return err
	}

	paths := ensureMap(doc, "paths")
	pathItem := ensureMap(paths, opPath)
	if _, exists := pathItem[methodLower]; exists {
		return &OperationExistsError{
			Method: strings.ToUpper(methodLower),
			Path:   opPath,
			Source: filepath.ToSlash(path),
		}
	}

	pathItem[methodLower] = buildOperationMap(op)
	return writeDocumentAtomic(path, doc)
}

func SaveCase(ctx context.Context, path string, selector string, c CaseSpec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	trimmedSelector := strings.TrimSpace(selector)
	if trimmedSelector == "" {
		return &OperationNotFoundError{Selector: selector, Source: filepath.ToSlash(path)}
	}
	caseName := strings.TrimSpace(c.Name)
	if caseName == "" {
		return errors.New("case name is required")
	}

	doc, err := readOwnedDoc(path)
	if err != nil {
		return err
	}

	opPath, opMap, found := findOperationMap(doc, trimmedSelector)
	if !found {
		return &OperationNotFoundError{Selector: selector, Source: filepath.ToSlash(path)}
	}

	if operationHasCase(opMap, caseName) {
		if !c.Overwrite {
			return &CaseExistsError{Operation: trimmedSelector, Case: caseName}
		}
		removeCaseFromOperation(opMap, caseName)
	}

	if server := strings.TrimSpace(c.Server); server != "" {
		applyCaseServer(opMap, server)
	}

	mediaType, headers := splitContentTypeHeader(c.Headers, c.Body != nil)
	applyCaseParams(opMap, opPath, caseName, c.Params)
	applyCaseHeaders(opMap, caseName, headers)
	if c.Body != nil {
		applyCaseBody(opMap, caseName, mediaType, c.Body)
	}

	return writeDocumentAtomic(path, doc)
}

func ensurePathWritableByRio(path string) error {
	existing, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read %s: %w", path, err)
	}
	owned, err := IsOwnedBytes(existing, filepath.ToSlash(path))
	if err != nil || !owned {
		return &NotOwnedError{Source: filepath.ToSlash(path)}
	}
	return nil
}

func readOwnedDoc(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	source := filepath.ToSlash(path)
	raw, err := contracts.DecodeSpecBytes(data, source)
	if err != nil {
		if errors.Is(err, contracts.ErrNotContract) {
			return nil, &NotOpenAPIError{Source: source, Err: err}
		}
		return nil, err
	}
	if !isOwnedDoc(raw.Doc) {
		return nil, &NotOwnedError{Source: source}
	}
	if raw.Version != contracts.SpecVersionOpenAPI3 {
		return nil, &contracts.ParseError{Source: source, Message: "only OpenAPI 3.x documents can be updated"}
	}
	return raw.Doc, nil
}

func normalizeOperationSpec(op OperationSpec) (string, string, error) {
	methodLower := strings.ToLower(strings.TrimSpace(op.Method))
	if !slices.Contains(httpMethods, methodLower) {
		return "", "", fmt.Errorf("unsupported HTTP method %q", op.Method)
	}
	opPath := strings.TrimSpace(op.Path)
	if opPath == "" {
		return "", "", errors.New("operation path is required")
	}
	if !strings.HasPrefix(opPath, "/") {
		opPath = "/" + opPath
	}
	return methodLower, opPath, nil
}

func buildOperationMap(op OperationSpec) map[string]any {
	opMap := map[string]any{
		"responses": map[string]any{
			"200": map[string]any{
				"description": "OK",
			},
		},
	}
	if id := strings.TrimSpace(op.OperationID); id != "" {
		opMap["operationId"] = id
	}
	if summary := strings.TrimSpace(op.Summary); summary != "" {
		opMap["summary"] = summary
	}

	mediaType, headers := splitContentTypeHeader(op.Headers, op.Body != nil)
	if len(headers) > 0 {
		params := make([]any, 0, len(headers))
		for _, name := range slices.Sorted(maps.Keys(headers)) {
			params = append(params, map[string]any{
				"name":    name,
				"in":      string(ParamInHeader),
				"schema":  map[string]any{"type": "string"},
				"example": headers[name],
			})
		}
		opMap["parameters"] = params
	}

	if op.Body != nil {
		if mediaType == "" {
			mediaType = "application/json"
		}
		opMap["requestBody"] = map[string]any{
			"content": map[string]any{
				mediaType: map[string]any{
					"example": op.Body,
				},
			},
		}
	}

	return opMap
}

func splitContentTypeHeader(headers map[string]string, hasBody bool) (string, map[string]string) {
	if len(headers) == 0 {
		return "", nil
	}
	var mediaType string
	out := make(map[string]string, len(headers))
	for _, k := range slices.Sorted(maps.Keys(headers)) {
		if hasBody && strings.EqualFold(k, "Content-Type") {
			mediaType = strings.TrimSpace(headers[k])
			continue
		}
		out[k] = headers[k]
	}
	return mediaType, out
}

func findOperationMap(doc map[string]any, selector string) (string, map[string]any, bool) {
	paths, ok := doc["paths"].(map[string]any)
	if !ok || len(paths) == 0 {
		return "", nil, false
	}
	if opPath, opMap, found := findOperationMapByID(paths, selector); found {
		return opPath, opMap, true
	}
	return findOperationMapByMethodPath(paths, selector)
}

func findOperationMapByID(paths map[string]any, id string) (string, map[string]any, bool) {
	for _, pathKey := range sortedKeys(paths) {
		item, ok := paths[pathKey].(map[string]any)
		if !ok {
			continue
		}
		if opMap, found := findMethodInPathItemByID(item, id); found {
			return pathKey, opMap, true
		}
	}
	return "", nil, false
}

func findMethodInPathItemByID(item map[string]any, id string) (map[string]any, bool) {
	for _, method := range httpMethods {
		opMap, ok := item[method].(map[string]any)
		if !ok {
			continue
		}
		if strings.TrimSpace(stringVal(opMap["operationId"])) == id {
			return opMap, true
		}
	}
	return nil, false
}

func findOperationMapByMethodPath(paths map[string]any, selector string) (string, map[string]any, bool) {
	parts := strings.Fields(selector)
	if len(parts) != 2 {
		return "", nil, false
	}
	methodLower := strings.ToLower(parts[0])
	pathKey := parts[1]
	item, ok := paths[pathKey].(map[string]any)
	if !ok {
		return "", nil, false
	}
	opMap, ok := item[methodLower].(map[string]any)
	if !ok {
		return "", nil, false
	}
	return pathKey, opMap, true
}

func operationHasCase(opMap map[string]any, caseName string) bool {
	return paramsHaveCase(opMap["parameters"], caseName) || bodyHasCase(opMap["requestBody"], caseName)
}

func paramsHaveCase(raw any, caseName string) bool {
	list, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, entry := range list {
		param, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if hasNamedExample(param, caseName) {
			return true
		}
	}
	return false
}

func bodyHasCase(raw any, caseName string) bool {
	reqBody, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	content, ok := reqBody["content"].(map[string]any)
	if !ok {
		return false
	}
	for _, mediaRaw := range content {
		mediaObj, ok := mediaRaw.(map[string]any)
		if !ok {
			continue
		}
		if hasNamedExample(mediaObj, caseName) {
			return true
		}
	}
	return false
}

func hasNamedExample(container map[string]any, caseName string) bool {
	examples, ok := container["examples"].(map[string]any)
	if !ok {
		return false
	}
	_, exists := examples[caseName]
	return exists
}

func removeCaseFromOperation(opMap map[string]any, caseName string) {
	removeCaseFromParams(opMap["parameters"], caseName)
	removeCaseFromBody(opMap["requestBody"], caseName)
}

func removeCaseFromParams(raw any, caseName string) {
	list, ok := raw.([]any)
	if !ok {
		return
	}
	for _, entry := range list {
		if param, ok := entry.(map[string]any); ok {
			deleteNamedExample(param, caseName)
		}
	}
}

func removeCaseFromBody(raw any, caseName string) {
	reqBody, ok := raw.(map[string]any)
	if !ok {
		return
	}
	content, ok := reqBody["content"].(map[string]any)
	if !ok {
		return
	}
	for _, mediaRaw := range content {
		if mediaObj, ok := mediaRaw.(map[string]any); ok {
			deleteNamedExample(mediaObj, caseName)
		}
	}
}

func deleteNamedExample(container map[string]any, caseName string) {
	examples, ok := container["examples"].(map[string]any)
	if !ok {
		return
	}
	delete(examples, caseName)
	if len(examples) == 0 {
		delete(container, "examples")
	}
}

func applyCaseServer(opMap map[string]any, server string) {
	normalized := normalizeServerURL(server)
	updated := []any{map[string]any{"url": normalized}}

	existing, _ := opMap["servers"].([]any)
	for _, entry := range existing {
		srv, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if normalizeServerURL(strings.TrimSpace(stringVal(srv["url"]))) == normalized {
			continue
		}
		updated = append(updated, srv)
	}
	opMap["servers"] = updated
}

func applyCaseParams(opMap map[string]any, opPath, caseName string, params map[string]string) {
	if len(params) == 0 {
		return
	}
	placeholders := extractPathPlaceholders(opPath)
	list := sliceOfAny(opMap["parameters"])

	for _, name := range slices.Sorted(maps.Keys(params)) {
		param, found := findParamByName(list, name)
		if !found {
			loc := ParamInQuery
			required := false
			if slices.Contains(placeholders, name) {
				loc = ParamInPath
				required = true
			}
			param = newParamMap(name, loc, required)
			list = append(list, param)
		}
		setNamedExample(param, caseName, params[name])
	}
	opMap["parameters"] = list
}

func applyCaseHeaders(opMap map[string]any, caseName string, headers map[string]string) {
	if len(headers) == 0 {
		return
	}
	list := sliceOfAny(opMap["parameters"])

	for _, name := range slices.Sorted(maps.Keys(headers)) {
		param, found := findHeaderParam(list, name)
		if !found {
			param = newParamMap(name, ParamInHeader, false)
			list = append(list, param)
		}
		setNamedExample(param, caseName, headers[name])
	}
	opMap["parameters"] = list
}

func applyCaseBody(opMap map[string]any, caseName, mediaType string, body any) {
	reqBody := ensureMap(opMap, "requestBody")
	content := ensureMap(reqBody, "content")

	if mediaType == "" {
		if len(content) > 0 {
			mediaType = pickMediaType(content)
		} else {
			mediaType = "application/json"
		}
	}

	mediaObj := ensureMap(content, mediaType)
	setNamedExample(mediaObj, caseName, body)
}

func findParamByName(list []any, name string) (map[string]any, bool) {
	for _, entry := range list {
		param, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if stringVal(param["name"]) == name && !strings.EqualFold(stringVal(param["in"]), string(ParamInHeader)) {
			return param, true
		}
	}
	return nil, false
}

func findHeaderParam(list []any, name string) (map[string]any, bool) {
	for _, entry := range list {
		param, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if strings.EqualFold(stringVal(param["in"]), string(ParamInHeader)) && strings.EqualFold(stringVal(param["name"]), name) {
			return param, true
		}
	}
	return nil, false
}

func newParamMap(name string, loc ParameterLocation, required bool) map[string]any {
	param := map[string]any{
		"name":   name,
		"in":     string(loc),
		"schema": map[string]any{"type": "string"},
	}
	if required {
		param["required"] = true
	}
	return param
}

func setNamedExample(container map[string]any, caseName string, value any) {
	examples := ensureMap(container, "examples")
	examples[caseName] = map[string]any{"value": value}
}

func ensureMap(parent map[string]any, key string) map[string]any {
	if existing, ok := parent[key].(map[string]any); ok && existing != nil {
		return existing
	}
	created := make(map[string]any)
	parent[key] = created
	return created
}

func sliceOfAny(raw any) []any {
	if list, ok := raw.([]any); ok {
		return list
	}
	return make([]any, 0)
}

func writeDocumentAtomic(path string, doc map[string]any) error {
	data, err := encodeDocument(path, doc)
	if err != nil {
		return err
	}
	return atomicWriteFile(path, data)
}

func encodeDocument(path string, doc map[string]any) ([]byte, error) {
	if strings.EqualFold(filepath.Ext(path), ".json") {
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("encode json: %w", err)
		}
		return append(data, '\n'), nil
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("encode yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close yaml encoder: %w", err)
	}
	return buf.Bytes(), nil
}

func atomicWriteFile(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".rio-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	cleanup = false
	return nil
}

package openapi

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
)

var httpMethods = []string{"get", "post", "put", "patch", "delete", "head", "options", "trace"}

func Load(ctx context.Context, path string) (*Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return LoadBytes(data, filepath.ToSlash(path))
}

func LoadBytes(data []byte, source string) (*Document, error) {
	raw, err := contracts.DecodeSpecBytes(data, source)
	if err != nil {
		if errors.Is(err, contracts.ErrNotContract) {
			return nil, &NotOpenAPIError{Source: source, Err: err}
		}
		return nil, err
	}

	l := &docLoader{
		raw:      raw,
		servers:  extractDocServers(raw.Doc, raw.Version),
		consumes: stringSlice(raw.Doc["consumes"]),
	}

	ops, err := l.parsePaths()
	if err != nil {
		return nil, err
	}

	return &Document{
		Source:     source,
		Version:    raw.Version,
		Servers:    l.servers,
		operations: ops,
	}, nil
}

type docLoader struct {
	raw      contracts.RawDocument
	servers  []string
	consumes []string
}

func (l *docLoader) parsePaths() ([]Operation, error) {
	pathsRaw, hasPaths := l.raw.Doc["paths"]
	if !hasPaths || pathsRaw == nil {
		return []Operation{}, nil
	}
	pathsMap, ok := pathsRaw.(map[string]any)
	if !ok {
		return nil, &contracts.ParseError{Source: l.raw.Source, Message: "paths must be an object"}
	}

	ops := make([]Operation, 0)
	for _, pathKey := range sortedKeys(pathsMap) {
		item, err := l.raw.ResolveRef(pathsMap[pathKey])
		if err != nil {
			return nil, &contracts.ParseError{Source: l.raw.Source, Message: fmt.Sprintf("path %s", pathKey), Err: err}
		}
		if item == nil {
			continue
		}
		pathOps, err := l.parsePathItem(pathKey, item)
		if err != nil {
			return nil, err
		}
		ops = append(ops, pathOps...)
	}
	return ops, nil
}

func (l *docLoader) parsePathItem(pathKey string, item map[string]any) ([]Operation, error) {
	pathParams := l.extractParamMaps(item["parameters"])
	pathServers := l.servers
	if l.raw.Version == contracts.SpecVersionOpenAPI3 {
		if itemServers := extractOpenAPI3Servers(item["servers"]); len(itemServers) > 0 {
			pathServers = itemServers
		}
	}

	ops := make([]Operation, 0)
	for _, method := range httpMethods {
		opRaw, exists := item[method]
		if !exists || opRaw == nil {
			continue
		}
		opMap, ok := opRaw.(map[string]any)
		if !ok {
			return nil, &contracts.ParseError{
				Source:  l.raw.Source,
				Message: fmt.Sprintf("operation %s %s must be an object", strings.ToUpper(method), pathKey),
			}
		}
		ops = append(ops, l.buildOperation(method, pathKey, pathServers, pathParams, opMap))
	}
	return ops, nil
}

func (l *docLoader) buildOperation(
	method, pathKey string,
	pathServers []string,
	pathParams []map[string]any,
	opMap map[string]any,
) Operation {
	opParams := l.extractParamMaps(opMap["parameters"])
	merged := mergeParamMaps(pathParams, opParams)

	params, bodyParam, formParams := l.classifyParams(merged)
	servers := l.resolveOperationServers(pathServers, opMap)

	summary := strings.TrimSpace(stringVal(opMap["summary"]))
	if summary == "" {
		summary = strings.TrimSpace(stringVal(opMap["description"]))
	}

	op := Operation{
		OperationID: strings.TrimSpace(stringVal(opMap["operationId"])),
		Method:      strings.ToUpper(method),
		Path:        pathKey,
		Summary:     summary,
		Servers:     servers,
		Parameters:  params,
		formParams:  formParams,
	}

	l.populateBody(&op, opMap, bodyParam)
	op.Examples = collectExampleNames(op.Parameters, op.bodyNamed)
	return op
}

func (l *docLoader) resolveOperationServers(pathServers []string, opMap map[string]any) []string {
	if l.raw.Version == contracts.SpecVersionOpenAPI3 {
		if opServers := extractOpenAPI3Servers(opMap["servers"]); len(opServers) > 0 {
			return opServers
		}
		return slices.Clone(pathServers)
	}
	if opSchemes := stringSlice(opMap["schemes"]); len(opSchemes) > 0 {
		if servers := extractSwagger2Servers(l.raw.Doc, opSchemes); len(servers) > 0 {
			return servers
		}
	}
	return slices.Clone(pathServers)
}

func (l *docLoader) classifyParams(merged []map[string]any) ([]Parameter, map[string]any, []formParam) {
	params := make([]Parameter, 0, len(merged))
	var bodyParam map[string]any
	var formParams []formParam

	for _, rawParam := range merged {
		name := stringVal(rawParam["name"])
		if name == "" {
			continue
		}
		switch strings.ToLower(stringVal(rawParam["in"])) {
		case "path":
			params = append(params, l.buildParameter(name, ParamInPath, true, rawParam))
		case "query":
			params = append(params, l.buildParameter(name, ParamInQuery, boolVal(rawParam["required"]), rawParam))
		case "header":
			params = append(params, l.buildParameter(name, ParamInHeader, boolVal(rawParam["required"]), rawParam))
		case "cookie":
			params = append(params, l.buildParameter(name, ParamInCookie, boolVal(rawParam["required"]), rawParam))
		case "body":
			bodyParam = rawParam
		case "formdata":
			ex, hasEx := l.extractParamDefaultExample(rawParam, nil)
			formParams = append(formParams, formParam{name: name, example: ex, hasExample: hasEx})
		}
	}
	return params, bodyParam, formParams
}

func (l *docLoader) buildParameter(name string, loc ParameterLocation, required bool, rawParam map[string]any) Parameter {
	named := l.extractNamedExamples(rawParam["examples"])
	ex, hasEx := l.extractParamDefaultExample(rawParam, named)
	return Parameter{
		Name:          name,
		In:            loc,
		Required:      required,
		Example:       ex,
		HasExample:    hasEx,
		NamedExamples: named,
	}
}

func (l *docLoader) extractParamDefaultExample(rawParam map[string]any, named map[string]any) (any, bool) {
	if ex, ok := rawParam["example"]; ok && ex != nil {
		return ex, true
	}
	if ex, ok := firstSortedExample(named); ok {
		return ex, true
	}
	if def, ok := rawParam["default"]; ok && def != nil {
		return def, true
	}
	return l.extractSchemaExample(rawParam["schema"])
}

func (l *docLoader) extractSchemaExample(rawSchema any) (any, bool) {
	if rawSchema == nil {
		return nil, false
	}
	schema, err := l.raw.ResolveRef(rawSchema)
	if err != nil || schema == nil {
		return nil, false
	}
	if ex, ok := schema["example"]; ok && ex != nil {
		return ex, true
	}
	if examples, ok := schema["examples"].([]any); ok && len(examples) > 0 && examples[0] != nil {
		return examples[0], true
	}
	if def, ok := schema["default"]; ok && def != nil {
		return def, true
	}
	return nil, false
}

func (l *docLoader) populateBody(op *Operation, opMap, bodyParam map[string]any) {
	if l.raw.Version == contracts.SpecVersionOpenAPI3 {
		l.populateOpenAPI3Body(op, opMap)
		return
	}
	l.populateSwagger2Body(op, opMap, bodyParam)
}

func (l *docLoader) populateOpenAPI3Body(op *Operation, opMap map[string]any) {
	reqBody, err := l.raw.ResolveRef(opMap["requestBody"])
	if err != nil || reqBody == nil {
		return
	}
	content, ok := reqBody["content"].(map[string]any)
	if !ok || len(content) == 0 {
		return
	}

	mediaType := pickMediaType(content)
	op.bodyContentType = mediaType
	mediaObj, ok := content[mediaType].(map[string]any)
	if !ok {
		return
	}

	op.bodyNamed = l.extractNamedExamples(mediaObj["examples"])
	if ex, ok := mediaObj["example"]; ok && ex != nil {
		op.bodyExample = ex
		op.hasBodyExample = true
	} else if ex, ok := firstSortedExample(op.bodyNamed); ok {
		op.bodyExample = ex
		op.hasBodyExample = true
	}

	if schema, ok := mediaObj["schema"]; ok && schema != nil {
		op.bodySynthesized = l.raw.SynthesizeSchema(schema)
		op.hasBodySchema = op.bodySynthesized != nil
	}
}

func (l *docLoader) populateSwagger2Body(op *Operation, opMap, bodyParam map[string]any) {
	consumes := stringSlice(opMap["consumes"])
	if len(consumes) == 0 {
		consumes = l.consumes
	}

	if bodyParam != nil {
		op.bodyContentType = pickConsumes(consumes, "application/json")
		op.bodyNamed = l.extractNamedExamples(bodyParam["examples"])
		if ex, ok := bodyParam["example"]; ok && ex != nil {
			op.bodyExample = ex
			op.hasBodyExample = true
		} else if ex, ok := firstSortedExample(op.bodyNamed); ok {
			op.bodyExample = ex
			op.hasBodyExample = true
		}
		if schema, ok := bodyParam["schema"]; ok && schema != nil {
			op.bodySynthesized = l.raw.SynthesizeSchema(schema)
			op.hasBodySchema = op.bodySynthesized != nil
		}
		return
	}

	if len(op.formParams) > 0 {
		op.bodyContentType = pickConsumes(consumes, "application/x-www-form-urlencoded")
	}
}

func (l *docLoader) extractNamedExamples(raw any) map[string]any {
	examples, ok := raw.(map[string]any)
	if !ok || len(examples) == 0 {
		return nil
	}
	named := make(map[string]any, len(examples))
	for _, key := range sortedKeys(examples) {
		exMap, err := l.raw.ResolveRef(examples[key])
		if err != nil || exMap == nil {
			continue
		}
		if val, ok := exMap["value"]; ok && val != nil {
			named[key] = val
		}
	}
	if len(named) == 0 {
		return nil
	}
	return named
}

func (l *docLoader) extractParamMaps(raw any) []map[string]any {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		param, err := l.raw.ResolveRef(entry)
		if err != nil || param == nil {
			continue
		}
		out = append(out, param)
	}
	return out
}

func mergeParamMaps(pathParams, opParams []map[string]any) []map[string]any {
	combined := slices.Concat(pathParams, opParams)
	merged := make([]map[string]any, 0, len(combined))
	index := make(map[string]int, len(combined))
	for _, param := range combined {
		key := paramKey(param)
		if pos, exists := index[key]; exists {
			merged[pos] = param
			continue
		}
		index[key] = len(merged)
		merged = append(merged, param)
	}
	return merged
}

func paramKey(param map[string]any) string {
	return strings.ToLower(stringVal(param["in"])) + ":" + stringVal(param["name"])
}

func extractDocServers(doc map[string]any, version contracts.SpecVersion) []string {
	switch version {
	case contracts.SpecVersionOpenAPI3:
		return extractOpenAPI3Servers(doc["servers"])
	case contracts.SpecVersionSwagger2:
		return extractSwagger2Servers(doc, stringSlice(doc["schemes"]))
	default:
		return nil
	}
}

func extractOpenAPI3Servers(raw any) []string {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	servers := make([]string, 0, len(list))
	for _, item := range list {
		srv, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rawURL := strings.TrimSpace(stringVal(srv["url"]))
		if rawURL == "" {
			continue
		}
		expanded := expandServerVariables(rawURL, srv["variables"])
		servers = append(servers, normalizeServerURL(expanded))
	}
	return servers
}

func expandServerVariables(rawURL string, varsRaw any) string {
	vars, ok := varsRaw.(map[string]any)
	if !ok || len(vars) == 0 {
		return rawURL
	}
	result := rawURL
	for _, name := range sortedKeys(vars) {
		varObj, ok := vars[name].(map[string]any)
		if !ok {
			continue
		}
		if def := stringVal(varObj["default"]); def != "" {
			result = strings.ReplaceAll(result, "{"+name+"}", def)
		}
	}
	return result
}

func extractSwagger2Servers(doc map[string]any, schemes []string) []string {
	host := strings.TrimSpace(stringVal(doc["host"]))
	basePath := strings.TrimSpace(stringVal(doc["basePath"]))
	if host == "" {
		if basePath == "" {
			return nil
		}
		return []string{normalizeServerURL(basePath)}
	}

	if len(schemes) == 0 {
		schemes = []string{"https"}
	}
	trimmedBase := trimBasePath(basePath)
	servers := make([]string, 0, len(schemes))
	for _, scheme := range schemes {
		servers = append(servers, fmt.Sprintf("%s://%s%s", scheme, host, trimmedBase))
	}
	return servers
}

func normalizeServerURL(raw string) string {
	if raw == "/" {
		return "/"
	}
	return strings.TrimRight(raw, "/")
}

func trimBasePath(raw string) string {
	if raw == "" || raw == "/" {
		return ""
	}
	return strings.TrimRight(raw, "/")
}

func collectExampleNames(params []Parameter, bodyNamed map[string]any) []string {
	seen := make(map[string]struct{})
	for _, p := range params {
		addMapKeys(seen, p.NamedExamples)
	}
	addMapKeys(seen, bodyNamed)
	if len(seen) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(seen))
}

func addMapKeys(dst map[string]struct{}, src map[string]any) {
	for k := range src {
		dst[k] = struct{}{}
	}
}

func firstSortedExample(named map[string]any) (any, bool) {
	if len(named) == 0 {
		return nil, false
	}
	keys := sortedKeys(named)
	return named[keys[0]], true
}

func pickMediaType(content map[string]any) string {
	keys := sortedKeys(content)
	if slices.Contains(keys, "application/json") {
		return "application/json"
	}
	for _, k := range keys {
		if strings.Contains(strings.ToLower(k), "json") {
			return k
		}
	}
	return keys[0]
}

func pickConsumes(consumes []string, fallback string) string {
	if len(consumes) == 0 {
		return fallback
	}
	if slices.Contains(consumes, "application/json") {
		return "application/json"
	}
	return consumes[0]
}

func sortedKeys(m map[string]any) []string {
	return slices.Sorted(maps.Keys(m))
}

func stringVal(raw any) string {
	s, _ := raw.(string)
	return s
}

func boolVal(raw any) bool {
	b, _ := raw.(bool)
	return b
}

func stringSlice(raw any) []string {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

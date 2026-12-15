package contracts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const maxSchemaDepth = 8

var (
	ErrNotContract = errors.New("not an openapi or swagger contract")

	httpMethods = []string{"get", "post", "put", "patch", "delete", "head", "options", "trace"}
)

type ParseError struct {
	Source  string
	Message string
	Err     error
}

func (e *ParseError) Error() string {
	prefix := "parse contract"
	if e.Source != "" {
		prefix = fmt.Sprintf("parse contract %s", e.Source)
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", prefix, e.Message, e.Err)
	}
	return fmt.Sprintf("%s: %s", prefix, e.Message)
}

func (e *ParseError) Unwrap() error {
	return e.Err
}

type specVersion int

const (
	specUnknown specVersion = iota
	specOpenAPI3
	specSwagger2
)

type specParser struct {
	doc        map[string]any
	source     string
	version    specVersion
	baseURL    string
	consumes   []string
	activeRefs map[string]bool
}

type SpecVersion string

const (
	SpecVersionOpenAPI3 SpecVersion = "openapi3"
	SpecVersionSwagger2 SpecVersion = "swagger2"
)

type RawDocument struct {
	Version SpecVersion
	Source  string
	Doc     map[string]any
}

func DecodeSpecBytes(data []byte, source string) (RawDocument, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return RawDocument{}, ErrNotContract
	}

	doc, err := decodeDocument(trimmed, source)
	if err != nil {
		return RawDocument{}, err
	}

	version, err := detectSpecVersion(doc, source)
	if err != nil {
		return RawDocument{}, err
	}

	return RawDocument{
		Version: specVersionToExported(version),
		Source:  source,
		Doc:     doc,
	}, nil
}

func (d RawDocument) ResolveRef(raw any) (map[string]any, error) {
	p := &specParser{
		doc:        d.Doc,
		source:     d.Source,
		activeRefs: make(map[string]bool),
	}
	return p.resolveMap(raw)
}

func (d RawDocument) SynthesizeSchema(raw any) any {
	p := &specParser{
		doc:        d.Doc,
		source:     d.Source,
		activeRefs: make(map[string]bool),
	}
	return p.synthesizeSchema(raw, 0)
}

func FormatScalar(val any) string {
	return formatScalar(val)
}

func specVersionToExported(v specVersion) SpecVersion {
	switch v {
	case specOpenAPI3:
		return SpecVersionOpenAPI3
	case specSwagger2:
		return SpecVersionSwagger2
	default:
		return ""
	}
}

func specVersionFromExported(v SpecVersion) specVersion {
	switch v {
	case SpecVersionOpenAPI3:
		return specOpenAPI3
	case SpecVersionSwagger2:
		return specSwagger2
	default:
		return specUnknown
	}
}

func ParseSpecBytes(data []byte, source string) ([]Endpoint, error) {
	raw, err := DecodeSpecBytes(data, source)
	if err != nil {
		return nil, err
	}
	doc := raw.Doc
	version := specVersionFromExported(raw.Version)

	pathsRaw, hasPaths := doc["paths"]
	if !hasPaths || pathsRaw == nil {
		return []Endpoint{}, nil
	}
	pathsMap, ok := pathsRaw.(map[string]any)
	if !ok {
		return nil, &ParseError{Source: source, Message: "paths must be an object"}
	}

	p := &specParser{
		doc:        doc,
		source:     source,
		version:    version,
		baseURL:    extractBaseURL(doc, version),
		consumes:   stringSlice(doc["consumes"]),
		activeRefs: make(map[string]bool),
	}

	return p.parsePaths(pathsMap)
}

func decodeDocument(trimmed []byte, source string) (map[string]any, error) {
	var raw any
	var err error
	if trimmed[0] == '{' || trimmed[0] == '[' {
		err = json.Unmarshal(trimmed, &raw)
	} else {
		err = yaml.Unmarshal(trimmed, &raw)
	}
	if err != nil {
		if looksLikeContract(trimmed, source) {
			return nil, &ParseError{Source: source, Message: "invalid syntax", Err: err}
		}
		return nil, ErrNotContract
	}

	doc, ok := raw.(map[string]any)
	if !ok {
		return nil, ErrNotContract
	}
	return doc, nil
}

func looksLikeContract(data []byte, source string) bool {
	base := strings.ToLower(filepath.Base(source))
	if strings.Contains(base, "openapi") || strings.Contains(base, "swagger") {
		return true
	}
	if bytes.Contains(data, []byte(`"openapi"`)) || bytes.Contains(data, []byte(`"swagger"`)) {
		return true
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		s := strings.TrimSpace(string(line))
		if strings.HasPrefix(s, "openapi:") || strings.HasPrefix(s, "swagger:") ||
			strings.HasPrefix(s, `"openapi":`) || strings.HasPrefix(s, `"swagger":`) ||
			strings.HasPrefix(s, "'openapi':") || strings.HasPrefix(s, "'swagger':") {
			return true
		}
	}
	return false
}

func detectSpecVersion(doc map[string]any, source string) (specVersion, error) {
	if raw, ok := doc["openapi"]; ok {
		v, ok := raw.(string)
		if !ok || !strings.HasPrefix(strings.TrimSpace(v), "3.") {
			return specUnknown, &ParseError{
				Source:  source,
				Message: fmt.Sprintf("unsupported openapi version %v", raw),
			}
		}
		return specOpenAPI3, nil
	}
	if raw, ok := doc["swagger"]; ok {
		v, ok := raw.(string)
		if !ok || strings.TrimSpace(v) != "2.0" {
			return specUnknown, &ParseError{
				Source:  source,
				Message: fmt.Sprintf("unsupported swagger version %v", raw),
			}
		}
		return specSwagger2, nil
	}
	return specUnknown, ErrNotContract
}

func extractBaseURL(doc map[string]any, version specVersion) string {
	switch version {
	case specOpenAPI3:
		return extractOpenAPI3BaseURL(doc)
	case specSwagger2:
		return extractSwagger2BaseURL(doc)
	default:
		return ""
	}
}

func extractOpenAPI3BaseURL(doc map[string]any) string {
	servers, ok := doc["servers"].([]any)
	if !ok || len(servers) == 0 {
		return ""
	}
	first, ok := servers[0].(map[string]any)
	if !ok {
		return ""
	}
	return trimTrailingSlash(stringVal(first["url"]))
}

func extractSwagger2BaseURL(doc map[string]any) string {
	host := strings.TrimSpace(stringVal(doc["host"]))
	basePath := trimTrailingSlash(strings.TrimSpace(stringVal(doc["basePath"])))
	if host == "" {
		return basePath
	}
	scheme := "https"
	if schemes := stringSlice(doc["schemes"]); len(schemes) > 0 {
		scheme = schemes[0]
	}
	return fmt.Sprintf("%s://%s%s", scheme, host, basePath)
}

func trimTrailingSlash(raw string) string {
	if raw == "/" {
		return ""
	}
	return strings.TrimRight(raw, "/")
}

func (p *specParser) parsePaths(pathsMap map[string]any) ([]Endpoint, error) {
	pathKeys := sortedKeys(pathsMap)
	endpoints := make([]Endpoint, 0)
	for _, pathKey := range pathKeys {
		item, err := p.resolveMap(pathsMap[pathKey])
		if err != nil {
			return nil, &ParseError{Source: p.source, Message: fmt.Sprintf("path %s", pathKey), Err: err}
		}
		if item == nil {
			continue
		}
		pathEndpoints, err := p.parsePathItem(pathKey, item)
		if err != nil {
			return nil, err
		}
		endpoints = append(endpoints, pathEndpoints...)
	}
	return endpoints, nil
}

func (p *specParser) parsePathItem(pathKey string, item map[string]any) ([]Endpoint, error) {
	pathParams := p.extractParameters(item["parameters"])
	endpoints := make([]Endpoint, 0)

	for _, method := range httpMethods {
		opRaw, exists := item[method]
		if !exists || opRaw == nil {
			continue
		}
		op, ok := opRaw.(map[string]any)
		if !ok {
			return nil, &ParseError{
				Source:  p.source,
				Message: fmt.Sprintf("operation %s %s must be an object", strings.ToUpper(method), pathKey),
			}
		}
		ep := p.buildEndpoint(method, pathKey, pathParams, op)
		endpoints = append(endpoints, ep)
	}
	return endpoints, nil
}

func (p *specParser) buildEndpoint(method, pathKey string, pathParams []map[string]any, op map[string]any) Endpoint {
	opParams := p.extractParameters(op["parameters"])
	mergedParams := mergeParameters(pathParams, opParams)

	headers := make(map[string]string)
	queryValues := url.Values{}
	cookies := make([]string, 0)
	formBody := make(map[string]any)
	var bodyParam map[string]any

	for _, param := range mergedParams {
		name := stringVal(param["name"])
		if name == "" {
			continue
		}
		switch strings.ToLower(stringVal(param["in"])) {
		case "header":
			headers[name] = p.paramSampleString(param)
		case "query":
			queryValues.Set(name, p.paramSampleString(param))
		case "cookie":
			cookies = append(cookies, fmt.Sprintf("%s=%s", name, p.paramSampleString(param)))
		case "body":
			bodyParam = param
		case "formdata":
			formBody[name] = p.paramSampleValue(param)
		}
	}

	if len(cookies) > 0 {
		sort.Strings(cookies)
		headers["Cookie"] = strings.Join(cookies, "; ")
	}

	fullPath := appendQueryParams(pathKey, queryValues)
	bodySample, contentType := p.extractBody(op, bodyParam, formBody)
	if contentType != "" && headers["Content-Type"] == "" {
		headers["Content-Type"] = contentType
	}
	if len(headers) == 0 {
		headers = nil
	}

	summary := strings.TrimSpace(stringVal(op["summary"]))
	if summary == "" {
		summary = strings.TrimSpace(stringVal(op["description"]))
	}

	return Endpoint{
		Method:      strings.ToUpper(method),
		Path:        fullPath,
		BaseURL:     p.baseURL,
		Summary:     summary,
		OperationID: strings.TrimSpace(stringVal(op["operationId"])),
		Headers:     headers,
		BodySample:  bodySample,
		Source:      SourceOpenAPI,
		SourceRef:   p.source,
	}
}

func appendQueryParams(pathKey string, queryValues url.Values) string {
	if len(queryValues) == 0 {
		return pathKey
	}
	encoded := queryValues.Encode()
	if strings.Contains(pathKey, "?") {
		return pathKey + "&" + encoded
	}
	return pathKey + "?" + encoded
}

func (p *specParser) extractBody(op, bodyParam map[string]any, formBody map[string]any) (any, string) {
	if p.version == specOpenAPI3 {
		return p.extractOpenAPI3Body(op)
	}
	return p.extractSwagger2Body(op, bodyParam, formBody)
}

func (p *specParser) extractOpenAPI3Body(op map[string]any) (any, string) {
	reqBody, err := p.resolveMap(op["requestBody"])
	if err != nil || reqBody == nil {
		return nil, ""
	}
	content, ok := reqBody["content"].(map[string]any)
	if !ok || len(content) == 0 {
		return nil, ""
	}
	mediaType := pickMediaType(content)
	mediaObj, ok := content[mediaType].(map[string]any)
	if !ok {
		return nil, mediaType
	}
	if example, ok := mediaObj["example"]; ok && example != nil {
		return example, mediaType
	}
	if example, ok := p.firstNamedExample(mediaObj["examples"]); ok {
		return example, mediaType
	}
	if schema, ok := mediaObj["schema"]; ok {
		return p.synthesizeSchema(schema, 0), mediaType
	}
	return nil, mediaType
}

func (p *specParser) extractSwagger2Body(op, bodyParam map[string]any, formBody map[string]any) (any, string) {
	consumes := stringSlice(op["consumes"])
	if len(consumes) == 0 {
		consumes = p.consumes
	}

	if bodyParam != nil {
		ct := pickConsumes(consumes, "application/json")
		if example, ok := bodyParam["example"]; ok && example != nil {
			return example, ct
		}
		if schema, ok := bodyParam["schema"]; ok {
			return p.synthesizeSchema(schema, 0), ct
		}
		return nil, ct
	}

	if len(formBody) > 0 {
		ct := pickConsumes(consumes, "application/x-www-form-urlencoded")
		return formBody, ct
	}
	return nil, ""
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

func (p *specParser) firstNamedExample(raw any) (any, bool) {
	examples, ok := raw.(map[string]any)
	if !ok || len(examples) == 0 {
		return nil, false
	}
	for _, k := range sortedKeys(examples) {
		exMap, err := p.resolveMap(examples[k])
		if err != nil || exMap == nil {
			continue
		}
		if val, ok := exMap["value"]; ok && val != nil {
			return val, true
		}
	}
	return nil, false
}

func (p *specParser) extractParameters(raw any) []map[string]any {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		param, err := p.resolveMap(entry)
		if err != nil || param == nil {
			continue
		}
		out = append(out, param)
	}
	return out
}

func mergeParameters(pathParams, opParams []map[string]any) []map[string]any {
	merged := make([]map[string]any, 0, len(pathParams)+len(opParams))
	index := make(map[string]int, len(pathParams)+len(opParams))
	for _, param := range pathParams {
		key := paramKey(param)
		index[key] = len(merged)
		merged = append(merged, param)
	}
	for _, param := range opParams {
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

func (p *specParser) paramSampleString(param map[string]any) string {
	val := p.paramSampleValue(param)
	return formatScalar(val)
}

func (p *specParser) paramSampleValue(param map[string]any) any {
	if example, ok := param["example"]; ok && example != nil {
		return example
	}
	if example, ok := p.firstNamedExample(param["examples"]); ok {
		return example
	}
	if def, ok := param["default"]; ok && def != nil {
		return def
	}
	if schema, ok := param["schema"]; ok {
		return p.synthesizeSchema(schema, 0)
	}
	return p.synthesizeSchema(param, 0)
}

func (p *specParser) synthesizeSchema(raw any, depth int) any {
	if depth > maxSchemaDepth || raw == nil {
		return nil
	}
	schema, ref, err := p.resolveMapWithRef(raw)
	if err != nil || schema == nil {
		return nil
	}
	if ref != "" {
		if p.activeRefs[ref] {
			return nil
		}
		p.activeRefs[ref] = true
		defer delete(p.activeRefs, ref)
	}

	if example, ok := schema["example"]; ok && example != nil {
		return example
	}
	if examples, ok := schema["examples"].([]any); ok && len(examples) > 0 && examples[0] != nil {
		return examples[0]
	}
	if def, ok := schema["default"]; ok && def != nil {
		return def
	}
	if enumVals, ok := schema["enum"].([]any); ok && len(enumVals) > 0 && enumVals[0] != nil {
		return enumVals[0]
	}
	if allOf, ok := schema["allOf"].([]any); ok && len(allOf) > 0 {
		return p.synthesizeAllOf(allOf, depth+1)
	}
	if combined := firstComposite(schema); len(combined) > 0 {
		return p.synthesizeFirstNonNull(combined, depth+1)
	}

	return p.synthesizeByType(schema, depth)
}

func firstComposite(schema map[string]any) []any {
	if oneOf, ok := schema["oneOf"].([]any); ok && len(oneOf) > 0 {
		return oneOf
	}
	if anyOf, ok := schema["anyOf"].([]any); ok && len(anyOf) > 0 {
		return anyOf
	}
	return nil
}

func (p *specParser) synthesizeAllOf(subSchemas []any, depth int) any {
	merged := make(map[string]any)
	var fallback any
	for _, sub := range subSchemas {
		val := p.synthesizeSchema(sub, depth)
		if obj, ok := val.(map[string]any); ok {
			maps.Copy(merged, obj)
			continue
		}
		if fallback == nil && val != nil {
			fallback = val
		}
	}
	if len(merged) > 0 {
		return merged
	}
	return fallback
}

func (p *specParser) synthesizeFirstNonNull(subSchemas []any, depth int) any {
	for _, sub := range subSchemas {
		val := p.synthesizeSchema(sub, depth)
		if val != nil {
			return val
		}
	}
	return nil
}

func (p *specParser) synthesizeByType(schema map[string]any, depth int) any {
	schemaType := primarySchemaType(schema)
	switch schemaType {
	case "object":
		return p.synthesizeObject(schema, depth)
	case "array":
		return p.synthesizeArray(schema, depth)
	case "string":
		return sampleStringForFormat(stringVal(schema["format"]))
	case "integer":
		return 0
	case "number":
		return 0.0
	case "boolean":
		return false
	default:
		if _, hasProps := schema["properties"]; hasProps {
			return p.synthesizeObject(schema, depth)
		}
		return "string"
	}
}

func (p *specParser) synthesizeObject(schema map[string]any, depth int) map[string]any {
	obj := make(map[string]any)
	if props, ok := schema["properties"].(map[string]any); ok {
		for _, key := range sortedKeys(props) {
			obj[key] = p.synthesizeSchema(props[key], depth+1)
		}
		return obj
	}
	if addProps, ok := schema["additionalProperties"].(map[string]any); ok {
		obj["key"] = p.synthesizeSchema(addProps, depth+1)
	}
	return obj
}

func (p *specParser) synthesizeArray(schema map[string]any, depth int) []any {
	if items, ok := schema["items"]; ok {
		if sample := p.synthesizeSchema(items, depth+1); sample != nil {
			return []any{sample}
		}
	}
	return []any{}
}

func primarySchemaType(schema map[string]any) string {
	switch t := schema["type"].(type) {
	case string:
		return strings.ToLower(t)
	case []any:
		for _, item := range t {
			s, ok := item.(string)
			if ok && !strings.EqualFold(s, "null") {
				return strings.ToLower(s)
			}
		}
	}
	return ""
}

func sampleStringForFormat(format string) string {
	switch strings.ToLower(format) {
	case "uuid":
		return "00000000-0000-0000-0000-000000000000"
	case "email":
		return "user@example.com"
	case "date-time":
		return "2025-01-01T00:00:00Z"
	case "date":
		return "2025-01-01"
	case "uri", "url":
		return "https://example.com"
	default:
		return "string"
	}
}

func (p *specParser) resolveMap(raw any) (map[string]any, error) {
	m, _, err := p.resolveMapWithRef(raw)
	return m, err
}

func (p *specParser) resolveMapWithRef(raw any) (map[string]any, string, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, "", nil
	}
	ref := stringVal(m["$ref"])
	if ref == "" {
		return m, "", nil
	}
	target, err := p.resolveJSONPointer(ref)
	if err != nil {
		return nil, ref, err
	}
	return target, ref, nil
}

func (p *specParser) resolveJSONPointer(ref string) (map[string]any, error) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("unsupported $ref %q", ref)
	}
	parts := strings.Split(strings.TrimPrefix(ref, "#/"), "/")
	var current any = p.doc
	for _, part := range parts {
		unescaped := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		obj, ok := current.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("unresolved $ref %q", ref)
		}
		next, exists := obj[unescaped]
		if !exists {
			return nil, fmt.Errorf("unresolved $ref %q", ref)
		}
		current = next
	}
	target, ok := current.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("$ref %q did not resolve to an object", ref)
	}
	return target, nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func stringVal(raw any) string {
	s, _ := raw.(string)
	return s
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

func formatScalar(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(data)
	}
}

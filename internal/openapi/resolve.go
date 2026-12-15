package openapi

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/core"
)

func (d *Document) Operations() []Operation {
	if d == nil || len(d.operations) == 0 {
		return []Operation{}
	}
	out := make([]Operation, len(d.operations))
	copy(out, d.operations)
	return out
}

func (d *Document) Operation(selector string) (Operation, error) {
	if d == nil {
		return Operation{}, &OperationNotFoundError{Selector: selector}
	}
	trimmed := strings.TrimSpace(selector)
	if trimmed == "" {
		return Operation{}, &OperationNotFoundError{Selector: selector, Source: d.Source}
	}

	if op, ok := d.findByOperationID(trimmed); ok {
		return op, nil
	}
	if op, ok := d.findByMethodPath(trimmed); ok {
		return op, nil
	}
	return Operation{}, &OperationNotFoundError{Selector: selector, Source: d.Source}
}

func (d *Document) Resolve(selector string, opts ResolveOptions) (core.Request, error) {
	op, err := d.Operation(selector)
	if err != nil {
		return core.Request{}, err
	}
	return op.Resolve(opts)
}

func (d *Document) findByOperationID(id string) (Operation, bool) {
	for _, op := range d.operations {
		if op.OperationID != "" && op.OperationID == id {
			return op, true
		}
	}
	return Operation{}, false
}

func (d *Document) findByMethodPath(selector string) (Operation, bool) {
	parts := strings.Fields(selector)
	if len(parts) != 2 {
		return Operation{}, false
	}
	method := strings.ToUpper(parts[0])
	path := parts[1]
	for _, op := range d.operations {
		if op.Method == method && op.Path == path {
			return op, true
		}
	}
	return Operation{}, false
}

func (op Operation) Resolve(opts ResolveOptions) (core.Request, error) {
	if opts.Example != "" && !slices.Contains(op.Examples, opts.Example) {
		return core.Request{}, &ExampleNotFoundError{
			Operation: op.DisplayName(),
			Example:   opts.Example,
			Available: slices.Clone(op.Examples),
		}
	}

	serverURL, err := op.resolveServerURL(opts.Server)
	if err != nil {
		return core.Request{}, err
	}

	resolvedPath, usedParams, err := op.resolvePath(opts)
	if err != nil {
		return core.Request{}, err
	}

	queryValues := url.Values{}
	headers := make(map[string]string)
	cookies := make([]string, 0)

	op.applyDeclaredParams(opts, usedParams, queryValues, headers, &cookies)
	body := op.resolveBody(opts, usedParams)
	applyExtraQueryParams(opts.Params, usedParams, queryValues)

	if len(cookies) > 0 {
		sort.Strings(cookies)
		headers["Cookie"] = strings.Join(cookies, "; ")
	}

	if body != nil && op.bodyContentType != "" && !hasHeaderCaseInsensitive(headers, "Content-Type") {
		headers["Content-Type"] = op.bodyContentType
	}

	applyHeaderOverrides(headers, opts.Headers)
	if len(headers) == 0 {
		headers = nil
	}

	fullURL := buildFullURL(serverURL, resolvedPath, queryValues)
	return core.Request{
		Name:    op.DisplayName(),
		Method:  op.Method,
		URL:     fullURL,
		Headers: headers,
		Body:    body,
	}, nil
}

func (op Operation) resolveServerURL(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		if !isAbsoluteURL(trimmed) {
			return "", &MissingServerURLError{
				Operation: op.DisplayName(),
				Servers:   []string{trimmed},
			}
		}
		return normalizeServerURL(trimmed), nil
	}

	for _, srv := range op.Servers {
		if isAbsoluteURL(srv) {
			return normalizeServerURL(srv), nil
		}
	}

	return "", &MissingServerURLError{
		Operation: op.DisplayName(),
		Servers:   slices.Clone(op.Servers),
	}
}

func (op Operation) resolvePath(opts ResolveOptions) (string, map[string]bool, error) {
	usedParams := make(map[string]bool)
	pathParamsByName := indexPathParams(op.Parameters)
	placeholders := extractPathPlaceholders(op.Path)

	resolved := op.Path
	for _, name := range placeholders {
		usedParams[name] = true
		val, ok := resolvePathParamValue(name, pathParamsByName[name], opts)
		if !ok {
			return "", nil, &MissingParameterError{
				Operation: op.DisplayName(),
				Parameter: name,
				Location:  ParamInPath,
			}
		}
		resolved = strings.ReplaceAll(resolved, "{"+name+"}", url.PathEscape(val))
	}

	if missing := firstMissingDeclaredPathParam(op.Parameters, usedParams, opts); missing != "" {
		return "", nil, &MissingParameterError{
			Operation: op.DisplayName(),
			Parameter: missing,
			Location:  ParamInPath,
		}
	}

	return resolved, usedParams, nil
}

func firstMissingDeclaredPathParam(params []Parameter, used map[string]bool, opts ResolveOptions) string {
	for _, p := range params {
		if p.In != ParamInPath || used[p.Name] {
			continue
		}
		used[p.Name] = true
		if _, ok := resolveParamString(p, opts); !ok && p.Required {
			return p.Name
		}
	}
	return ""
}

func (op Operation) applyDeclaredParams(
	opts ResolveOptions,
	usedParams map[string]bool,
	queryValues url.Values,
	headers map[string]string,
	cookies *[]string,
) {
	for _, p := range op.Parameters {
		if p.In == ParamInPath {
			continue
		}
		usedParams[p.Name] = true
		val, ok := resolveParamString(p, opts)
		if !ok {
			continue
		}
		switch p.In {
		case ParamInQuery:
			queryValues.Set(p.Name, val)
		case ParamInHeader:
			setHeaderCaseInsensitive(headers, p.Name, val)
		case ParamInCookie:
			*cookies = append(*cookies, fmt.Sprintf("%s=%s", p.Name, val))
		}
	}
}

func applyExtraQueryParams(overrides map[string]string, usedParams map[string]bool, queryValues url.Values) {
	if len(overrides) == 0 {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(overrides)) {
		if !usedParams[k] {
			queryValues.Set(k, overrides[k])
		}
	}
}

func (op Operation) resolveBody(opts ResolveOptions, usedParams map[string]bool) any {
	if opts.HasBody || opts.Body != nil {
		return opts.Body
	}
	if opts.Example != "" {
		if val, ok := op.bodyNamed[opts.Example]; ok {
			return val
		}
	}
	if op.hasBodyExample {
		return op.bodyExample
	}
	if op.hasBodySchema {
		return op.bodySynthesized
	}
	if len(op.formParams) > 0 {
		return resolveFormBody(op.formParams, opts.Params, usedParams)
	}
	return nil
}

func resolveFormBody(formParams []formParam, overrides map[string]string, usedParams map[string]bool) any {
	body := make(map[string]any, len(formParams))
	for _, fp := range formParams {
		usedParams[fp.name] = true
		if val, ok := overrides[fp.name]; ok {
			body[fp.name] = val
			continue
		}
		if fp.hasExample {
			body[fp.name] = fp.example
		}
	}
	if len(body) == 0 {
		return nil
	}
	return body
}

func indexPathParams(params []Parameter) map[string]Parameter {
	byName := make(map[string]Parameter)
	for _, p := range params {
		if p.In == ParamInPath {
			byName[p.Name] = p
		}
	}
	return byName
}

func resolvePathParamValue(name string, param Parameter, opts ResolveOptions) (string, bool) {
	if val, ok := opts.Params[name]; ok {
		return val, true
	}
	if param.Name == "" {
		return "", false
	}
	return resolveParamString(param, opts)
}

func resolveParamString(p Parameter, opts ResolveOptions) (string, bool) {
	if val, ok := opts.Params[p.Name]; ok {
		return val, true
	}
	if opts.Example != "" {
		if val, ok := p.NamedExamples[opts.Example]; ok {
			return contracts.FormatScalar(val), true
		}
	}
	if p.HasExample {
		return contracts.FormatScalar(p.Example), true
	}
	return "", false
}

func extractPathPlaceholders(path string) []string {
	parts := strings.Split(path, "{")
	if len(parts) <= 1 {
		return nil
	}
	var names []string
	seen := make(map[string]bool)
	for _, part := range parts[1:] {
		name, _, found := strings.Cut(part, "}")
		name = strings.TrimSpace(name)
		if found && name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

func applyHeaderOverrides(headers map[string]string, overrides map[string]string) {
	if len(overrides) == 0 {
		return
	}
	for _, k := range slices.Sorted(maps.Keys(overrides)) {
		setHeaderCaseInsensitive(headers, k, overrides[k])
	}
}

func setHeaderCaseInsensitive(headers map[string]string, key, value string) {
	for existing := range headers {
		if strings.EqualFold(existing, key) {
			delete(headers, existing)
			break
		}
	}
	headers[key] = value
}

func hasHeaderCaseInsensitive(headers map[string]string, key string) bool {
	for existing := range headers {
		if strings.EqualFold(existing, key) {
			return true
		}
	}
	return false
}

func isAbsoluteURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func buildFullURL(serverURL, resolvedPath string, queryValues url.Values) string {
	full := serverURL
	if resolvedPath != "" {
		if !strings.HasPrefix(resolvedPath, "/") {
			full += "/"
		}
		full += resolvedPath
	}
	if len(queryValues) == 0 {
		return full
	}
	encoded := queryValues.Encode()
	if strings.Contains(full, "?") {
		return full + "&" + encoded
	}
	return full + "?" + encoded
}

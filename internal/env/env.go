// Package env expands {{name}} variables in requests. It does no I/O.
package env

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
)

// Var is one variable of an environment.
type Var struct {
	Key    string
	Value  string
	Secret bool
}

// Masked reports whether the value must be hidden from previews and handoffs.
func (v Var) Masked() bool {
	return v.Secret || LooksSecret(v.Key)
}

// Environment is a named set of variables.
type Environment struct {
	Name string
	Vars []Var
}

const namePattern = `([A-Za-z_][A-Za-z0-9_.-]*)`

var (
	placeholder    = regexp.MustCompile(`\{\{\s*` + namePattern + `\s*\}\}`)
	urlPlaceholder = regexp.MustCompile(`(?:\{\{|%7[Bb]%7[Bb])(?:\s|%20|\+)*` + namePattern + `(?:\s|%20|\+)*(?:\}\}|%7[Dd]%7[Dd])`)
	varKey         = regexp.MustCompile(`^` + namePattern + `$`)
)

// LooksSecret reports whether a variable or header name suggests a secret value.
func LooksSecret(key string) bool {
	lower := strings.ToLower(key)
	return slices.ContainsFunc([]string{"token", "secret", "key", "password", "auth", "cookie"}, func(word string) bool {
		return strings.Contains(lower, word)
	})
}

// HasPlaceholder reports whether s references a variable.
func HasPlaceholder(s string) bool {
	return placeholder.MatchString(s)
}

type expansion struct {
	vars    map[string]string
	unknown map[string]bool
}

func newExpansion(vars map[string]string) *expansion {
	return &expansion{vars: vars, unknown: map[string]bool{}}
}

func (x *expansion) replace(re *regexp.Regexp, s string, encode func(match, value string) string) string {
	return re.ReplaceAllStringFunc(s, func(match string) string {
		name := re.FindStringSubmatch(match)[1]
		value, ok := x.vars[name]
		if !ok {
			x.unknown[name] = true
			return match
		}
		return encode(match, value)
	})
}

func (x *expansion) text(s string) string {
	return x.replace(placeholder, s, func(_, v string) string { return v })
}

func (x *expansion) url(raw string) string {
	path, query, hasQuery := strings.Cut(raw, "?")
	out := x.urlPart(path, url.PathEscape)
	if hasQuery {
		out += "?" + x.urlPart(query, url.QueryEscape)
	}
	return out
}

// urlPart escapes values of percent-encoded placeholders, which come from params.
// Literal ones are written into the URL as they are, except for spaces.
func (x *expansion) urlPart(s string, escape func(string) string) string {
	return x.replace(urlPlaceholder, s, func(match, v string) string {
		if strings.HasPrefix(match, "%") {
			return escape(v)
		}
		return strings.ReplaceAll(v, " ", "%20")
	})
}

// rawJSON substitutes inside the string literals of valid JSON, keeping every other byte.
func (x *expansion) rawJSON(raw json.RawMessage) json.RawMessage {
	return json.RawMessage(x.replace(placeholder, string(raw), func(_, v string) string { return JSONEscape(v) }))
}

// JSONEscape is v as written inside a JSON string, without HTML escaping.
func JSONEscape(v string) string {
	quoted, err := EncodeJSON(v)
	if err != nil {
		return v
	}
	return strings.TrimSuffix(strings.TrimPrefix(quoted, `"`), `"`)
}

// EncodeJSON marshals v without HTML escaping.
func EncodeJSON(v any) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

func (x *expansion) value(v any) any {
	switch t := v.(type) {
	case string:
		return x.text(t)
	case json.RawMessage:
		return x.rawJSON(t)
	case map[string]any:
		return x.object(t)
	case []any:
		return x.array(t)
	default:
		return v
	}
}

func (x *expansion) object(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, item := range in {
		out[k] = x.value(item)
	}
	return out
}

func (x *expansion) array(in []any) []any {
	out := make([]any, len(in))
	for i, item := range in {
		out[i] = x.value(item)
	}
	return out
}

func (x *expansion) values(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = x.text(v)
	}
	return out
}

func (x *expansion) missing() []string {
	if len(x.unknown) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(x.unknown))
}

// Expand replaces every {{name}} in s once and returns the names it does not know.
func Expand(s string, vars map[string]string) (string, []string) {
	x := newExpansion(vars)
	return x.text(s), x.missing()
}

// ExpandURL is Expand for URLs, where placeholders may be percent-encoded.
func ExpandURL(raw string, vars map[string]string) (string, []string) {
	x := newExpansion(vars)
	return x.url(raw), x.missing()
}

// ExpandAny expands the string leaves of a decoded or raw JSON value, returning a copy.
func ExpandAny(v any, vars map[string]string) (any, []string) {
	x := newExpansion(vars)
	return x.value(v), x.missing()
}

// ExpandOptions expands the server, params, headers and body of resolve options.
// A templated first spec server becomes the server when none is set.
func ExpandOptions(opts openapi.ResolveOptions, specServers []string, vars map[string]string) (openapi.ResolveOptions, []string) {
	x := newExpansion(vars)
	if opts.Server == "" && len(specServers) > 0 && HasPlaceholder(specServers[0]) {
		opts.Server = specServers[0]
	}
	opts.Server = x.text(opts.Server)
	opts.Params = x.values(opts.Params)
	opts.Headers = x.values(opts.Headers)
	opts.Body = x.value(opts.Body)
	return opts, x.missing()
}

// ExpandRequest expands a resolved request: URL, header values and body.
func ExpandRequest(req core.Request, vars map[string]string) (core.Request, []string) {
	x := newExpansion(vars)
	req.URL = x.url(req.URL)
	req.Headers = x.values(req.Headers)
	req.Body = x.value(req.Body)
	return req, x.missing()
}

// ParseVarLines reads one KEY=value per line, skipping blank lines and # comments.
func ParseVarLines(raw string) ([]Var, error) {
	var out []Var
	seen := map[string]bool{}
	for i, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		v, err := parseVarLine(trimmed)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if seen[v.Key] {
			return nil, fmt.Errorf("line %d: duplicate variable %q", i+1, v.Key)
		}
		seen[v.Key] = true
		out = append(out, v)
	}
	return out, nil
}

func parseVarLine(line string) (Var, error) {
	key, value, found := strings.Cut(line, "=")
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	switch {
	case !found:
		return Var{}, fmt.Errorf("expected KEY=value")
	case !varKey.MatchString(key):
		return Var{}, fmt.Errorf("invalid variable name %q", key)
	case HasPlaceholder(value):
		return Var{}, fmt.Errorf("%s: a value cannot reference another variable", key)
	}
	return Var{Key: key, Value: value, Secret: LooksSecret(key)}, nil
}

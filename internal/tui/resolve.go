package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
)

// varView picks which variable values a resolved request may show.
type varView int

const (
	varsSend    varView = iota // real values
	varsPreview                // secrets shown as maskedValue
	varsHandoff                // secrets left as placeholders
)

const (
	maskedValue = "****"
	// standInServer lets a request resolve while its server is still a template.
	standInServer = "http://rio.invalid"
)

var (
	// readablePlaceholders undoes URL encoding for placeholders and masks in previews.
	readablePlaceholders = strings.NewReplacer("%7B%7B", "{{", "%7D%7D", "}}", url.QueryEscape(maskedValue), maskedValue)
)

type unknownVarsError struct {
	names []string
	env   string
}

func (e *unknownVarsError) Error() string {
	return fmt.Sprintf("unknown variables: %s (env %s) · press E to add them", strings.Join(e.names, ", "), envLabel(e.env))
}

func envLabel(name string) string {
	if name == "" {
		return "none"
	}
	return name
}

func (m Model) varMap(view varView) map[string]string {
	out := map[string]string{}
	for _, v := range m.activeVars() {
		switch {
		case view == varsSend || !v.Masked():
			out[v.Key] = v.Value
		case view == varsPreview:
			out[v.Key] = maskedValue
		}
	}
	return out
}

// resolveRequest is the one path from an operation to the request that is sent,
// previewed or handed off. It also returns the variables it could not expand.
func (m Model) resolveRequest(entry OperationEntry, example string, view varView) (core.Request, []string, error) {
	vars := m.varMap(view)
	opts, unknown := env.ExpandOptions(m.resolveOptions(entry, example), entry.Operation.Servers, vars)

	// A server that is not a URL yet (unknown or masked variable) is put back after resolving.
	server := ""
	if opts.Server != "" && !isValidHTTPURL(opts.Server) && (view != varsSend || len(unknown) > 0) {
		server, opts.Server = opts.Server, standInServer
	}
	req, err := entry.Operation.Resolve(opts)
	if err != nil {
		return core.Request{}, unknown, err
	}
	if server != "" {
		req.URL = strings.TrimRight(server, "/") + strings.TrimPrefix(req.URL, standInServer)
	}
	req, more := env.ExpandRequest(req, vars)
	if view != varsSend {
		req.URL = readablePlaceholders.Replace(req.URL)
	}
	unknown = append(unknown, more...)
	slices.Sort(unknown)
	return req, slices.Compact(unknown), nil
}

// hasTemplatedServer reports whether a missing server URL comes from a variable,
// which the server prompt cannot fix.
func hasTemplatedServer(op openapi.Operation) bool {
	return slices.ContainsFunc(op.Servers, env.HasPlaceholder)
}

// rememberSecrets keeps the secrets of a send, so that responses holding them are
// still scrubbed after the variable is changed or deleted.
func (m Model) rememberSecrets() Model {
	for _, v := range m.activeVars() {
		if v.Masked() && !slices.Contains(m.sentSecrets, v) {
			m.sentSecrets = append(slices.Clip(m.sentSecrets), v)
		}
	}
	return m
}

func (m Model) knownVars() []env.Var {
	vars := slices.Clone(m.sentSecrets)
	for _, e := range m.envs.list {
		vars = append(vars, e.Vars...)
	}
	return vars
}

// secretReplacer rewrites every known secret value, in the forms it takes inside
// URLs and JSON.
func (m Model) secretReplacer(replacement func(key string) string) *strings.Replacer {
	forms := m.secretForms(replacement)
	values := slices.Collect(maps.Keys(forms))
	// Longest first, so a secret containing another one is replaced whole.
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	return replacerFor(values, forms)
}

func (m Model) secretForms(replacement func(key string) string) map[string]string {
	forms := map[string]string{}
	for _, v := range m.knownVars() {
		addSecretForms(forms, v, m.cfg.MinScrubbedSecretLen, replacement)
	}
	return forms
}

// replacerFor replaces each value, in order of preference, with its form.
func replacerFor(values []string, forms map[string]string) *strings.Replacer {
	pairs := make([]string, 0, 2*len(values))
	for _, value := range values {
		pairs = append(pairs, value, forms[value])
	}
	return strings.NewReplacer(pairs...)
}

func addSecretForms(forms map[string]string, v env.Var, minLen int, replacement func(string) string) {
	// Very short values would rewrite unrelated text.
	if !v.Masked() || len(v.Value) < minLen {
		return
	}
	escaped, _ := json.Marshal(v.Value)
	for _, form := range []string{
		v.Value,
		strings.Trim(string(escaped), `"`),
		env.JSONEscape(v.Value),
		url.QueryEscape(v.Value),
		url.PathEscape(v.Value),
		strings.ReplaceAll(v.Value, " ", "%20"),
	} {
		forms[form] = replacement(v.Key)
	}
}

// scrubResponse removes secrets before the body is truncated, which could
// otherwise cut a value in half.
func scrubResponse(resp core.Response, scrub *strings.Replacer) core.Response {
	if scrub == nil {
		return resp
	}
	resp.RawBody = scrub.Replace(resp.RawBody)
	if resp.Body == nil {
		return resp
	}
	encoded, err := env.EncodeJSON(resp.Body)
	if err != nil {
		resp.Body = nil
		return resp
	}
	if clean := scrub.Replace(encoded); clean != encoded {
		resp.Body, resp.RawBody = nil, clean
	}
	return resp
}

func (m Model) maskReplacer() *strings.Replacer {
	return m.secretReplacer(func(string) string { return maskedValue })
}

func (m Model) placeholderReplacer() *strings.Replacer {
	return m.secretReplacer(func(key string) string { return "{{" + key + "}}" })
}

// maskError hides secret values that transport errors repeat, such as the URL.
func maskError(err error, mask *strings.Replacer) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	var reqErr *core.RequestError
	if !errors.As(err, &reqErr) {
		return errors.New(mask.Replace(err.Error()))
	}
	masked := *reqErr
	masked.URL = mask.Replace(reqErr.URL)
	if reqErr.Err != nil {
		masked.Err = errors.New(mask.Replace(reqErr.Err.Error()))
	}
	return &masked
}

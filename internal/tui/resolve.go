package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

const maskedValue = "****"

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
	var readable *strings.Replacer
	if view != varsSend {
		readable = env.ReadableReplacer(maskedValue)
	}
	return env.ResolveRequest(entry.Operation, m.resolveOptions(entry, example), m.varMap(view), readable)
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

// secretReplacer rewrites every known secret value.
func (m Model) secretReplacer(replacement func(key string) string) *strings.Replacer {
	return env.SecretReplacer(m.knownVars(), m.cfg.MinScrubbedSecretLen, replacement)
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

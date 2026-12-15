package env

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/core"
)

// SecretReplacer rewrites the values of masked variables, in the forms they take
// inside URLs and JSON. Values shorter than minLen are left alone, as they would
// rewrite unrelated text.
func SecretReplacer(vars []Var, minLen int, replacement func(key string) string) *strings.Replacer {
	forms := map[string]string{}
	for _, v := range vars {
		addSecretForms(forms, v, minLen, replacement)
	}
	// Longest first, so a secret containing another one is replaced whole.
	values := slices.SortedFunc(maps.Keys(forms), func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(values))
	for _, value := range values {
		pairs = append(pairs, value, forms[value])
	}
	return strings.NewReplacer(pairs...)
}

// ScrubResponse removes secrets before the body is truncated, which could
// otherwise cut a value in half.
func ScrubResponse(resp core.Response, scrub *strings.Replacer) core.Response {
	if scrub == nil {
		return resp
	}
	resp.RawBody = scrub.Replace(resp.RawBody)
	if resp.Body == nil {
		return resp
	}
	encoded, err := EncodeJSON(resp.Body)
	if err != nil {
		resp.Body = nil
		return resp
	}
	if clean := scrub.Replace(encoded); clean != encoded {
		resp.Body, resp.RawBody = nil, clean
	}
	return resp
}

// ScrubError hides secret values that transport errors repeat, such as the URL.
// A cancellation is returned as it is.
func ScrubError(err error, scrub *strings.Replacer) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	var reqErr *core.RequestError
	if !errors.As(err, &reqErr) {
		return errors.New(scrub.Replace(err.Error()))
	}
	clean := *reqErr
	clean.URL = scrub.Replace(reqErr.URL)
	if reqErr.Err != nil {
		clean.Err = errors.New(scrub.Replace(reqErr.Err.Error()))
	}
	return &clean
}

func addSecretForms(forms map[string]string, v Var, minLen int, replacement func(string) string) {
	if !v.Masked() {
		return
	}
	for _, value := range credentialParts(v) {
		// Very short values would rewrite unrelated text.
		if value != "" && len(value) >= minLen {
			addValueForms(forms, value, replacement(v.Key))
		}
	}
}

// credentialParts is a secret value and the credentials a server may echo on
// their own: the one after an authorization scheme, and each cookie's value.
func credentialParts(v Var) []string {
	parts := []string{v.Value}
	scheme, credential, found := strings.Cut(v.Value, " ")
	if found && slices.ContainsFunc([]string{"Bearer", "Basic", "Token", "ApiKey"}, func(s string) bool { return strings.EqualFold(s, scheme) }) {
		parts = append(parts, strings.TrimSpace(credential))
	}
	if strings.Contains(strings.ToLower(v.Key), "cookie") {
		parts = append(parts, cookieValues(v.Value)...)
	}
	return parts
}

func cookieValues(header string) []string {
	var out []string
	for _, pair := range strings.Split(header, ";") {
		_, value, _ := strings.Cut(pair, "=")
		out = append(out, strings.TrimSpace(value))
	}
	return out
}

func addValueForms(forms map[string]string, value, replacement string) {
	escaped, _ := json.Marshal(value)
	encoded := JSONEscape(value)
	for _, form := range []string{
		value,
		strings.Trim(string(escaped), `"`),
		encoded,
		// Some servers escape slashes in JSON.
		strings.ReplaceAll(encoded, "/", `\/`),
		url.QueryEscape(value),
		url.PathEscape(value),
		strings.ReplaceAll(value, " ", "%20"),
	} {
		forms[form] = replacement
	}
}

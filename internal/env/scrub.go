package env

import (
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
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

func addSecretForms(forms map[string]string, v Var, minLen int, replacement func(string) string) {
	if !v.Masked() || v.Value == "" || len(v.Value) < minLen {
		return
	}
	escaped, _ := json.Marshal(v.Value)
	for _, form := range []string{
		v.Value,
		strings.Trim(string(escaped), `"`),
		JSONEscape(v.Value),
		url.QueryEscape(v.Value),
		url.PathEscape(v.Value),
		strings.ReplaceAll(v.Value, " ", "%20"),
	} {
		forms[form] = replacement(v.Key)
	}
}

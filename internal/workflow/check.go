package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
)

func expectedValues(checks []BodyCheck, vars map[string]string, envName string) ([]BodyCheck, error) {
	out := slices.Clone(checks)
	var unknown []string
	for i, check := range checks {
		value, missing := env.ExpandAny(check.Equals, vars)
		out[i].Equals = value
		unknown = append(unknown, missing...)
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		return nil, &cli.UnknownVarsError{Names: slices.Compact(unknown), Env: envName}
	}
	return out, nil
}

func evaluate(status StatusExpect, body []BodyCheck, resp core.Response) []CheckResult {
	out := []CheckResult{status.check(resp.StatusCode)}
	exact := normalizeNumbers(decodeKeepingLargeNumbers(resp))
	for _, check := range body {
		out = append(out, check.check(exact))
	}
	return out
}

func failedChecks(results []CheckResult) error {
	var failed []string
	for _, result := range results {
		if !result.Passed {
			failed = append(failed, result.Check+": "+result.Message)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return errors.New(strings.Join(failed, "; "))
}

const successClass = 2

func (s StatusExpect) check(code int) CheckResult {
	class := s.Class
	if class == 0 && len(s.Codes) == 0 {
		class = successClass
	}
	name, passed := fmt.Sprintf("status in %dxx", class), code/100 == class
	if len(s.Codes) > 0 {
		name, passed = fmt.Sprintf("status in %v", s.Codes), slices.Contains(s.Codes, code)
	}
	return checkResult(name, passed, fmt.Sprintf("got %d", code))
}

func (c BodyCheck) check(body any) CheckResult {
	actual, err := Lookup(body, c.Path)
	if c.Exists != nil {
		return existsResult(c.Path, *c.Exists, err)
	}
	name := c.Path + " equals the expected value"
	if err != nil {
		return checkResult(name, false, err.Error())
	}
	return checkResult(name, sameJSON(c.Equals, actual), "the value differs")
}

func existsResult(path string, want bool, lookupErr error) CheckResult {
	if want {
		return checkResult(path+" exists", lookupErr == nil, fmt.Sprint(lookupErr))
	}
	return checkResult(path+" does not exist", lookupErr != nil, "the path exists")
}

func checkResult(name string, passed bool, failure string) CheckResult {
	if passed {
		return CheckResult{Check: name, Passed: true}
	}
	return CheckResult{Check: name, Message: failure}
}

func sameJSON(want, got any) bool {
	a, errA := env.EncodeJSON(want)
	b, errB := env.EncodeJSON(got)
	return errA == nil && errB == nil && a == b
}

type extracted struct {
	values     map[string]string
	secretKeys []string
}

func extractAll(sources map[string]Extract, resp core.Response) (extracted, error) {
	out := extracted{values: map[string]string{}}
	body := decodeKeepingLargeNumbers(resp)
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		source := sources[name]
		value, err := source.value(resp, body)
		if err != nil {
			return extracted{}, fmt.Errorf("extract %s: %w", name, err)
		}
		if err := rejectVarReferences(value); err != nil {
			return extracted{}, fmt.Errorf("extract %s: %w", name, err)
		}
		out.values[name] = value
		if source.Secret || env.LooksSecret(name) {
			out.secretKeys = append(out.secretKeys, name)
		}
	}
	return out, nil
}

// rejectVarReferences stops a server from having the send pipeline expand, and
// so send back to it, any variable it names.
func rejectVarReferences(value string) error {
	if _, names := env.ExpandURL(value, nil); len(names) > 0 {
		return errors.New("the value holds a {{variable}} reference")
	}
	return nil
}

func decodeKeepingLargeNumbers(resp core.Response) any {
	if _, isText := resp.Body.(string); isText || resp.Body == nil {
		return resp.Body
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte(resp.RawBody)))
	decoder.UseNumber()
	var body any
	if err := decoder.Decode(&body); err != nil {
		return resp.Body
	}
	return body
}

// normalizeNumbers writes integers as received and other numbers as float64 does,
// so that 1.50 still equals 1.5.
func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		return normalizeNumber(t)
	case map[string]any:
		return normalizeObject(t)
	case []any:
		return normalizeArray(t)
	default:
		return v
	}
}

func normalizeNumber(n json.Number) any {
	if !strings.ContainsAny(n.String(), ".eE") {
		return n
	}
	f, err := n.Float64()
	if err != nil {
		return n
	}
	return f
}

func normalizeObject(in map[string]any) map[string]any {
	for key, item := range in {
		in[key] = normalizeNumbers(item)
	}
	return in
}

func normalizeArray(in []any) []any {
	for i, item := range in {
		in[i] = normalizeNumbers(item)
	}
	return in
}

// responseSecrets are the secret values the step declares that resp holds.
func responseSecrets(sources map[string]Extract, resp core.Response) []env.Var {
	// The response shows a number both as received (raw_body) and as parsed (body).
	bodies := []any{decodeKeepingLargeNumbers(resp), resp.Body}
	var out []env.Var
	for name, source := range sources {
		if source.Secret || env.LooksSecret(name) {
			out = append(out, source.secretForms(name, resp, bodies)...)
		}
	}
	return out
}

func (e Extract) secretForms(name string, resp core.Response, bodies []any) []env.Var {
	var out []env.Var
	for _, body := range bodies {
		if value, err := e.value(resp, body); err == nil {
			out = append(out, e.secretVars(name, value)...)
		}
	}
	return out
}

func (e Extract) value(resp core.Response, body any) (string, error) {
	if e.From == "status" {
		return strconv.Itoa(resp.StatusCode), nil
	}
	if name, ok := strings.CutPrefix(e.From, headerPrefix); ok {
		values := resp.Headers.Values(strings.TrimSpace(name))
		if len(values) == 0 {
			return "", fmt.Errorf("the response has no %s header", name)
		}
		return values[0], nil
	}
	found, err := Lookup(body, e.From)
	if err != nil {
		return "", err
	}
	return Render(found), nil
}

// A server echoes the value of a Set-Cookie header without its attributes.
func (e Extract) secretVars(name, value string) []env.Var {
	out := []env.Var{{Key: name, Value: value, Secret: true}}
	header, _ := strings.CutPrefix(e.From, headerPrefix)
	if !strings.EqualFold(strings.TrimSpace(header), "Set-Cookie") {
		return out
	}
	cookie, err := http.ParseSetCookie(value)
	if err != nil {
		return out
	}
	return append(out, env.Var{Key: name, Value: cookie.Value, Secret: true})
}

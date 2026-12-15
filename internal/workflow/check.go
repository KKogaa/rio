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

// expectedValues expands the equals value of every body check, so that an unknown
// variable is reported before the request is sent.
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

// evaluate runs every check on the response. Messages never quote response values.
func evaluate(status StatusExpect, body []BodyCheck, resp core.Response) []CheckResult {
	out := []CheckResult{status.check(resp.StatusCode)}
	for _, check := range body {
		out = append(out, check.check(resp.Body))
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

// extracted is what a step copied from its response.
type extracted struct {
	values  map[string]string
	secrets []env.Var
}

// extractAll copies every value or none.
func extractAll(sources map[string]Extract, resp core.Response) (extracted, error) {
	out := extracted{values: map[string]string{}}
	body := preciseBody(resp)
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		source := sources[name]
		value, err := source.value(resp, body)
		if err != nil {
			return extracted{}, fmt.Errorf("extract %s: %w", name, err)
		}
		// The send pipeline would expand it, handing a server any variable it names.
		if _, names := env.ExpandURL(value, nil); len(names) > 0 {
			return extracted{}, fmt.Errorf("extract %s: the value holds a {{variable}} reference", name)
		}
		out.values[name] = value
		if source.Secret || env.LooksSecret(name) {
			out.secrets = append(out.secrets, source.secretVars(name, value)...)
		}
	}
	return out, nil
}

// preciseBody keeps large numbers exact, which the decoded float64 body does not.
func preciseBody(resp core.Response) any {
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

// secretVars are the forms of an extracted secret to scrub. A server echoes the
// value of a Set-Cookie header without its attributes.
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

package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/env"
)

// scrubber hides the secrets of every environment, of earlier sends in this
// session, and the given ones.
func (s *service) scrubber(project cli.Project, extra []env.Var) *strings.Replacer {
	s.mu.Lock()
	vars := slices.Concat(s.sent, extra)
	s.mu.Unlock()
	for _, e := range project.Envs {
		vars = append(vars, e.Vars...)
	}
	return env.SecretReplacer(vars, s.opts.MinSecretLen, func(string) string { return cli.MaskedValue })
}

// rememberSecrets keeps sent secrets scrubbed after their variable changes.
func (s *service) rememberSecrets(secrets []env.Var) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range secrets {
		if !slices.Contains(s.sent, v) {
			s.sent = append(s.sent, v)
		}
	}
}

func scrubError(err error, scrub *strings.Replacer) error {
	return errors.New(scrub.Replace(err.Error()))
}

func scrubRequest(req cli.RequestSummary, scrub *strings.Replacer) cli.RequestSummary {
	req.URL = scrub.Replace(req.URL)
	headers := make(map[string]string, len(req.Headers))
	for name, value := range req.Headers {
		headers[name] = scrub.Replace(value)
	}
	req.Headers = headers
	req.Body = scrubValue(req.Body, scrub)
	return req
}

func scrubValue(v any, scrub *strings.Replacer) any {
	if v == nil {
		return nil
	}
	encoded, err := env.EncodeJSON(v)
	if err != nil {
		return nil
	}
	clean := scrub.Replace(encoded)
	switch {
	case clean == encoded:
		return v
	case json.Valid([]byte(clean)):
		return json.RawMessage(clean)
	default:
		return clean
	}
}

func scrubHeader(in http.Header, scrub *strings.Replacer) http.Header {
	out := make(http.Header, len(in))
	for name, values := range in {
		clean := scrub.Replace(name)
		out[clean] = append(out[clean], scrubAll(values, scrub)...)
	}
	return out
}

func scrubAll(values []string, scrub *strings.Replacer) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = scrub.Replace(value)
	}
	return out
}

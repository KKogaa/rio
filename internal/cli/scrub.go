package cli

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/KKogaa/rio/internal/env"
)

// ScrubRequest hides secret values in a request summary.
func ScrubRequest(req RequestSummary, scrub *strings.Replacer) RequestSummary {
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

// ScrubHeader hides secret values in header names and values.
func ScrubHeader(in http.Header, scrub *strings.Replacer) http.Header {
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

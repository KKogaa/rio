package env

import (
	"net/url"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
)

// StandInServer lets a request resolve while its server is still a template.
const StandInServer = "http://rio.invalid"

// ReadableReplacer undoes URL encoding of placeholders and of mask in previewed URLs.
func ReadableReplacer(mask string) *strings.Replacer {
	return strings.NewReplacer("%7B%7B", "{{", "%7D%7D", "}}", url.QueryEscape(mask), mask, url.PathEscape(mask), mask)
}

// ResolveRequest expands vars into an operation's request and returns the names it
// does not know. A nil readable resolves a request to be sent; otherwise the URL is
// rewritten for display and the server may stay unexpanded.
func ResolveRequest(op openapi.Operation, opts openapi.ResolveOptions, vars map[string]string, readable *strings.Replacer) (core.Request, []string, error) {
	opts, unknown := ExpandOptions(opts, op.Servers, vars)

	// A server that is not a URL yet (unknown or masked variable) is put back after resolving.
	server := ""
	if opts.Server != "" && !IsValidHTTPURL(opts.Server) && (readable != nil || len(unknown) > 0) {
		server, opts.Server = opts.Server, StandInServer
	}
	req, err := op.Resolve(opts)
	if err != nil {
		return core.Request{}, unknown, err
	}
	if server != "" {
		req.URL = strings.TrimRight(server, "/") + strings.TrimPrefix(req.URL, StandInServer)
	}
	req, more := ExpandRequest(req, vars)
	if readable != nil {
		req.URL = readable.Replace(req.URL)
	}
	unknown = append(unknown, more...)
	slices.Sort(unknown)
	return req, slices.Compact(unknown), nil
}

// IsValidHTTPURL reports an absolute http or https URL.
func IsValidHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ServerFor is the server a document-wide override base gives an operation. An
// operation with only relative servers keeps its path under base.
func ServerFor(op openapi.Operation, base string) string {
	if base == "" || slices.ContainsFunc(op.Servers, isAbsoluteBase) {
		return base
	}
	return joinServerPath(base, FirstRelativeServer(op))
}

// isAbsoluteBase also accepts a server like {{baseUrl}}/v1, absolute once expanded.
func isAbsoluteBase(server string) bool {
	return IsValidHTTPURL(server) || strings.HasPrefix(server, "{{") || strings.Contains(server, "://{{")
}

// FirstRelativeServer is the first server of an operation without a host, "" if none.
func FirstRelativeServer(op openapi.Operation) string {
	if i := slices.IndexFunc(op.Servers, func(s string) bool { return !isAbsoluteBase(s) }); i >= 0 {
		return op.Servers[i]
	}
	return ""
}

func joinServerPath(base, rel string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel == "" || strings.HasSuffix(base, "/"+rel) {
		return base
	}
	return base + "/" + rel
}

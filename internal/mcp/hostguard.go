package mcp

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
)

type HostNotAllowedError struct {
	Host       string
	Allowed    []string
	ConfigPath string
}

func (e *HostNotAllowedError) Error() string {
	return fmt.Sprintf(
		"host %q is not one of the document's servers (%s); restart rio mcp with --allow-host %s or add %q to mcp.allowed_hosts in %s",
		e.Host, strings.Join(e.Allowed, ", "), e.Host, e.Host, e.ConfigPath,
	)
}

// allowedHosts are the hosts of the document's servers and of extra, templated
// ones filled from vars.
func allowedHosts(doc *openapi.Document, op openapi.Operation, vars map[string]string, extra ...string) []string {
	var hosts []string
	for _, raw := range slices.Concat(doc.Servers, op.Servers, extra) {
		expanded, unknown := env.Expand(raw, vars)
		if len(unknown) > 0 {
			continue
		}
		u, err := url.Parse(expanded)
		if err != nil || u.Host == "" {
			continue
		}
		hosts = append(hosts, u.Host)
	}
	return hosts
}

func checkHost(rawURL string, docHosts, allowlist []string, configPath string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("parse request url: %w", err)
	}
	if slices.ContainsFunc(docHosts, func(h string) bool { return strings.EqualFold(h, u.Host) }) {
		return nil
	}
	if slices.ContainsFunc(allowlist, func(h string) bool {
		return strings.EqualFold(h, u.Host) || strings.EqualFold(h, u.Hostname())
	}) {
		return nil
	}
	return &HostNotAllowedError{Host: u.Host, Allowed: docHosts, ConfigPath: configPath}
}

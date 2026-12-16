package mcp

import (
	"errors"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/env"
)

// scrubber hides the secrets of every environment, of earlier sends in this
// session, and the given ones.
func (s *service) scrubber(project cli.Project, extra []env.Var) *strings.Replacer {
	vars := slices.Concat(s.sentSecrets(), extra)
	for _, e := range project.Envs {
		vars = append(vars, e.Vars...)
	}
	return env.SecretReplacer(vars, s.opts.MinSecretLen, func(string) string { return cli.MaskedValue })
}

func (s *service) sentSecrets() []env.Var {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sent)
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

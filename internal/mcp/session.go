package mcp

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
)

const maskedValue = "***"

type unknownVarsError struct {
	names []string
	env   string
}

func (e *unknownVarsError) Error() string {
	name := e.env
	if name == "" {
		name = "none"
	}
	return fmt.Sprintf("unknown variables: %s (environment %s); no request was sent", strings.Join(e.names, ", "), name)
}

// session is what the local store holds for the served directory during one tool call.
type session struct {
	envName   string
	vars      []env.Var
	envs      []env.Environment
	active    string
	overrides []store.Override
	servers   map[string]string
}

// loadSession reads the store and selects environment, or the active one when it is empty.
func (s *service) loadSession(ctx context.Context, environment string) (session, error) {
	sess, err := s.readStore(ctx)
	if err != nil {
		return session{}, err
	}
	sess.envName = environment
	if environment == "" {
		sess.envName = sess.active
	}
	i := slices.IndexFunc(sess.envs, func(e env.Environment) bool { return e.Name == sess.envName })
	if i >= 0 {
		sess.vars = sess.envs[i].Vars
		return sess, nil
	}
	if environment != "" {
		return session{}, fmt.Errorf("unknown environment %q (see list_environments)", environment)
	}
	sess.envName = ""
	return sess, nil
}

func (s *service) readStore(ctx context.Context) (sess session, err error) {
	st, project := s.opts.Store, s.opts.Root
	if st == nil {
		return session{}, nil
	}
	if sess.envs, err = st.Environments(ctx, project); err != nil {
		return session{}, err
	}
	if sess.active, err = st.ActiveEnvironment(ctx, project); err != nil {
		return session{}, err
	}
	if sess.overrides, err = st.Overrides(ctx, project); err != nil {
		return session{}, err
	}
	sess.servers, err = st.DocServers(ctx, project)
	return sess, err
}

func (sess session) varMap(masked bool) map[string]string {
	out := make(map[string]string, len(sess.vars))
	for _, v := range sess.vars {
		out[v.Key] = v.Value
		if masked && v.Masked() {
			out[v.Key] = maskedValue
		}
	}
	return out
}

// withSavedEdits lays the edits saved in the TUI under the options of a tool
// call, and returns the secret-named values they hold.
func (sess session) withSavedEdits(document string, op openapi.Operation, call openapi.ResolveOptions) (openapi.ResolveOptions, []env.Var) {
	opts := openapi.ResolveOptions{Example: call.Example, Server: env.ServerFor(op, sess.servers[document])}
	caseName := call.Example
	if caseName == "" && len(op.Examples) > 0 {
		caseName = op.Examples[0]
	}
	var secrets []env.Var
	opKey := store.OpKey(document, op.Method, op.Path)
	i := slices.IndexFunc(sess.overrides, func(o store.Override) bool { return o.OpKey == opKey && o.Case == caseName })
	if i >= 0 {
		opts.Example = caseName
		opts = sess.overrides[i].Apply(opts)
		secrets = sess.secretNamed(sess.overrides[i].Params, sess.overrides[i].Headers)
	}
	return overlay(opts, call), secrets
}

func (sess session) secretNamed(groups ...map[string]string) []env.Var {
	vars := sess.varMap(false)
	var out []env.Var
	for _, group := range groups {
		out = append(out, secretEntries(group, vars)...)
	}
	return out
}

func secretEntries(values, vars map[string]string) []env.Var {
	var out []env.Var
	for name, raw := range values {
		if !env.LooksSecret(name) {
			continue
		}
		value, _ := env.Expand(raw, vars)
		out = append(out, env.Var{Key: name, Value: value, Secret: true})
	}
	return out
}

// overlay puts the values a tool call names on top of base.
func overlay(base, call openapi.ResolveOptions) openapi.ResolveOptions {
	if call.Server != "" {
		base.Server = call.Server
	}
	params := map[string]string{}
	maps.Copy(params, base.Params)
	maps.Copy(params, call.Params)
	headers := map[string]string{}
	maps.Copy(headers, base.Headers)
	maps.DeleteFunc(headers, func(name, _ string) bool { return hasName(call.Headers, name) })
	maps.Copy(headers, call.Headers)
	base.Params, base.Headers = params, headers
	if call.HasBody {
		base.Body, base.HasBody = call.Body, true
	}
	return base
}

func hasName(headers map[string]string, name string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Keys(headers)), func(k string) bool { return strings.EqualFold(k, name) })
}

type buildInput struct {
	document string
	doc      *openapi.Document
	op       openapi.Operation
	call     openapi.ResolveOptions
	useSaved bool
}

// built is an operation's request twice: to send, and to show with secrets masked.
type built struct {
	send    core.Request
	echo    core.Request
	unknown []string
	secrets []env.Var
}

func (sess session) build(in buildInput) (built, error) {
	opts, secrets := in.call, []env.Var(nil)
	if in.useSaved {
		opts, secrets = sess.withSavedEdits(in.document, in.op, in.call)
	}
	for _, v := range sess.vars {
		if v.Masked() {
			secrets = append(secrets, v)
		}
	}
	out := built{secrets: secrets}

	var err error
	out.send, out.unknown, err = env.ResolveRequest(in.op, opts, sess.varMap(false), nil)
	if err == nil {
		out.echo, _, err = env.ResolveRequest(in.op, opts, sess.varMap(true), env.ReadableReplacer(maskedValue))
	}
	if len(out.unknown) > 0 {
		return out, &unknownVarsError{names: out.unknown, env: sess.envName}
	}
	if err != nil {
		return out, cli.ClassifyResolveError(false, in.doc, in.op.DisplayName(), err)
	}
	return out, nil
}

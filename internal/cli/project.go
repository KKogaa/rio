package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
)

// MaskedValue replaces secret values in anything shown to a caller.
const MaskedValue = "***"

// UnknownVarsError reports the variables a request could not expand, by name only.
type UnknownVarsError struct {
	Names []string
	Env   string
}

func (e *UnknownVarsError) Error() string {
	name := e.Env
	if name == "" {
		name = "none"
	}
	return fmt.Sprintf("unknown variables: %s (environment %s); no request was sent", strings.Join(e.Names, ", "), name)
}

// UnknownEnvironmentError reports an environment the project does not have.
type UnknownEnvironmentError struct {
	Name string
}

func (e *UnknownEnvironmentError) Error() string {
	return fmt.Sprintf("unknown environment %q", e.Name)
}

// Project is what the local store holds for a specs directory, with one
// environment selected.
type Project struct {
	EnvName   string
	Active    string
	Envs      []env.Environment
	vars      []env.Var
	overrides []store.Override
	servers   map[string]string
}

// LoadProject reads dir's state from st and selects environment, or the active
// one when it is empty.
func LoadProject(ctx context.Context, st *store.Store, dir, environment string) (Project, error) {
	project, err := readProject(ctx, st, dir)
	if err != nil {
		return Project{}, err
	}
	name := environment
	if name == "" {
		name = project.Active
	}
	i := slices.IndexFunc(project.Envs, func(e env.Environment) bool { return e.Name == name })
	if i >= 0 {
		project.EnvName, project.vars = name, project.Envs[i].Vars
		return project, nil
	}
	if environment != "" {
		return Project{}, &UnknownEnvironmentError{Name: environment}
	}
	return project, nil
}

func readProject(ctx context.Context, st *store.Store, dir string) (project Project, err error) {
	if st == nil {
		return Project{}, nil
	}
	if project.Envs, err = st.Environments(ctx, dir); err != nil {
		return Project{}, err
	}
	if project.Active, err = st.ActiveEnvironment(ctx, dir); err != nil {
		return Project{}, err
	}
	if project.overrides, err = st.Overrides(ctx, dir); err != nil {
		return Project{}, err
	}
	project.servers, err = st.DocServers(ctx, dir)
	return project, err
}

// Vars are the values of the selected environment, with secrets replaced by
// MaskedValue when masked is set.
func (p Project) Vars(masked bool) map[string]string {
	out := make(map[string]string, len(p.vars))
	for _, v := range p.vars {
		out[v.Key] = v.Value
		if masked && v.Masked() {
			out[v.Key] = MaskedValue
		}
	}
	return out
}

// withTemplates adds values that reference variables. One that cannot be expanded
// leaves its name undefined, so a request using it reports it as unknown.
func (p Project) withTemplates(templates, extra map[string]string, secretKeys []string) Project {
	known, public := p.Vars(false), p.publicVars()
	maps.Copy(known, extra)
	maps.Copy(public, extra)
	for _, key := range secretKeys {
		delete(public, key)
	}
	expanded := map[string]string{}
	var secrets, unresolved []string
	for key, template := range templates {
		value, unknown := env.Expand(template, known)
		if len(unknown) > 0 {
			unresolved = append(unresolved, key)
			continue
		}
		expanded[key] = value
		if _, hidden := env.Expand(template, public); len(hidden) > 0 {
			secrets = append(secrets, key)
		}
	}
	p.vars = slices.DeleteFunc(slices.Clone(p.vars), func(v env.Var) bool { return slices.Contains(unresolved, v.Key) })
	return p.withVars(expanded, secrets)
}

func (p Project) publicVars() map[string]string {
	out := p.Vars(false)
	for _, v := range p.vars {
		if v.Masked() {
			delete(out, v.Key)
		}
	}
	return out
}

func (p Project) withVars(extra map[string]string, secretKeys []string) Project {
	vars := slices.Clone(p.vars)
	for key, value := range extra {
		secret := slices.Contains(secretKeys, key) || slices.ContainsFunc(p.vars, func(v env.Var) bool { return v.Key == key && v.Masked() })
		vars = append(vars, env.Var{Key: key, Value: value, Secret: secret})
	}
	p.vars = vars
	return p
}

// BuildInput is one operation of a project and what the caller puts on it.
type BuildInput struct {
	Document   string
	Doc        *openapi.Document
	Operation  openapi.Operation
	Call       openapi.ResolveOptions
	SavedEdits bool
}

// Built is an operation's request twice: to send, and to show with secrets masked.
type Built struct {
	Send    core.Request
	Echo    core.Request
	Unknown []string
	Secrets []env.Var
}

// Build layers the saved edit and then the call over the operation's case, and
// expands the environment.
func (p Project) Build(in BuildInput) (Built, error) {
	opts, secrets := in.Call, []env.Var(nil)
	if in.SavedEdits {
		opts, secrets = p.withSavedEdits(in.Document, in.Operation, in.Call)
	}
	for _, v := range p.vars {
		if v.Masked() {
			secrets = append(secrets, v)
		}
	}
	out := Built{Secrets: secrets}

	var err error
	out.Send, out.Unknown, err = env.ResolveRequest(in.Operation, opts, p.Vars(false), nil)
	if err == nil {
		out.Echo, _, err = env.ResolveRequest(in.Operation, opts, p.Vars(true), env.ReadableReplacer(MaskedValue))
	}
	if len(out.Unknown) > 0 {
		return out, &UnknownVarsError{Names: out.Unknown, Env: p.EnvName}
	}
	if err != nil {
		return out, ClassifyResolveError(false, in.Doc, in.Operation.DisplayName(), err)
	}
	return out, nil
}

func (p Project) withSavedEdits(document string, op openapi.Operation, call openapi.ResolveOptions) (openapi.ResolveOptions, []env.Var) {
	opts := openapi.ResolveOptions{Example: call.Example, Server: env.ServerFor(op, p.servers[document])}
	caseName := call.Example
	if caseName == "" && len(op.Examples) > 0 {
		caseName = op.Examples[0]
	}
	var secrets []env.Var
	opKey := store.OpKey(document, op.Method, op.Path)
	i := slices.IndexFunc(p.overrides, func(o store.Override) bool { return o.OpKey == opKey && o.Case == caseName })
	if i >= 0 {
		opts.Example = caseName
		opts = p.overrides[i].Apply(opts)
		secrets = p.secretNamed(p.overrides[i].Params, p.overrides[i].Headers)
	}
	return overlay(opts, call), secrets
}

func (p Project) secretNamed(groups ...map[string]string) []env.Var {
	vars := p.Vars(false)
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

func overlay(base, call openapi.ResolveOptions) openapi.ResolveOptions {
	if call.Server != "" {
		base.Server = call.Server
	}
	params := map[string]string{}
	maps.Copy(params, base.Params)
	maps.Copy(params, call.Params)
	headers := map[string]string{}
	maps.Copy(headers, base.Headers)
	maps.DeleteFunc(headers, func(name, _ string) bool { return hasHeader(call.Headers, name) })
	maps.Copy(headers, call.Headers)
	base.Params, base.Headers = params, headers
	if call.HasBody {
		base.Body, base.HasBody = call.Body, true
	}
	return base
}

func hasHeader(headers map[string]string, name string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Keys(headers)), func(k string) bool { return strings.EqualFold(k, name) })
}

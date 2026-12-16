package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
)

type HostCheck func(prepared cli.PreparedProjectSend, rawURL string) error

type Runner struct {
	Store        *store.Store
	Timeout      time.Duration
	Transport    http.RoundTripper
	HostCheck    HostCheck
	MinSecretLen int
	OnStep       func(StepResult)
	// Secrets are hidden from the output besides those of the run itself.
	Secrets []env.Var
	// OnSecrets receives, after the run, every value it treated as a secret.
	OnSecrets func([]env.Var)
}

type RunOptions struct {
	Vars map[string]string
}

type run struct {
	Runner
	workflow   Workflow
	vars       map[string]string
	extracted  map[string]string
	secretKeys []string
	secrets    []env.Var
	records    []stepRecord
	setupErr   error
	stopped    bool
}

func (r Runner) Run(ctx context.Context, w Workflow, opts RunOptions) RunResult {
	start := time.Now()
	state := &run{Runner: r, workflow: w, vars: opts.Vars, secrets: append(varList(opts.Vars), r.Secrets...), extracted: map[string]string{}}
	state.setupErr = state.collectSecrets(ctx)
	for i, step := range w.Steps {
		state.advance(ctx, i, step)
	}

	if r.OnSecrets != nil {
		r.OnSecrets(state.secrets)
	}

	out := tally(w, state.results())
	out.DurationMS = time.Since(start).Milliseconds()
	return out
}

func (s *run) results() []StepResult {
	scrub := s.scrubber()
	steps := make([]StepResult, len(s.records))
	for i, record := range s.records {
		steps[i] = record.scrubbed(scrub)
	}
	return steps
}

func varList(values map[string]string) []env.Var {
	out := make([]env.Var, 0, len(values))
	for key, value := range values {
		out = append(out, env.Var{Key: key, Value: value})
	}
	return out
}

func allVars(environments []env.Environment) []env.Var {
	var out []env.Var
	for _, environment := range environments {
		out = append(out, environment.Vars...)
	}
	return out
}

// resolvableProjectDirs leaves out the steps whose project is invalid, which
// report it themselves when they run.
func (w Workflow) resolvableProjectDirs() []string {
	var dirs []string
	for _, step := range w.Steps {
		if dir, err := w.ProjectDir(step); err == nil {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func (s *run) collectSecrets(ctx context.Context) error {
	for _, dir := range s.workflow.resolvableProjectDirs() {
		project, err := cli.LoadProject(ctx, s.Store, dir, "")
		if err != nil {
			return fmt.Errorf("read environments of %s: %w", dir, err)
		}
		s.secrets = append(s.secrets, allVars(project.Envs)...)
	}
	return nil
}

func (s *run) scrubber() *strings.Replacer {
	return env.SecretReplacer(s.secrets, s.MinSecretLen, func(string) string { return cli.MaskedValue })
}

func (s *run) emit(record stepRecord) {
	if s.OnStep != nil {
		s.OnStep(record.scrubbed(s.scrubber()))
	}
}

func (s *run) advance(ctx context.Context, index int, step Step) {
	record := stepRecord{result: StepResult{
		Index:     index + 1,
		Name:      step.Name,
		Project:   step.Project,
		Operation: step.Operation,
		Status:    StatusSkipped,
	}}
	if !s.stopped && ctx.Err() == nil {
		s.execute(ctx, step, &record)
	}
	s.records = append(s.records, record)
	s.emit(record)
}

func (s *run) execute(ctx context.Context, step Step, record *stepRecord) {
	record.result.Status = StatusRunning
	s.emit(*record)
	start := time.Now()
	err := s.perform(ctx, step, record)
	record.result.DurationMS = time.Since(start).Milliseconds()
	record.result.Status = StatusPassed
	if err == nil {
		return
	}
	record.result.Status = StatusFailed
	record.result.Error = err.Error()
	record.result.ErrorKind = errorKind(err)
	s.stopped = !step.ContinueOnFailure
}

type stepError struct {
	kind ErrorKind
	err  error
}

func (e *stepError) Error() string { return e.err.Error() }

func (e *stepError) Unwrap() error { return e.err }

func errorKind(err error) ErrorKind {
	var refused *refusedError
	if errors.As(err, &refused) {
		return ErrorHost
	}
	var unknown *cli.UnknownVarsError
	if errors.As(err, &unknown) {
		return ErrorUnknownVars
	}
	var failure *stepError
	if errors.As(err, &failure) {
		return failure.kind
	}
	return ErrorLoad
}

func (s *run) perform(ctx context.Context, step Step, record *stepRecord) error {
	if s.setupErr != nil {
		return &stepError{ErrorLoad, s.setupErr}
	}
	prepared, err := s.prepare(ctx, step, record)
	if err != nil {
		return &stepError{ErrorLoad, err}
	}
	expected, err := expectedValues(step.Expect.Body, prepared.Vars, prepared.Env)
	if err != nil {
		return err
	}
	resp, err := s.send(ctx, prepared, record)
	// Before any return: the response is shown even when the step fails.
	s.secrets = append(s.secrets, responseSecrets(step.Extract, resp)...)
	if err != nil {
		return &stepError{ErrorTransport, err}
	}
	record.result.Checks = evaluate(step.Expect.Status, expected, resp)
	if err := failedChecks(record.result.Checks); err != nil {
		return &stepError{ErrorAssertion, err}
	}
	found, err := extractAll(step.Extract, resp)
	if err != nil {
		return &stepError{ErrorExtract, err}
	}
	s.keep(found, record)
	return nil
}

func (s *run) keep(found extracted, record *stepRecord) {
	if len(found.values) == 0 {
		return
	}
	s.secretKeys = append(s.secretKeys, found.secretKeys...)
	maps.Copy(s.extracted, found.values)
	record.result.Extracted = s.masked(found.values)
}

func (s *run) masked(values map[string]string) map[string]string {
	out := maps.Clone(values)
	for name := range out {
		if slices.Contains(s.secretKeys, name) || env.LooksSecret(name) {
			out[name] = cli.MaskedValue
		}
	}
	return out
}

func (s *run) prepare(ctx context.Context, step Step, record *stepRecord) (cli.PreparedProjectSend, error) {
	dir, err := s.workflow.ProjectDir(step)
	if err != nil {
		return cli.PreparedProjectSend{}, err
	}
	overlay, err := step.overlay()
	if err != nil {
		return cli.PreparedProjectSend{}, err
	}
	extra := maps.Clone(s.extracted)
	for key, value := range s.vars {
		if _, found := extra[key]; !found {
			extra[key] = value
		}
	}
	prepared, err := cli.PrepareProjectSend(ctx, s.Store, cli.ProjectSendInput{
		Dir:        dir,
		Document:   step.Document,
		Selector:   step.Operation,
		Case:       step.Case,
		Env:        step.Env,
		SavedEdits: step.SavedEdits == nil || *step.SavedEdits,
		Overlay:    overlay,
		Templates:  s.workflow.Vars,
		ExtraVars:  extra,
		SecretKeys: s.secretKeys,
	})
	s.secrets = append(s.secrets, prepared.Secrets...)
	record.result.Env = prepared.Env
	if prepared.Echo.URL != "" {
		echo := cli.PreparedSend{RelPath: prepared.RelPath, Operation: prepared.Operation, Request: prepared.Echo}
		request := cli.BuildSendOutput(echo, core.Response{}).Request
		record.result.Request = &request
	}
	return prepared, err
}

func (s Step) overlay() (openapi.ResolveOptions, error) {
	out := openapi.ResolveOptions{Params: s.Params, Headers: s.Headers, Body: s.Body, HasBody: s.HasBody || s.Body != nil}
	if _, isText := s.Body.(string); isText || s.Body == nil {
		return out, nil
	}
	encoded, err := env.EncodeJSON(s.Body)
	if err != nil {
		return openapi.ResolveOptions{}, fmt.Errorf("body: %w", err)
	}
	out.Body = json.RawMessage(encoded)
	return out, nil
}

type refusedError struct{ err error }

func (e *refusedError) Error() string { return e.err.Error() }

func (e *refusedError) Unwrap() error { return e.err }

func (s *run) checkHost(prepared cli.PreparedProjectSend, rawURL string) error {
	if s.HostCheck == nil {
		return nil
	}
	if err := s.HostCheck(prepared, rawURL); err != nil {
		return &refusedError{err}
	}
	return nil
}

// maxRedirects is net/http's own limit, which setting CheckRedirect replaces.
func maxRedirects() int { return 10 }

func (s *run) send(ctx context.Context, prepared cli.PreparedProjectSend, record *stepRecord) (core.Response, error) {
	if err := s.checkHost(prepared, prepared.Request.URL); err != nil {
		return core.Response{}, err
	}
	client := &http.Client{
		Timeout:   s.Timeout,
		Transport: s.Transport,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects() {
				return fmt.Errorf("stopped after %d redirects", len(via))
			}
			return s.checkHost(prepared, next.URL.String())
		},
	}
	resp, err := core.NewHTTPExecutorWithClient(client).Execute(ctx, prepared.Request)
	record.result.Sent = !isInvalidRequest(err)
	if resp.StatusCode != 0 {
		record.response = &resp
	}
	if err != nil {
		return resp, maskedRequestError(err, prepared.Echo.URL)
	}
	return resp, nil
}

func isInvalidRequest(err error) bool {
	var requestErr *core.RequestError
	return errors.As(err, &requestErr) && requestErr.Kind == core.ErrKindInvalidRequest
}

func maskedRequestError(err error, maskedURL string) error {
	var requestErr *core.RequestError
	if !errors.As(err, &requestErr) {
		return err
	}
	clean := *requestErr
	clean.URL = maskedURL
	var urlErr *url.Error
	if errors.As(requestErr.Err, &urlErr) {
		clean.Err = urlErr.Err
	}
	return &clean
}

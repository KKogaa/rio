package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type ListOperationsInput struct {
	Document string `json:"document,omitempty" jsonschema:"OpenAPI document path relative to the served directory; omit to list every document"`
}

type ListOperationsOutput struct {
	Operations []cli.OperationSummary `json:"operations"`
}

type GetOperationInput struct {
	Document  string `json:"document,omitempty" jsonschema:"OpenAPI document path relative to the served directory"`
	Operation string `json:"operation" jsonschema:"operationId or 'METHOD /path'"`
	Example   string `json:"example,omitempty" jsonschema:"named example to preview"`

	Environment   string `json:"environment,omitempty" jsonschema:"environment whose {{var}} values fill the request; default the active one"`
	UseSavedEdits *bool  `json:"use_saved_edits,omitempty" jsonschema:"apply the request edits saved in the rio TUI; default true"`
}

type GetOperationOutput struct {
	Document     string            `json:"document"`
	Operation    openapi.Operation `json:"operation"`
	Request      *core.Request     `json:"request,omitempty"`
	ResolveError string            `json:"resolve_error,omitempty"`
}

type SendOperationInput struct {
	Document  string            `json:"document,omitempty" jsonschema:"OpenAPI document path relative to the served directory"`
	Operation string            `json:"operation" jsonschema:"operationId or 'METHOD /path'"`
	Example   string            `json:"example,omitempty" jsonschema:"named example to use"`
	Server    string            `json:"server,omitempty" jsonschema:"server URL override; its host must be allowed"`
	Params    map[string]string `json:"params,omitempty" jsonschema:"parameter value overrides by name"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"request header overrides"`
	Body      any               `json:"body,omitempty" jsonschema:"request body override: a JSON value, or a string sent raw"`

	Environment   string `json:"environment,omitempty" jsonschema:"environment whose {{var}} values fill the request; default the active one"`
	UseSavedEdits *bool  `json:"use_saved_edits,omitempty" jsonschema:"apply the request edits saved in the rio TUI; default true"`
}

type ResponseResult struct {
	StatusCode    int         `json:"status_code"`
	Status        string      `json:"status"`
	Headers       http.Header `json:"headers"`
	ContentType   string      `json:"content_type"`
	DurationMS    int64       `json:"duration_ms"`
	Body          string      `json:"body"`
	BodyTruncated bool        `json:"body_truncated"`
	BodyBytes     int         `json:"body_bytes"`
}

type SendResult struct {
	Request  cli.RequestSummary `json:"request"`
	Response ResponseResult     `json:"response"`
}

type GetLastResponseInput struct{}

type SaveCaseInput struct {
	Document  string            `json:"document,omitempty" jsonschema:"OpenAPI document path relative to the served directory"`
	Operation string            `json:"operation" jsonschema:"operationId or 'METHOD /path'"`
	Name      string            `json:"name" jsonschema:"case name"`
	Server    string            `json:"server,omitempty" jsonschema:"server URL to store with the case"`
	Params    map[string]string `json:"params,omitempty" jsonschema:"parameter values"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"request headers"`
	Body      any               `json:"body,omitempty" jsonschema:"request body"`
	Overwrite bool              `json:"overwrite,omitempty" jsonschema:"replace an existing case with the same name"`
}

type SaveCaseOutput struct {
	Document  string `json:"document"`
	Operation string `json:"operation"`
	Case      string `json:"case"`
	Companion bool   `json:"companion"`
}

func (s *service) register(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{Name: "list_environments", Description: "List the environments of the served directory and their variables; secret values are shown as ***."}, s.listEnvironments)
	sdk.AddTool(server, &sdk.Tool{Name: "list_operations", Description: "List the operations of the OpenAPI documents rio serves."}, s.listOperations)
	sdk.AddTool(server, &sdk.Tool{Name: "get_operation", Description: "Show an operation and a preview of the request rio would send. Nothing is sent."}, s.getOperation)
	sdk.AddTool(server, &sdk.Tool{Name: "send_operation", Description: "Send the HTTP request for an operation, like 'rio send', and return the response."}, s.sendOperation)
	sdk.AddTool(server, &sdk.Tool{Name: "get_last_response", Description: "Return the result of the last successful send_operation in this session."}, s.getLastResponse)
	sdk.AddTool(server, &sdk.Tool{Name: "save_case", Description: "Save a named test case for an operation into a rio-owned OpenAPI document; a contract rio does not own gets a companion .rio.yaml file."}, s.saveCase)
	sdk.AddTool(server, &sdk.Tool{Name: "list_workflows", Description: "List the user's workflows: ordered API calls, possibly across projects."}, s.listWorkflows)
	sdk.AddTool(server, &sdk.Tool{Name: "run_workflow", Description: "Run a workflow by name, sending its requests in order, like 'rio workflow run'."}, s.runWorkflow)
}

func (s *service) listOperations(ctx context.Context, _ *sdk.CallToolRequest, in ListOperationsInput) (*sdk.CallToolResult, ListOperationsOutput, error) {
	if in.Document == "" && s.opts.Document == "" {
		ops, err := cli.DiscoverOperations(ctx, s.opts.Root)
		return nil, ListOperationsOutput{Operations: ops}, err
	}
	rel, err := s.resolveDocument(in.Document)
	if err != nil {
		return nil, ListOperationsOutput{}, err
	}
	docs := []string{rel}
	if in.Document == "" {
		if _, statErr := os.Stat(filepath.Join(s.opts.Root, filepath.FromSlash(openapi.CompanionPath(rel)))); statErr == nil {
			docs = append(docs, openapi.CompanionPath(rel))
		}
	}
	ops := []cli.OperationSummary{}
	for _, d := range docs {
		doc, relPath, err := cli.LoadDocument(ctx, s.opts.Root, d)
		if err != nil {
			return nil, ListOperationsOutput{}, cli.ClassifyLoadError(false, d, err)
		}
		ops = append(ops, summarize(doc, relPath)...)
	}
	return nil, ListOperationsOutput{Operations: ops}, nil
}

func summarize(doc *openapi.Document, relPath string) []cli.OperationSummary {
	var out []cli.OperationSummary
	for _, op := range doc.Operations() {
		out = append(out, cli.OperationSummary{
			Document:    relPath,
			OperationID: op.OperationID,
			Method:      op.Method,
			Path:        op.Path,
			Summary:     op.Summary,
			Examples:    op.Examples,
		})
	}
	return out
}

func (s *service) getOperation(ctx context.Context, _ *sdk.CallToolRequest, in GetOperationInput) (*sdk.CallToolResult, GetOperationOutput, error) {
	rel, err := s.resolveDocument(in.Document)
	if err != nil {
		return nil, GetOperationOutput{}, err
	}
	doc, relPath, op, err := cli.LoadOperation(ctx, false, s.opts.Root, rel, in.Operation)
	if err != nil {
		return nil, GetOperationOutput{}, err
	}
	project, err := s.loadProject(ctx, in.Environment)
	if err != nil {
		return nil, GetOperationOutput{}, err
	}
	req, err := project.Build(cli.BuildInput{
		Document:   relPath,
		Doc:        doc,
		Operation:  op,
		Call:       openapi.ResolveOptions{Example: in.Example},
		SavedEdits: useSavedEdits(in.UseSavedEdits),
	})
	scrub := s.scrubber(project, req.Secrets)
	out := GetOperationOutput{Document: relPath, Operation: op}
	if err != nil {
		out.ResolveError = scrub.Replace(err.Error())
	}
	if err == nil || len(req.Unknown) > 0 && req.Echo.URL != "" {
		out.Request = previewRequest(req.Echo, scrub)
	}
	return nil, out, nil
}

func useSavedEdits(flag *bool) bool {
	return flag == nil || *flag
}

func previewRequest(req core.Request, scrub *strings.Replacer) *core.Request {
	clean := cli.ScrubRequest(cli.RequestSummary{URL: req.URL, Headers: req.Headers, Body: req.Body}, scrub)
	req.URL, req.Headers, req.Body = clean.URL, clean.Headers, clean.Body
	return &req
}

func (s *service) sendOperation(ctx context.Context, _ *sdk.CallToolRequest, in SendOperationInput) (*sdk.CallToolResult, SendResult, error) {
	rel, err := s.resolveDocument(in.Document)
	if err != nil {
		return nil, SendResult{}, err
	}
	doc, relPath, op, err := cli.LoadOperation(ctx, false, s.opts.Root, rel, in.Operation)
	if err != nil {
		return nil, SendResult{}, err
	}
	project, err := s.loadProject(ctx, in.Environment)
	if err != nil {
		return nil, SendResult{}, err
	}
	req, err := project.Build(cli.BuildInput{
		Document:  relPath,
		Doc:       doc,
		Operation: op,
		Call: openapi.ResolveOptions{
			Server:  in.Server,
			Example: in.Example,
			Params:  in.Params,
			Headers: in.Headers,
			Body:    in.Body,
			HasBody: in.Body != nil,
		},
		SavedEdits: useSavedEdits(in.UseSavedEdits),
	})
	scrub := s.scrubber(project, req.Secrets)
	if err != nil {
		return nil, SendResult{}, scrubError(err, scrub)
	}
	s.rememberSecrets(req.Secrets)
	resp, err := s.execute(ctx, req.Send, allowedHosts(doc, op, project.Vars(false)))
	if err != nil {
		return nil, SendResult{}, scrubError(err, scrub)
	}

	bodyBytes := len(resp.RawBody)
	resp = env.ScrubResponse(resp, scrub)
	summary := cli.BuildSendOutput(cli.PreparedSend{Document: doc, RelPath: relPath, Operation: op, Request: req.Echo}, resp)
	body, truncated := truncateBody(resp.RawBody, s.opts.MaxBodyBytes)
	result := SendResult{
		Request: cli.ScrubRequest(summary.Request, scrub),
		Response: ResponseResult{
			StatusCode:    resp.StatusCode,
			Status:        scrub.Replace(resp.Status),
			Headers:       cli.ScrubHeader(summary.Response.Headers, scrub),
			ContentType:   scrub.Replace(resp.ContentType),
			DurationMS:    summary.Response.DurationMS,
			Body:          body,
			BodyTruncated: truncated,
			BodyBytes:     bodyBytes,
		},
	}
	s.mu.Lock()
	s.last = &result
	s.mu.Unlock()
	return nil, result, nil
}

func (s *service) execute(ctx context.Context, req core.Request, docHosts []string) (core.Response, error) {
	if err := checkHost(req.URL, docHosts, s.opts.AllowedHosts, s.opts.ConfigPath); err != nil {
		return core.Response{}, err
	}
	client := &http.Client{
		Timeout:   s.opts.Timeout,
		Transport: s.opts.Transport,
		CheckRedirect: func(next *http.Request, _ []*http.Request) error {
			return checkHost(next.URL.String(), docHosts, s.opts.AllowedHosts, s.opts.ConfigPath)
		},
	}
	resp, err := core.NewHTTPExecutorWithClient(client).Execute(ctx, req)
	if err != nil {
		return core.Response{}, cli.FromRequestError(false, err)
	}
	return resp, nil
}

func (s *service) getLastResponse(context.Context, *sdk.CallToolRequest, GetLastResponseInput) (*sdk.CallToolResult, SendResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		return nil, SendResult{}, errors.New("no request has been sent in this session")
	}
	return nil, *s.last, nil
}

func (s *service) saveCase(ctx context.Context, _ *sdk.CallToolRequest, in SaveCaseInput) (*sdk.CallToolResult, SaveCaseOutput, error) {
	rel, err := s.resolveDocument(in.Document)
	if err != nil {
		return nil, SaveCaseOutput{}, err
	}
	doc, _, op, err := cli.LoadOperation(ctx, false, s.opts.Root, rel, in.Operation)
	if err != nil {
		return nil, SaveCaseOutput{}, err
	}
	if err := s.checkSavedServer(ctx, doc, op, in.Server); err != nil {
		return nil, SaveCaseOutput{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	docPath := filepath.Join(s.opts.Root, filepath.FromSlash(rel))
	written, err := openapi.SaveCaseOwned(ctx, docPath, op, openapi.CaseSpec{
		Name:      in.Name,
		Server:    in.Server,
		Params:    in.Params,
		Headers:   in.Headers,
		Body:      in.Body,
		Overwrite: in.Overwrite,
	})
	if err != nil {
		return nil, SaveCaseOutput{}, err
	}
	writtenRel, err := filepath.Rel(s.opts.Root, written)
	if err != nil {
		return nil, SaveCaseOutput{}, fmt.Errorf("relativize %s: %w", written, err)
	}
	return nil, SaveCaseOutput{
		Document:  filepath.ToSlash(writtenRel),
		Operation: op.DisplayName(),
		Case:      in.Name,
		Companion: written != docPath,
	}, nil
}

// checkSavedServer keeps a saved case from adding a host that sends would refuse,
// which would otherwise let a call reach any host with the environment's secrets.
func (s *service) checkSavedServer(ctx context.Context, doc *openapi.Document, op openapi.Operation, server string) error {
	if server == "" || slices.Contains(slices.Concat(doc.Servers, op.Servers), server) {
		return nil
	}
	project, err := s.loadProject(ctx, "")
	if err != nil {
		return err
	}
	vars := project.Vars(false)
	expanded, unknown := env.Expand(server, vars)
	if len(unknown) > 0 {
		return fmt.Errorf("unknown variables in server: %s", strings.Join(unknown, ", "))
	}
	if err := checkHost(expanded, allowedHosts(doc, op, vars), s.opts.AllowedHosts, s.opts.ConfigPath); err != nil {
		return scrubError(err, s.scrubber(project, nil))
	}
	return nil
}

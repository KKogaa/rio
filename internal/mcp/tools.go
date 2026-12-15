package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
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
	sdk.AddTool(server, &sdk.Tool{Name: "list_operations", Description: "List the operations of the OpenAPI documents rio serves."}, s.listOperations)
	sdk.AddTool(server, &sdk.Tool{Name: "get_operation", Description: "Show an operation and a preview of the request rio would send. Nothing is sent."}, s.getOperation)
	sdk.AddTool(server, &sdk.Tool{Name: "send_operation", Description: "Send the HTTP request for an operation, like 'rio send', and return the response."}, s.sendOperation)
	sdk.AddTool(server, &sdk.Tool{Name: "get_last_response", Description: "Return the result of the last successful send_operation in this session."}, s.getLastResponse)
	sdk.AddTool(server, &sdk.Tool{Name: "save_case", Description: "Save a named test case for an operation into a rio-owned OpenAPI document; a contract rio does not own gets a companion .rio.yaml file."}, s.saveCase)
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
	_, relPath, op, err := cli.LoadOperation(ctx, false, s.opts.Root, rel, in.Operation)
	if err != nil {
		return nil, GetOperationOutput{}, err
	}
	out := GetOperationOutput{Document: relPath, Operation: op}
	req, err := op.Resolve(openapi.ResolveOptions{Example: in.Example})
	if err != nil {
		out.ResolveError = err.Error()
		return nil, out, nil
	}
	out.Request = &req
	return nil, out, nil
}

func (s *service) sendOperation(ctx context.Context, _ *sdk.CallToolRequest, in SendOperationInput) (*sdk.CallToolResult, SendResult, error) {
	rel, err := s.resolveDocument(in.Document)
	if err != nil {
		return nil, SendResult{}, err
	}
	prepared, err := cli.PrepareSend(ctx, false, cli.SendInput{
		Dir:      s.opts.Root,
		Document: rel,
		Selector: in.Operation,
		Resolve: openapi.ResolveOptions{
			Server:  in.Server,
			Example: in.Example,
			Params:  in.Params,
			Headers: in.Headers,
			Body:    in.Body,
			HasBody: in.Body != nil,
		},
	})
	if err != nil {
		return nil, SendResult{}, err
	}

	docHosts := allowedHosts(prepared.Document, prepared.Operation)
	if err := checkHost(prepared.Request.URL, docHosts, s.opts.AllowedHosts, s.opts.ConfigPath); err != nil {
		return nil, SendResult{}, err
	}

	client := &http.Client{
		Timeout:   s.opts.Timeout,
		Transport: s.opts.Transport,
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			return checkHost(req.URL.String(), docHosts, s.opts.AllowedHosts, s.opts.ConfigPath)
		},
	}
	resp, err := core.NewHTTPExecutorWithClient(client).Execute(ctx, prepared.Request)
	if err != nil {
		return nil, SendResult{}, cli.FromRequestError(false, err)
	}

	summary := cli.BuildSendOutput(prepared, resp)
	body, truncated := truncateBody(resp.RawBody, s.opts.MaxBodyBytes)
	result := SendResult{
		Request: summary.Request,
		Response: ResponseResult{
			StatusCode:    resp.StatusCode,
			Status:        resp.Status,
			Headers:       summary.Response.Headers,
			ContentType:   resp.ContentType,
			DurationMS:    summary.Response.DurationMS,
			Body:          body,
			BodyTruncated: truncated,
			BodyBytes:     len(resp.RawBody),
		},
	}
	s.mu.Lock()
	s.last = &result
	s.mu.Unlock()
	return nil, result, nil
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
	s.mu.Lock()
	defer s.mu.Unlock()

	_, _, op, err := cli.LoadOperation(ctx, false, s.opts.Root, rel, in.Operation)
	if err != nil {
		return nil, SaveCaseOutput{}, err
	}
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

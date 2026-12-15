package cli

import (
	"context"
	"net/http"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
)

type SendOutput struct {
	Request  RequestSummary  `json:"request"`
	Response ResponseSummary `json:"response"`
}

type RequestSummary struct {
	Name        string            `json:"name"`
	Document    string            `json:"document,omitempty"`
	OperationID string            `json:"operation_id,omitempty"`
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        any               `json:"body,omitempty"`
}

type ResponseSummary struct {
	StatusCode  int         `json:"status_code"`
	Status      string      `json:"status"`
	Headers     http.Header `json:"headers"`
	Body        any         `json:"body,omitempty"`
	RawBody     string      `json:"raw_body"`
	ContentType string      `json:"content_type"`
	DurationMS  int64       `json:"duration_ms"`
}

// SendInput selects an operation and how to resolve it.
type SendInput struct {
	Dir      string
	Document string
	Selector string
	Resolve  openapi.ResolveOptions
}

// PreparedSend is a loaded document and operation with its resolved request.
type PreparedSend struct {
	Document  *openapi.Document
	RelPath   string
	Operation openapi.Operation
	Request   core.Request
}

// LoadOperation loads the document under dir and selects the operation.
func LoadOperation(ctx context.Context, jsonMode bool, dir, document, selector string) (*openapi.Document, string, openapi.Operation, error) {
	doc, relPath, err := LoadDocument(ctx, dir, document)
	if err != nil {
		return nil, "", openapi.Operation{}, ClassifyLoadError(jsonMode, document, err)
	}
	op, err := doc.Operation(selector)
	if err != nil {
		return nil, "", openapi.Operation{}, classifyResolveError(jsonMode, doc, selector, err)
	}
	return doc, relPath, op, nil
}

// PrepareSend loads the operation and resolves it into a request.
func PrepareSend(ctx context.Context, jsonMode bool, in SendInput) (PreparedSend, error) {
	doc, relPath, op, err := LoadOperation(ctx, jsonMode, in.Dir, in.Document, in.Selector)
	if err != nil {
		return PreparedSend{}, err
	}
	req, err := op.Resolve(in.Resolve)
	if err != nil {
		return PreparedSend{}, classifyResolveError(jsonMode, doc, in.Selector, err)
	}
	return PreparedSend{Document: doc, RelPath: relPath, Operation: op, Request: req}, nil
}

// BuildSendOutput summarizes a prepared request and its response.
func BuildSendOutput(p PreparedSend, resp core.Response) SendOutput {
	headers := resp.Headers
	if headers == nil {
		headers = http.Header{}
	}
	req := p.Request
	return SendOutput{
		Request: RequestSummary{
			Name:        req.Name,
			Document:    p.RelPath,
			OperationID: p.Operation.OperationID,
			Method:      req.Method,
			URL:         req.URL,
			Headers:     req.Headers,
			Body:        req.Body,
		},
		Response: ResponseSummary{
			StatusCode:  resp.StatusCode,
			Status:      resp.Status,
			Headers:     headers,
			Body:        resp.Body,
			RawBody:     resp.RawBody,
			ContentType: resp.ContentType,
			DurationMS:  resp.Duration.Milliseconds(),
		},
	}
}

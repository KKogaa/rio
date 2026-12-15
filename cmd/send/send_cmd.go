package send

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	Executor core.Executor
	WorkDir  string
}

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

var SendCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var (
		verbose          bool
		jsonOutput       bool
		failOnHTTPStatus bool
		serverOverride   string
		paramOverrides   []string
		headerOverrides  []string
		bodyOverride     string
		exampleOverride  string
	)

	cmd := &cobra.Command{
		Use:           "send <document> <operation>",
		Short:         "Send an HTTP request for an OpenAPI operation",
		SilenceUsage:  true,
		SilenceErrors: true,
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) == 0 {
				return nil, cobra.ShellCompDirectiveDefault
			}
			if len(args) == 1 {
				return completeOperationNames(cmd.Context(), opts, args[0], toComplete), cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := opts.WorkDir
			if dir == "" {
				var err error
				dir, err = os.Getwd()
				if err != nil {
					return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
				}
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
				if _, _, loadErr := cli.LoadDocument(ctx, dir, args[0]); errors.Is(loadErr, cli.ErrLegacySpecFormat) {
					return classifyLoadError(jsonOutput, args[0], loadErr)
				}
			}

			docPath, selector, err := parseSendArgs(args, jsonOutput)
			if err != nil {
				return err
			}

			params, err := parseParamOverrides(paramOverrides, jsonOutput)
			if err != nil {
				return err
			}

			headers, err := parseHeaderOverrides(headerOverrides, jsonOutput)
			if err != nil {
				return err
			}

			body, hasBody := parseBodyOverride(bodyOverride, cmd.Flags().Changed("body"))

			doc, relPath, err := cli.LoadDocument(ctx, dir, docPath)
			if err != nil {
				return classifyLoadError(jsonOutput, docPath, err)
			}

			op, err := doc.Operation(selector)
			if err != nil {
				return classifyResolveError(jsonOutput, doc, selector, err)
			}

			req, err := op.Resolve(openapi.ResolveOptions{
				Server:  serverOverride,
				Example: exampleOverride,
				Params:  params,
				Headers: headers,
				Body:    body,
				HasBody: hasBody,
			})
			if err != nil {
				return classifyResolveError(jsonOutput, doc, selector, err)
			}

			executor := opts.Executor
			if executor == nil {
				executor = core.NewHTTPExecutor(config.DefaultConfig().Timeout)
			}

			resp, err := executor.Execute(ctx, req)
			if err != nil {
				return cli.FromRequestError(jsonOutput, err)
			}

			payload := buildSendOutput(relPath, op, req, resp)
			out := cmd.OutOrStdout()
			if jsonOutput {
				if err := cli.WriteJSON(out, payload); err != nil {
					return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
				}
			} else {
				if err := writeHumanOutput(out, req, payload.Response, verbose); err != nil {
					return cli.NewCommandError(false, cli.ErrKindIO, err.Error(), err)
				}
			}

			if failOnHTTPStatus && resp.StatusCode >= http.StatusBadRequest {
				return &cli.CommandError{
					JSONMode: jsonOutput,
					Detail: cli.ErrorDetail{
						Kind:       cli.ErrKindHTTPStatus,
						Message:    fmt.Sprintf("request returned HTTP %s", resp.Status),
						Method:     req.Method,
						URL:        req.URL,
						StatusCode: resp.StatusCode,
					},
				}
			}

			return nil
		},
	}

	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Show verbose output")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output request summary and response as JSON")
	cmd.Flags().BoolVar(&failOnHTTPStatus, "fail", false, "Exit non-zero on HTTP 4xx or 5xx responses")
	cmd.Flags().StringVar(&serverOverride, "server", "", "Override the OpenAPI server URL")
	cmd.Flags().StringArrayVar(&paramOverrides, "param", nil, "Override a parameter value (name=value, repeatable)")
	cmd.Flags().StringArrayVar(&headerOverrides, "header", nil, "Override or add a request header ('Name: value', repeatable)")
	cmd.Flags().StringVar(&bodyOverride, "body", "", "Override the request body (JSON or raw string)")
	cmd.Flags().StringVar(&exampleOverride, "example", "", "Select a named example from the operation")

	return cmd
}

func parseSendArgs(args []string, jsonOutput bool) (string, string, error) {
	if len(args) != 2 {
		return "", "", cli.NewCommandError(
			jsonOutput,
			cli.ErrKindInvalidArgument,
			"expected <document> and <operation> (operationId or 'METHOD /path')",
			nil,
		)
	}
	if strings.TrimSpace(args[0]) == "" || strings.TrimSpace(args[1]) == "" {
		return "", "", cli.NewCommandError(
			jsonOutput,
			cli.ErrKindInvalidArgument,
			"document path and operation selector must be non-empty",
			nil,
		)
	}
	return args[0], args[1], nil
}

func parseParamOverrides(raw []string, jsonOutput bool) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	params := make(map[string]string, len(raw))
	for _, entry := range raw {
		name, value, found := strings.Cut(entry, "=")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return nil, cli.NewCommandError(
				jsonOutput,
				cli.ErrKindInvalidArgument,
				fmt.Sprintf("invalid --param %q: expected name=value", entry),
				nil,
			)
		}
		params[name] = value
	}
	return params, nil
}

func parseHeaderOverrides(raw []string, jsonOutput bool) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	headers := make(map[string]string, len(raw))
	for _, entry := range raw {
		name, value, found := strings.Cut(entry, ":")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			return nil, cli.NewCommandError(
				jsonOutput,
				cli.ErrKindInvalidArgument,
				fmt.Sprintf("invalid --header %q: expected 'Name: value'", entry),
				nil,
			)
		}
		headers[name] = strings.TrimSpace(value)
	}
	return headers, nil
}

func parseBodyOverride(raw string, changed bool) (any, bool) {
	if !changed {
		return nil, false
	}
	if raw == "" {
		return nil, true
	}
	var decoded any
	if err := json.Unmarshal([]byte(raw), &decoded); err == nil {
		return decoded, true
	}
	return raw, true
}

func classifyLoadError(jsonOutput bool, docPath string, err error) *cli.CommandError {
	kind := cli.ErrKindIO
	var parseErr *contracts.ParseError
	switch {
	case errors.Is(err, os.ErrNotExist):
		kind = cli.ErrKindSpecNotFound
	case errors.Is(err, cli.ErrLegacySpecFormat):
		kind = cli.ErrKindLegacySpecFormat
	case errors.Is(err, openapi.ErrNotOpenAPI) || errors.As(err, &parseErr):
		kind = cli.ErrKindInvalidSpec
	}
	return &cli.CommandError{
		JSONMode: jsonOutput,
		Detail: cli.ErrorDetail{
			Kind:    kind,
			Message: err.Error(),
			Target:  docPath,
		},
		Err: err,
	}
}

func classifyResolveError(jsonOutput bool, doc *openapi.Document, selector string, err error) *cli.CommandError {
	var opNotFound *openapi.OperationNotFoundError
	if errors.As(err, &opNotFound) {
		available := availableOperations(doc)
		msg := opNotFound.Error()
		if len(available) > 0 {
			msg = fmt.Sprintf("%s (available: %s)", msg, strings.Join(available, ", "))
		}
		return &cli.CommandError{
			JSONMode: jsonOutput,
			Detail: cli.ErrorDetail{
				Kind:      cli.ErrKindOperationNotFound,
				Message:   msg,
				Target:    selector,
				Available: available,
			},
			Err: err,
		}
	}

	var exNotFound *openapi.ExampleNotFoundError
	if errors.As(err, &exNotFound) {
		return &cli.CommandError{
			JSONMode: jsonOutput,
			Detail: cli.ErrorDetail{
				Kind:      cli.ErrKindExampleNotFound,
				Message:   exNotFound.Error(),
				Target:    exNotFound.Example,
				Available: slices.Clone(exNotFound.Available),
			},
			Err: err,
		}
	}

	var missingParam *openapi.MissingParameterError
	if errors.As(err, &missingParam) {
		return &cli.CommandError{
			JSONMode: jsonOutput,
			Detail: cli.ErrorDetail{
				Kind:      cli.ErrKindMissingParameter,
				Message:   missingParam.Error(),
				Target:    missingParam.Operation,
				Parameter: missingParam.Parameter,
				Location:  string(missingParam.Location),
			},
			Err: err,
		}
	}

	var missingServer *openapi.MissingServerURLError
	if errors.As(err, &missingServer) {
		return &cli.CommandError{
			JSONMode: jsonOutput,
			Detail: cli.ErrorDetail{
				Kind:      cli.ErrKindMissingServerURL,
				Message:   missingServer.Error(),
				Target:    missingServer.Operation,
				Available: slices.Clone(missingServer.Servers),
			},
			Err: err,
		}
	}

	return &cli.CommandError{
		JSONMode: jsonOutput,
		Detail: cli.ErrorDetail{
			Kind:    cli.ErrKindInvalidSpec,
			Message: err.Error(),
			Target:  selector,
		},
		Err: err,
	}
}

func availableOperations(doc *openapi.Document) []string {
	if doc == nil {
		return nil
	}
	ops := doc.Operations()
	if len(ops) == 0 {
		return nil
	}
	names := make([]string, 0, len(ops))
	for _, op := range ops {
		names = append(names, op.DisplayName())
	}
	return names
}

func buildSendOutput(document string, op openapi.Operation, req core.Request, resp core.Response) SendOutput {
	headers := resp.Headers
	if headers == nil {
		headers = http.Header{}
	}
	return SendOutput{
		Request: RequestSummary{
			Name:        req.Name,
			Document:    document,
			OperationID: op.OperationID,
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

func writeHumanOutput(out io.Writer, req core.Request, resp ResponseSummary, verbose bool) error {
	useColor := cli.IsTTY(out)
	green := cli.NewColor(useColor, color.FgGreen)
	if verbose {
		fmt.Fprintln(out, green.Sprint("Request:"))
		if err := cli.WritePrettyJSON(out, req, useColor); err != nil {
			return err
		}
		fmt.Fprintln(out, green.Sprint("Response:"))
	}
	return cli.WritePrettyJSON(out, resp, useColor)
}

func completeOperationNames(ctx context.Context, opts Options, docPath, toComplete string) []string {
	dir := opts.WorkDir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return nil
		}
	}
	doc, _, err := cli.LoadDocument(ctx, dir, docPath)
	if err != nil {
		return nil
	}
	ops := doc.Operations()
	names := make([]string, 0, len(ops))
	for _, op := range ops {
		name := op.DisplayName()
		if strings.HasPrefix(name, toComplete) {
			names = append(names, name)
		}
	}
	return names
}

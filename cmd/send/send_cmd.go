package send

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	Store    core.Store
	Executor core.Executor
	WorkDir  string
}

type SendOutput struct {
	Request  RequestSummary  `json:"request"`
	Response ResponseSummary `json:"response"`
}

type RequestSummary struct {
	Name    string            `json:"name"`
	Path    string            `json:"path,omitempty"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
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
		requestName      string
		jsonOutput       bool
		failOnHTTPStatus bool
	)

	cmd := &cobra.Command{
		Use:           "send [spec-name-or-path]",
		Short:         "Sends an HTTP request based on a rio spec",
		SilenceUsage:  true,
		SilenceErrors: true,
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return completeSpecNames(opts, toComplete), cobra.ShellCompDirectiveDefault
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			target, byName, err := parseTarget(requestName, args, jsonOutput)
			if err != nil {
				return err
			}

			dir := opts.WorkDir
			if dir == "" {
				dir, err = os.Getwd()
				if err != nil {
					return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
				}
			}

			spec, err := cli.ResolveSpec(dir, target, byName, opts.Store)
			if err != nil {
				return wrapResolveError(jsonOutput, target, err)
			}

			executor := opts.Executor
			if executor == nil {
				executor = core.NewHTTPExecutor(config.DefaultConfig().Timeout)
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			resp, err := executor.Execute(ctx, spec.Request)
			if err != nil {
				return cli.FromRequestError(jsonOutput, err)
			}

			payload := buildSendOutput(spec, resp)
			out := cmd.OutOrStdout()
			if jsonOutput {
				if err := cli.WriteJSON(out, payload); err != nil {
					return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
				}
			} else {
				if err := writeHumanOutput(out, spec.Request, payload.Response, verbose); err != nil {
					return cli.NewCommandError(false, cli.ErrKindIO, err.Error(), err)
				}
			}

			if failOnHTTPStatus && resp.StatusCode >= http.StatusBadRequest {
				return &cli.CommandError{
					JSONMode: jsonOutput,
					Detail: cli.ErrorDetail{
						Kind:       cli.ErrKindHTTPStatus,
						Message:    fmt.Sprintf("request returned HTTP %s", resp.Status),
						Method:     spec.Request.Method,
						URL:        spec.Request.URL,
						StatusCode: resp.StatusCode,
					},
				}
			}

			return nil
		},
	}

	cmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Show verbose output")
	cmd.Flags().StringVarP(&requestName, "name", "n", "", "Execute a request by spec name")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output request summary and response as JSON")
	cmd.Flags().BoolVar(&failOnHTTPStatus, "fail", false, "Exit non-zero on HTTP 4xx or 5xx responses")

	_ = cmd.RegisterFlagCompletionFunc("name", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return completeSpecNames(opts, toComplete), cobra.ShellCompDirectiveNoFileComp
	})

	return cmd
}

func parseTarget(requestName string, args []string, jsonOutput bool) (string, bool, error) {
	if requestName != "" && len(args) > 0 {
		return "", false, cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "specify either --name or a positional spec argument, not both", nil)
	}
	if requestName != "" {
		return requestName, true, nil
	}
	if len(args) == 0 {
		return "", false, cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "no spec name or file path provided", nil)
	}
	if len(args) > 1 {
		return "", false, cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "expected at most one spec name or file path", nil)
	}
	return args[0], false, nil
}

func wrapResolveError(jsonOutput bool, target string, err error) *cli.CommandError {
	kind := cli.ErrKindIO
	if errors.Is(err, core.ErrSpecNotFound) {
		kind = cli.ErrKindSpecNotFound
	} else if errors.Is(err, core.ErrInvalidSpec) {
		kind = cli.ErrKindInvalidSpec
	}
	return &cli.CommandError{
		JSONMode: jsonOutput,
		Detail: cli.ErrorDetail{
			Kind:    kind,
			Message: err.Error(),
			Target:  target,
		},
		Err: err,
	}
}

func buildSendOutput(spec core.Spec, resp core.Response) SendOutput {
	headers := resp.Headers
	if headers == nil {
		headers = http.Header{}
	}
	return SendOutput{
		Request: RequestSummary{
			Name:    spec.Request.Name,
			Path:    spec.Filename,
			Method:  spec.Request.Method,
			URL:     spec.Request.URL,
			Headers: spec.Request.Headers,
			Body:    spec.Request.Body,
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

func completeSpecNames(opts Options, toComplete string) []string {
	dir := opts.WorkDir
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return nil
		}
	}
	specs, err := cli.DiscoverSpecs(dir, opts.Store)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(specs))
	for _, spec := range specs {
		if strings.HasPrefix(spec.SpecName, toComplete) {
			names = append(names, spec.SpecName)
		}
	}
	return names
}

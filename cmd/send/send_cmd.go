package send

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	Executor core.Executor
	WorkDir  string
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
					return cli.ClassifyLoadError(jsonOutput, args[0], loadErr)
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

			prepared, err := cli.PrepareSend(ctx, jsonOutput, cli.SendInput{
				Dir:      dir,
				Document: docPath,
				Selector: selector,
				Resolve: openapi.ResolveOptions{
					Server:  serverOverride,
					Example: exampleOverride,
					Params:  params,
					Headers: headers,
					Body:    body,
					HasBody: hasBody,
				},
			})
			if err != nil {
				return err
			}
			req := prepared.Request

			executor := opts.Executor
			if executor == nil {
				executor = core.NewHTTPExecutor(config.DefaultConfig().Timeout)
			}

			resp, err := executor.Execute(ctx, req)
			if err != nil {
				return cli.FromRequestError(jsonOutput, err)
			}

			payload := cli.BuildSendOutput(prepared, resp)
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

func writeHumanOutput(out io.Writer, req core.Request, resp cli.ResponseSummary, verbose bool) error {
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

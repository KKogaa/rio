package convert

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/convert"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

const (
	errKindNoValidSpecs = "no_valid_specs"
	errKindOutputExists = "output_exists"
)

type Options struct {
	WorkDir string
}

var ConvertCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var (
		outputPath string
		overwrite  bool
		jsonOutput bool
	)

	cmd := &cobra.Command{
		Use:           "convert <path> [paths...]",
		Short:         "Convert legacy rio JSON request specs into an OpenAPI document",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "at least one input file or directory is required", nil)
			}
			if strings.TrimSpace(outputPath) == "" {
				return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "--output is required", nil)
			}

			inputs := resolvePaths(args, opts.WorkDir)
			resolvedOutput := resolvePath(strings.TrimSpace(outputPath), opts.WorkDir)

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			result, err := convert.Convert(ctx, convert.Options{
				Inputs:    inputs,
				Output:    resolvedOutput,
				Overwrite: overwrite,
			})
			if err != nil {
				if errors.Is(err, convert.ErrNoValidSpecs) {
					if renderErr := renderResult(cmd.OutOrStdout(), result, jsonOutput); renderErr != nil {
						return cli.NewCommandError(jsonOutput, cli.ErrKindIO, renderErr.Error(), renderErr)
					}
				}
				return classifyConvertError(jsonOutput, resolvedOutput, err)
			}

			if err := renderResult(cmd.OutOrStdout(), result, jsonOutput); err != nil {
				return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&outputPath, "output", "o", "", "Output OpenAPI document path")
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "Overwrite output document if it already exists")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output conversion result as JSON")

	return cmd
}

func resolvePaths(paths []string, workDir string) []string {
	resolved := make([]string, 0, len(paths))
	for _, p := range paths {
		resolved = append(resolved, resolvePath(p, workDir))
	}
	return resolved
}

func resolvePath(path, workDir string) string {
	if workDir == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(workDir, path)
}

func classifyConvertError(jsonMode bool, outputPath string, err error) *cli.CommandError {
	var existsErr *convert.OutputExistsError
	if errors.As(err, &existsErr) {
		return &cli.CommandError{
			JSONMode: jsonMode,
			Detail: cli.ErrorDetail{
				Kind:    errKindOutputExists,
				Message: existsErr.Error(),
				Target:  existsErr.Path,
			},
			Err: err,
		}
	}
	if errors.Is(err, convert.ErrNoValidSpecs) {
		return &cli.CommandError{
			JSONMode: jsonMode,
			Detail: cli.ErrorDetail{
				Kind:    errKindNoValidSpecs,
				Message: err.Error(),
				Target:  filepath.ToSlash(filepath.Clean(outputPath)),
			},
			Err: err,
		}
	}
	return cli.NewCommandError(jsonMode, cli.ErrKindIO, err.Error(), err)
}

func renderResult(out io.Writer, result convert.Result, jsonOutput bool) error {
	if jsonOutput {
		return cli.WriteJSON(out, result)
	}

	useColor := cli.IsTTY(out)
	green := cli.NewColor(useColor, color.FgGreen)
	yellow := cli.NewColor(useColor, color.FgYellow)

	if len(result.Converted) > 0 {
		fmt.Fprintf(out, "%s %s (%d converted, %d skipped)\n",
			green.Sprint("Converted:"),
			result.Output,
			len(result.Converted),
			len(result.Skipped),
		)
	}

	writeConvertedLines(out, result.Converted)
	writeSkippedLines(out, yellow, result.Skipped)
	return nil
}

func writeConvertedLines(out io.Writer, items []convert.ConvertedEntry) {
	for _, item := range items {
		target := item.OperationID
		if item.Case != "" {
			target = fmt.Sprintf("%s [case: %s]", item.OperationID, item.Case)
		}
		fmt.Fprintf(out, "  %s -> %s (%s %s)\n", item.Source, target, item.Method, item.Path)
	}
}

func writeSkippedLines(out io.Writer, yellow *color.Color, items []convert.SkippedEntry) {
	for _, item := range items {
		fmt.Fprintf(out, "  %s %s (%s: %s)\n", yellow.Sprint("skipped"), item.Source, item.Reason, item.Message)
	}
}

package detect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	Registry *contracts.Registry
	WorkDir  string
}

var DetectCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var (
		source     string
		dirFlag    string
		fileFlag   string
		jsonOutput bool
	)

	cmd := &cobra.Command{
		Use:           "detect",
		Short:         "Auto-detect API contracts and normalize endpoints",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			registry := opts.Registry
			if registry == nil {
				registry = contracts.NewDefaultRegistry()
			}

			target, err := resolveTarget(fileFlag, dirFlag, opts.WorkDir)
			if err != nil {
				return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			result, err := registry.Detect(ctx, source, target)
			if err != nil {
				return classifyDetectError(jsonOutput, err)
			}

			return renderResult(cmd.OutOrStdout(), cmd.ErrOrStderr(), result, jsonOutput)
		},
	}

	cmd.Flags().StringVar(&source, "source", contracts.SourceFiles, "Contract source to scan (files)")
	cmd.Flags().StringVar(&dirFlag, "dir", "", "Directory to scan for API contract files")
	cmd.Flags().StringVar(&fileFlag, "file", "", "Explicit OpenAPI/Swagger file to parse")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output detected endpoints as JSON")

	return cmd
}

func resolveTarget(fileFlag, dirFlag, workDir string) (string, error) {
	if fileFlag != "" {
		return resolvePath(fileFlag, workDir), nil
	}
	if dirFlag != "" {
		return resolvePath(dirFlag, workDir), nil
	}
	if workDir != "" {
		return workDir, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	return cwd, nil
}

func resolvePath(path, workDir string) string {
	if workDir == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(workDir, path)
}

func classifyDetectError(jsonOutput bool, err error) *cli.CommandError {
	var parseErr *contracts.ParseError
	if errors.As(err, &parseErr) {
		return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidSpec, err.Error(), err)
	}
	if strings.Contains(err.Error(), "unknown contract source") {
		return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, err.Error(), err)
	}
	return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
}

func renderResult(out, errOut io.Writer, result contracts.DetectResult, jsonOutput bool) error {
	if jsonOutput {
		if err := cli.WriteJSON(out, result); err != nil {
			return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
		}
		return nil
	}

	for _, w := range result.Warnings {
		fmt.Fprintf(errOut, "warning: %s\n", w.Message)
	}

	if len(result.Endpoints) == 0 {
		fmt.Fprintln(out, "No endpoints detected.")
		return nil
	}

	green := cli.NewColor(cli.IsTTY(out), color.FgGreen)
	for _, ep := range result.Endpoints {
		line := fmt.Sprintf("%-7s %-35s %-30s %s", ep.Method, ep.Path, ep.Summary, ep.SourceRef)
		fmt.Fprintln(out, green.Sprint(strings.TrimRight(line, " ")))
	}
	return nil
}

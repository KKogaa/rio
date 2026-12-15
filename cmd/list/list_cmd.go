package list

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	WorkDir string
}

var ListCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:           "list",
		Short:         "List OpenAPI operations in the working directory",
		SilenceUsage:  true,
		SilenceErrors: true,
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

			ops, err := cli.DiscoverOperations(ctx, dir)
			if err != nil {
				return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
			}

			out := cmd.OutOrStdout()
			if jsonOutput {
				if err := cli.WriteJSON(out, ops); err != nil {
					return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
				}
				return nil
			}

			green := cli.NewColor(cli.IsTTY(out), color.FgGreen)
			fmt.Fprintln(out, green.Sprint("Operations:"))
			for _, op := range ops {
				fmt.Fprintln(out, green.Sprint(formatOperationLine(op)))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output operations as JSON")
	return cmd
}

func formatOperationLine(op cli.OperationSummary) string {
	opID := op.OperationID
	if opID == "" {
		opID = "-"
	}
	line := fmt.Sprintf("%-30s %-20s %-6s %-30s", op.Document, opID, op.Method, op.Path)
	if op.Summary != "" {
		line += " " + op.Summary
	}
	if len(op.Examples) > 0 {
		line += " [examples: " + strings.Join(op.Examples, ", ") + "]"
	}
	return strings.TrimRight(line, " ")
}

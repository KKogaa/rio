package list

import (
	"fmt"
	"os"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	Store   core.Store
	WorkDir string
}

var ListCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:           "list",
		Short:         "Lists all the rio specs in the working directory for use with the send cmd",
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

			specs, err := cli.DiscoverSpecs(dir, opts.Store)
			if err != nil {
				return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
			}

			summaries := make([]cli.SpecSummary, 0, len(specs))
			for _, spec := range specs {
				summaries = append(summaries, cli.NewSpecSummary(spec))
			}

			out := cmd.OutOrStdout()
			if jsonOutput {
				if err := cli.WriteJSON(out, summaries); err != nil {
					return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
				}
				return nil
			}

			green := cli.NewColor(cli.IsTTY(out), color.FgGreen)
			fmt.Fprintln(out, green.Sprint("List of specs in cwd:"))
			for _, summary := range summaries {
				line := fmt.Sprintf("%-20s %-30s %-6s %-35s %s",
					summary.Name, summary.Path, summary.Method, summary.URL, summary.Hash)
				fmt.Fprintln(out, green.Sprint(line))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output specs as JSON")
	return cmd
}

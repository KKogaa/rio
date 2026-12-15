package create

import (
	"fmt"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/core"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	Store core.Store
}

type CreateOutput struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Method string `json:"method"`
	URL    string `json:"url"`
}

var CreateCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var (
		file        string
		requestName string
		method      string
		url         string
		jsonOutput  bool
	)

	cmd := &cobra.Command{
		Use:           "create [file]",
		Short:         "Creates a json file structure to use for the send command",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "expected at most one output file path", nil)
			}
			target := file
			if !cmd.Flags().Changed("output") && len(args) == 1 {
				target = args[0]
			}

			store := opts.Store
			if store == nil {
				store = core.NewFileStore()
			}

			req := core.Request{
				Name:    requestName,
				Method:  method,
				URL:     url,
				Headers: map[string]string{},
				Body:    map[string]any{},
			}

			savedPath, err := store.Save(target, req)
			if err != nil {
				return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
			}

			out := cmd.OutOrStdout()
			if jsonOutput {
				if err := cli.WriteJSON(out, CreateOutput{
					Path:   savedPath,
					Name:   req.Name,
					Method: req.Method,
					URL:    req.URL,
				}); err != nil {
					return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
				}
				return nil
			}

			green := cli.NewColor(cli.IsTTY(out), color.FgGreen)
			fmt.Fprintf(out, "%s %s\n", green.Sprint("File created at:"), savedPath)
			return nil
		},
	}

	cmd.Flags().StringVarP(&file, "output", "o", "sample.json", "File path to output the request")
	cmd.Flags().StringVarP(&requestName, "requestName", "r", "TestRequest", "Brief description of the request")
	cmd.Flags().StringVarP(&method, "method", "m", "GET", "HTTP Method of the request")
	cmd.Flags().StringVarP(&url, "url", "u", "http://localhost:8080", "URL to send the HTTP request")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output created spec metadata as JSON")
	return cmd
}

// Package workflow implements the "rio workflow" commands.
package workflow

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	engine "github.com/KKogaa/rio/internal/workflow"
)

// Options replaces what the commands otherwise take from the process.
type Options struct {
	WorkDir    string
	ConfigPath string
	Transport  http.RoundTripper
}

type command struct {
	Options
	dirFlag    string
	jsonOutput bool
}

// NewCommand builds "rio workflow" and its subcommands.
func NewCommand(opts Options) *cobra.Command {
	c := &command{Options: opts}
	cmd := &cobra.Command{
		Use:           "workflow",
		Short:         "Run multi-step workflows across OpenAPI projects",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.PersistentFlags().StringVar(&c.dirFlag, "dir", "", "Workflows directory (default: workflows_dir from the config)")
	cmd.AddCommand(c.listCommand(), c.runCommand(), c.newCommand())
	return cmd
}

func (c *command) listCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "list",
		Short:         "List workflows",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          c.list,
	}
	c.addJSONFlag(cmd, "Output workflows as JSON")
	return cmd
}

func (c *command) addJSONFlag(cmd *cobra.Command, usage string) {
	cmd.Flags().BoolVar(&c.jsonOutput, "json", false, usage)
}

func (c *command) list(cmd *cobra.Command, _ []string) error {
	_, dir, err := c.settings()
	if err != nil {
		return err
	}
	summaries, err := engine.List(cmd.Context(), dir)
	if err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	if c.jsonOutput {
		return c.writeJSON(cmd.OutOrStdout(), summaries)
	}
	if err := writeSummaries(cmd.OutOrStdout(), dir, summaries); err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	return nil
}

func writeSummaries(out io.Writer, dir string, summaries []engine.Summary) error {
	if len(summaries) == 0 {
		_, err := fmt.Fprintf(out, "No workflows in %s\n", dir)
		return err
	}
	for _, s := range summaries {
		if _, err := fmt.Fprintln(out, summaryLine(s)); err != nil {
			return err
		}
	}
	return nil
}

func summaryLine(s engine.Summary) string {
	if s.Error != "" {
		return fmt.Sprintf("%-30s error: %s", s.Name, strings.ReplaceAll(s.Error, "\n", "; "))
	}
	return strings.TrimRight(fmt.Sprintf("%-30s %d steps  %s", s.Name, s.Steps, s.Description), " ")
}

func (c *command) settings() (config.Config, string, error) {
	path := c.ConfigPath
	if path == "" {
		// Without a user config directory there is no config file to read.
		if defaultPath, err := config.DefaultPath(); err == nil {
			path = defaultPath
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		return config.Config{}, "", c.fail(cli.ErrKindIO, err)
	}
	dir, err := engine.ResolveDir(cfg.WorkflowsDir, c.dirFlag)
	if err != nil {
		return config.Config{}, "", c.fail(cli.ErrKindIO, err)
	}
	dir, err = c.absolute(dir)
	if err != nil {
		return config.Config{}, "", c.fail(cli.ErrKindIO, err)
	}
	return cfg, dir, nil
}

func (c *command) absolute(path string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if c.WorkDir != "" {
		return filepath.Join(c.WorkDir, path), nil
	}
	workDir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	return filepath.Join(workDir, path), nil
}

func (c *command) fail(kind string, err error) error {
	return cli.NewCommandError(c.jsonOutput, kind, err.Error(), err)
}

func (c *command) writeJSON(out io.Writer, value any) error {
	if err := cli.WriteJSON(out, value); err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	return nil
}

func (c *command) completeNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	_, dir, err := c.settings()
	if err != nil {
		return nil, cobra.ShellCompDirectiveDefault
	}
	summaries, err := engine.List(ctx, dir)
	if err != nil {
		return nil, cobra.ShellCompDirectiveDefault
	}
	var names []string
	for _, s := range summaries {
		if strings.HasPrefix(s.Name, toComplete) {
			names = append(names, s.Name)
		}
	}
	// Default keeps file completion for workflow files outside the directory.
	return names, cobra.ShellCompDirectiveDefault
}

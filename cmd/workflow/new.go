package workflow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/KKogaa/rio/internal/cli"
	engine "github.com/KKogaa/rio/internal/workflow"
)

type scaffoldFlags struct {
	project, operation, caseName string
}

func (c *command) newCommand() *cobra.Command {
	var flags scaffoldFlags
	cmd := &cobra.Command{
		Use:           "new <name>",
		Short:         "Create a one-step workflow to edit",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.create(cmd, args[0], flags)
		},
	}
	cmd.Flags().StringVar(&flags.project, "project", "", "Specs directory of the step (default: the working directory)")
	cmd.Flags().StringVar(&flags.operation, "operation", "", "operationId or 'METHOD /path' of the step")
	cmd.Flags().StringVar(&flags.caseName, "case", "", "Named example of the operation")
	return cmd
}

func (c *command) create(cmd *cobra.Command, name string, flags scaffoldFlags) error {
	_, dir, err := c.settings()
	if err != nil {
		return err
	}
	project, err := c.projectPath(flags.project)
	if err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	w := engine.Scaffold(name, project, flags.operation, flags.caseName)
	if err := w.Validate(); err != nil {
		return c.fail(cli.ErrKindInvalidArgument, err)
	}
	path, err := saveNew(cmd.Context(), dir, w)
	if err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), path); err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	return nil
}

// projectPath keeps a ~ path as written; any other one is made absolute, because
// a relative project is read against the workflow file's directory.
func (c *command) projectPath(project string) (string, error) {
	if strings.HasPrefix(project, "~") {
		return project, nil
	}
	return c.absolute(project)
}

func saveNew(ctx context.Context, dir string, w engine.Workflow) (string, error) {
	target := filepath.Join(dir, w.Name+".yaml")
	_, err := os.Lstat(target)
	if err == nil {
		return "", fmt.Errorf("%s already exists", target)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("check %s: %w", target, err)
	}
	return engine.Save(ctx, dir, w)
}

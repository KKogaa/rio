package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/KKogaa/rio/internal/cli"
)

// loadProject reads the served directory's state for one tool call.
func (s *service) loadProject(ctx context.Context, environment string) (cli.Project, error) {
	project, err := cli.LoadProject(ctx, s.opts.Store, s.opts.Root, environment)
	var unknown *cli.UnknownEnvironmentError
	if errors.As(err, &unknown) {
		return cli.Project{}, fmt.Errorf("%w (see list_environments)", err)
	}
	return project, err
}

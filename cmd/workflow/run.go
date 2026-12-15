package workflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/store"
	engine "github.com/KKogaa/rio/internal/workflow"
)

const (
	errKindNotFound = "workflow_not_found"
	errKindInvalid  = "invalid_workflow"
	errKindFailed   = "workflow_failed"
)

func (c *command) runCommand() *cobra.Command {
	var vars []string
	cmd := &cobra.Command{
		Use:               "run <name|file.yaml>",
		Short:             "Run a workflow by name or from a file",
		Args:              cobra.ExactArgs(1),
		SilenceUsage:      true,
		SilenceErrors:     true,
		ValidArgsFunction: c.completeNames,
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.run(cmd, args[0], vars)
		},
	}
	cmd.Flags().StringArrayVar(&vars, "var", nil, "Set a workflow variable (key=value, repeatable)")
	c.addJSONFlag(cmd, "Output the run result as JSON")
	return cmd
}

func (c *command) run(cmd *cobra.Command, nameOrPath string, rawVars []string) error {
	vars, err := parseVars(rawVars)
	if err != nil {
		return c.fail(cli.ErrKindInvalidArgument, err)
	}
	cfg, dir, err := c.settings()
	if err != nil {
		return err
	}
	w, err := c.load(cmd.Context(), dir, nameOrPath)
	if err != nil {
		return err
	}
	result, err := c.execute(cmd, cfg, w, engine.RunOptions{Vars: vars})
	if err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	if err := c.writeResult(cmd.OutOrStdout(), result); err != nil {
		return err
	}
	if result.Status == engine.StatusPassed {
		return nil
	}
	message := fmt.Sprintf("workflow %s failed: %d passed, %d failed, %d skipped",
		result.Workflow, result.Passed, result.Failed, result.Skipped)
	return cli.NewCommandError(c.jsonOutput, errKindFailed, message, nil)
}

// parseVars never repeats a rejected entry, which may be a pasted secret.
func parseVars(raw []string) (map[string]string, error) {
	vars := make(map[string]string, len(raw))
	for i, entry := range raw {
		key, value, found := strings.Cut(entry, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return nil, fmt.Errorf("invalid --var number %d: expected key=value", i+1)
		}
		vars[key] = value
	}
	return vars, nil
}

func (c *command) load(ctx context.Context, dir, nameOrPath string) (engine.Workflow, error) {
	if ext := filepath.Ext(nameOrPath); ext == ".yaml" || ext == ".yml" {
		path, err := c.absolute(nameOrPath)
		if err != nil {
			return engine.Workflow{}, c.fail(cli.ErrKindIO, err)
		}
		nameOrPath = path
	}
	w, err := engine.Load(ctx, dir, nameOrPath)
	if errors.Is(err, fs.ErrNotExist) {
		return engine.Workflow{}, c.fail(errKindNotFound, err)
	}
	if err != nil {
		return engine.Workflow{}, c.fail(errKindInvalid, err)
	}
	return w, nil
}

// execute runs w against the local store. Like "rio send", it has no host guard.
func (c *command) execute(cmd *cobra.Command, cfg config.Config, w engine.Workflow, opts engine.RunOptions) (engine.RunResult, error) {
	ctx := cmd.Context()
	path, err := store.DefaultPath()
	if err != nil {
		return engine.RunResult{}, fmt.Errorf("locate the local store: %w", err)
	}
	st, err := store.Open(ctx, path)
	if err != nil {
		return engine.RunResult{}, fmt.Errorf("open the local store: %w", err)
	}
	// The requests are already sent by then, so the result still has to be printed.
	defer func() {
		if err := st.Close(); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "warning: close the local store: %v\n", err)
		}
	}()
	runner := engine.Runner{
		Store:        st,
		Timeout:      cfg.Timeout,
		Transport:    c.Transport,
		MinSecretLen: cfg.MinScrubbedSecretLen,
	}
	return runner.Run(ctx, w, opts), nil
}

func (c *command) writeResult(out io.Writer, result engine.RunResult) error {
	if c.jsonOutput {
		return c.writeJSON(out, result)
	}
	if _, err := io.WriteString(out, humanResult(result)); err != nil {
		return c.fail(cli.ErrKindIO, err)
	}
	return nil
}

func humanResult(result engine.RunResult) string {
	var out strings.Builder
	for _, step := range result.Steps {
		out.WriteString(stepLines(step))
	}
	fmt.Fprintf(&out, "%s: %d passed, %d failed, %d skipped in %dms\n",
		result.Status, result.Passed, result.Failed, result.Skipped, result.DurationMS)
	return out.String()
}

func stepLines(step engine.StepResult) string {
	if step.Status == engine.StatusSkipped {
		return fmt.Sprintf("– %d %s  %s  skipped\n", step.Index, step.Name, step.Operation)
	}
	mark := "✓"
	if step.Status == engine.StatusFailed {
		mark = "✗"
	}
	code := "-"
	if step.Response != nil {
		code = fmt.Sprint(step.Response.StatusCode)
	}
	line := fmt.Sprintf("%s %d %s  %s  %s  %dms\n", mark, step.Index, step.Name, requestLine(step), code, step.DurationMS)
	if step.Error != "" {
		for _, message := range strings.Split(step.Error, "\n") {
			line += "    " + printable(message) + "\n"
		}
	}
	return line
}

// requestLine is the method and path sent, or the operation when nothing was built.
func requestLine(step engine.StepResult) string {
	if step.Request == nil {
		return step.Operation
	}
	parsed, err := url.Parse(step.Request.URL)
	if err != nil {
		return step.Operation
	}
	return step.Request.Method + " " + printable(parsed.Path)
}

// printable keeps server data from adding lines or terminal control sequences to
// the report.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s)
}

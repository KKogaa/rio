package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	"github.com/spf13/cobra"
)

type Deps struct {
	LoadConfig func(path string) (config.Config, error)
	LookPath   agent.LookPathFunc
	ExecFunc   agent.ExecFunc
}

type ListPayload struct {
	Active    string                `json:"active"`
	Harnesses []agent.HarnessStatus `json:"harnesses"`
}

type jsonErrorEnvelope struct {
	Error agent.AgentError `json:"error"`
}

type commandError struct {
	jsonMode bool
	detail   agent.AgentError
	err      error
}

func (e *commandError) Error() string {
	if !e.jsonMode {
		return e.detail.Error()
	}
	data, err := json.Marshal(jsonErrorEnvelope{Error: e.detail})
	if err != nil {
		return fmt.Sprintf(`{"error":{"kind":%q,"message":%q}}`, e.detail.Kind, e.detail.Message)
	}
	return string(data)
}

func (e *commandError) Unwrap() error {
	return e.err
}

func NewAgentsCmd() *cobra.Command {
	return NewAgentsCmdWithDeps(defaultDeps())
}

func NewAgentsCmdWithDeps(deps Deps) *cobra.Command {
	if deps.LoadConfig == nil {
		deps.LoadConfig = defaultLoadConfig
	}

	cmd := &cobra.Command{
		Use:           "agents",
		Short:         "List and verify configured AI coding agent harnesses",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	cmd.AddCommand(newListCmd(deps))
	cmd.AddCommand(newCheckCmd(deps))
	return cmd
}

func defaultDeps() Deps {
	return Deps{
		LoadConfig: defaultLoadConfig,
	}
}

func defaultLoadConfig(path string) (config.Config, error) {
	if path != "" {
		return config.Load(path)
	}
	defaultPath, err := config.DefaultPath()
	if err != nil {
		return config.DefaultConfig(), nil
	}
	return config.Load(defaultPath)
}

func newListCmd(deps Deps) *cobra.Command {
	var (
		asJSON     bool
		configPath string
	)

	cmd := &cobra.Command{
		Use:           "list",
		Short:         "List built-in and custom AI agent harnesses and their availability",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := deps.LoadConfig(configPath)
			if err != nil {
				return wrapCommandError(asJSON, err)
			}

			payload := ListPayload{
				Active:    agent.ActiveHarnessName(cfg),
				Harnesses: agent.ListStatuses(cfg, deps.LookPath),
			}

			if asJSON {
				if err := cli.WriteJSON(cmd.OutOrStdout(), payload); err != nil {
					return wrapCommandError(true, err)
				}
				return nil
			}
			return writeListText(cmd.OutOrStdout(), payload.Harnesses)
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit output as JSON")
	cmd.Flags().StringVar(&configPath, "config", "", "Path to rio config file")
	return cmd
}

func newCheckCmd(deps Deps) *cobra.Command {
	var (
		asJSON     bool
		configPath string
	)

	cmd := &cobra.Command{
		Use:           "check [harness]",
		Short:         "Verify that an AI agent harness binary is available and executable",
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := deps.LoadConfig(configPath)
			if err != nil {
				return wrapCommandError(asJSON, err)
			}

			target := ""
			if len(args) > 0 {
				target = args[0]
			}

			result, err := agent.CheckHarness(commandContext(cmd), cfg, target, agent.CheckOptions{
				LookPath: deps.LookPath,
				ExecFunc: deps.ExecFunc,
			})
			if err != nil {
				return wrapCommandError(asJSON, err)
			}

			if asJSON {
				if err := cli.WriteJSON(cmd.OutOrStdout(), result); err != nil {
					return wrapCommandError(true, err)
				}
				return nil
			}
			return writeCheckText(cmd.OutOrStdout(), result)
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit output as JSON")
	cmd.Flags().StringVar(&configPath, "config", "", "Path to rio config file")
	return cmd
}

func wrapCommandError(jsonMode bool, err error) error {
	var agentErr *agent.AgentError
	if errors.As(err, &agentErr) {
		return &commandError{
			jsonMode: jsonMode,
			detail:   *agentErr,
			err:      err,
		}
	}
	return &commandError{
		jsonMode: jsonMode,
		detail: agent.AgentError{
			Kind:    agent.ErrKindInvalidConfig,
			Message: err.Error(),
		},
		err: err,
	}
}

func commandContext(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func writeListText(w io.Writer, statuses []agent.HarnessStatus) error {
	for _, s := range statuses {
		marker := " "
		if s.Active {
			marker = "*"
		}
		state := "missing"
		if s.Available {
			state = "available"
		}
		invocation := s.Command
		if len(s.Args) > 0 {
			invocation = fmt.Sprintf("%s %s", s.Command, strings.Join(s.Args, " "))
		}
		if _, err := fmt.Fprintf(w, "%s %-10s %-10s %s\n", marker, s.Name, state, invocation); err != nil {
			return err
		}
	}
	return nil
}

func writeCheckText(w io.Writer, result agent.CheckResult) error {
	if result.Version != "" {
		_, err := fmt.Fprintf(w, "%s: ok (%s, %s)\n", result.Harness, result.Path, result.Version)
		return err
	}
	_, err := fmt.Fprintf(w, "%s: ok (%s)\n", result.Harness, result.Path)
	return err
}

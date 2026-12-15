package cmd

import (
	"fmt"
	"os"
	"strings"

	agentscmd "github.com/KKogaa/rio/cmd/agents"
	"github.com/KKogaa/rio/cmd/completion"
	"github.com/KKogaa/rio/cmd/convert"
	"github.com/KKogaa/rio/cmd/create"
	"github.com/KKogaa/rio/cmd/detect"
	"github.com/KKogaa/rio/cmd/generate"
	"github.com/KKogaa/rio/cmd/list"
	mcpcmd "github.com/KKogaa/rio/cmd/mcp"
	"github.com/KKogaa/rio/cmd/send"
	skillscmd "github.com/KKogaa/rio/cmd/skills"
	workflowcmd "github.com/KKogaa/rio/cmd/workflow"
	internalskills "github.com/KKogaa/rio/internal/skills"
	"github.com/KKogaa/rio/internal/tui"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

func NewRootCmd(isTTY func() bool, runTUI func() error) *cobra.Command {
	root := &cobra.Command{
		Use:           "rio",
		Short:         "rio: interactive TUI and scriptable HTTP client",
		Long:          "rio is an interactive Bubble Tea TUI and non-interactive HTTP client driven by OpenAPI documents.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			if isSkillsCommand(cmd) {
				return
			}
			internalskills.StartupAutoInstall(cmd.Context(), cmd.ErrOrStderr(), isTTY())
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if isTTY() {
				return runTUI()
			}
			return cmd.Help()
		},
	}

	root.AddCommand(send.SendCmd)
	root.AddCommand(create.CreateCmd)
	root.AddCommand(list.ListCmd)
	root.AddCommand(completion.CompletionCmd)
	root.AddCommand(skillscmd.NewSkillsCmd())
	root.AddCommand(detect.DetectCmd)
	root.AddCommand(generate.GenerateCmd)
	root.AddCommand(agentscmd.NewAgentsCmd())
	root.AddCommand(convert.ConvertCmd)
	root.AddCommand(mcpcmd.NewCommand(mcpcmd.Options{}))
	root.AddCommand(workflowcmd.NewCommand(workflowcmd.Options{}))

	return root
}

func Execute() {
	root := NewRootCmd(isInteractiveTTY, func() error {
		return tui.Run()
	})
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func isSkillsCommand(cmd *cobra.Command) bool {
	path := cmd.CommandPath()
	skillsPath := cmd.Root().Name() + " skills"
	return path == skillsPath || strings.HasPrefix(path, skillsPath+" ")
}

func isInteractiveTTY() bool {
	return IsTerminalFile(os.Stdin) && IsTerminalFile(os.Stdout)
}

func IsTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	fd := f.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

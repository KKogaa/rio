package cmd

import (
	"fmt"
	"os"

	"github.com/KKogaa/rio/cmd/create"
	"github.com/KKogaa/rio/cmd/list"
	"github.com/KKogaa/rio/cmd/send"
	"github.com/KKogaa/rio/internal/tui"
	"github.com/spf13/cobra"
)

func NewRootCmd(isTTY func() bool, runTUI func() error) *cobra.Command {
	root := &cobra.Command{
		Use:   "rio",
		Short: "rio: interactive TUI and scriptable HTTP client",
		Long:  "rio is an interactive Bubble Tea TUI and non-interactive HTTP client driven by JSON spec files.",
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

func isInteractiveTTY() bool {
	return isCharDevice(os.Stdin) && isCharDevice(os.Stdout)
}

func isCharDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

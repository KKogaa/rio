package completion_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/completion"
	"github.com/spf13/cobra"
)

func TestCompletionGeneratesScriptsForSupportedShells(t *testing.T) {
	cases := []struct {
		shell    string
		contains string
	}{
		{shell: "bash", contains: "__start_rio"},
		{shell: "zsh", contains: "#compdef rio"},
		{shell: "fish", contains: "__rio_perform_completion"},
	}

	for _, tc := range cases {
		t.Run(tc.shell, func(t *testing.T) {
			root := &cobra.Command{Use: "rio"}
			root.AddCommand(completion.NewCommand())

			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&bytes.Buffer{})
			root.SetArgs([]string{"completion", tc.shell})

			if err := root.Execute(); err != nil {
				t.Fatalf("completion %s failed: %v", tc.shell, err)
			}
			if !strings.Contains(out.String(), tc.contains) {
				t.Fatalf("expected %s completion script to contain %q, got prefix %q", tc.shell, tc.contains, truncate(out.String(), 200))
			}
		})
	}
}

func TestCompletionRejectsUnsupportedShell(t *testing.T) {
	root := &cobra.Command{Use: "rio", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(completion.NewCommand())

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"completion", "tcsh"})

	if err := root.Execute(); err == nil {
		t.Fatal("expected error for unsupported shell")
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

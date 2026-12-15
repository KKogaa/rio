package cmd_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd"
)

func TestRootCmdNonTTYPrintsUsageWithoutLaunchingTUI(t *testing.T) {
	tuiCalled := false
	root := cmd.NewRootCmd(
		func() bool { return false },
		func() error {
			tuiCalled = true
			return nil
		},
	)

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{})

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if tuiCalled {
		t.Fatal("expected TUI not to launch when not attached to a TTY")
	}
	if !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("expected CLI usage output, got %q", out.String())
	}
}

func TestRootCmdTTYLaunchesTUI(t *testing.T) {
	tuiCalled := false
	root := cmd.NewRootCmd(
		func() bool { return true },
		func() error {
			tuiCalled = true
			return nil
		},
	)

	root.SetArgs([]string{})
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if !tuiCalled {
		t.Fatal("expected TUI to launch when attached to a TTY")
	}
}

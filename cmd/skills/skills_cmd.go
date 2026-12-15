package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/KKogaa/rio/internal/config"
	internalskills "github.com/KKogaa/rio/internal/skills"
	"github.com/spf13/cobra"
)

type ManagerFactory func() (*internalskills.FileManager, error)

func NewSkillsCmd() *cobra.Command {
	return NewSkillsCmdWithManager(defaultManagerFactory)
}

func NewSkillsCmdWithManager(factory ManagerFactory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills",
		Short: "Install, uninstall, and inspect embedded rio agent skills",
	}

	cmd.AddCommand(newInstallCmd(factory))
	cmd.AddCommand(newUninstallCmd(factory))
	cmd.AddCommand(newStatusCmd(factory))
	return cmd
}

func defaultManagerFactory() (*internalskills.FileManager, error) {
	cfg := config.DefaultConfig()
	if cfgPath, err := config.DefaultPath(); err == nil {
		loaded, loadErr := config.Load(cfgPath)
		if loadErr != nil {
			return nil, loadErr
		}
		cfg = loaded
	}

	return internalskills.NewFileManager(internalskills.Options{
		Targets: cfg.SkillTargets,
	})
}

func newInstallCmd(factory ManagerFactory) *cobra.Command {
	var (
		targets []string
		force   bool
		dryRun  bool
		asJSON  bool
	)

	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install embedded rio skills to supported AI coding harnesses",
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := factory()
			if err != nil {
				return err
			}
			results, err := mgr.InstallWithReport(commandContext(cmd), internalskills.InstallOptions{
				Targets: targets,
				DryRun:  dryRun,
				Force:   force,
			})
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), results)
			}
			return writeOperationsText(cmd.OutOrStdout(), results)
		},
	}

	cmd.Flags().StringSliceVar(&targets, "target", nil, "Target harness name or explicit directory path (repeatable)")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite locally modified skill files")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned operations without writing files")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit output as JSON")
	return cmd
}

func newUninstallCmd(factory ManagerFactory) *cobra.Command {
	var (
		targets []string
		dryRun  bool
		asJSON  bool
	)

	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove rio-managed skill files from harness directories",
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := factory()
			if err != nil {
				return err
			}
			results, err := mgr.UninstallWithReport(commandContext(cmd), targets, dryRun)
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), results)
			}
			return writeOperationsText(cmd.OutOrStdout(), results)
		},
	}

	cmd.Flags().StringSliceVar(&targets, "target", nil, "Target harness name or explicit directory path (repeatable)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show planned removals without deleting files")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit output as JSON")
	return cmd
}

func newStatusCmd(factory ManagerFactory) *cobra.Command {
	var (
		targets []string
		asJSON  bool
	)

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show installation status and hash verification for rio skills",
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := factory()
			if err != nil {
				return err
			}
			statuses, err := mgr.DetailedStatus(commandContext(cmd), targets)
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), statuses)
			}
			return writeStatusText(cmd.OutOrStdout(), statuses)
		},
	}

	cmd.Flags().StringSliceVar(&targets, "target", nil, "Target harness name or explicit directory path (repeatable)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit output as JSON")
	return cmd
}

func commandContext(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func writeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func writeOperationsText(w io.Writer, results []internalskills.OperationResult) error {
	for _, r := range results {
		prefix := ""
		if r.DryRun {
			prefix = "[dry-run] "
		}
		if _, err := fmt.Fprintf(w, "%s%-10s %-10s %s", prefix, r.Action, r.Target, r.Path); err != nil {
			return err
		}
		if len(r.Files) > 0 {
			if _, err := fmt.Fprintf(w, " (%s)", strings.Join(r.Files, ", ")); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
	}
	return nil
}

func writeStatusText(w io.Writer, statuses []internalskills.DetailedTargetStatus) error {
	for _, s := range statuses {
		state := formatStatusState(s)
		if _, err := fmt.Fprintf(w, "%-10s %-18s %s\n", s.Target, state, s.Path); err != nil {
			return err
		}
	}
	return nil
}

func formatStatusState(s internalskills.DetailedTargetStatus) string {
	if !s.Installed {
		return "not installed"
	}
	flags := []string{"installed"}
	if s.Modified {
		flags = append(flags, "modified")
	}
	if s.UpdateAvailable {
		flags = append(flags, "update available")
	}
	return strings.Join(flags, ", ")
}

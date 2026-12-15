package skills

import "context"

type TargetStatus struct {
	Target    string `json:"target"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	Modified  bool   `json:"modified"`
}

type InstallOptions struct {
	Targets []string
	DryRun  bool
	Force   bool
}

type Manager interface {
	Install(ctx context.Context, opts InstallOptions) ([]TargetStatus, error)
	Uninstall(ctx context.Context, targets []string, dryRun bool) ([]TargetStatus, error)
	Status(ctx context.Context) ([]TargetStatus, error)
}

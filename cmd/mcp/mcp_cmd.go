package mcp

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	riomcp "github.com/KKogaa/rio/internal/mcp"
	"github.com/KKogaa/rio/internal/store"
	"github.com/KKogaa/rio/internal/workflow"
	"github.com/spf13/cobra"
)

type Options struct {
	WorkDir    string
	LoadConfig func(path string) (config.Config, error)
	Transport  http.RoundTripper
}

func NewCommand(opts Options) *cobra.Command {
	var (
		dir        string
		configPath string
		allowHosts []string
	)

	cmd := &cobra.Command{
		Use:           "mcp [document]",
		Short:         "Serve rio operations to AI agents over MCP (stdio)",
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			workDir := opts.WorkDir
			if workDir == "" {
				var err error
				workDir, err = os.Getwd()
				if err != nil {
					return cli.NewCommandError(false, cli.ErrKindIO, err.Error(), err)
				}
			}

			loadCfg := opts.LoadConfig
			if loadCfg == nil {
				loadCfg = defaultLoadConfig
			}
			cfg, err := loadCfg(configPath)
			if err != nil {
				return err
			}

			root := dir
			if root == "" {
				root = cfg.SpecsDir
			}
			if !filepath.IsAbs(root) {
				root = filepath.Join(workDir, root)
			}

			serveOpts := riomcp.Options{
				Root:         filepath.Clean(root),
				AllowedHosts: append(append([]string{}, cfg.MCP.AllowedHosts...), allowHosts...),
				MaxBodyBytes: cfg.MCP.MaxBodyBytes,
				Timeout:      cfg.Timeout,
				Transport:    opts.Transport,
				ConfigPath:   resolveConfigPath(configPath),
				Logger:       slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil)),
				MinSecretLen: cfg.MinScrubbedSecretLen,
			}
			serveOpts.WorkflowsDir, err = workflowsDir(workDir, cfg.WorkflowsDir)
			if err != nil {
				serveOpts.Logger.Warn("workflows are unavailable", "error", err)
			}
			st, err := openStore(cmd.Context())
			if err != nil {
				serveOpts.Logger.Warn("environments and saved edits are unavailable", "error", err)
			}
			defer func() {
				if err := st.Close(); err != nil {
					serveOpts.Logger.Warn("close the local store", "error", err)
				}
			}()
			serveOpts.Store = st
			if len(args) == 1 {
				serveOpts.Document = args[0]
			}
			return riomcp.Serve(cmd.Context(), serveOpts, cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}

	cmd.Flags().StringVar(&dir, "dir", "", "Directory of OpenAPI documents to serve (default: specs_dir from config)")
	cmd.Flags().StringArrayVar(&allowHosts, "allow-host", nil, "Allow sending to a host outside the document's servers (repeatable)")
	cmd.Flags().StringVar(&configPath, "config", "", "Path to a rio config file")

	return cmd
}

func workflowsDir(workDir, configured string) (string, error) {
	dir, err := workflow.ResolveDir(configured, "")
	if err != nil || filepath.IsAbs(dir) {
		return dir, err
	}
	return filepath.Join(workDir, dir), nil
}

func openStore(ctx context.Context) (*store.Store, error) {
	path, err := store.DefaultPath()
	if err != nil {
		return nil, err
	}
	return store.Open(ctx, path)
}

func resolveConfigPath(path string) string {
	if path != "" {
		return path
	}
	defaultPath, err := config.DefaultPath()
	if err != nil {
		return "the rio config file"
	}
	return defaultPath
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

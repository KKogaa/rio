package detect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/agent"
	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/config"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type Options struct {
	Registry    *contracts.Registry
	WorkDir     string
	AgentRunner agent.Runner
	LoadConfig  func(path string) (config.Config, error)
	LookPath    agent.LookPathFunc
	ExecFunc    agent.ExecFunc
}

var DetectCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var (
		source      string
		dirFlag     string
		fileFlag    string
		urlFlag     string
		agentFlag   string
		headerFlags []string
		jsonOutput  bool
	)

	cmd := &cobra.Command{
		Use:           "detect",
		Short:         "Auto-detect API contracts and normalize endpoints",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			effectiveSource, target, headers, err := resolveDetectInput(
				source,
				cmd.Flags().Changed("source"),
				fileFlag,
				dirFlag,
				urlFlag,
				agentFlag,
				headerFlags,
				opts.WorkDir,
			)
			if err != nil {
				return classifyInputError(jsonOutput, err)
			}

			registry := opts.Registry
			if registry == nil {
				registry = contracts.NewDefaultRegistry()
				registry.Register(contracts.SourceCode, buildSourceAgentDetector(opts, strings.TrimSpace(agentFlag), cmd.ErrOrStderr()))
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			result, err := runDetect(ctx, registry, effectiveSource, target, headers)
			if err != nil {
				return classifyDetectError(jsonOutput, err)
			}

			return renderResult(cmd.OutOrStdout(), cmd.ErrOrStderr(), result, jsonOutput)
		},
	}

	cmd.Flags().StringVar(&source, "source", contracts.SourceAuto, "Contract source to scan (auto, files, live, code)")
	cmd.Flags().StringVar(&dirFlag, "dir", "", "Directory to scan for API contract files")
	cmd.Flags().StringVar(&fileFlag, "file", "", "Explicit OpenAPI/Swagger file to parse")
	cmd.Flags().StringVar(&urlFlag, "url", "", "Base URL or direct OpenAPI/Swagger document URL to probe")
	cmd.Flags().StringVar(&agentFlag, "agent", "", "AI agent harness to use for source-code route detection")
	cmd.Flags().StringArrayVar(&headerFlags, "header", nil, "Custom HTTP header for live URL probing (Key: Value)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output detected endpoints as JSON")

	return cmd
}

func resolveTarget(fileFlag, dirFlag, workDir string) (string, error) {
	if fileFlag != "" {
		return resolvePath(fileFlag, workDir), nil
	}
	if dirFlag != "" {
		return resolvePath(dirFlag, workDir), nil
	}
	if workDir != "" {
		return workDir, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	return cwd, nil
}

func resolvePath(path, workDir string) string {
	if workDir == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(workDir, path)
}

var errInvalidDetectArg = errors.New("invalid detect argument")

func resolveDetectInput(
	source string,
	sourceExplicit bool,
	fileFlag, dirFlag, urlFlag, agentFlag string,
	headerFlags []string,
	workDir string,
) (string, string, map[string]string, error) {
	trimmedURL := strings.TrimSpace(urlFlag)
	trimmedAgent := strings.TrimSpace(agentFlag)
	effectiveSource := source
	if trimmedURL != "" && !sourceExplicit {
		effectiveSource = contracts.SourceLive
	} else if fileFlag != "" && !sourceExplicit {
		effectiveSource = contracts.SourceFiles
	}
	normSource := strings.ToLower(strings.TrimSpace(effectiveSource))

	if trimmedURL != "" {
		if normSource != contracts.SourceLive {
			return "", "", nil, fmt.Errorf("%w: --url cannot be used with --source %s", errInvalidDetectArg, effectiveSource)
		}
		if fileFlag != "" || dirFlag != "" {
			return "", "", nil, fmt.Errorf("%w: --url cannot be combined with --file or --dir", errInvalidDetectArg)
		}
	}

	if fileFlag != "" && normSource == contracts.SourceCode {
		return "", "", nil, fmt.Errorf("%w: --file cannot be used with --source code", errInvalidDetectArg)
	}

	if trimmedAgent != "" && normSource != contracts.SourceCode && normSource != contracts.SourceAuto {
		return "", "", nil, fmt.Errorf("%w: --agent is only supported with --source code or auto", errInvalidDetectArg)
	}

	if normSource == contracts.SourceLive {
		if trimmedURL == "" {
			return "", "", nil, fmt.Errorf("%w: --url is required when --source is live", errInvalidDetectArg)
		}
		headers, err := parseHeaderFlags(headerFlags)
		if err != nil {
			return "", "", nil, fmt.Errorf("%w: %v", errInvalidDetectArg, err)
		}
		return effectiveSource, trimmedURL, headers, nil
	}

	if len(headerFlags) > 0 {
		return "", "", nil, fmt.Errorf("%w: --header is only supported with live URL detection", errInvalidDetectArg)
	}

	target, err := resolveTarget(fileFlag, dirFlag, workDir)
	if err != nil {
		return "", "", nil, err
	}
	return effectiveSource, target, nil, nil
}

func buildSourceAgentDetector(opts Options, agentName string, progress io.Writer) *contracts.SourceAgentDetector {
	if opts.AgentRunner != nil && agentName == "" {
		return contracts.NewSourceAgentDetector(opts.AgentRunner)
	}
	loadCfg := opts.LoadConfig
	if loadCfg == nil {
		loadCfg = defaultLoadConfig
	}
	return contracts.NewSourceAgentDetectorWithFactory(func(_ context.Context, targetDir string) (agent.Runner, error) {
		cfg, err := loadCfg("")
		if err != nil {
			return nil, err
		}
		harness, err := agent.ResolveHarness(cfg, agentName)
		if err != nil {
			return nil, err
		}
		return agent.NewExecRunner(harness, agent.RunnerOptions{
			WorkDir:  targetDir,
			LookPath: opts.LookPath,
			ExecFunc: opts.ExecFunc,
			OnEvent:  cli.AgentProgress(progress),
		}), nil
	})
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

func parseHeaderFlags(rawHeaders []string) (map[string]string, error) {
	if len(rawHeaders) == 0 {
		return nil, nil
	}
	headers := make(map[string]string, len(rawHeaders))
	for _, raw := range rawHeaders {
		key, val, ok := strings.Cut(raw, ":")
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if !ok || key == "" {
			return nil, fmt.Errorf("invalid header %q: expected Key: Value format", raw)
		}
		headers[key] = val
	}
	return headers, nil
}

func runDetect(ctx context.Context, registry *contracts.Registry, source, target string, headers map[string]string) (contracts.DetectResult, error) {
	if strings.EqualFold(strings.TrimSpace(source), contracts.SourceLive) && len(headers) > 0 {
		if det, ok := registry.Get(contracts.SourceLive); ok {
			if liveDet, ok := det.(*contracts.LiveDetector); ok {
				endpoints, err := liveDet.WithHeaders(headers).Detect(ctx, target)
				if err != nil {
					return contracts.DetectResult{}, err
				}
				return contracts.DetectResult{Endpoints: endpoints}, nil
			}
		}
	}
	return registry.Detect(ctx, source, target)
}

func classifyInputError(jsonOutput bool, err error) *cli.CommandError {
	if errors.Is(err, errInvalidDetectArg) {
		return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, err.Error(), err)
	}
	return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
}

func classifyDetectError(jsonOutput bool, err error) *cli.CommandError {
	var parseErr *contracts.ParseError
	if errors.As(err, &parseErr) || errors.Is(err, contracts.ErrInvalidAgentOutput) {
		return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidSpec, err.Error(), err)
	}
	if errors.Is(err, contracts.ErrUnknownSource) || errors.Is(err, contracts.ErrInvalidLiveURL) {
		return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, err.Error(), err)
	}
	var agentErr *agent.AgentError
	if errors.As(err, &agentErr) {
		if agentErr.Kind == agent.ErrKindUnknownHarness || agentErr.Kind == agent.ErrKindInvalidConfig {
			return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, err.Error(), err)
		}
		return cli.NewCommandError(jsonOutput, string(agentErr.Kind), err.Error(), err)
	}
	return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
}

func renderResult(out, errOut io.Writer, result contracts.DetectResult, jsonOutput bool) error {
	if jsonOutput {
		if err := cli.WriteJSON(out, result); err != nil {
			return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
		}
		return nil
	}

	for _, w := range result.Warnings {
		fmt.Fprintf(errOut, "warning: %s\n", w.Message)
	}

	if len(result.Endpoints) == 0 {
		fmt.Fprintln(out, "No endpoints detected.")
		return nil
	}

	green := cli.NewColor(cli.IsTTY(out), color.FgGreen)
	for _, ep := range result.Endpoints {
		line := fmt.Sprintf("%-7s %-35s %-30s %s", ep.Method, ep.Path, ep.Summary, ep.SourceRef)
		fmt.Fprintln(out, green.Sprint(strings.TrimRight(line, " ")))
	}
	return nil
}

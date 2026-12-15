package generate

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
	"github.com/KKogaa/rio/internal/generator"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

const (
	errKindValidation = "validation_error"
	errKindNotOwned   = "not_owned"
)

type Options struct {
	Registry    *contracts.Registry
	WorkDir     string
	AgentRunner agent.Runner
	LoadConfig  func(path string) (config.Config, error)
	LookPath    agent.LookPathFunc
	ExecFunc    agent.ExecFunc
}

var GenerateCmd = NewCommand(Options{})

func NewCommand(opts Options) *cobra.Command {
	var (
		sourceFlag     string
		dirFlag        string
		fileFlag       string
		urlFlag        string
		baseURLFlag    string
		outputFlag     string
		overwriteFlag  bool
		agentFlag      string
		operationFlags []string
		jsonOutput     bool
	)

	cmd := &cobra.Command{
		Use:           "generate",
		Short:         "Generate runnable test cases as named OpenAPI examples via an AI agent harness",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			workDir, err := resolveWorkDir(opts.WorkDir)
			if err != nil {
				return cli.NewCommandError(jsonOutput, cli.ErrKindIO, err.Error(), err)
			}

			effectiveSource, target, err := resolveInput(
				sourceFlag,
				cmd.Flags().Changed("source"),
				fileFlag,
				dirFlag,
				urlFlag,
				workDir,
			)
			if err != nil {
				return classifyError(jsonOutput, err)
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			runner, err := resolveAgentRunner(opts, strings.TrimSpace(agentFlag), workDir, cmd.ErrOrStderr())
			if err != nil {
				return classifyError(jsonOutput, err)
			}

			registry := opts.Registry
			if registry == nil {
				registry = contracts.NewDefaultRegistry()
				registry.Register(contracts.SourceCode, contracts.NewSourceAgentDetector(runner))
			}

			detected, err := registry.Detect(ctx, effectiveSource, target)
			if err != nil {
				return classifyError(jsonOutput, err)
			}
			if len(detected.Endpoints) == 0 {
				return cli.NewCommandError(jsonOutput, cli.ErrKindSpecNotFound, "no endpoints detected for generation", nil)
			}

			selected, err := filterEndpoints(detected.Endpoints, operationFlags)
			if err != nil {
				return classifyError(jsonOutput, err)
			}

			contractPath := resolveContractPath(fileFlag, target, selected, workDir)
			outputPath := resolveExplicitOutput(outputFlag, contractPath, workDir)

			svc := generator.NewService(runner)
			result, err := svc.Generate(ctx, generator.GenerateRequest{
				Endpoints:    selected,
				BaseURL:      strings.TrimSpace(baseURLFlag),
				ContractPath: contractPath,
				OutputPath:   outputPath,
				Overwrite:    overwriteFlag,
			})
			if err != nil {
				return classifyError(jsonOutput, err)
			}

			return renderResult(cmd.OutOrStdout(), result, jsonOutput)
		},
	}

	cmd.Flags().StringVar(&sourceFlag, "source", contracts.SourceAuto, "Contract source to scan (auto, files, live, code)")
	cmd.Flags().StringVar(&dirFlag, "dir", "", "Directory to scan for API contract files")
	cmd.Flags().StringVarP(&fileFlag, "file", "f", "", "Explicit OpenAPI/Swagger contract file")
	cmd.Flags().StringVar(&urlFlag, "url", "", "Live OpenAPI/Swagger URL to detect endpoints from")
	cmd.Flags().StringVar(&baseURLFlag, "base-url", "", "Base URL for generated test cases")
	cmd.Flags().StringVarP(&outputFlag, "output", "o", "", "Output path for the rio-owned OpenAPI document")
	cmd.Flags().BoolVar(&overwriteFlag, "overwrite", false, "Overwrite existing cases with the same name")
	cmd.Flags().StringVar(&agentFlag, "agent", "", "AI agent harness to use for case generation")
	cmd.Flags().StringArrayVar(&operationFlags, "operation", nil, "Limit generation to specific operationId or 'METHOD /path' (repeatable)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output generated document path and cases as JSON")

	return cmd
}

var (
	errInvalidGenerateArg = errors.New("invalid generate argument")
	errOperationNotFound  = errors.New("operation not found")
)

func resolveWorkDir(workDir string) (string, error) {
	if strings.TrimSpace(workDir) != "" {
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
		return filepath.Clean(path)
	}
	return filepath.Join(workDir, path)
}

func resolveInput(
	source string,
	sourceExplicit bool,
	fileFlag, dirFlag, urlFlag, workDir string,
) (string, string, error) {
	trimmedURL := strings.TrimSpace(urlFlag)
	effectiveSource := source
	if trimmedURL != "" && !sourceExplicit {
		effectiveSource = contracts.SourceLive
	} else if fileFlag != "" && !sourceExplicit {
		effectiveSource = contracts.SourceFiles
	}
	normSource := strings.ToLower(strings.TrimSpace(effectiveSource))

	if trimmedURL != "" {
		if normSource != contracts.SourceLive {
			return "", "", fmt.Errorf("%w: --url cannot be used with --source %s", errInvalidGenerateArg, effectiveSource)
		}
		if fileFlag != "" || dirFlag != "" {
			return "", "", fmt.Errorf("%w: --url cannot be combined with --file or --dir", errInvalidGenerateArg)
		}
		return effectiveSource, trimmedURL, nil
	}

	if fileFlag != "" && normSource == contracts.SourceCode {
		return "", "", fmt.Errorf("%w: --file cannot be used with --source code", errInvalidGenerateArg)
	}
	if normSource == contracts.SourceLive {
		return "", "", fmt.Errorf("%w: --url is required when --source is live", errInvalidGenerateArg)
	}

	if fileFlag != "" {
		return effectiveSource, resolvePath(fileFlag, workDir), nil
	}
	if dirFlag != "" {
		return effectiveSource, resolvePath(dirFlag, workDir), nil
	}
	return effectiveSource, workDir, nil
}

func resolveAgentRunner(opts Options, agentName, workDir string, progress io.Writer) (agent.Runner, error) {
	if opts.AgentRunner != nil && agentName == "" {
		return opts.AgentRunner, nil
	}
	loadCfg := opts.LoadConfig
	if loadCfg == nil {
		loadCfg = defaultLoadConfig
	}
	cfg, err := loadCfg("")
	if err != nil {
		return nil, err
	}
	harness, err := agent.ResolveHarness(cfg, agentName)
	if err != nil {
		return nil, err
	}
	return agent.NewExecRunner(harness, agent.RunnerOptions{
		WorkDir:  workDir,
		LookPath: opts.LookPath,
		ExecFunc: opts.ExecFunc,
		OnEvent:  cli.AgentProgress(progress),
	}), nil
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

func filterEndpoints(endpoints []contracts.Endpoint, selectors []string) ([]contracts.Endpoint, error) {
	if len(selectors) == 0 {
		return endpoints, nil
	}
	filtered := make([]contracts.Endpoint, 0, len(selectors))
	seen := make(map[int]bool, len(selectors))

	for _, sel := range selectors {
		idx, ok := findEndpointIndex(endpoints, sel)
		if !ok {
			return nil, fmt.Errorf("%w: %q", errOperationNotFound, sel)
		}
		if seen[idx] {
			continue
		}
		seen[idx] = true
		filtered = append(filtered, endpoints[idx])
	}
	return filtered, nil
}

func findEndpointIndex(endpoints []contracts.Endpoint, selector string) (int, bool) {
	trimmed := strings.TrimSpace(selector)
	if trimmed == "" {
		return -1, false
	}
	parts := strings.Fields(trimmed)
	for i, ep := range endpoints {
		if ep.OperationID != "" && ep.OperationID == trimmed {
			return i, true
		}
		if len(parts) == 2 && strings.EqualFold(ep.Method, parts[0]) && ep.Path == parts[1] {
			return i, true
		}
	}
	return -1, false
}

func resolveContractPath(fileFlag, target string, endpoints []contracts.Endpoint, workDir string) string {
	if strings.TrimSpace(fileFlag) != "" {
		return resolvePath(fileFlag, workDir)
	}
	for _, ep := range endpoints {
		if ep.Source != contracts.SourceOpenAPI || strings.TrimSpace(ep.SourceRef) == "" {
			continue
		}
		ref := filepath.FromSlash(strings.TrimSpace(ep.SourceRef))
		if filepath.IsAbs(ref) {
			return filepath.Clean(ref)
		}
		if info, err := os.Stat(target); err == nil && info.IsDir() {
			return filepath.Join(target, ref)
		}
		return resolvePath(ref, workDir)
	}
	return ""
}

func resolveExplicitOutput(outputFlag, contractPath, workDir string) string {
	if trimmed := strings.TrimSpace(outputFlag); trimmed != "" {
		return resolvePath(trimmed, workDir)
	}
	if contractPath != "" {
		return ""
	}
	return filepath.Join(workDir, "rio-cases.rio.yaml")
}

func classifyError(jsonOutput bool, err error) *cli.CommandError {
	if errors.Is(err, errInvalidGenerateArg) || errors.Is(err, generator.ErrInvalidRequest) || errors.Is(err, contracts.ErrUnknownSource) || errors.Is(err, contracts.ErrInvalidLiveURL) {
		return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, err.Error(), err)
	}
	if errors.Is(err, errOperationNotFound) {
		return cli.NewCommandError(jsonOutput, cli.ErrKindOperationNotFound, err.Error(), err)
	}
	if errors.Is(err, generator.ErrValidation) {
		return cli.NewCommandError(jsonOutput, errKindValidation, err.Error(), err)
	}
	if errors.Is(err, openapi.ErrNotOwned) {
		return cli.NewCommandError(jsonOutput, errKindNotOwned, err.Error(), err)
	}
	var parseErr *contracts.ParseError
	if errors.As(err, &parseErr) || errors.Is(err, contracts.ErrInvalidAgentOutput) {
		return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidSpec, err.Error(), err)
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

func renderResult(out io.Writer, result generator.GenerateResult, jsonOutput bool) error {
	if jsonOutput {
		if err := cli.WriteJSON(out, result); err != nil {
			return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
		}
		return nil
	}

	green := cli.NewColor(cli.IsTTY(out), color.FgGreen)
	fmt.Fprintf(out, "Generated %d test case(s) in %s\n", len(result.Cases), green.Sprint(result.Document))
	for _, c := range result.Cases {
		fmt.Fprintf(out, "  %-24s %s (%s %s)\n", c.Name, c.Operation, c.Method, c.Path)
	}
	return nil
}

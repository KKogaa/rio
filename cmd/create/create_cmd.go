package create

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/contracts"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

const (
	errKindNotOwned        = "not_owned"
	errKindOperationExists = "operation_exists"
)

var supportedHTTPMethods = []string{
	"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE",
}

type Options struct{}

type CreateOperationOutput struct {
	OperationID string `json:"operation_id"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Summary     string `json:"summary,omitempty"`
}

type CreateOutput struct {
	Document  string                `json:"document"`
	Server    string                `json:"server"`
	Operation CreateOperationOutput `json:"operation"`
}

var CreateCmd = NewCommand(Options{})

func NewCommand(_ Options) *cobra.Command {
	var (
		file        string
		requestName string
		method      string
		rawURL      string
		jsonOutput  bool
	)

	cmd := &cobra.Command{
		Use:           "create [file]",
		Short:         "Scaffold a minimal rio-owned OpenAPI document or add an operation",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "expected at most one output file path", nil)
			}

			target := strings.TrimSpace(file)
			if !cmd.Flags().Changed("output") && len(args) == 1 {
				target = strings.TrimSpace(args[0])
			}
			if target == "" {
				return cli.NewCommandError(jsonOutput, cli.ErrKindInvalidArgument, "--output path is required", nil)
			}

			normalizedMethod, err := validateMethod(method)
			if err != nil {
				return &cli.CommandError{
					JSONMode: jsonOutput,
					Detail: cli.ErrorDetail{
						Kind:    cli.ErrKindInvalidArgument,
						Message: err.Error(),
						Method:  method,
					},
					Err: err,
				}
			}

			origin, opPath, err := parseAbsoluteURL(rawURL)
			if err != nil {
				return &cli.CommandError{
					JSONMode: jsonOutput,
					Detail: cli.ErrorDetail{
						Kind:    cli.ErrKindInvalidArgument,
						Message: err.Error(),
						URL:     rawURL,
					},
					Err: err,
				}
			}

			summary := strings.TrimSpace(requestName)
			opID := deriveOperationID(summary, normalizedMethod, opPath)
			opSpec := openapi.OperationSpec{
				OperationID: opID,
				Method:      normalizedMethod,
				Path:        opPath,
				Summary:     summary,
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}

			if err := writeOperation(ctx, target, origin, opSpec); err != nil {
				return classifyCreateError(jsonOutput, target, normalizedMethod, err)
			}

			docPath := filepath.ToSlash(filepath.Clean(target))
			result := CreateOutput{
				Document: docPath,
				Server:   origin,
				Operation: CreateOperationOutput{
					OperationID: opID,
					Method:      normalizedMethod,
					Path:        opPath,
					Summary:     summary,
				},
			}

			out := cmd.OutOrStdout()
			if jsonOutput {
				if err := cli.WriteJSON(out, result); err != nil {
					return cli.NewCommandError(true, cli.ErrKindIO, err.Error(), err)
				}
				return nil
			}

			green := cli.NewColor(cli.IsTTY(out), color.FgGreen)
			fmt.Fprintf(out, "%s %s (%s %s) in %s\n", green.Sprint("Operation created:"), opID, normalizedMethod, opPath, docPath)
			return nil
		},
	}

	cmd.Flags().StringVarP(&file, "output", "o", "openapi.yaml", "File path to output the OpenAPI document")
	cmd.Flags().StringVarP(&requestName, "requestName", "r", "", "Human-readable name for the operation")
	cmd.Flags().StringVarP(&method, "method", "m", "GET", "HTTP method of the operation")
	cmd.Flags().StringVarP(&rawURL, "url", "u", "", "Absolute HTTP(S) URL for the operation")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output created OpenAPI operation metadata as JSON")
	return cmd
}

func validateMethod(raw string) (string, error) {
	normalized := strings.ToUpper(strings.TrimSpace(raw))
	if normalized == "" {
		return "", errors.New("--method is required")
	}
	if !slices.Contains(supportedHTTPMethods, normalized) {
		return "", fmt.Errorf("unsupported HTTP method %q", raw)
	}
	return normalized, nil
}

func parseAbsoluteURL(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", errors.New("--url is required")
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", "", fmt.Errorf("invalid --url %q: %w", raw, err)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if (scheme != "http" && scheme != "https") || parsed.Host == "" || parsed.Hostname() == "" {
		return "", "", fmt.Errorf("--url %q must be an absolute http or https URL", raw)
	}

	origin := scheme + "://" + parsed.Host
	opPath := parsed.EscapedPath()
	if opPath == "" {
		opPath = "/"
	}
	return origin, opPath, nil
}

func writeOperation(ctx context.Context, target, origin string, op openapi.OperationSpec) error {
	_, err := os.Stat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return openapi.Scaffold(ctx, target, openapi.ScaffoldSpec{
				Title:     deriveTitle(target),
				ServerURL: origin,
				Operation: op,
			})
		}
		return fmt.Errorf("stat %s: %w", target, err)
	}
	return openapi.AddOperation(ctx, target, op)
}

func classifyCreateError(jsonMode bool, target, method string, err error) *cli.CommandError {
	cleanTarget := filepath.ToSlash(filepath.Clean(target))

	if errors.Is(err, openapi.ErrNotOwned) {
		return &cli.CommandError{
			JSONMode: jsonMode,
			Detail: cli.ErrorDetail{
				Kind:    errKindNotOwned,
				Message: err.Error(),
				Target:  cleanTarget,
			},
			Err: err,
		}
	}

	var parseErr *contracts.ParseError
	if errors.Is(err, openapi.ErrNotOpenAPI) || errors.As(err, &parseErr) {
		return &cli.CommandError{
			JSONMode: jsonMode,
			Detail: cli.ErrorDetail{
				Kind:    errKindNotOwned,
				Message: fmt.Sprintf("%s: existing file is not a rio-owned OpenAPI document (%v)", cleanTarget, err),
				Target:  cleanTarget,
			},
			Err: err,
		}
	}

	if errors.Is(err, openapi.ErrOperationExists) {
		return &cli.CommandError{
			JSONMode: jsonMode,
			Detail: cli.ErrorDetail{
				Kind:    errKindOperationExists,
				Message: err.Error(),
				Target:  cleanTarget,
				Method:  method,
			},
			Err: err,
		}
	}

	return &cli.CommandError{
		JSONMode: jsonMode,
		Detail: cli.ErrorDetail{
			Kind:    cli.ErrKindIO,
			Message: err.Error(),
			Target:  cleanTarget,
		},
		Err: err,
	}
}

func deriveTitle(outputPath string) string {
	base := filepath.Base(outputPath)
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, openapi.CompanionSuffix) {
		base = base[:len(base)-len(openapi.CompanionSuffix)]
	} else {
		base = strings.TrimSuffix(base, filepath.Ext(base))
	}
	base = strings.TrimSpace(base)
	if base == "" || base == "." {
		return "Untitled API"
	}
	return base
}

func deriveOperationID(name, method, opPath string) string {
	if s := slugify(name); s != "" {
		return s
	}
	fallback := strings.ToLower(method)
	if pathSlug := slugify(opPath); pathSlug != "" {
		return fallback + "-" + pathSlug
	}
	return fallback
}

func slugify(raw string) string {
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

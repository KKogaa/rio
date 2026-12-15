package mcp

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/KKogaa/rio/internal/cli"
	"github.com/KKogaa/rio/internal/workflow"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type ListWorkflowsInput struct{}

type ListWorkflowsOutput struct {
	Workflows []workflow.Summary `json:"workflows"`
}

type RunWorkflowInput struct {
	Name string            `json:"name" jsonschema:"workflow name (see list_workflows)"`
	Vars map[string]string `json:"vars,omitempty" jsonschema:"variable values; they win over the workflow's vars and the environment"`
}

var errNoWorkflowsDir = errors.New("rio mcp has no workflows directory")

func (s *service) listWorkflows(ctx context.Context, _ *sdk.CallToolRequest, _ ListWorkflowsInput) (*sdk.CallToolResult, ListWorkflowsOutput, error) {
	if s.opts.WorkflowsDir == "" {
		return nil, ListWorkflowsOutput{}, errNoWorkflowsDir
	}
	summaries, err := workflow.List(ctx, s.opts.WorkflowsDir)
	return nil, ListWorkflowsOutput{Workflows: summaries}, err
}

func (s *service) runWorkflow(ctx context.Context, _ *sdk.CallToolRequest, in RunWorkflowInput) (*sdk.CallToolResult, workflow.RunResult, error) {
	loaded, err := s.loadWorkflow(ctx, in.Name)
	if err != nil {
		return nil, workflow.RunResult{}, err
	}
	runner := workflow.Runner{
		Store:        s.opts.Store,
		Timeout:      s.opts.Timeout,
		Transport:    s.opts.Transport,
		HostCheck:    s.checkStepHost,
		MinSecretLen: s.opts.MinSecretLen,
		Secrets:      s.sentSecrets(),
		OnSecrets:    s.rememberSecrets,
	}
	result := runner.Run(ctx, loaded, workflow.RunOptions{Vars: in.Vars})
	for i := range result.Steps {
		truncateStep(&result.Steps[i], s.opts.MaxBodyBytes)
	}
	return nil, result, nil
}

// loadWorkflow takes a name only: a path would let the agent run any YAML file.
func (s *service) loadWorkflow(ctx context.Context, name string) (workflow.Workflow, error) {
	if s.opts.WorkflowsDir == "" {
		return workflow.Workflow{}, errNoWorkflowsDir
	}
	if ext := filepath.Ext(name); ext == ".yaml" || ext == ".yml" || strings.ContainsRune(name, filepath.Separator) {
		return workflow.Workflow{}, errors.New("name must be a workflow name, not a path (see list_workflows)")
	}
	return workflow.Load(ctx, s.opts.WorkflowsDir, name)
}

// checkStepHost expands servers with the environment only, so that neither the
// vars argument nor a value extracted from a response can allow a host.
func (s *service) checkStepHost(prepared cli.PreparedProjectSend, rawURL string) error {
	hosts := allowedHosts(prepared.Document, prepared.Operation, prepared.EnvVars, prepared.SavedServer)
	return checkHost(rawURL, hosts, s.opts.AllowedHosts, s.opts.ConfigPath)
}

// truncateStep expects a scrubbed step: cutting first could split a secret.
func truncateStep(step *workflow.StepResult, limit int) {
	truncateValues(step.Extracted, limit)
	if step.Response == nil {
		return
	}
	body, truncated := truncateBody(step.Response.RawBody, limit)
	if !truncated {
		return
	}
	step.Response.RawBody, step.Response.Body = body, nil
	step.BodyTruncated = true
}

func truncateValues(values map[string]string, limit int) {
	for name, value := range values {
		if cut, truncated := truncateBody(value, limit); truncated {
			values[name] = cut + "…[truncated]"
		}
	}
}

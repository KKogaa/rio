package mcp

import (
	"context"

	"github.com/KKogaa/rio/internal/env"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type ListEnvironmentsInput struct{}

type VariableSummary struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

type EnvironmentSummary struct {
	Name      string            `json:"name"`
	Active    bool              `json:"active"`
	Variables []VariableSummary `json:"variables"`
}

type ListEnvironmentsOutput struct {
	Environments []EnvironmentSummary `json:"environments"`
}

func (s *service) listEnvironments(ctx context.Context, _ *sdk.CallToolRequest, _ ListEnvironmentsInput) (*sdk.CallToolResult, ListEnvironmentsOutput, error) {
	sess, err := s.readStore(ctx)
	if err != nil {
		return nil, ListEnvironmentsOutput{}, err
	}
	scrub := s.scrubber(sess, nil)
	out := ListEnvironmentsOutput{Environments: []EnvironmentSummary{}}
	for _, e := range sess.envs {
		out.Environments = append(out.Environments, EnvironmentSummary{
			Name:      e.Name,
			Active:    e.Name == sess.active,
			Variables: summarizeVars(e.Vars, scrub.Replace),
		})
	}
	return nil, out, nil
}

func summarizeVars(vars []env.Var, scrub func(string) string) []VariableSummary {
	out := []VariableSummary{}
	for _, v := range vars {
		value := maskedValue
		if !v.Masked() {
			value = scrub(v.Value)
		}
		out = append(out, VariableSummary{Name: v.Key, Value: value, Secret: v.Masked()})
	}
	return out
}

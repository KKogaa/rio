package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/core"
	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
)

// NoEnvironment as ProjectSendInput.Env sends without any environment.
const NoEnvironment = "none"

// ProjectSendInput names one request of a project and what goes on top of it.
type ProjectSendInput struct {
	// Dir must be absolute: it is the project's key in the store.
	Dir        string
	Document   string
	Selector   string
	Case       string
	Env        string
	SavedEdits bool
	Overlay    openapi.ResolveOptions
	// Templates win over the environment and may reference its variables and ExtraVars.
	Templates map[string]string
	// ExtraVars are taken literally and win over Templates and the environment.
	ExtraVars map[string]string
	// SecretKeys name the ExtraVars to mask whatever their names are.
	SecretKeys []string
}

// PreparedProjectSend is a request ready to send, holding real secret values.
type PreparedProjectSend struct {
	PreparedSend
	// Echo is Request with secrets masked, for display.
	Echo    core.Request
	Env     string
	Secrets []env.Var
	// Vars are the values the request was expanded with.
	Vars map[string]string
	// EnvVars are the environment's own values, without what the caller added.
	EnvVars map[string]string
	// SavedServer is the server saved for the document, if any.
	SavedServer string
}

// PrepareProjectSend loads the operation, applies the saved edit and the
// overlay, and expands the environment.
func PrepareProjectSend(ctx context.Context, st *store.Store, in ProjectSendInput) (PreparedProjectSend, error) {
	document := in.Document
	if document == "" {
		found, err := findDocument(ctx, in.Dir, in.Selector)
		if err != nil {
			return PreparedProjectSend{}, err
		}
		document = found
	}
	doc, relPath, op, err := LoadOperation(ctx, false, in.Dir, document, in.Selector)
	if err != nil {
		return PreparedProjectSend{}, err
	}
	environment, err := loadSendProject(ctx, st, in)
	if err != nil {
		return PreparedProjectSend{}, err
	}
	project := environment.withTemplates(in.Templates, in.ExtraVars, in.SecretKeys).withVars(in.ExtraVars, in.SecretKeys)
	call := in.Overlay
	call.Example = in.Case
	built, err := project.Build(BuildInput{Document: relPath, Doc: doc, Operation: op, Call: call, SavedEdits: in.SavedEdits})
	return PreparedProjectSend{
		PreparedSend: PreparedSend{Document: doc, RelPath: relPath, Operation: op, Request: built.Send},
		Echo:         built.Echo,
		Env:          project.EnvName,
		Secrets:      built.Secrets,
		Vars:         project.Vars(false),
		EnvVars:      environment.Vars(false),
		SavedServer:  project.servers[relPath],
	}, err
}

func loadSendProject(ctx context.Context, st *store.Store, in ProjectSendInput) (Project, error) {
	environment := in.Env
	if environment == NoEnvironment {
		environment = ""
	}
	project, err := LoadProject(ctx, st, in.Dir, environment)
	if err != nil {
		return Project{}, err
	}
	if in.Env == NoEnvironment {
		project.EnvName, project.vars = "", nil
	}
	return project, nil
}

func findDocument(ctx context.Context, dir, selector string) (string, error) {
	operations, err := DiscoverOperations(ctx, dir)
	if err != nil {
		return "", err
	}
	var matches []string
	for _, relPath := range documentsOf(operations) {
		doc, _, err := LoadDocument(ctx, dir, relPath)
		if err != nil {
			return "", ClassifyLoadError(false, relPath, err)
		}
		if _, err := doc.Operation(selector); err == nil {
			matches = append(matches, relPath)
		}
	}
	switch len(matches) {
	case 0:
		notFound := &openapi.OperationNotFoundError{Selector: selector, Source: dir}
		return "", ClassifyResolveError(false, nil, selector, notFound)
	case 1:
		return matches[0], nil
	default:
		message := fmt.Sprintf("operation %q is in several documents: %s; name one", selector, strings.Join(matches, ", "))
		return "", NewCommandError(false, ErrKindInvalidArgument, message, nil)
	}
}

func documentsOf(operations []OperationSummary) []string {
	documents := make([]string, len(operations))
	for i, op := range operations {
		documents[i] = op.Document
	}
	return slices.Compact(documents)
}

package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
	"github.com/KKogaa/rio/internal/store"
)

// NoEnvironment as ProjectSendInput.Env sends without any environment.
const NoEnvironment = "none"

// ProjectSendInput names one request of a project and what goes on top of it.
type ProjectSendInput struct {
	// Dir is the absolute specs directory, which keys the project in the store.
	Dir string
	// Document may be empty when one document of Dir has the operation.
	Document string
	Selector string
	Case     string
	// Env is the environment to use; empty is the active one.
	Env        string
	SavedEdits bool
	// Overlay wins over the saved edit. Its Example is ignored in favour of Case.
	Overlay openapi.ResolveOptions
	// ExtraVars win over the environment's variables.
	ExtraVars map[string]string
}

// PreparedProjectSend is a request ready to send. Request holds real values, so
// scrub Secrets from anything shown.
type PreparedProjectSend struct {
	PreparedSend
	Env     string
	Secrets []env.Var
}

// PrepareProjectSend loads the operation, applies the saved edit and the
// overlay, and expands the environment. When building the request fails, the
// result still carries Env and Secrets.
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
	project, err := loadSendProject(ctx, st, in)
	if err != nil {
		return PreparedProjectSend{}, err
	}
	call := in.Overlay
	call.Example = in.Case
	built, err := project.Build(BuildInput{Document: relPath, Doc: doc, Operation: op, Call: call, SavedEdits: in.SavedEdits})
	return PreparedProjectSend{
		PreparedSend: PreparedSend{Document: doc, RelPath: relPath, Operation: op, Request: built.Send},
		Env:          project.EnvName,
		Secrets:      built.Secrets,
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
	return project.withVars(in.ExtraVars), nil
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

// documentsOf lists each document of operations sorted by document once.
func documentsOf(operations []OperationSummary) []string {
	documents := make([]string, len(operations))
	for i, op := range operations {
		documents[i] = op.Document
	}
	return slices.Compact(documents)
}

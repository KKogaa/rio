package agent

import (
	"fmt"
	"strings"
)

const (
	placeholderPrompt      = "{{prompt}}"
	placeholderWorkdir     = "{{workdir}}"
	placeholderSession     = "{{session}}"
	placeholderContextFile = "{{context_file}}"
)

type RenderedCommand struct {
	Binary   string
	Args     []string
	Stdin    string
	UseStdin bool
}

type templateVars struct {
	Prompt  string
	Workdir string
	Session string
}

func RenderCommand(cfg HarnessConfig, prompt, workdir string) (RenderedCommand, error) {
	return renderArgs(cfg, cfg.Args, templateVars{Prompt: prompt, Workdir: workdir})
}

func renderArgs(cfg HarnessConfig, argv []string, vars templateVars) (RenderedCommand, error) {
	command := strings.TrimSpace(cfg.Command)
	if command == "" {
		return RenderedCommand{}, &AgentError{
			Kind:    ErrKindInvalidConfig,
			Harness: cfg.Name,
			Message: fmt.Sprintf("harness %q has an empty command", cfg.Name),
		}
	}

	replacer := strings.NewReplacer(
		placeholderPrompt, vars.Prompt,
		placeholderWorkdir, vars.Workdir,
		placeholderSession, vars.Session,
	)

	args := make([]string, len(argv))
	promptInArgs := false
	for i, arg := range argv {
		if strings.Contains(arg, placeholderPrompt) {
			promptInArgs = true
		}
		args[i] = replacer.Replace(arg)
	}

	rendered := RenderedCommand{
		Binary: command,
		Args:   args,
	}
	if !promptInArgs && vars.Prompt != "" {
		rendered.Stdin = vars.Prompt
		rendered.UseStdin = true
	}
	return rendered, nil
}

func RenderInteractiveCommand(cfg HarnessConfig, prompt, contextFile, workdir string) (RenderedCommand, error) {
	command := strings.TrimSpace(cfg.Command)
	if command == "" {
		return RenderedCommand{}, &AgentError{
			Kind:    ErrKindInvalidConfig,
			Harness: cfg.Name,
			Message: fmt.Sprintf("harness %q has an empty command", cfg.Name),
		}
	}
	if len(cfg.InteractiveArgs) == 0 {
		return RenderedCommand{}, &AgentError{
			Kind:    ErrKindNoInteractive,
			Harness: cfg.Name,
			Binary:  command,
			Message: fmt.Sprintf("harness %q has no interactive_args", cfg.Name),
		}
	}

	replacer := strings.NewReplacer(
		placeholderPrompt, prompt,
		placeholderContextFile, contextFile,
		placeholderWorkdir, workdir,
	)
	args := make([]string, len(cfg.InteractiveArgs))
	for i, arg := range cfg.InteractiveArgs {
		args[i] = replacer.Replace(arg)
	}
	return RenderedCommand{Binary: command, Args: args}, nil
}

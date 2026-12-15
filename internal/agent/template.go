package agent

import (
	"fmt"
	"strings"
)

const (
	placeholderPrompt  = "{{prompt}}"
	placeholderWorkdir = "{{workdir}}"
	placeholderSession = "{{session}}"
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

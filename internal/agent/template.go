package agent

import (
	"fmt"
	"strings"
)

const (
	placeholderPrompt  = "{{prompt}}"
	placeholderWorkdir = "{{workdir}}"
)

type RenderedCommand struct {
	Binary   string
	Args     []string
	Stdin    string
	UseStdin bool
}

func RenderCommand(cfg HarnessConfig, prompt, workdir string) (RenderedCommand, error) {
	command := strings.TrimSpace(cfg.Command)
	if command == "" {
		return RenderedCommand{}, &AgentError{
			Kind:    ErrKindInvalidConfig,
			Harness: cfg.Name,
			Message: fmt.Sprintf("harness %q has an empty command", cfg.Name),
		}
	}

	replacer := strings.NewReplacer(
		placeholderPrompt, prompt,
		placeholderWorkdir, workdir,
	)

	args := make([]string, len(cfg.Args))
	promptInArgs := false
	for i, arg := range cfg.Args {
		if strings.Contains(arg, placeholderPrompt) {
			promptInArgs = true
		}
		args[i] = replacer.Replace(arg)
	}

	rendered := RenderedCommand{
		Binary: command,
		Args:   args,
	}
	if !promptInArgs && prompt != "" {
		rendered.Stdin = prompt
		rendered.UseStdin = true
	}
	return rendered, nil
}

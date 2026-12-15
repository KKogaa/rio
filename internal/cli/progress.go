package cli

import (
	"fmt"
	"io"

	"github.com/KKogaa/rio/internal/agent"
)

const agentProgressMaxRunes = 120

func AgentProgress(w io.Writer) func(agent.Event) {
	return func(e agent.Event) {
		fmt.Fprintf(w, "agent: %s\n", e.Summary(agentProgressMaxRunes))
	}
}

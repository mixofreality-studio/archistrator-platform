package methodcheck

import (
	"strings"
	"unicode"
)

// agentWords are the words of an actor's role that classify it as an automated agent.
var agentWords = map[string]bool{"agent": true, "agents": true, "assistant": true, "assistants": true}

// isAgentActor reports an actor the use case classifies as an agent: kind "agent", or a role
// with the word agent or assistant in it.
func isAgentActor(a Actor) bool {
	if strings.EqualFold(a.Kind, "agent") {
		return true
	}
	words := strings.FieldsFunc(strings.ToLower(a.Role), func(r rune) bool { return !unicode.IsLetter(r) })
	for _, w := range words {
		if agentWords[w] {
			return true
		}
	}
	return false
}

// AgentActors is the set of actor ids the core use cases classify as agents (isAgentActor): the actors
// whose calls carry a delegation claim (testplan RUNAS/delegation).
func AgentActors(p Project) map[string]bool {
	agents := map[string]bool{}
	cu, ok, err := p.coreUseCases()
	if err != nil || !ok {
		return agents
	}
	for _, d := range cu.Decisions {
		for _, a := range d.UseCase.Actors {
			if isAgentActor(a) {
				agents[a.ID] = true
			}
		}
	}
	return agents
}

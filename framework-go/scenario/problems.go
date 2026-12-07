package scenario

import "sort"

// Problem codes: defects of the design that derivation found and reports
// instead of dropping the scenario or stimulus they concern.
const (
	// ProblemUnaddressed: an input stimulus has no target component, or a target
	// that has no contract, so no test of any component would ever receive it.
	ProblemUnaddressed = "SCN-UNADDRESSED"
	// ProblemActorPathClient: a path carries an actor's input but no stimulus
	// reaches a contracted Client, so the actor's side of the path is untested.
	ProblemActorPathClient = "SCN-ACTOR-PATH-CLIENT"
)

// Problem is one defect found while deriving a scenario.
type Problem struct {
	UseCase  string
	Scenario string // scenario id (UseCase-P<n>)
	Node     string // activity node the defect is at
	Code     string
	Message  string
}

// scenarioProblems reports every defect of the kept scenario s over graph g:
// each input stimulus that no contracted component receives, then, when an
// actor-decided or actor-lane node lies on the path and no stimulus reaches a
// Client, the first such node.
func scenarioProblems(in Input, g graph, s Scenario) []Problem {
	out := unaddressedProblems(in, s)
	if reachesClient(in, s) {
		return out
	}
	if id, ok := firstActorNode(in, g, s.Path); ok {
		out = append(out, Problem{
			UseCase: s.UseCase, Scenario: s.ID, Node: id, Code: ProblemActorPathClient,
			Message: "path carries an input of an actor at node " + id + " but no stimulus reaches a contracted Client",
		})
	}
	return out
}

// addressed reports whether a stimulus targets a contracted component.
func addressed(in Input, st Stimulus) bool {
	return st.Input.To != "" && isComponent(in, st.Input.To)
}

// unaddressedProblems is SCN-UNADDRESSED for the stimuli of s that no
// contracted component receives, in stimulus order. A stimulus with no target
// is its own defect at its node. Stimuli into a named component with no
// contract (an alternative Client not designed yet) are one defect of the
// scenario, that component's missing contract: one problem per target, at the
// first node reaching it, naming the target. Its text names neither the nodes
// nor the ops, so drawing a further call into the same uncontracted component
// (a remedy's read) restates the defect instead of raising a new one.
func unaddressedProblems(in Input, s Scenario) []Problem {
	var out []Problem
	seen := map[string]bool{}
	for _, st := range s.Stimuli {
		if addressed(in, st) {
			continue
		}
		msg := "input stimulus at node " + st.Node + " names no contracted component; no component test receives it"
		if to := st.Input.To; to != "" {
			if seen[to] {
				continue
			}
			seen[to] = true
			msg = "input stimuli into " + to + " name a component with no contract; no component test receives them"
		}
		out = append(out, Problem{UseCase: s.UseCase, Scenario: s.ID, Node: st.Node, Code: ProblemUnaddressed, Message: msg})
	}
	return out
}

// reachesClient reports whether some stimulus of s lands on a contracted Client.
func reachesClient(in Input, s Scenario) bool {
	for _, st := range s.Stimuli {
		if addressed(in, st) && isClientComponent(in, st.Input.To) {
			return true
		}
	}
	return false
}

// firstActorNode is the first node on path that is an input of an actor: an
// input-classified node in an actor's lane or decided by an actor.
func firstActorNode(in Input, g graph, path []string) (string, bool) {
	for _, id := range path {
		n := g.nodes[id]
		if classify(n, in) == classInput && (in.Actors[n.LinkedActorID] || in.Actors[n.DecidedBy]) {
			return id, true
		}
	}
	return "", false
}

// isClientComponent reports whether id names a component whose contract family
// includes a Client's contract.
func isClientComponent(in Input, id string) bool {
	for _, kc := range family(in, id) {
		if kc.contract.Client {
			return true
		}
	}
	return false
}

// sortProblems orders problems by scenario id, node, code, so a Report is
// canonical (scenario ids sort the same way Report.Scenarios does).
func sortProblems(ps []Problem) {
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if a.Scenario != b.Scenario {
			return a.Scenario < b.Scenario
		}
		if a.Node != b.Node {
			return a.Node < b.Node
		}
		return a.Code < b.Code
	})
}

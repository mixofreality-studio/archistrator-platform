package testplan

import "github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"

// PrincipalKey is the principal a projected stimulus runs as: the actor whose act opened the chain of
// calls that reaches it (InputEv.Actor), never its immediate caller (InputEv.From), which for a stimulus
// behind a Client is a component. It is the one principal-by-actor function: the RunAs obligations key on
// it (and so the form's principal holes and Check's RUNAS phase), and testgen.Lower (Task 6.4) calls it
// too. It is "" for a chain no actor opens (an un-called timeEvent).
func PrincipalKey(st scenario.Stimulus) string { return st.Input.Actor }

// originators is every actor behind st: its principal (PrincipalKey) and the actors behind the Client that
// made it (ViaActors). It is empty for a chain no actor opens. It is the one actors-of-a-stimulus
// function: the RunAs obligations (the plan's and the acceptance plan's) collect it, and RUNAS-E judges a
// stimulus actorless when it is empty.
func originators(st scenario.Stimulus) []string {
	var out []string
	if k := PrincipalKey(st); k != "" {
		out = append(out, k)
	}
	return append(out, st.Input.ViaActors...)
}

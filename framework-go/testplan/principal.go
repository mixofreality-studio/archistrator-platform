package testplan

import "github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"

// PrincipalKey is the principal a projected stimulus runs as: the actor whose act opened the chain of
// calls that reaches it (InputEv.Actor), never its immediate caller (InputEv.From), which for a stimulus
// behind a Client is a component. It is the one principal-by-actor function: the RunAs obligations key on
// it (and so the form's principal holes and Check's RUNAS phase), and testgen.Lower (Task 6.4) calls it
// too. It is "" for a chain no actor opens (an un-called timeEvent).
func PrincipalKey(st scenario.Stimulus) string { return st.Input.Actor }

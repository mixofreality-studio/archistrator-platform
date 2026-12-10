package testplan

import (
	"testing"
)

// RUN-050: listGoverningEngine's only step is Authorize, which the Manager reads at decision `permitted`;
// `which-settlement` follows `permitted` with no call drawn between them, so it branches on the request the
// Manager already holds, not on the engine's answer (an intervening decision consumed it). The engine owes
// Separates on `permitted` (P1 against P3..P5), and none on `which-settlement`, nor on the capture use
// cases' `blank-new-or-existing` / `new-or-existing`, which follow `title-ok` the same way.
const run050Kit, run050Key = "recorded/run050.json", "listGoverningEngine"

func run050Separates(t *testing.T) map[string][]Separate {
	t.Helper()
	obs, err := Obligations(loadKit(t, run050Kit), run050Key)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]Separate{}
	for _, o := range obs {
		if sp, ok := o.(Separate); ok {
			out[sp.Decision] = append(out[sp.Decision], sp)
		}
	}
	return out
}

// TestSeparate_IntervenedDecisionOwesNothing (item 1): a Separate is owed from the subject's step only when
// that step is the decision's nearest predecessor read, with no other decision between them.
func TestSeparate_IntervenedDecisionOwesNothing(t *testing.T) {
	seps := run050Separates(t)
	for _, d := range []string{"which-settlement", "blank-new-or-existing", "new-or-existing"} {
		if len(seps[d]) > 0 {
			t.Errorf("Separates on %s = %+v, want none: an earlier decision consumed the engine's answer", d, seps[d])
		}
	}
	// The decisions that read the engine's answer directly are still held.
	for _, want := range []Separate{
		{A: "settle-todos-P1", B: "settle-todos-P3", Decision: "permitted", From: 1},
		{A: "settle-todos-P1", B: "settle-todos-P4", Decision: "permitted", From: 1},
		{A: "settle-todos-P1", B: "settle-todos-P5", Decision: "permitted", From: 1},
		{A: "agent-settles-todos-P1", B: "agent-settles-todos-P5", Decision: "permitted", From: 1},
		{A: "capture-a-todo-P1", B: "capture-a-todo-P3", Decision: "title-ok", From: 2},
	} {
		found := false
		for _, sp := range seps[want.Decision] {
			found = found || sp == want
		}
		if !found {
			t.Errorf("missing %+v (got %+v)", want, seps[want.Decision])
		}
	}
}

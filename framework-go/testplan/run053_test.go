package testplan

import (
	"testing"
)

// RUN-053: keep-the-list-current draws one call, web-app → list-manager, naming six alternative list
// actions (addTodo | rewordTodo | removeTodo | markTodo | markAllTodos | clearCompleted): the member asks
// for one. The derivation lays them out as six stimuli in a row on every path (A2), and the first five
// each open a Manager segment the next alternative closes at once: no drawn call, so no write the path
// makes is theirs. Owing each an effect forced the plan to invent outcomes for requests the path never
// takes and to probe an observation that cannot change (the generated vacuity guard failed eight
// scenarios at integration).
const run053Kit, run053Key = "recorded/run053.json", "listManager"

// TestAlternation_SiblingClosedSegmentOwesNoEffect (Cause A, the ruled minimum): a stimulus of a
// multi-op call whose segment the next alternative closes owes no effect; the last alternative, whose
// segment holds the path's drawn calls, still does.
func TestAlternation_SiblingClosedSegmentOwesNoEffect(t *testing.T) {
	obs, err := Obligations(loadKit(t, run053Kit), run053Key)
	if err != nil {
		t.Fatal(err)
	}
	for _, scn := range []string{"keep-the-list-current-P8", "agent-changes-a-list-P1"} {
		owed := map[int]bool{}
		for _, o := range obs {
			if oe, ok := o.(ObserveEffect); ok && oe.At.Scenario == scn {
				owed[oe.At.Seq] = true
			}
		}
		for seq := 1; seq <= 5; seq++ {
			if owed[seq] {
				t.Errorf("%s s%d owes an effect: its segment is closed by the next alternative of the same call", scn, seq)
			}
		}
		if !owed[6] {
			t.Errorf("%s s6 owes no effect: the path's drawn calls are its segment's", scn)
		}
	}
}

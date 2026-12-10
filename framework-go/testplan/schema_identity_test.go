package testplan

import (
	"strings"
	"testing"
)

// TestFormSchema_DefIdentityIsKept (RUN-047 F5): a parameter whose inline schema equals a $def's once its
// annotations are stripped is not that $def. todosAccess's owner ({"type":"string","minLength":1}) is
// structurally TodoId, but its hole's schema is not named TodoId, and no RecordTodo result (a TodoId) is
// offered as a ref for it; TodoId's own holes keep their name.
func TestFormSchema_DefIdentityIsKept(t *testing.T) {
	for name, p := range mintedSubjects(t) {
		t.Run(name, func(t *testing.T) {
			f := formOf(t, p, todosKey)
			mints := map[string]bool{} // "<scenario> s<seq>" of every RecordTodo step
			for _, s := range stepsOn(f, "RecordTodo") {
				mints[s.sf.ID+" "+refTargetHead(s.st.Seq)] = true
			}
			owners, ids := 0, 0
			for _, sf := range f.Scenarios {
				for _, h := range scenarioInputHoles(sf) {
					switch lastSegment(h.ID) {
					case "owner":
						owners++
						if h.Schema == "TodoId" {
							t.Errorf("%s: the owner's schema is named TodoId", h.ID)
						}
						for _, id := range h.RefTargets {
							head, _, _ := strings.Cut(string(id), ".")
							if mints[sf.ID+" "+head] {
								t.Errorf("%s: offers %s, RecordTodo's TodoId, as an owner", h.ID, id)
							}
						}
					case "todoId":
						ids++
						if h.Schema != "TodoId" {
							t.Errorf("%s: a TodoId parameter's schema is %s, want TodoId", h.ID, h.Schema)
						}
					}
				}
			}
			if owners == 0 {
				t.Fatal("no owner input: vacuous")
			}
			if ids == 0 && name == "halts/run047.json" { // the kit has no op taking a TodoId
				t.Fatal("no todoId input: the TodoId name is never shown kept")
			}
		})
	}
}

// refTargetHead is a step result's target head, s<seq>.
func refTargetHead(seq int) string {
	id := refTargetID(StepResult{Seq: seq}, nil)
	head, _, _ := strings.Cut(string(id), ".")
	return head
}

// scenarioInputHoles is every input hole of a scenario: its steps' inputs and, recursively, the input
// holes of every option of its effect holes.
func scenarioInputHoles(sf ScenarioForm) []Hole {
	var out []Hole
	var walk func(hs []Hole)
	walk = func(hs []Hole) {
		for _, h := range hs {
			if h.Kind == HoleKindInput {
				out = append(out, h)
			}
			for _, o := range h.Options {
				walk(o.Holes)
			}
		}
	}
	for _, st := range sf.Steps {
		walk(st.Inputs)
		if st.Effect != nil {
			walk([]Hole{*st.Effect})
		}
	}
	walk(sf.Pre)
	return out
}

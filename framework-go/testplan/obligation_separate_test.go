package testplan

import (
	"slices"
	"testing"
)

// Separate binds only a subject that can affect the separating decision (SPEC §5.11: the step "whose
// answer the decision read"). todomvc's add-a-todo parts at n3 "Title acceptable?", which ListManager
// decides on JudgeTitle's answer: listRulingEngine (the decider's last call before n3 goes into it) and
// listManager (the decider) are bound by add-a-todo-P1/P2, accessGrantingEngine (asked earlier, whose
// answer is the same on both branches) is not. The todoApi Client is upstream of the decider.
func TestSeparate_BindsOnlyWhoAffectsTheDecision(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	separates := func(contract, a, b string) bool {
		t.Helper()
		obs, err := Obligations(p, contract)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(obs, func(o Obligation) bool {
			s, ok := o.(Separate)
			return ok && s.A == a && s.B == b
		})
	}
	for _, c := range []struct {
		contract, a, b string
		want           bool
	}{
		{"listRulingEngine", "add-a-todo-P1", "add-a-todo-P2", true},
		{"listManager", "add-a-todo-P1", "add-a-todo-P2", true},
		{"accessGrantingEngine", "add-a-todo-P1", "add-a-todo-P2", false},
		{"accessGrantingEngine", "reword-a-todo-P2", "reword-a-todo-P3", false},
		{"accessGrantingEngine", "toggle-all-todos-P1", "toggle-all-todos-P2", false},
		{"messageBus", "toggle-all-todos-P1", "toggle-all-todos-P2", false},
	} {
		if got := separates(c.contract, c.a, c.b); got != c.want {
			t.Errorf("%s bound by Separate(%s, %s) = %v, want %v", c.contract, c.a, c.b, got, c.want)
		}
	}
	// The Client upstream of the decider is bound wherever its projection carries the pair.
	obs, err := Obligations(p, "todoMcpServer")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(obs, func(o Obligation) bool { _, ok := o.(Separate); return ok }) {
		t.Error("todoMcpServer (upstream of ListManager's decisions) is bound by no Separate")
	}
}

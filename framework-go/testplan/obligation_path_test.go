package testplan

import (
	"slices"
	"testing"
)

// An effect is owed per path (observesEffect): todomvc's ListManager.AddTodo writes on the branch that
// keeps the todo (add-a-todo-P1: JudgeTitle, then RecordTodo and Publish) and writes nothing on the
// branch that refuses a blank title (add-a-todo-P2: JudgeTitle only). The op is a Writes op on both, but
// only the writing branch owes an ObserveEffect, so only it has an effect hole.
func TestObligations_EffectOwedPerPath(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	obs, err := Obligations(p, "listManager")
	if err != nil {
		t.Fatal(err)
	}
	owes := func(scn string) bool {
		return slices.ContainsFunc(obs, func(o Obligation) bool {
			e, ok := o.(ObserveEffect)
			return ok && e.At == StepRef{Scenario: scn, Seq: 1}
		})
	}
	if a, _ := AccessOf(p, "listManager", "AddTodo"); !isWrites(a) {
		t.Fatalf("AddTodo is %T, want Writes", a)
	}
	if !owes("add-a-todo-P1") {
		t.Error("add-a-todo-P1 (the todo is kept) owes no ObserveEffect")
	}
	if owes("add-a-todo-P2") {
		t.Error("add-a-todo-P2 (a blank title, nothing kept) owes an ObserveEffect")
	}
	seen := 0
	for _, sf := range formOf(t, p, "listManager").Scenarios {
		switch sf.ID {
		case "add-a-todo-P1":
			seen++
			if sf.Steps[0].Effect == nil {
				t.Error("add-a-todo-P1 s1 has no effect hole")
			}
		case "add-a-todo-P2":
			seen++
			if sf.Steps[0].Effect != nil {
				t.Errorf("add-a-todo-P2 s1 has an effect hole %s", sf.Steps[0].Effect.ID)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("the form has %d of add-a-todo-P1/P2", seen)
	}
}

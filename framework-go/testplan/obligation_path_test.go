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

// One call label naming several ops ("AddTodo / RewordTodo / … / ClearCompleted", Calls "…/n2/0.0" to
// "…/n2/0.5") is one segment: work-the-list-P3 draws the label's ops side by side and the access decision
// after the last, which refuses, so every op of the label writes nothing there and none owes an effect,
// in ListManager's plan or in an acceptance variant of the path (its "@client" stripped). A read step of
// a variant still owes one (resume-the-list-P1@todoApi s1, ListOpenList).
func TestObligations_RefusedLabelOwesNoEffect(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	effects := func(key, scn string) (n, steps int) {
		for _, sf := range formOf(t, p, key).Scenarios {
			if sf.ID != scn {
				continue
			}
			for _, st := range sf.Steps {
				if st.Effect != nil {
					n++
				}
			}
			return n, len(sf.Steps)
		}
		t.Fatalf("%s has no scenario %s", key, scn)
		return 0, 0
	}
	if n, steps := effects("listManager", "work-the-list-P3"); n != 0 || steps == 0 {
		t.Errorf("listManager work-the-list-P3: %d of %d steps owe an effect, want none", n, steps)
	}
	for _, v := range []string{"work-the-list-P3@todoWebApp", "work-the-list-P3@todoApi"} {
		if n, steps := effects(AcceptanceKey, v); n != 0 || steps != 6 {
			t.Errorf("%s: %d of %d steps owe an effect, want none of 6", v, n, steps)
		}
	}
	if n, _ := effects(AcceptanceKey, "resume-the-list-P1@todoApi"); n == 0 {
		t.Error("resume-the-list-P1@todoApi (a read told elsewhere) owes no effect")
	}
}

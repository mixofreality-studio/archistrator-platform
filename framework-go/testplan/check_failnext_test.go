package testplan

import (
	"encoding/json"
	"testing"
)

// A FailNext names a code of the callee's error model (methodcheck.ErrorCodes): todomvc's todoListAccess
// declares AccessError {TodoNotFound, InvalidRequest, StoreUnavailable}, so StoreUnavailable is a code a
// listManager scenario may arrange and Refused (ListManager's own) is not.
func TestCheck_FailNextCodeIsTheCalleesErrorModel(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	w, err := Witness(p, "listManager")
	if err != nil {
		t.Fatal(err)
	}
	const scn = "add-a-todo-P1"
	check := func(code string) []Finding {
		t.Helper()
		w.Holes[EnvHole(scn)] = Env{Steps: []EnvStep{FailNext{Component: "todo-list-access", Op: "RecordTodo", Code: code}}}
		raw, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		return withCode(Check(p, "listManager", raw, CheckOptions{}), CodeValueFailsCode)
	}
	if fs := check("StoreUnavailable"); len(fs) != 0 {
		t.Errorf("StoreUnavailable (AccessError's) refused: %s", renderFindings(fs))
	}
	fs := check("Refused")
	if len(fs) != 1 || fs[0].At() != (HoleLocus{Hole: EnvHole(scn)}) {
		t.Fatalf("Refused (not AccessError's) = %s, want one VALUE/fails-code at the env hole", renderFindings(fs))
	}
	assertMessage(t, fs[0], "Refused", "StoreUnavailable")
}

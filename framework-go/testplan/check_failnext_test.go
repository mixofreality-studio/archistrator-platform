package testplan

import (
	"encoding/json"
	"slices"
	"testing"

	projectmodel "github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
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
	check := func(code string, every bool) []Finding {
		t.Helper()
		w.Holes[EnvHole(scn)] = Env{Steps: []EnvStep{FailNext{Component: "todo-list-access", Op: "RecordTodo", Code: code, Every: every}}}
		raw, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		return withCode(Check(p, "listManager", raw, CheckOptions{}), CodeValueFailsCode)
	}
	for _, every := range []bool{false, true} { // a sticky fault is held to the same codes
		if fs := check("StoreUnavailable", every); len(fs) != 0 {
			t.Errorf("every=%v: StoreUnavailable (AccessError's) refused: %s", every, renderFindings(fs))
		}
		fs := check("Refused", every)
		if len(fs) != 1 || fs[0].At() != (HoleLocus{Hole: EnvHole(scn)}) {
			t.Fatalf("every=%v: Refused (not AccessError's) = %s, want one VALUE/fails-code at the env hole", every, renderFindings(fs))
		}
		assertMessage(t, fs[0], "Refused", "StoreUnavailable")
	}
}

// The codes a FailNext may name are the callee's layer's (methodcheck.LayerErrorKinds) unless its
// contract points at an error model: a ResourceAccess fails with resourceaccess kinds (Conflict, never
// the Manager kind Unauthorized), a Manager with errorcode kinds, and an Engine, which has no fault
// seam, with none.
func TestFailNextCodes_ByLayer(t *testing.T) {
	op := methodcheck.ContractInterface{Operations: []methodcheck.ContractOperation{{Name: "Open", Error: true}}}
	d := newDesign(methodcheck.Project{ServiceContracts: map[string]methodcheck.ServiceContract{
		"store":  {Component: "store", Layer: "ResourceAccess", Interface: op},
		"flow":   {Component: "flow", Layer: "Manager", Interface: op},
		"ruling": {Component: "ruling", Layer: "Engine", Interface: op},
		"modeled": {Component: "modeled", Layer: "ResourceAccess", Interface: op, ErrorModel: &projectmodel.ErrorModel{Def: "StoreError", Discriminator: "kind"},
			Defs: map[string]json.RawMessage{"StoreError": json.RawMessage(`{"properties":{"kind":{"enum":["Taken","Gone"]}}}`)}},
	}})
	if codes := failNextCodes(d, "store"); !slices.Contains(codes, "Conflict") || slices.Contains(codes, "Unauthorized") {
		t.Errorf("ResourceAccess codes = %v", codes)
	}
	if codes := failNextCodes(d, "flow"); !slices.Contains(codes, "Unauthorized") || slices.Contains(codes, "Conflict") {
		t.Errorf("Manager codes = %v", codes)
	}
	if codes := failNextCodes(d, "ruling"); len(codes) != 0 {
		t.Errorf("Engine codes = %v, want none: an Engine has no fault seam", codes)
	}
	if codes := failNextCodes(d, "modeled"); !slices.Equal(codes, []string{"Gone", "Taken"}) {
		t.Errorf("modeled codes = %v, want its error model's", codes)
	}
}

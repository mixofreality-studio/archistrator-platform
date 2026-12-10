package testplan

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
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

// A step's or a probe's Fails names a code of its callee's error model, or a kind of the callee's
// layer: listManager declares ListError {InvalidRequest, Refused, TodoNotFound, Unavailable} and maps
// Refused to the Manager kind Unauthorized (errorKinds), so Refused and Unauthorized are codes its call
// fails with, and a code of neither is refused with the legal codes as its remedy. A machine Client
// answers with the codes of the Managers it fronts: todoApi's Fails{Refused} is listManager's.
func TestCheck_FailsCodeIsTheCalleesErrorModel(t *testing.T) {
	p := todomvc(t)
	const scn = "work-the-list-P3"
	for _, key := range []string{"listManager", "todoApi", "todoMcpServer"} {
		t.Run(key, func(t *testing.T) {
			r := witnessOf(t, p, key)
			h := ExpectHole(scn, 1)
			check := func(code string) []Finding {
				t.Helper()
				r.Holes[h] = Fails{Code: code}
				return withCode(checkRecord(t, p, key, r, CheckOptions{}), CodeValueFailsCode)
			}
			for _, legal := range []string{"Refused", "Unauthorized", "TodoNotFound"} {
				if fs := check(legal); len(fs) != 0 {
					t.Errorf("Fails{%s} refused: %s", legal, renderFindings(fs))
				}
			}
			f := onlyFinding(t, check("TotallyBogusCode"), CodeValueFailsCode, h)
			assertMessage(t, f, "TotallyBogusCode", "Refused", "Unauthorized")
		})
	}
}

// A Fails code is matched at runtime as a case-sensitive substring of the error text (or the kind's
// name), never normalised, so Check admits exactly a declared spelling: "refused", "todo not found" and
// "Not Found" are no code any call answers with. A kind's wire spelling ("forbidden", "not_found")
// reaches only the REST dialect, whose match also reads the wire code: admitted on todoApi (REST),
// refused on listManager (a Go call) and todoMcpServer (MCP text). The remedy names the exact spellings.
func TestCheck_FailsCodeIsExactAsRuntimeMatchesIt(t *testing.T) {
	p := todomvc(t)
	const scn = "work-the-list-P3"
	for key, wireOK := range map[string]bool{"listManager": false, "todoMcpServer": false, "todoApi": true} {
		t.Run(key, func(t *testing.T) {
			r := witnessOf(t, p, key)
			h := ExpectHole(scn, 1)
			check := func(code string) []Finding {
				t.Helper()
				r.Holes[h] = Fails{Code: code}
				return withCode(checkRecord(t, p, key, r, CheckOptions{}), CodeValueFailsCode)
			}
			for _, bad := range []string{"refused", "todo not found", "Not Found", "contract misuse"} {
				f := onlyFinding(t, check(bad), CodeValueFailsCode, h)
				assertMessage(t, f, bad, "Refused")
			}
			for _, wire := range []string{"forbidden", "not_found", "contract_misuse"} {
				fs := check(wire)
				if wireOK && len(fs) != 0 {
					t.Errorf("Fails{%s} (a wire code the REST match reads) refused on a REST client: %s", wire, renderFindings(fs))
				}
				if !wireOK && len(fs) != 1 {
					t.Errorf("Fails{%s} (a wire code only REST answers with) = %s, want one VALUE/fails-code", wire, renderFindings(fs))
				}
			}
		})
	}
}

// A probe's Fails is held to the probed op's error model the same way: todoListAccess's reads fail
// with its AccessError codes or a ResourceAccess kind, never a code of neither.
func TestCheck_ProbeFailsCodeIsTheProbedOpsErrorModel(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, "todoListAccess")
	var at HoleID
	var probe Choose
	for _, id := range slices.Sorted(maps.Keys(r.Holes)) {
		if c, ok := r.Holes[id].(Choose); ok && strings.HasSuffix(string(id), "/effect") && c.Holes[id.expect()] != nil {
			at, probe = id, c
			break
		}
	}
	if at == "" {
		t.Fatal("the witness has no effect probe with an expect")
	}
	check := func(code string) []Finding {
		t.Helper()
		holes := maps.Clone(probe.Holes)
		holes[at.expect()] = Fails{Code: code}
		r.Holes[at] = Choose{Option: probe.Option, Holes: holes}
		return withCode(checkRecord(t, p, "todoListAccess", r, CheckOptions{}), CodeValueFailsCode)
	}
	if fs := check("TodoNotFound"); len(fs) != 0 {
		t.Errorf("Fails{TodoNotFound} on the probe refused: %s", renderFindings(fs))
	}
	if fs := check("NotFound"); len(fs) != 0 {
		t.Errorf("Fails{NotFound} (a ResourceAccess kind) on the probe refused: %s", renderFindings(fs))
	}
	fs := check("TotallyBogusCode")
	if len(fs) != 1 {
		t.Fatalf("Fails{TotallyBogusCode} on probe %s = %s, want one VALUE/fails-code", at, renderFindings(fs))
	}
	assertMessage(t, fs[0], "TotallyBogusCode", "TodoNotFound")
}

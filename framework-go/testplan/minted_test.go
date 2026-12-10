package testplan

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// RUN-047's shape: a create op whose result is the bare id it mints (todosAccess.RecordTodo → TodoId,
// a string Def no parameter takes). The id cannot be known before the call, so no Returns can state it.

const (
	mintedKit = "ra_minted_scalar_id.json"
	todosKey  = "todosAccess"
)

// mintedSubjects are RUN-047's halt fixture and the gate-1 kit built from its todosAccess contract.
func mintedSubjects(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	return map[string]methodcheck.Project{"halts/run047.json": loadHalt(t, "run047.json"), mintedKit: loadKit(t, mintedKit)}
}

// stepOn is one step of a form, with its scenario.
type stepOn struct {
	sf ScenarioForm
	st StepForm
}

// stepsOn is every step of the form on op.
func stepsOn(f PlanForm, op string) []stepOn {
	var out []stepOn
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			if st.Op == op {
				out = append(out, stepOn{sf, st})
			}
		}
	}
	return out
}

// catalogExpect is the expect hole of the form's setup catalog option id.
func catalogExpect(t *testing.T, f PlanForm, id OptionID) Hole {
	t.Helper()
	i := slices.IndexFunc(f.Catalog, func(o Option) bool { return o.ID == id })
	if i < 0 {
		t.Fatalf("no catalog option %s", id)
	}
	h, ok := optionExpect(f.Catalog[i])
	if !ok {
		t.Fatalf("catalog option %s has no expect", id)
	}
	return h
}

// TestMinted_WholeResultExpect: a step on an op that mints its whole result states it as succeeds (or
// fails), never returns, and the hole names the minted part; an op whose result it does not mint keeps
// returns, and the setup catalog's call of the minting op is succeeds alone.
func TestMinted_WholeResultExpect(t *testing.T) {
	for name, p := range mintedSubjects(t) {
		t.Run(name, func(t *testing.T) {
			f := formOf(t, p, todosKey)
			steps := stepsOn(f, "RecordTodo")
			if len(steps) == 0 {
				t.Fatal("no step on RecordTodo: vacuous")
			}
			for _, s := range steps {
				h := s.st.Expect
				if want := []FillKind{FillFails, FillSucceeds}; !slices.Equal(h.Accepts, want) {
					t.Errorf("%s accepts %v, want %v", h.ID, h.Accepts, want)
				}
				if want := []string{"result"}; !slices.Equal(h.Minted, want) {
					t.Errorf("%s minted %v, want %v", h.ID, h.Minted, want)
				}
			}
			for _, op := range []string{"RetrieveList", "RetrieveItemsLeft", "StampListRevision"} {
				for _, s := range stepsOn(f, op) {
					h := s.st.Expect
					if len(h.Minted) != 0 || !slices.Contains(h.Accepts, FillReturns) || slices.Contains(h.Accepts, FillSucceeds) {
						t.Errorf("%s (%s) accepts %v minted %v, want returns and nothing minted", h.ID, op, h.Accepts, h.Minted)
					}
				}
			}
			h := catalogExpect(t, f, setupOption("todos-access", "RecordTodo"))
			if !slices.Equal(h.Accepts, []FillKind{FillSucceeds}) || !slices.Equal(h.Minted, []string{"result"}) {
				t.Errorf("setup RecordTodo expect accepts %v minted %v, want [succeeds] and [result]", h.Accepts, h.Minted)
			}
		})
	}
}

// TestMinted_WitnessStatesNoMintedValue: the witness never writes a Returns that states a minted part (gate 1
// is honest), writes succeeds where the whole result is minted, and passes Check.
func TestMinted_WitnessStatesNoMintedValue(t *testing.T) {
	for name, p := range mintedSubjects(t) {
		t.Run(name, func(t *testing.T) {
			r := witnessOf(t, p, todosKey)
			f := formOf(t, p, todosKey)
			succeeds := 0
			for _, s := range stepsOn(f, "RecordTodo") {
				fill := r.Holes[s.st.Expect.ID]
				if _, ok := fill.(Succeeds); ok {
					succeeds++
				} else if _, ok := fill.(Fails); !ok {
					t.Errorf("%s: witness %+v, want succeeds or fails", s.st.Expect.ID, fill)
				}
			}
			if succeeds == 0 {
				t.Error("the witness states no RecordTodo step as succeeds")
			}
			if fs := checkRecord(t, p, todosKey, r, CheckOptions{}); len(fs) != 0 {
				t.Errorf("witness findings = %s, want none", renderFindings(fs))
			}
		})
	}
}

// TestMinted_CheckRefusesALiteralId: a Returns that states a minted id (the whole result, or a minted part of
// it) is a plan-owned VALUE/minted finding whose remedy says succeeds and ref; a Returns that leaves the
// minted part out passes.
func TestMinted_CheckRefusesALiteralId(t *testing.T) {
	p := loadHalt(t, "run047.json")
	r := witnessOf(t, p, todosKey)
	steps := stepsOn(formOf(t, p, todosKey), "RecordTodo")
	if len(steps) == 0 {
		t.Fatal("no step on RecordTodo")
	}
	hole := steps[0].st.Expect.ID
	r.Holes[hole] = returnsOf(`"todo-1"`)
	f := onlyFinding(t, checkRecord(t, p, todosKey, r, CheckOptions{}), CodeValueMinted, hole)
	fix, ok := f.Remedies()[0].(FillHole)
	if !ok || !strings.Contains(fix.Constraint, "succeeds") || !strings.Contains(fix.Constraint, "ref") {
		t.Errorf("remedy %+v, want a FillHole saying succeeds and ref", f.Remedies()[0])
	}
	assertRemedyCloses(t, p, todosKey, r, f)

	// A minted member of a result: the kit's RecordTodo answering the whole Todo {id, wording, done}.
	q := withRecordTodoResult(t, loadKit(t, mintedKit), `{"$ref": "#/$defs/Todo"}`)
	qs := stepsOn(formOf(t, q, todosKey), "RecordTodo")
	if len(qs) == 0 {
		t.Fatal("no step on RecordTodo")
	}
	h := qs[0].st.Expect
	if want := []string{"result.id"}; !slices.Equal(h.Minted, want) || !slices.Contains(h.Accepts, FillReturns) || slices.Contains(h.Accepts, FillSucceeds) {
		t.Fatalf("%s accepts %v minted %v, want returns and %v", h.ID, h.Accepts, h.Minted, want)
	}
	w := witnessOf(t, q, todosKey)
	ret, ok := w.Holes[h.ID].(Returns)
	if !ok || strings.Contains(string(ret.Value), `"id"`) {
		t.Errorf("the witness answers %s with %+v, want a Returns without the minted id", h.ID, w.Holes[h.ID])
	}
	if fs := checkRecord(t, q, todosKey, w, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("witness findings = %s, want none", renderFindings(fs))
	}
	w.Holes[h.ID] = returnsOf(`{"id":"todo-1","wording":"milk"}`)
	f = onlyFinding(t, checkRecord(t, q, todosKey, w, CheckOptions{}), CodeValueMinted, h.ID)
	if fix, ok := f.Remedies()[0].(FillHole); !ok || !strings.Contains(fix.Constraint, "leaves out result.id") {
		t.Errorf("remedy %+v, want a FillHole naming the part to leave out", f.Remedies()[0])
	}
	assertRemedyCloses(t, q, todosKey, w, f)
}

// assertRemedyCloses: applying f's plan remedy to r (gate 2's mechanical application) leaves no finding.
func assertRemedyCloses(t *testing.T, p methodcheck.Project, key string, r TestPlanRecord, f Finding) {
	t.Helper()
	rem, ok := f.Remedies()[0].(PlanRemedy)
	if !ok {
		t.Fatalf("remedy %T is no plan remedy", f.Remedies()[0])
	}
	fixed, err := ApplyPlanRemedy(formOf(t, p, key), r, rem)
	if err != nil {
		t.Fatalf("ApplyPlanRemedy: %v", err)
	}
	if fs := checkRecord(t, p, key, fixed, CheckOptions{}); len(fs) != 0 {
		t.Errorf("after the remedy: %s, want none", renderFindings(fs))
	}
}

// withRecordTodoResult is p with todosAccess.RecordTodo answering result instead; p is not mutated.
func withRecordTodoResult(t *testing.T, p methodcheck.Project, result string) methodcheck.Project {
	t.Helper()
	sc := p.ServiceContracts[todosKey]
	ops := slices.Clone(sc.Interface.Operations)
	i := slices.IndexFunc(ops, func(o methodcheck.ContractOperation) bool { return o.Name == "RecordTodo" })
	if i < 0 {
		t.Fatal("no RecordTodo")
	}
	ops[i].Result = json.RawMessage(result)
	sc.Interface.Operations = ops
	contracts := maps.Clone(p.ServiceContracts)
	contracts[todosKey] = sc
	p.ServiceContracts = contracts
	return p
}

// TestMinted_SucceedsIsKilledByItsProbe: a succeeds step on a minting op is killed by its effect probe (k3),
// so DISC holds without a Returns.
func TestMinted_SucceedsIsKilledByItsProbe(t *testing.T) {
	for name, p := range mintedSubjects(t) {
		t.Run(name, func(t *testing.T) {
			r := witnessOf(t, p, todosKey)
			verdicts, err := KillVerdicts(p, todosKey, r)
			if err != nil {
				t.Fatal(err)
			}
			if !verdicts["RecordTodo"] {
				t.Errorf("RecordTodo is not killed: %v", verdicts)
			}
		})
	}
}

// TestMinted_IdentityIsABareString: only a bare (possibly nullable) string Def is an identity a call can
// mint; an enum, a const, a number (a version a design states by rule), an object or a branch is not.
func TestMinted_IdentityIsABareString(t *testing.T) {
	defs := map[string]json.RawMessage{
		"TodoId":   json.RawMessage(`{"type":"string","minLength":1}`),
		"MaybeId":  json.RawMessage(`{"type":["string","null"]}`),
		"Alias":    json.RawMessage(`{"$ref":"#/$defs/TodoId"}`),
		"Version":  json.RawMessage(`{"type":"integer","minimum":1}`),
		"Status":   json.RawMessage(`{"type":"string","enum":["open","done"]}`),
		"Fixed":    json.RawMessage(`{"type":"string","const":"x"}`),
		"Todo":     json.RawMessage(`{"type":"object","properties":{"id":{"$ref":"#/$defs/TodoId"}}}`),
		"OneOfIds": json.RawMessage(`{"oneOf":[{"type":"string"},{"type":"integer"}]}`),
	}
	want := map[Def]bool{"TodoId": true, "MaybeId": true, "Alias": true, "Version": false, "Status": false, "Fixed": false, "Todo": false, "OneOfIds": false}
	for d, w := range want {
		if got := identityDef(defs, d); got != w {
			t.Errorf("identityDef(%s) = %v, want %v", d, got, w)
		}
	}
}

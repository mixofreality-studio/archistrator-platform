package validate_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/validate"
)

// The plan families (∀) from S6: Run checks every recorded plan with testplan.Check, and PlanWriteGate the
// written one, each with Options.Tier1 (phase 7) bound to the document judged.

// zeroRefusal is the kit the plan tests record fills in: a Manager and an Engine, each with a witness.
const zeroRefusal = "engine_zero_refusal.json"

// witnessFill is contract key's witness over raw's design, on the wire.
func witnessFill(t *testing.T, raw []byte, key string) testplan.TestPlanRecord {
	t.Helper()
	p, _, err := methodcheck.DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	w, err := testplan.Witness(p, key)
	if err != nil {
		t.Fatalf("%s: Witness: %v", key, err)
	}
	return w
}

func wire(t *testing.T, r testplan.TestPlanRecord) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// withWitnesses is raw with the witness of each key recorded as its plan.
func withWitnesses(t *testing.T, raw []byte, keys ...string) []byte {
	t.Helper()
	out := raw
	for _, key := range keys {
		out = withTestPlan(t, out, key, wire(t, witnessFill(t, raw, key)))
	}
	return out
}

// tier1Spy is a Tier1 hook that records what it was bound to and called with, and answers every plan
// with one phase-7 finding naming it.
type tier1Spy struct {
	bound []string // the documents it was bound to
	calls []string // "<form contract>/<fill contract>" per call
}

func (s *tier1Spy) hook(raw []byte) func(testplan.PlanForm, testplan.TestPlanRecord) []testplan.Finding {
	s.bound = append(s.bound, string(raw))
	return func(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding {
		s.calls = append(s.calls, f.Contract+"/"+r.Contract)
		return []testplan.Finding{testplan.EmitFinding(testplan.RecordHole, "spy: "+f.Contract)}
	}
}

// TestPlanWriteGate_ChecksThePlanWithTier1: the written plan is judged by testplan.Check, phase 7
// included: Tier1 is bound to the document under judgment, runs on the clean fill and its findings are
// the plan's, located by their hole; no other plan is checked, and no design finding is reported.
func TestPlanWriteGate_ChecksThePlanWithTier1(t *testing.T) {
	raw := withWitnesses(t, readKit(t, zeroRefusal), "policyEngine", "accessManager")
	var spy tier1Spy
	r, err := validate.PlanWriteGate(raw, "policyEngine", validate.Options{Tier1: spy.hook})
	if err != nil {
		t.Fatal(err)
	}
	if len(spy.bound) != 1 || spy.bound[0] != string(raw) {
		t.Fatalf("Tier1 bound to %d document(s), want once to the judged document", len(spy.bound))
	}
	if !slices.Equal(spy.calls, []string{"policyEngine/policyEngine"}) {
		t.Fatalf("Tier1 calls %v, want the written plan's only", spy.calls)
	}
	want := map[string][]testplan.Finding{"policyEngine": {testplan.EmitFinding(testplan.RecordHole, "spy: policyEngine")}}
	if !reflect.DeepEqual(r.Plans, want) {
		t.Fatalf("Plans = %#v, want the Tier1 finding of policyEngine", r.Plans)
	}
	if len(r.Plan) != 0 {
		t.Errorf("Plan = %s, want no design finding", render(r.Plan))
	}
	// Without the hook the clean witness has no finding at all.
	r, err = validate.PlanWriteGate(raw, "policyEngine", validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if fs := r.Plans["policyEngine"]; len(fs) != 0 {
		t.Errorf("Plans[policyEngine] without Tier1 = %s, want none", render(fs))
	}
}

// TestPlanWriteGate_RefusesWhatCheckRefuses: a fill the earlier phases refuse is refused at its hole, and
// phase 7 does not run.
func TestPlanWriteGate_RefusesWhatCheckRefuses(t *testing.T) {
	base := readKit(t, zeroRefusal)
	w := witnessFill(t, base, "policyEngine")
	var gone testplan.HoleID
	for h := range w.Holes {
		if strings.HasSuffix(string(h), "/expect") {
			gone = h
			break
		}
	}
	delete(w.Holes, gone)
	var spy tier1Spy
	r, err := validate.PlanWriteGate(withTestPlan(t, base, "policyEngine", wire(t, w)), "policyEngine", validate.Options{Tier1: spy.hook})
	if err != nil {
		t.Fatal(err)
	}
	fs := r.Plans["policyEngine"]
	if len(spy.calls) != 0 {
		t.Errorf("Tier1 ran on a fill phases 1–6 refuse")
	}
	if !slices.ContainsFunc(fs, func(f testplan.Finding) bool { return f.At() == testplan.HoleLocus{Hole: gone} }) {
		t.Fatalf("Plans[policyEngine] = %s, want a finding at the missing %s", render(fs), gone)
	}
}

// TestPlanWriteGate_JudgesAPlanThatDoesNotDecode: a recorded plan that is no fill loads (the document
// holds it) and is refused by Check's decode phase, at its hole, not as an unloadable document.
func TestPlanWriteGate_JudgesAPlanThatDoesNotDecode(t *testing.T) {
	raw := withTestPlan(t, readKit(t, filepath.Join("halts", "run044.json")), "todoListAccess",
		`{"component": "todoListAccess", "principals": {}, "bindings": [], "hook": "x"}`)
	r, err := validate.PlanWriteGate(raw, "todoListAccess", validate.Options{})
	if errors.Is(err, validate.ErrUnloadable) || err != nil {
		t.Fatalf("PlanWriteGate = %v, want the plan judged", err)
	}
	if fs := withCode(r.Plans["todoListAccess"], testplan.CodeValueShape); len(fs) == 0 {
		t.Fatalf("Plans[todoListAccess] = %s, want VALUE/shape", render(r.Plans["todoListAccess"]))
	}
}

// TestRun_ChecksEveryRecordedPlan: the whole-document gate checks every recorded plan, each with Tier1
// bound once to the document, and flattens each plan's findings located in that plan.
func TestRun_ChecksEveryRecordedPlan(t *testing.T) {
	raw := withWitnesses(t, readKit(t, zeroRefusal), "policyEngine", "accessManager")
	var spy tier1Spy
	o := validate.Options{Tier1: spy.hook}
	r, err := validate.Run(raw, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(spy.bound) != 1 || spy.bound[0] != string(raw) {
		t.Fatalf("Tier1 bound to %d document(s), want once to the judged document", len(spy.bound))
	}
	if !slices.Equal(spy.calls, []string{"accessManager/accessManager", "policyEngine/policyEngine"}) {
		t.Fatalf("Tier1 calls %v, want every recorded plan in key order", spy.calls)
	}
	if len(r.Plans) != 2 || len(r.Plans["accessManager"]) != 1 || len(r.Plans["policyEngine"]) != 1 {
		t.Fatalf("Plans = %#v, want one Tier1 finding per plan", r.Plans)
	}
	fs, err := validate.ProjectJSON(raw, o)
	if err != nil {
		t.Fatal(err)
	}
	var located []string
	for _, f := range fs {
		if f.RuleID == "VALUE" && f.Location != nil {
			located = append(located, f.Location.Section+" | "+f.Message)
		}
	}
	want := []string{
		"phaseArtifacts.testPlan.accessManager hole record | VALUE/emit: spy: accessManager",
		"phaseArtifacts.testPlan.policyEngine hole record | VALUE/emit: spy: policyEngine",
	}
	if !slices.Equal(located, want) {
		t.Fatalf("flattened plan findings %q, want %q", located, want)
	}
	if len(fs) != len(r.Method)+len(r.Plan)+2 {
		t.Errorf("ProjectJSON has %d findings, Run %d + %d + 2", len(fs), len(r.Method), len(r.Plan))
	}
}

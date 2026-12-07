package validate_test

import (
	"encoding/json"
	"errors"
	"maps"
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

// withAcceptancePlan is raw with plan recorded as phaseArtifacts.acceptancePlan.
func withAcceptancePlan(t *testing.T, raw []byte, plan string) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal([]byte(plan), &v); err != nil {
		t.Fatal(err)
	}
	doc["phaseArtifacts"].(map[string]any)["acceptancePlan"] = v
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPlanWriteGate_JudgesTheAcceptancePlan: the acceptance plan is held to the same write gate, reached
// through testplan.Form under testplan.AcceptanceKey: Check phases 1–7 with Tier1 injected, its findings
// under Plans["acceptance"], located in phaseArtifacts.acceptancePlan by the whole-document gate. Its
// PlanLiterals resolve against the recorded contract plans that are fills.
func TestPlanWriteGate_JudgesTheAcceptancePlan(t *testing.T) {
	const acc = testplan.AcceptanceKey
	base := equivalenceFixtures(t)["todomvc"]
	w := witnessFill(t, base, acc)
	raw := withAcceptancePlan(t, base, wire(t, w))

	var spy tier1Spy
	r, err := validate.PlanWriteGate(raw, acc, validate.Options{Tier1: spy.hook})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(spy.calls, []string{acc + "/" + acc}) {
		t.Fatalf("Tier1 calls %v, want the acceptance plan's only", spy.calls)
	}
	// The platform warns of the todomvc variants through the MCP App it cannot host yet; the warning does
	// not stop phase 7.
	if hostless := withCode(r.Plans[acc], testplan.CodeObsNoHost); len(hostless) != 1 {
		t.Fatalf("Plans = %s, want the platform's OBS/no-host warning", render(r.Plans[acc]))
	}
	r.Plans[acc] = withoutCode(r.Plans[acc], testplan.CodeObsNoHost)
	want := map[string][]testplan.Finding{acc: {testplan.EmitFinding(testplan.RecordHole, "spy: "+acc)}}
	if !reflect.DeepEqual(r.Plans, want) {
		t.Fatalf("Plans = %#v, want the Tier1 finding of the acceptance plan", r.Plans)
	}
	if r, err = validate.PlanWriteGate(raw, acc, validate.Options{}); err != nil || len(withoutCode(r.Plans[acc], testplan.CodeObsNoHost)) != 0 {
		t.Fatalf("the acceptance witness without Tier1: Plans = %s, err %v, want none", render(r.Plans[acc]), err)
	}

	// A PlanLiteral resolves against the recorded todoApi plan, when it is a fill: over a todoApi record
	// that is none (the fixture's own plan is a fill), it does not.
	in := testplan.InputHole("work-the-list-P1@todoApi", 1, "wording")
	w.Holes[in] = testplan.Ref{Target: "plan:todoApi:work-the-list-P1/s1/in/wording.result"}
	literal := withTestPlan(t, withAcceptancePlan(t, raw, wire(t, w)), "todoApi", `{"contract":"todoApi"}`)
	r, err = validate.PlanWriteGate(literal, acc, validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if fs := withCode(r.Plans[acc], testplan.CodeValueRefTarget); len(fs) != 1 || fs[0].At() != (testplan.HoleLocus{Hole: in}) {
		t.Fatalf("todoApi's recorded plan is no fill: Plans = %s, want one VALUE/ref-target at %s", render(r.Plans[acc]), in)
	}
	resolved := withTestPlan(t, literal, "todoApi", wire(t, witnessFill(t, base, "todoApi")))
	if r, err = validate.PlanWriteGate(resolved, acc, validate.Options{}); err != nil || len(withoutCode(r.Plans[acc], testplan.CodeObsNoHost)) != 0 {
		t.Fatalf("todoApi's plan recorded as a fill: Plans = %s, err %v, want none", render(r.Plans[acc]), err)
	}
	if r, err = validate.Run(resolved, validate.Options{}); err != nil || len(withoutCode(r.Plans[acc], testplan.CodeObsNoHost)) != 0 {
		t.Fatalf("the whole-document gate over the same document: Plans[%s] = %s, err %v, want none", acc, render(r.Plans[acc]), err)
	}

	// The whole-document gate checks it too, located in the acceptance plan.
	fs, err := validate.ProjectJSON(raw, validate.Options{Tier1: (&tier1Spy{}).hook})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(fs, func(f methodcheck.Finding) bool {
		return f.Location != nil && f.Location.Section == "phaseArtifacts.acceptancePlan hole record" && strings.Contains(f.Message, "spy: "+acc)
	}) {
		t.Fatalf("the whole-document gate does not report the acceptance plan's finding in phaseArtifacts.acceptancePlan")
	}
}

// withoutCode is fs without the findings of code.
func withoutCode(fs []testplan.Finding, code string) []testplan.Finding {
	return slices.DeleteFunc(slices.Clone(fs), func(f testplan.Finding) bool { return f.Code == code })
}

// TestRun_AcceptanceDesignWithoutAPlan: the acceptance plan's design findings surface at design time, plan
// or no plan: a variant whose browser steps two actors make (reword-a-todo's decision redrawn as the
// agent's) fails the whole-document gate as RUNAS-E/browser-actors, owned by the use cases, with no
// acceptance plan recorded; the platform's skip of the MCP App variants is a design-time Warning too. With a
// plan recorded, the plan's check does not repeat them, and they never block its write.
func TestRun_AcceptanceDesignWithoutAPlan(t *testing.T) {
	raw := twoActorBrowser(t)
	r := run(t, raw)
	actors := withCode(r.Plan, testplan.CodeRunAsBrowserActors)
	if len(actors) == 0 || actors[0].Owner() != testplan.Owner(testplan.UseCases{}) {
		t.Fatalf("Plan = %s, want RUNAS-E/browser-actors owned by the use cases", render(r.Plan))
	}
	if len(withCode(r.Plan, testplan.CodeObsNoHost)) != 1 {
		t.Errorf("Plan = %s, want the platform's OBS/no-host Warning", render(r.Plan))
	}
	if _, ok := r.Plans[testplan.AcceptanceKey]; ok {
		t.Errorf("no acceptance plan is recorded, yet Plans has one: %s", render(r.Plans[testplan.AcceptanceKey]))
	}
	fs, err := validate.ProjectJSON(raw, validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(fs, func(f methodcheck.Finding) bool {
		return f.RuleID == "RUNAS-E" && f.Severity == methodcheck.SeverityError && strings.Contains(f.Message, "RUNAS-E/browser-actors")
	}) {
		t.Fatalf("the whole-document gate does not fail on the browser actors")
	}

	// With a plan recorded: the plan's check repeats neither, and the write gate is not blocked by them.
	withPlan := withAcceptancePlan(t, raw, wire(t, witnessFill(t, raw, testplan.AcceptanceKey)))
	if rp := run(t, withPlan); len(rp.Plans[testplan.AcceptanceKey]) != 0 {
		t.Errorf("Plans[acceptance] = %s, want none: the design gate reports the design's", render(rp.Plans[testplan.AcceptanceKey]))
	}
	gate, err := validate.PlanWriteGate(withPlan, testplan.AcceptanceKey, validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if fs := withCode(gate.Plans[testplan.AcceptanceKey], testplan.CodeRunAsBrowserActors); len(fs) != 0 {
		t.Errorf("a design finding blocks the plan write: %s", render(fs))
	}
}

// TestRun_EveryDesignFindingOfCheckIsTheDesignGates: Run drops a design-owned finding from a plan's check
// (the design gate reports it, and it never blocks a plan write), so every one Check emits must be one the
// design gate (Analysis.Unsatisfiable at every scope, Analysis.Acceptance) also emits: a design finding
// only Check raised would otherwise vanish from both. Pinned over every equivalence fixture and the
// two-actor acceptance design with its witness recorded, whose check does raise design findings.
func TestRun_EveryDesignFindingOfCheckIsTheDesignGates(t *testing.T) {
	docs := equivalenceFixtures(t)
	two := twoActorBrowser(t)
	docs["two_actor_browser_with_plan"] = withAcceptancePlan(t, two, wire(t, witnessFill(t, two, testplan.AcceptanceKey)))
	seen := 0
	for _, name := range slices.Sorted(maps.Keys(docs)) {
		raw := docs[name]
		p, ok, err := methodcheck.DecodeProject(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !ok {
			continue // no design to judge
		}
		r := run(t, raw)
		plans := recordedPlans(t, raw)
		for _, key := range slices.Sorted(maps.Keys(plans)) {
			for _, f := range testplan.Check(p, key, plans[key], testplan.CheckOptions{Plans: testplan.RecordedFills(raw)}) {
				if !designOwned(f) {
					continue
				}
				seen++
				if !slices.ContainsFunc(r.Plan, func(d testplan.Finding) bool { return sameCause(d, f) }) {
					t.Errorf("%s: the %s plan's check raises the design finding %s (%s), which the design gate does not: Run would drop it",
						name, key, f.Code, f.Message())
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("no fixture's check raises a design finding: the pin is vacuous")
	}
}

// designOwned: the finding's owner is a design artifact, not the plan or the platform.
func designOwned(f testplan.Finding) bool {
	switch f.Owner().(type) {
	case testplan.UseCases, testplan.DetailedDesign, testplan.Architecture:
		return true
	case testplan.ThisPlan, testplan.Platform:
	}
	return false
}

// sameCause: a and b are one design cause as testplan.Merge keys it (family, code and locus; the first
// occurrence's message is kept and the remedies are unioned), with one owner.
func sameCause(a, b testplan.Finding) bool {
	return a.Family == b.Family && a.Code == b.Code && reflect.DeepEqual(a.At(), b.At()) && reflect.DeepEqual(a.Owner(), b.Owner())
}

// recordedPlans is every plan recorded in raw, by plan key: each contract's, and the acceptance plan's
// under testplan.AcceptanceKey.
func recordedPlans(t *testing.T, raw []byte) map[string]json.RawMessage {
	t.Helper()
	var doc struct {
		PhaseArtifacts *struct {
			TestPlan       map[string]json.RawMessage `json:"testPlan"`
			AcceptancePlan json.RawMessage            `json:"acceptancePlan"`
		} `json:"phaseArtifacts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]json.RawMessage{}
	if doc.PhaseArtifacts == nil {
		return out
	}
	maps.Copy(out, doc.PhaseArtifacts.TestPlan)
	if len(doc.PhaseArtifacts.AcceptancePlan) > 0 && string(doc.PhaseArtifacts.AcceptancePlan) != "null" {
		out[testplan.AcceptanceKey] = doc.PhaseArtifacts.AcceptancePlan
	}
	return out
}

// twoActorBrowser is the todomvc fixture without its acceptance plan, reword-a-todo's decision redrawn as
// the team agent's: a residual acceptance variant whose browser steps two actors make.
func twoActorBrowser(t *testing.T) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(equivalenceFixtures(t)["todomvc"], &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc["phaseArtifacts"].(map[string]any), "acceptancePlan")
	uc := doc["slots"].(map[string]any)["4"].(map[string]any)["model"].(map[string]any)["decisions"].([]any)[3].(map[string]any)["useCase"].(map[string]any)
	uc["actors"] = append(uc["actors"].([]any), map[string]any{"id": "team-agent", "role": "Team Agent"})
	for _, n := range uc["activity"].(map[string]any)["nodes"].([]any) {
		if node := n.(map[string]any); node["id"] == "n2" {
			node["decidedBy"] = "team-agent"
		}
	}
	view := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)["dynamicViews"].([]any)[3].(map[string]any)
	for _, st := range view["steps"].([]any) {
		if step := st.(map[string]any); step["activityNodeId"] == "n2" {
			step["calls"].([]any)[0].(map[string]any)["from"] = "team-agent"
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

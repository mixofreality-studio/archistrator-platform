package migrate

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

const (
	todomvcPath = "../../../framework-go-conformance/testdata/todomvc/project.json"
	// todomvcOldPlans is the conformance todomvc fixture's plans as they were before Task 6.10 converted
	// them (the binding model, S1–S5): {"testPlan": {...}, "acceptancePlan": {...}}. The fixture now
	// records their fills; the conversion is pinned over the originals, against the fixture's design.
	todomvcOldPlans = "testdata/todomvc-binding-plans.json"
)

// todomvcWithOldPlans is the todomvc fixture's design with its plans put back to the binding model.
func todomvcWithOldPlans(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(todomvcPath)
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(todomvcOldPlans)
	if err != nil {
		t.Fatal(err)
	}
	var doc, plans map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(old, &plans); err != nil {
		t.Fatal(err)
	}
	var artifacts map[string]json.RawMessage
	if err := json.Unmarshal(doc["phaseArtifacts"], &artifacts); err != nil {
		t.Fatal(err)
	}
	artifacts["testPlan"], artifacts["acceptancePlan"] = plans["testPlan"], plans["acceptancePlan"]
	if doc["phaseArtifacts"], err = json.Marshal(artifacts); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The conformance todomvc fixture's real old plans (the 9 contract plans and the acceptance plan) all
// convert: every fill encodes and decodes strictly, every hole of the form is either filled or listed
// (never both, never neither), nothing outside the form is filled, and Check's phases 1–4 (decode,
// STALE, shape, VALUE) raise nothing on a filled hole; only the listed holes are missing. The unfilled
// count per contract is logged: Task 6.10 completed them by hand.
func TestConvert_TodomvcPlans(t *testing.T) {
	raw := todomvcWithOldPlans(t)
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok || p.PhaseArtifacts == nil {
		t.Fatalf("decode todomvc: ok=%v err=%v", ok, err)
	}
	keys := make([]string, 0, len(p.PhaseArtifacts.TestPlan))
	for k := range p.PhaseArtifacts.TestPlan {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) != 9 || len(p.PhaseArtifacts.AcceptancePlan) == 0 {
		t.Fatalf("todomvc has %d plans (want 9) and acceptance plan %d bytes", len(keys), len(p.PhaseArtifacts.AcceptancePlan))
	}
	fills := map[string]testplan.TestPlanRecord{}
	var report []string
	filledTotal := 0
	convert := func(k string, old json.RawMessage, form testplan.PlanForm) {
		fill, unfilled, err := ConvertPlan(old, form, testplan.UITargets(p, k))
		if err != nil {
			t.Fatalf("%s: ConvertPlan: %v", k, err)
		}
		lost, err := LostAssertions(old, form)
		if err != nil {
			t.Fatalf("%s: LostAssertions: %v", k, err)
		}
		filled, total := judgeConversion(t, p, k, form, fill, unfilled, fills)
		assertPartition(t, k, old, form, fill, unfilled, lost)
		filledTotal += filled
		fills[k] = fill
		report = append(report, fmt.Sprintf("%s: %d unfilled of %d holes, %d lost", k, len(unfilled), total, len(lost)))
		for _, l := range lost {
			report = append(report, fmt.Sprintf("    lost %s s%d: %s", l.Scenario, l.Seq, l.What))
		}
	}
	for _, k := range keys {
		form, err := testplan.Form(p, k)
		if err != nil {
			t.Fatalf("%s: form: %v", k, err)
		}
		convert(k, p.PhaseArtifacts.TestPlan[k], form)
	}
	form, err := testplan.AcceptanceForm(p)
	if err != nil {
		t.Fatalf("acceptance form: %v", err)
	}
	convert(testplan.AcceptanceKey, p.PhaseArtifacts.AcceptancePlan, form)
	if filledTotal == 0 {
		t.Fatal("no hole of any todomvc plan converted: vacuous")
	}
	t.Logf("todomvc conversion (%d holes filled in all):\n%s", filledTotal, strings.Join(report, "\n"))
}

// judgeConversion asserts one conversion and returns how many holes it filled and how many the form has.
func judgeConversion(t *testing.T, p methodcheck.Project, key string, form testplan.PlanForm, fill testplan.TestPlanRecord, unfilled []testplan.HoleID, plans map[string]testplan.TestPlanRecord) (int, int) {
	t.Helper()
	raw, err := json.Marshal(fill)
	if err != nil {
		t.Fatalf("%s: the fill does not encode: %v", key, err)
	}
	if _, err := testplan.DecodePlan(raw); err != nil {
		t.Fatalf("%s: the fill does not decode: %v", key, err)
	}
	all := formHoles(form)
	listed := map[testplan.HoleID]bool{}
	for _, id := range unfilled {
		if listed[id] {
			t.Errorf("%s: hole %s listed twice", key, id)
		}
		listed[id] = true
	}
	filled := map[testplan.HoleID]bool{}
	for _, id := range all {
		_, isFilled := fill.Holes[id]
		if actor, ok := strings.CutPrefix(string(id), "principal/"); ok {
			_, isFilled = fill.Principals[actor]
		}
		switch {
		case isFilled && listed[id]:
			t.Errorf("%s: hole %s is filled and listed", key, id)
		case !isFilled && !listed[id]:
			t.Errorf("%s: hole %s is neither filled nor listed", key, id)
		case isFilled:
			filled[id] = true
		}
	}
	for id := range fill.Holes {
		if !slices.Contains(all, id) {
			t.Errorf("%s: filled hole %s is no hole of the form", key, id)
		}
	}
	for id := range listed {
		if !slices.Contains(all, id) {
			t.Errorf("%s: listed hole %s is no hole of the form", key, id)
		}
	}
	for _, f := range testplan.Check(p, key, raw, testplan.CheckOptions{Partial: true, Plans: plans}) {
		if f.Family == testplan.DISC || f.Family == testplan.DISCE {
			continue // DISC judges the whole plan, which the engineer completes
		}
		at, onHole := f.At().(testplan.HoleLocus)
		valueOrStale := f.Family == testplan.VALUE || f.Family == testplan.STALE
		switch {
		case onHole && (at.Hole == testplan.RecordHole || underFilled(at.Hole, filled)),
			!onHole && valueOrStale:
			t.Errorf("%s: %s at %v on a converted hole: %s", key, f.Code, f.At(), f.Message())
		}
	}
	return len(filled), len(all)
}

// assertPartition: every old assertion (a step's expect, each probe, a Before, an arrange call's Returns
// or Fails) lands somewhere: its target hole is filled or listed unfilled, or LostAssertions names it at
// its scenario and seq (or at seq 0, the whole binding). None vanishes.
func assertPartition(t *testing.T, key string, old json.RawMessage, form testplan.PlanForm, fill testplan.TestPlanRecord, unfilled []testplan.HoleID, lost []Lost) {
	t.Helper()
	plan, err := decodeOldPlan(old)
	if err != nil {
		t.Fatal(err)
	}
	lostAt := map[string]bool{}
	for _, l := range lost {
		lostAt[fmt.Sprintf("%s#%d", l.Scenario, l.Seq)] = true
	}
	held := func(id testplan.HoleID) bool {
		_, filled := fill.Holes[id]
		return id != "" && (filled || slices.Contains(unfilled, id))
	}
	place := func(scn string, seq int, what string, ids ...testplan.HoleID) {
		if slices.ContainsFunc(ids, held) || lostAt[fmt.Sprintf("%s#%d", scn, seq)] || lostAt[scn+"#0"] {
			return
		}
		t.Errorf("%s: the %s of %s s%d is neither held by a hole (%v) nor lost", key, what, scn, seq, ids)
	}
	forms := map[string]testplan.ScenarioForm{}
	for _, sf := range form.Scenarios {
		forms[sf.ID] = sf
	}
	for _, b := range plan.Bindings {
		sf := forms[b.Scenario]
		for _, st := range b.Steps {
			expect, effect := assertionHoles(sf, st.Seq)
			if st.Expect != nil {
				place(b.Scenario, st.Seq, "expect", expect...)
			}
			for range st.Probes {
				place(b.Scenario, st.Seq, "probe", effect)
			}
			if st.Before != nil {
				place(b.Scenario, st.Seq, "before", effect)
			}
		}
		for _, a := range b.Arrange {
			if cc, isCall := a.(oldContractCall); isCall && !assertsOnlySuccess(cc.Expect) {
				holes := []testplan.HoleID{sf.Setup.ID}
				for _, h := range sf.Pre { // a mint's call is a Precondition's
					holes = append(holes, h.ID)
				}
				place(b.Scenario, 0, "arrange expect", holes...)
			}
		}
	}
}

// assertionHoles is where a step's old expect can land (its expect hole, or a browser step's observable
// replies) and its probes and Before (its effect hole); "" where the form has none.
func assertionHoles(sf testplan.ScenarioForm, seq int) ([]testplan.HoleID, testplan.HoleID) {
	i := slices.IndexFunc(sf.Steps, func(s testplan.StepForm) bool { return s.Seq == seq })
	if i < 0 {
		return nil, ""
	}
	fs := sf.Steps[i]
	var effect testplan.HoleID
	if fs.Effect != nil {
		effect = fs.Effect.ID
	}
	if !slices.ContainsFunc(fs.Inputs, func(h testplan.Hole) bool { return h.Kind == testplan.HoleKindAct }) {
		return []testplan.HoleID{fs.Expect.ID}, effect
	}
	var replies []testplan.HoleID
	for _, r := range fs.Replies {
		if slices.Contains(r.Accepts, testplan.FillUIObservations) {
			replies = append(replies, r.ID)
		}
	}
	return replies, effect
}

// underFilled: the hole is a filled hole or one of its own (an option's) holes.
func underFilled(h testplan.HoleID, filled map[testplan.HoleID]bool) bool {
	for id := range filled {
		if h == id || strings.HasPrefix(string(h), string(id)+"/") {
			return true
		}
	}
	return false
}

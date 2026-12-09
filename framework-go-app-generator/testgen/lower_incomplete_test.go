package testgen

import (
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// answerable is every top-level hole of sf that takes an answer, in form order.
func answerable(sf testplan.ScenarioForm) []testplan.HoleID {
	var out []testplan.HoleID
	for _, h := range testplan.ScenarioHoles(sf) {
		if len(h.Accepts) > 0 {
			out = append(out, h.ID)
		}
	}
	return out
}

// scenarioWithHoles is the first scenario of f with at least n answerable holes.
func scenarioWithHoles(t *testing.T, f testplan.PlanForm, n int) testplan.ScenarioForm {
	t.Helper()
	for _, sf := range f.Scenarios {
		if sf.Skip == nil && len(answerable(sf)) >= n {
			return sf
		}
	}
	t.Fatalf("%s has no scenario with %d answerable holes", f.Contract, n)
	return testplan.ScenarioForm{}
}

// A scenario the fill leaves a hole of unanswered is skipped by the platform as Incomplete, naming the
// holes in form order, but only while the fill answers the current form: a stale fill still fails, since
// STALE owns it. Every other scenario lowers as it does from the whole fill.
func TestLower_IncompleteOnlyOnTheCurrentDigest(t *testing.T) {
	const key = "listManager"
	p, f, w := todomvcWitness(t, key)
	whole := mustLower(t, witnessed{p: p, key: key, form: f, fill: w})
	sf := scenarioWithHoles(t, f, 2)
	holes := answerable(sf)
	unanswered := []testplan.HoleID{holes[0], holes[len(holes)-1]}
	rec := cloneFill(t, w)
	for _, id := range unanswered {
		delete(rec.Holes, id)
	}
	if rec.FormDigest != f.Digest {
		t.Fatalf("the witness answers digest %s, the form is %s", rec.FormDigest, f.Digest)
	}
	lp, err := Lower(f, rec)
	if err != nil {
		t.Fatalf("Lower of a fill on the current form with unanswered holes: %v", err)
	}
	skipped := 0
	for i, ls := range lp.Scenarios {
		if ls.ID != sf.ID {
			if !reflect.DeepEqual(ls, whole.Scenarios[i]) {
				t.Errorf("%s: lowered %+v, want it as the whole fill lowers it %+v", ls.ID, ls, whole.Scenarios[i])
			}
			continue
		}
		skipped++
		want := testplan.Incomplete{Holes: unanswered}
		if !reflect.DeepEqual(ls.Skip, testplan.DerivedSkip(want)) {
			t.Errorf("%s: skip %+v, want %+v", ls.ID, ls.Skip, want)
		}
		if len(ls.Steps) != 0 || len(ls.Setup) != 0 {
			t.Errorf("%s: an incomplete scenario lowers no call, got %d steps and %d setup calls", ls.ID, len(ls.Steps), len(ls.Setup))
		}
	}
	if skipped != 1 {
		t.Fatalf("%d scenarios named %s", skipped, sf.ID)
	}

	rec.FormDigest = "0000"
	if _, err := Lower(f, rec); err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Fatalf("Lower of a stale fill with unanswered holes: err %v, want the unanswered hole refused", err)
	}
}

// Tier 1 (Check's phase 7) admits a fill whose scenario is incomplete: Lower skips it, so the generator
// can emit the plan (Check's earlier phases refuse the unanswered hole itself at a write).
func TestTier1_IncompleteScenarioIsAdmitted(t *testing.T) {
	raw := readFile(t, filepath.Join(testplanKits, "engine_zero_refusal.json"))
	p := designOfDoc(t, raw)
	w, f := witnessAndForm(t, p, "policyEngine")
	gone := f.Scenarios[1].Steps[0].Expect.ID
	delete(w.Holes, gone)
	if fs := Tier1(raw)(f, w); len(fs) != 0 {
		t.Fatalf("Tier1 = %s, want the incomplete scenario admitted as a skip", renderTier1(fs))
	}
	lp, err := Lower(f, w)
	if err != nil {
		t.Fatal(err)
	}
	if want := testplan.DerivedSkip(testplan.Incomplete{Holes: []testplan.HoleID{gone}}); !reflect.DeepEqual(lp.Scenarios[1].Skip, want) {
		t.Fatalf("%s: skip %+v, want %+v", f.Scenarios[1].ID, lp.Scenarios[1].Skip, want)
	}
}

// usesKey: the lowered scenario runs something as principal key (a step, a setup call or mint, a probe,
// the browser).
func usesKey(ls LoweredScenario, key string) bool {
	if ls.Browser == key {
		return true
	}
	for _, c := range ls.Setup {
		if c.As == key {
			return true
		}
	}
	for _, st := range ls.Steps {
		if st.Principal == key || slices.ContainsFunc(st.Probes, func(pr LoweredProbe) bool { return pr.As == key }) {
			return true
		}
	}
	return false
}

// A fill without the principal of one actor skips only the scenarios that run something as that actor,
// naming its principal hole; the plan still lowers, and every other scenario runs. On a stale fill the
// missing principal still fails the plan.
func TestLower_MissingPrincipalSkipsOnlyItsScenarios(t *testing.T) {
	const key, actor = "listManager", "team-agent"
	p, f, w := todomvcWitness(t, key)
	whole := mustLower(t, witnessed{p: p, key: key, form: f, fill: w})
	rec := cloneFill(t, w)
	delete(rec.Principals, actor)
	lp, err := Lower(f, rec)
	if err != nil {
		t.Fatalf("Lower of a fill on the current form without %s's principal: %v", actor, err)
	}
	if _, ok := lp.Principals[actor]; ok {
		t.Errorf("the plan carries a principal for %s, which the fill does not answer", actor)
	}
	skipped := 0
	for i, ls := range lp.Scenarios {
		was := whole.Scenarios[i]
		if !usesKey(was, actor) {
			if !reflect.DeepEqual(ls, was) {
				t.Errorf("%s does not run as %s, yet lowers as %+v, not %+v", ls.ID, actor, ls, was)
			}
			continue
		}
		skipped++
		want := testplan.Incomplete{Holes: []testplan.HoleID{testplan.HoleID("principal/" + actor)}}
		if !reflect.DeepEqual(ls.Skip, testplan.DerivedSkip(want)) {
			t.Errorf("%s runs as %s: skip %+v, want %+v", ls.ID, actor, ls.Skip, want)
		}
	}
	if skipped == 0 || skipped == len(lp.Scenarios) {
		t.Fatalf("%d of %d scenarios run as %s; the test needs some, not all", skipped, len(lp.Scenarios), actor)
	}

	rec.FormDigest = "0000"
	if _, err := Lower(f, rec); err == nil || !strings.Contains(err.Error(), "no principal for actor") {
		t.Fatalf("Lower of a stale fill without a principal: err %v, want the plan refused", err)
	}
}

// The skip message of an Incomplete scenario is bounded: the count and the first five holes.
func TestDerivedSkipReason_IncompleteIsBounded(t *testing.T) {
	var holes []testplan.HoleID
	for i := 1; i <= 7; i++ {
		holes = append(holes, testplan.HoleID("scn/s"+strconv.Itoa(i)+"/expect"))
	}
	got := derivedSkipReason(testplan.Incomplete{Holes: holes})
	if !strings.Contains(got, "7 ") {
		t.Errorf("reason %q does not count the 7 holes", got)
	}
	for i, h := range holes {
		if in := strings.Contains(got, string(h)); in != (i < 5) {
			t.Errorf("reason %q: names %s = %v, want %v (first five only)", got, h, in, i < 5)
		}
	}
	short := derivedSkipReason(testplan.Incomplete{Holes: holes[:2]})
	if !strings.Contains(short, string(holes[0])) || !strings.Contains(short, string(holes[1])) || strings.Contains(short, "…") {
		t.Errorf("reason %q of two holes names both and elides nothing", short)
	}
}

// Generate emits an incomplete scenario as a skipped test with the bounded reason, Go and Playwright alike,
// and warns once per plan with the count.
func TestGenerate_IncompleteScenarioIsSkippedAndWarnedOnce(t *testing.T) {
	fills := map[string]testplan.TestPlanRecord{}
	cut := map[string]testplan.ScenarioForm{}
	for _, key := range []string{"listManager", "todoWebApp"} {
		_, f, w := todomvcWitness(t, key)
		sf := scenarioWithHoles(t, f, 2)
		rec := cloneFill(t, w)
		for _, id := range answerable(sf) {
			delete(rec.Holes, id)
		}
		fills[key], cut[key] = rec, sf
	}
	out, err := Generate(todomvcWith(t, fills), Config{ModulePath: "example.com/todomvc/server"})
	if err != nil {
		t.Fatalf("Generate over incomplete plans: %v", err)
	}
	for key, sf := range cut {
		reason := derivedSkipReason(testplan.Incomplete{Holes: answerable(sf)})
		goSkip, tsSkip := "t.Skip("+strconv.Quote(reason)+")", "// skipped: "+reason+"\ntest.skip("
		found := false
		for path, b := range out.Generated {
			if strings.Contains(string(b), goSkip) || strings.Contains(string(b), tsSkip) {
				found = true
				if key == "todoWebApp" && !strings.HasSuffix(path, sf.ID+".spec.gen.ts") {
					t.Errorf("%s: the skip lands in %s", key, path)
				}
			}
		}
		if !found {
			t.Errorf("%s %s: no test skipped with %q", key, sf.ID, reason)
		}
		warned := 0
		for _, w := range out.Warnings {
			if strings.Contains(w, key+":") && strings.Contains(w, "incomplete") {
				warned++
				if !strings.Contains(w, "1 scenario") || !strings.Contains(w, strconv.Itoa(len(answerable(sf)))+" unanswered") {
					t.Errorf("%s: warning %q does not count 1 scenario and %d holes", key, w, len(answerable(sf)))
				}
			}
		}
		if warned != 1 {
			t.Errorf("%s: %d incomplete warnings, want 1: %q", key, warned, out.Warnings)
		}
	}
}

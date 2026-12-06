package testplan

import (
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// timingForm is a two-scenario form, A and B, each one browser step (seq 1) whose replies are the nodes
// named, with Immediate marking the Immediate ones: what a Separate pair from step 1 compares.
func timingForm(immediate map[string]bool, a, b []string) PlanForm {
	scn := func(id string, nodes []string) ScenarioForm {
		st := StepForm{Seq: 1, Expect: newHole(ExpectHole(id, 1), HoleKindExpect, nil)}
		sf := ScenarioForm{ID: id}
		for _, n := range nodes {
			st.Replies = append(st.Replies, newHole(ReplyHole(id, 1, n), HoleKindReply, []FillKind{FillUIObservations}))
			sf.Path = append(sf.Path, PathNodeView{Node: n, Kind: "sendSignal", Reply: &scenario.Reply{Node: n, Immediate: immediate[n]}})
		}
		sf.Steps = []StepForm{st}
		return sf
	}
	return PlanForm{Contract: "web", Scenarios: []ScenarioForm{scn("A", a), scn("B", b)}}
}

// status is a reply observing the status element's text.
func status(text string) UIObservations {
	return UIObservations{Items: []methodcheck.UIObservable{methodcheck.UIText{Target: methodcheck.UITarget{Element: "status"}, Text: text}}}
}

// A Separate pair's replies are compared within one timing class: an Immediate answer ("Saving") is never
// compared with a settled page ("Saved"), whichever node shows either; within a class every reply of the
// step is one page.
func TestDisc_SeparateComparesOneTimingClass(t *testing.T) {
	imm := map[string]bool{"now": true, "later": false, "other": false}
	sep := Separate{A: "A", B: "B", From: 1}

	// identical plans, each with an Immediate "Saving" and a settled "Saved": not separated
	f := timingForm(imm, []string{"now", "later"}, []string{"now", "later"})
	r := TestPlanRecord{Holes: map[HoleID]Fill{
		ReplyHole("A", 1, "now"): status("Saving"), ReplyHole("A", 1, "later"): status("Saved"),
		ReplyHole("B", 1, "now"): status("Saving"), ReplyHole("B", 1, "later"): status("Saved"),
	}}
	if separated(f, r, sep) {
		t.Error("identical plans with Immediate Saving and settled Saved are separated")
	}

	// Saving (Immediate, A) against Saved (settled, B), across nodes: not separated
	f = timingForm(imm, []string{"now"}, []string{"later"})
	r = TestPlanRecord{Holes: map[HoleID]Fill{ReplyHole("A", 1, "now"): status("Saving"), ReplyHole("B", 1, "later"): status("Saved")}}
	if separated(f, r, sep) {
		t.Error("an Immediate Saving against a settled Saved separates")
	}

	// settled Saved (A, one node) against settled Failed (B, another node): one page each, in conflict
	f = timingForm(imm, []string{"later"}, []string{"other"})
	r = TestPlanRecord{Holes: map[HoleID]Fill{ReplyHole("A", 1, "later"): status("Saved"), ReplyHole("B", 1, "other"): status("Failed")}}
	if !separated(f, r, sep) {
		t.Error("a settled Saved against a settled Failed does not separate")
	}
}

// Check refuses a step whose replies of one timing class pin one element facet to two states (the page
// shows them at once); the same states in different classes are a run, not a contradiction.
func TestCheck_OneTimingClassIsOnePage(t *testing.T) {
	imm := map[string]bool{"now": true, "later": false, "other": false}
	f := timingForm(imm, []string{"now", "later", "other"}, nil)
	run := func(holes map[HoleID]Fill) []Finding {
		c := &checker{f: f, r: TestPlanRecord{Holes: holes}}
		c.oneTimingOnePage(site{}, f.Scenarios[0], f.Scenarios[0].Steps[0])
		return c.result(false)
	}
	contradict := run(map[HoleID]Fill{
		ReplyHole("A", 1, "now"): status("Saving"), ReplyHole("A", 1, "later"): status("Saved"), ReplyHole("A", 1, "other"): status("Failed"),
	})
	if len(contradict) != 1 || contradict[0].Code != CodeValueShape || !strings.Contains(contradict[0].Message(), string(ReplyHole("A", 1, "other"))) {
		t.Errorf("two settled replies stating Saved and Failed = %s, want one VALUE/shape at the second", renderFindings(contradict))
	}
	if fs := run(map[HoleID]Fill{
		ReplyHole("A", 1, "now"): status("Saving"), ReplyHole("A", 1, "later"): status("Saved"), ReplyHole("A", 1, "other"): status("Saved"),
	}); len(fs) != 0 {
		t.Errorf("Immediate Saving then a settled Saved twice = %s, want none", renderFindings(fs))
	}
}

// The witness's reply observations are one per timing class and variant: two replies of one class at a
// step state the same (one page, which Check admits), and a Separate pair's two variants differ within
// the class (so the pair separates under the per-class rule).
func TestWitness_ReplyObservationsOnePerTimingClass(t *testing.T) {
	w := witness{entry: "/", uiDesigns: []methodcheck.UIDesignRecord{{Surface: "web", Screens: []methodcheck.UIScreen{{ID: "home", Route: "/", Elements: []methodcheck.UIElement{
		{ID: "go", Role: methodcheck.UIRoleButton, Name: "Go"}, {ID: "status", Role: methodcheck.UIRoleStatus, Name: "Status"},
	}}}}}}
	obs := func(node string, v int, immediate bool) UIObservations {
		t.Helper()
		f, err := w.observations(newHole(ReplyHole("A", 1, node), HoleKindReply, []FillKind{FillUIObservations}), v, immediate)
		if err != nil {
			t.Fatal(err)
		}
		return f.(UIObservations)
	}
	for _, immediate := range []bool{true, false} {
		a, b := obs("n1", 0, immediate), obs("n2", 0, immediate)
		if observationsConflict(a.Items, b.Items) {
			t.Errorf("immediate %v: two replies of one class contradict: %+v, %+v", immediate, a, b)
		}
		if !observationsConflict(a.Items, obs("n1", 1, immediate).Items) {
			t.Errorf("immediate %v: variants 0 and 1 state the same: no Separate pair would separate", immediate)
		}
	}
}

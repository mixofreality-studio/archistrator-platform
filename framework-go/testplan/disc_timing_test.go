package testplan

import (
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// The fixtures have no step with two observable replies, so these tests run on a synthetic kit: a form of
// two scenarios, A and B, each one browser step (seq 1) whose replies are the nodes named, each at the
// stage (scenario.Reply.Stage: component-call nodes between the step's stimulus and the reply; 0 is the
// Immediate answer) stages gives it. A node written "name!" is Final: the step's calls end before it, so
// it is on the page the step settles on; any other has a further call after it.
func stagedForm(stages map[string]int, a, b []string) PlanForm {
	scn := func(id string, nodes []string) ScenarioForm {
		st := StepForm{Seq: 1, Expect: newHole(ExpectHole(id, 1), HoleKindExpect, nil)}
		sf := ScenarioForm{ID: id}
		for _, n := range nodes {
			n, final := strings.CutSuffix(n, "!")
			st.Replies = append(st.Replies, newHole(ReplyHole(id, 1, n), HoleKindReply, []FillKind{FillUIObservations}))
			sf.Path = append(sf.Path, PathNodeView{Node: n, Kind: "sendSignal", Reply: &scenario.Reply{Node: n, Immediate: stages[n] == 0, Stage: stages[n], Final: final}})
		}
		sf.Steps = []StepForm{st}
		return sf
	}
	return PlanForm{Contract: "web", Scenarios: []ScenarioForm{scn("A", a), scn("B", b)}}
}

// The kit's reply nodes: "saving" answers at once, "saved" after one component call, "failed" too (another
// node of that stage), and "synced" after a further call.
var kitStages = map[string]int{"saving": 0, "saved": 1, "failed": 1, "synced": 2}

// status is a reply observing the status element's text.
func status(text string) UIObservations {
	return UIObservations{Items: []methodcheck.UIObservable{methodcheck.UIText{Target: methodcheck.UITarget{Element: "status"}, Text: text}}}
}

// The reviewer's counterexample: A asserts "Saved" and B "Failed", both at stage 1 with a further call
// after them, and both end on "Synced". Each stage-1 assertion retries, so one run going Saved, then
// Failed, then Synced passes both; the final pages agree. The pair is not separated.
func TestDisc_SeparateIgnoresNonFinalStages(t *testing.T) {
	f := stagedForm(kitStages, []string{"saved", "synced!"}, []string{"failed", "synced!"})
	r := TestPlanRecord{Holes: map[HoleID]Fill{
		ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("A", 1, "synced"): status("Synced"),
		ReplyHole("B", 1, "failed"): status("Failed"), ReplyHole("B", 1, "synced"): status("Synced"),
	}}
	if separated(f, r, IncompleteScenarios(f, r), Separate{A: "A", B: "B", From: 1}) {
		t.Error("stage-1 Saved against Failed, both ending on Synced: separated = true, want false (one run passes both)")
	}
}

// Browser Separate is judged on the final pages: the step's replies after its last call, re-asserted at
// rest once the calls are done, which an implementation ignoring the decision cannot make two different
// pages for one gesture. Two final pages that cannot be one separate the pair, whatever their stages.
func TestDisc_SeparateOnFinalPageConflict(t *testing.T) {
	sep := Separate{A: "A", B: "B", From: 1}
	for name, c := range map[string]struct {
		a, b  []string
		holes map[HoleID]Fill
		want  bool
	}{
		"Saved at rest (stage 1) against Synced at rest (stage 2)": {
			[]string{"saved!"}, []string{"synced!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("B", 1, "synced"): status("Synced")}, true},
		"Saved against Failed, both final at stage 1": {
			[]string{"saved!"}, []string{"failed!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("B", 1, "failed"): status("Failed")}, true},
		"two final pages that agree": {
			[]string{"saved!"}, []string{"synced!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Done"), ReplyHole("B", 1, "synced"): status("Done")}, false},
		"only B has a final page": {
			[]string{"saved"}, []string{"synced!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("B", 1, "synced"): status("Synced")}, false},
	} {
		f, r := stagedForm(kitStages, c.a, c.b), TestPlanRecord{Holes: c.holes}
		if got := separated(f, r, IncompleteScenarios(f, r), sep); got != c.want {
			t.Errorf("%s: separated = %v, want %v", name, got, c.want)
		}
	}
}

// Check refuses only a final page that contradicts itself (its replies are asserted at once, at rest). A
// reply before the last call is a moment of a run asserted with retries: two states of one element
// there, or one state there and another on the final page, are sequential.
func TestCheck_FinalPageIsOnePage(t *testing.T) {
	run := func(nodes []string, holes map[HoleID]Fill) []Finding {
		f := stagedForm(kitStages, nodes, nil)
		c := &checker{f: f, r: TestPlanRecord{Holes: holes}}
		c.finalPageIsOnePage(site{}, f.Scenarios[0], f.Scenarios[0].Steps[0])
		return c.result(false)
	}
	if fs := run([]string{"saving", "saved", "synced!"}, map[HoleID]Fill{
		ReplyHole("A", 1, "saving"): status("Saving"), ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("A", 1, "synced"): status("Synced"),
	}); len(fs) != 0 {
		t.Errorf("Saving, then Saved, then Synced at rest = %s, want none", renderFindings(fs))
	}
	if fs := run([]string{"saved", "failed", "synced!"}, map[HoleID]Fill{
		ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("A", 1, "failed"): status("Failed"), ReplyHole("A", 1, "synced"): status("Synced"),
	}); len(fs) != 0 {
		t.Errorf("two stage-1 states before the last call = %s, want none (sequential)", renderFindings(fs))
	}
	fs := run([]string{"saved!", "failed!"}, map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("A", 1, "failed"): status("Failed")})
	if len(fs) != 1 || fs[0].Code != CodeValueShape || !strings.Contains(fs[0].Message(), string(ReplyHole("A", 1, "failed"))) {
		t.Errorf("a final page stating Saved and Failed = %s, want one VALUE/shape at the second", renderFindings(fs))
	}
	two := UIObservations{Items: append(status("Saved").Items, status("Failed").Items...)}
	if fs := run([]string{"synced!"}, map[HoleID]Fill{ReplyHole("A", 1, "synced"): two}); len(fs) != 1 {
		t.Errorf("one final reply stating Saved and Failed = %s, want one VALUE/shape", renderFindings(fs))
	}
}

// The witness's reply observations are one per stage and variant: two replies of one stage at a step
// state the same (a step's final replies are all of its last stage, so its final page is one, which Check
// admits), replies of two stages differ, and a Separate pair's two variants differ (so their final pages
// conflict and the pair separates).
func TestWitness_ReplyObservationsOnePerStage(t *testing.T) {
	w := witness{entry: "/", uiDesigns: []methodcheck.UIDesignRecord{{Surface: "web", Screens: []methodcheck.UIScreen{{ID: "home", Route: "/", Elements: []methodcheck.UIElement{
		{ID: "go", Role: methodcheck.UIRoleButton, Name: "Go"}, {ID: "status", Role: methodcheck.UIRoleStatus, Name: "Status"},
	}}}}}}
	obs := func(node string, v, stage int) UIObservations {
		t.Helper()
		f, err := w.observations(newHole(ReplyHole("A", 1, node), HoleKindReply, []FillKind{FillUIObservations}), v, stage)
		if err != nil {
			t.Fatal(err)
		}
		return f.(UIObservations)
	}
	for _, stage := range []int{0, 1, 2} {
		a, b := obs("n1", 0, stage), obs("n2", 0, stage)
		if observationsConflict(a.Items, b.Items) {
			t.Errorf("stage %d: two replies of one stage contradict: %+v, %+v", stage, a, b)
		}
		if !observationsConflict(a.Items, obs("n1", 1, stage).Items) {
			t.Errorf("stage %d: variants 0 and 1 state the same: no Separate pair would separate", stage)
		}
	}
	if !observationsConflict(obs("n1", 0, 1).Items, obs("n2", 0, 2).Items) {
		t.Error("stages 1 and 2 state the same text: a stage is no page of its own")
	}
}

// DISC-E predicts what the witness can do: a pair's browser replies at a step can separate it only when
// each ends on a final page and the witness's final pages for the two variants conflict
// (observationsConflict); any other reply is asserted with retries, and the pair is a design gap there.
func TestDiscE_RepliesCanDifferOnFinalPagesOnly(t *testing.T) {
	sp := Separate{A: "A", B: "B", From: 1}
	d := newDesign(loadKit(t, "browser_surface.json"))
	judge := func(strict bool, obs []Obligation) unsat {
		return unsat{s: subject{p: d}, key: "webApp", h: d.capabilities(), obs: obs, strict: strict}
	}
	at := func(sc string) StepRef { return StepRef{Scenario: sc, Seq: 1} }
	reply := func(sc string, stage int, final bool) Obligation {
		return ObserveReply{At: at(sc), Reply: scenario.Reply{Node: sc, Stage: stage, Final: final}, Surface: Browser}
	}
	for name, c := range map[string]struct {
		obs  []Obligation
		want bool
	}{
		"one stage, neither final":          {[]Obligation{reply("A", 1, false), reply("B", 1, false)}, false},
		"stages 1 and 2, only B final":      {[]Obligation{reply("A", 1, false), reply("B", 2, true)}, false},
		"stages 1 and 2, both final":        {[]Obligation{reply("A", 1, true), reply("B", 2, true)}, true},
		"B observes nothing":                {[]Obligation{reply("A", 1, true)}, false},
		"a machine reply is no observation": {[]Obligation{reply("A", 1, true), ObserveReply{At: at("B"), Reply: scenario.Reply{Stage: 1, Final: true}, Surface: Machine}}, false},
	} {
		if got := judge(true, c.obs).repliesCanDiffer(sp, at("A"), 0, 1); got != c.want {
			t.Errorf("%s: repliesCanDiffer = %v, want %v", name, got, c.want)
		}
	}
	both := []Obligation{reply("A", 1, true), reply("B", 1, true)}
	if judge(true, both).repliesCanDiffer(sp, at("B"), 0, 1) {
		t.Error("the pair is judged once, at A's step; B's step is not judged again")
	}
	if judge(true, both).repliesCanDiffer(sp, at("A"), 1, 1) {
		t.Error("one variant's final pages are one page: they cannot conflict")
	}
	// With no UI design, the witness observes nothing: the plan now cannot separate, while a contract
	// record predicts the design to come can.
	bare := newDesign(loadKit(t, "browser_surface.json"))
	bare.PhaseArtifacts = nil
	noDesign := func(strict bool) unsat {
		return unsat{s: subject{p: bare}, key: "webApp", obs: both, strict: strict}
	}
	if noDesign(true).repliesCanDiffer(sp, at("A"), 0, 1) || !noDesign(false).repliesCanDiffer(sp, at("A"), 0, 1) {
		t.Error("without a UI design: strict must say no, a contract record's prediction yes")
	}
}

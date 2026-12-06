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

// A Separate pair's replies are compared within one stage (what is shown after n component calls is one
// page, whichever node shows it; pages of different stages are one run, never a conflict), and on the
// final pages: the step's replies after its last call, which the emitter re-asserts once the calls are
// done, so two that cannot be one separate whatever their stages.
func TestDisc_SeparateComparesOneStage(t *testing.T) {
	sep := Separate{A: "A", B: "B", From: 1}
	for name, c := range map[string]struct {
		a, b  []string
		holes map[HoleID]Fill
		want  bool
	}{
		"identical plans, Saving then Saved": {
			[]string{"saving", "saved!"}, []string{"saving", "saved!"},
			map[HoleID]Fill{
				ReplyHole("A", 1, "saving"): status("Saving"), ReplyHole("A", 1, "saved"): status("Saved"),
				ReplyHole("B", 1, "saving"): status("Saving"), ReplyHole("B", 1, "saved"): status("Saved"),
			}, false},
		"Saving (stage 0) against Saved (stage 1)": {
			[]string{"saving"}, []string{"saved"},
			map[HoleID]Fill{ReplyHole("A", 1, "saving"): status("Saving"), ReplyHole("B", 1, "saved"): status("Saved")}, false},
		"Saved (stage 1, a call after it) against a later Synced (stage 2, final)": {
			[]string{"saved"}, []string{"synced!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("B", 1, "synced"): status("Synced")}, false},
		"Saved against Failed, both at stage 1, across nodes": {
			[]string{"saved"}, []string{"failed"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("B", 1, "failed"): status("Failed")}, true},
		"Saved at rest (stage 1, final) against Synced at rest (stage 2, final)": {
			[]string{"saved!"}, []string{"synced!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("B", 1, "synced"): status("Synced")}, true},
		"Saving at rest (stage 0, final) against Synced at rest": {
			[]string{"saving!"}, []string{"synced!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saving"): status("Saving"), ReplyHole("B", 1, "synced"): status("Synced")}, true},
		"two final pages that agree": {
			[]string{"saved!"}, []string{"synced!"},
			map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Done"), ReplyHole("B", 1, "synced"): status("Done")}, false},
	} {
		if got := separated(stagedForm(kitStages, c.a, c.b), TestPlanRecord{Holes: c.holes}, sep); got != c.want {
			t.Errorf("%s: separated = %v, want %v", name, got, c.want)
		}
	}
}

// Check refuses a step whose replies of one stage pin one element facet to two states (the page shows
// them at once); the same element changing from stage to stage is a run, not a contradiction. The final
// page is the step's last stage, so a final page that contradicts itself is refused by the same rule.
func TestCheck_OneStageIsOnePage(t *testing.T) {
	f := stagedForm(kitStages, []string{"saving", "saved!", "failed!", "synced"}, nil)
	run := func(holes map[HoleID]Fill) []Finding {
		c := &checker{f: f, r: TestPlanRecord{Holes: holes}}
		c.oneTimingOnePage(site{}, f.Scenarios[0], f.Scenarios[0].Steps[0])
		return c.result(false)
	}
	if fs := run(map[HoleID]Fill{
		ReplyHole("A", 1, "saving"): status("Saving"), ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("A", 1, "synced"): status("Synced"),
	}); len(fs) != 0 {
		t.Errorf("Saving, then Saved, then Synced after a further call = %s, want none", renderFindings(fs))
	}
	fs := run(map[HoleID]Fill{ReplyHole("A", 1, "saved"): status("Saved"), ReplyHole("A", 1, "failed"): status("Failed")})
	if len(fs) != 1 || fs[0].Code != CodeValueShape || !strings.Contains(fs[0].Message(), string(ReplyHole("A", 1, "failed"))) {
		t.Errorf("two final stage-1 replies stating Saved and Failed = %s, want one VALUE/shape at the second", renderFindings(fs))
	}
}

// The witness's reply observations are one per stage and variant: two replies of one stage at a step
// state the same (one page, which Check admits), replies of two stages differ, and a Separate pair's two
// variants differ within a stage (so the pair separates under the per-stage rule).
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

// DISC-E predicts what the witness can do: a pair's browser replies at a step can separate it when a reply
// of each is at one stage, or each ends on a final page; replies of different stages, not both final, are
// one run, and the pair is a design gap there.
func TestDiscE_RepliesCanDifferPerStageOrFinal(t *testing.T) {
	sp := Separate{A: "A", B: "B", From: 1}
	at := func(sc string) StepRef { return StepRef{Scenario: sc, Seq: 1} }
	reply := func(sc string, stage int, final bool) Obligation {
		return ObserveReply{At: at(sc), Reply: scenario.Reply{Node: sc, Stage: stage, Final: final}, Surface: Browser}
	}
	for name, c := range map[string]struct {
		obs  []Obligation
		want bool
	}{
		"one stage":                         {[]Obligation{reply("A", 1, false), reply("B", 1, false)}, true},
		"stages 1 and 2, only B final":      {[]Obligation{reply("A", 1, false), reply("B", 2, true)}, false},
		"stages 1 and 2, both final":        {[]Obligation{reply("A", 1, true), reply("B", 2, true)}, true},
		"B observes nothing":                {[]Obligation{reply("A", 1, true)}, false},
		"a machine reply is no observation": {[]Obligation{reply("A", 1, true), ObserveReply{At: at("B"), Reply: scenario.Reply{Stage: 1, Final: true}, Surface: Machine}}, false},
	} {
		if got := (unsat{obs: c.obs}).repliesCanDiffer(sp, at("A")); got != c.want {
			t.Errorf("%s: repliesCanDiffer = %v, want %v", name, got, c.want)
		}
	}
	if (unsat{obs: []Obligation{reply("A", 1, false), reply("B", 1, false)}}).repliesCanDiffer(sp, at("B")) {
		t.Error("the pair is judged once, at A's step; B's step is not judged again")
	}
}

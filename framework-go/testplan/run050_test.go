package testplan

import (
	"encoding/json"
	"slices"
	"testing"
)

// RUN-050: listGoverningEngine's only step is Authorize, which the Manager reads at decision `permitted`;
// `which-settlement` follows `permitted` with no call drawn between them, so it branches on the request the
// Manager already holds, not on the engine's answer (an intervening decision consumed it). The engine owes
// Separates on `permitted` (P1 against P3..P5), and none on `which-settlement`, nor on the capture use
// cases' `blank-new-or-existing` / `new-or-existing`, which follow `title-ok` the same way.
const run050Kit, run050Key = "recorded/run050.json", "listGoverningEngine"

func run050Separates(t *testing.T) map[string][]Separate {
	t.Helper()
	obs, err := Obligations(loadKit(t, run050Kit), run050Key)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]Separate{}
	for _, o := range obs {
		if sp, ok := o.(Separate); ok {
			out[sp.Decision] = append(out[sp.Decision], sp)
		}
	}
	return out
}

// TestWitness_OneAnswerPerBranch (item 2): the witness never states, at a step a decision reads, answers
// its scenarios' branches contradict. `permitted` reads Authorize: every scenario down one of its branches
// states the same answer, and the two branches' answers conflict. (Which answer is "permitted" is the
// guard's to say, prose the witness never reads: gate 7.) RUN-050's witness answered refused on P3 and P5
// and permitted on P4, all three down the same branch.
func TestWitness_OneAnswerPerBranch(t *testing.T) {
	p := loadKit(t, run050Kit)
	r := witnessOf(t, p, run050Key)
	f := formOf(t, p, run050Key)
	s, err := newSubject(newDesign(p), run050Key)
	if err != nil {
		t.Fatal(err)
	}
	byBranch := map[string]map[string]string{} // use case → branch target → the answer
	checked := 0
	for _, sf := range f.Scenarios {
		sn, _ := s.scenarioOf(sf.ID)
		k := slices.Index(sn.Path, "permitted")
		if k < 0 || len(sf.Steps) == 0 || sf.Steps[0].Op != "Authorize" {
			continue
		}
		ret, ok := r.Holes[sf.Steps[0].Expect.ID].(Returns)
		if !ok {
			t.Errorf("%s: Authorize expect %#v, want a Returns", sf.ID, r.Holes[sf.Steps[0].Expect.ID])
			continue
		}
		answer := decisionOf(t, ret) // the member the branch turns on (the free reason is generated per hole)
		if byBranch[sn.UseCase] == nil {
			byBranch[sn.UseCase] = map[string]string{}
		}
		branch := sn.Path[k+1]
		if prev, ok := byBranch[sn.UseCase][branch]; ok && prev != answer {
			t.Errorf("%s: Authorize answers %s, another scenario down branch %s answers %s", sf.ID, answer, branch, prev)
		}
		byBranch[sn.UseCase][branch] = answer
		checked++
	}
	for uc, answers := range byBranch {
		if len(answers) == 2 {
			var vs []string
			for _, v := range answers {
				vs = append(vs, v)
			}
			if vs[0] == vs[1] {
				t.Errorf("%s: both branches of permitted answer %s", uc, vs[0])
			}
		}
	}
	if checked < 10 {
		t.Fatalf("only %d Authorize steps checked: vacuous", checked)
	}
	if fs := checkRecord(t, p, run050Key, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("witness findings = %s", renderFindings(fs))
	}
}

// TestSeparate_VariantsFollowBranches (item 2): the variants DISC-E judges a pair at and the witness
// generates at (separateVariants, one predicate) follow the branches of a decision that reads the step:
// settle-todos P2..P5 take one branch of `permitted`, P1 the other.
func TestSeparate_VariantsFollowBranches(t *testing.T) {
	p := loadKit(t, run050Kit)
	s, err := newSubject(newDesign(p), run050Key)
	if err != nil {
		t.Fatal(err)
	}
	obs, err := Obligations(p, run050Key)
	if err != nil {
		t.Fatal(err)
	}
	vs := s.separateVariants(obs)
	at := func(scn string) int { return variantAt(vs, scn, 1) }
	// P2 takes the same branch as P3..P5 and is in no Separate with P1 (its ops differ): one branch, one
	// variant all the same.
	if at("settle-todos-P2") != at("settle-todos-P3") || at("settle-todos-P3") != at("settle-todos-P4") || at("settle-todos-P4") != at("settle-todos-P5") {
		t.Errorf("one branch, variants P2 %d P3 %d P4 %d P5 %d: want one", at("settle-todos-P2"), at("settle-todos-P3"), at("settle-todos-P4"), at("settle-todos-P5"))
	}
	if at("settle-todos-P1") == at("settle-todos-P3") {
		t.Errorf("two branches, one variant %d", at("settle-todos-P1"))
	}
}

// TestSeparate_IntervenedDecisionOwesNothing (item 1): a Separate is owed from the subject's step only when
// that step is the decision's nearest predecessor read, with no other decision between them.
func TestSeparate_IntervenedDecisionOwesNothing(t *testing.T) {
	seps := run050Separates(t)
	for _, d := range []string{"which-settlement", "blank-new-or-existing", "new-or-existing"} {
		if len(seps[d]) > 0 {
			t.Errorf("Separates on %s = %+v, want none: an earlier decision consumed the engine's answer", d, seps[d])
		}
	}
	// The decisions that read the engine's answer directly are still held.
	for _, want := range []Separate{
		{A: "settle-todos-P1", B: "settle-todos-P3", Decision: "permitted", From: 1},
		{A: "settle-todos-P1", B: "settle-todos-P4", Decision: "permitted", From: 1},
		{A: "settle-todos-P1", B: "settle-todos-P5", Decision: "permitted", From: 1},
		{A: "agent-settles-todos-P1", B: "agent-settles-todos-P5", Decision: "permitted", From: 1},
		{A: "capture-a-todo-P1", B: "capture-a-todo-P3", Decision: "title-ok", From: 2},
	} {
		found := false
		for _, sp := range seps[want.Decision] {
			found = found || sp == want
		}
		if !found {
			t.Errorf("missing %+v (got %+v)", want, seps[want.Decision])
		}
	}
}

// decisionOf is the decision member a Returns states.
func decisionOf(t *testing.T, r Returns) string {
	t.Helper()
	var v struct {
		Decision string `json:"decision"`
	}
	if err := json.Unmarshal(r.Value, &v); err != nil {
		t.Fatal(err)
	}
	return v.Decision
}

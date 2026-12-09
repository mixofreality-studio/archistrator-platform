package testplan

import (
	"reflect"
	"testing"
)

// A scenario the fill leaves incomplete (IncompleteScenarios: an unanswered hole on the current form) never
// runs, so it kills nothing and separates nothing, whatever it answers; on a stale fill the plan is judged
// whole (Task 6.12b fix M-1).
func TestDisc_IncompleteScenarioKillsAndSeparatesNothing(t *testing.T) {
	f := synthForm(StepForm{Seq: 1}, StepForm{Seq: 2})
	f.Digest = "current"
	sep := Separate{A: "a", B: "b", Decision: "d", From: 1}
	r := TestPlanRecord{FormDigest: "current", Holes: map[HoleID]Fill{
		ExpectHole("a", 1): returnsOf(`{"n":1}`), ExpectHole("a", 2): returnsOf(`{"n":1}`),
		ExpectHole("b", 1): returnsOf(`{"n":2}`), ExpectHole("b", 2): returnsOf(`{"n":2}`),
	}}
	if !killed(f, r, IncompleteScenarios(f, r), "X") || !separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("the whole fill kills X and separates a from b")
	}
	delete(r.Holes, ExpectHole("b", 2))
	if got := IncompleteScenarios(f, r); !reflect.DeepEqual(got, map[string][]HoleID{"b": {ExpectHole("b", 2)}}) {
		t.Fatalf("IncompleteScenarios = %v, want b missing its step-2 expect", got)
	}
	if separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("an incomplete scenario separates, want not: it never runs")
	}
	stale := r
	stale.FormDigest = "stale"
	if len(IncompleteScenarios(f, stale)) != 0 || !separated(f, stale, IncompleteScenarios(f, stale), sep) {
		t.Fatal("a stale fill is judged whole: no scenario is incomplete, and b's answers separate it from a")
	}
	delete(r.Holes, ExpectHole("a", 1))
	if killed(f, r, IncompleteScenarios(f, r), "X") {
		t.Fatal("only incomplete scenarios kill X, yet it counts as killed")
	}
	stale.FormDigest = "stale"
	if !killed(f, stale, IncompleteScenarios(f, stale), "X") {
		t.Fatal("a stale fill is judged whole: its answers kill X")
	}
}

// Reason is bounded: the count of unanswered holes and the first IncompleteShown of them.
func TestIncomplete_ReasonIsBounded(t *testing.T) {
	var holes []HoleID
	for i := range IncompleteShown + 2 {
		holes = append(holes, ExpectHole("s", i+1))
	}
	got := Incomplete{Holes: holes}.Reason()
	if want := "incomplete plan: 7 unanswered hole(s): s/s1/expect, s/s2/expect, s/s3/expect, s/s4/expect, s/s5/expect, …"; got != want {
		t.Fatalf("Reason = %q, want %q", got, want)
	}
	if got := (Incomplete{Holes: holes[:1]}).Reason(); got != "incomplete plan: 1 unanswered hole(s): s/s1/expect" {
		t.Fatalf("Reason of one hole = %q", got)
	}
}

// IncompleteScenarios names the principal hole of a missing actor only on the scenarios that run
// something as it: a step, or an answer choosing it (a setup call's as, a principal option).
func TestIncompleteScenarios_MissingPrincipalByUse(t *testing.T) {
	f := synthForm(StepForm{Seq: 1})
	f.Digest = "d"
	f.Principals = []Hole{{ID: "principal/agent", Kind: HoleKindPrincipal, Accepts: []FillKind{FillPrincipal}}}
	f.Scenarios[0].Setup = Hole{ID: SetupHole("a"), Kind: HoleKindSetup, Accepts: []FillKind{FillSetup}}
	r := TestPlanRecord{FormDigest: "d", Holes: map[HoleID]Fill{
		ExpectHole("a", 1): returnsOf(`{"n":1}`), ExpectHole("b", 1): returnsOf(`{"n":2}`),
		SetupHole("a"): Setup{Calls: []SetupCall{{Op: "setup:x.Y", As: "agent"}}},
	}}
	if got := IncompleteScenarios(f, r); !reflect.DeepEqual(got, map[string][]HoleID{"a": {"principal/agent"}}) {
		t.Fatalf("IncompleteScenarios = %v, want only a (its setup runs as agent)", got)
	}
	r.Principals = map[string]Principal{"agent": {Subject: "s"}}
	if got := IncompleteScenarios(f, r); len(got) != 0 {
		t.Fatalf("IncompleteScenarios = %v with every principal answered, want none", got)
	}
}

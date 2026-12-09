package testplan

import (
	"slices"
	"strings"
)

// IncompleteScenarios is the one predicate of an incomplete scenario (Task 6.12b): by scenario id, the
// holes that leave a scenario of fill r unable to run, in form order. They are the principal hole of
// every actor the fill gives no principal that the scenario runs something as (a step, a setup call, a
// mint, a probe, its browser), then every top-level hole of the scenario that takes an answer the fill
// does not give.
//
// It holds only for a fill of the current form (r.FormDigest == f.Digest): a stale fill is STALE's, and
// is judged whole. Check refuses every unanswered hole at a plan write (no waiver covers one), so an
// incomplete scenario exists only in committed legacy state. testgen.Lower skips it (DerivedSkip
// Incomplete), and DISC counts neither its kills nor its separations: a test that never runs kills
// nothing (unlike a WaitsOn skip, a transient wait on another activity whose assertions are whole).
//
// A missing NESTED answer (a hole of a chosen option: a mint's inputs or principal, a probe's expect) does
// not make a scenario incomplete: the top-level hole is answered, so the answer is malformed, not absent.
// Lower refuses it and fails the plan, as Check does at every write; migrate.ConvertPlan never writes a
// partial nested answer (a Choose it cannot answer whole is left unanswered at the top).
func IncompleteScenarios(f PlanForm, r TestPlanRecord) map[string][]HoleID {
	out := map[string][]HoleID{}
	if r.FormDigest != f.Digest {
		return out
	}
	missing := map[string]bool{}
	for _, h := range f.Principals {
		if actor, _ := principalActor(h.ID); !hasPrincipal(r, actor) {
			missing[actor] = true
		}
	}
	for _, sf := range f.Scenarios {
		if sf.Skip != nil {
			continue // the platform's own skip: it has no holes
		}
		if holes := incompleteHoles(f, r, sf, missing); len(holes) > 0 {
			out[sf.ID] = holes
		}
	}
	return out
}

// hasPrincipal: the fill gives actor a principal.
func hasPrincipal(r TestPlanRecord, actor string) bool {
	_, ok := r.Principals[actor]
	return ok
}

// incompleteHoles is IncompleteScenarios' list for one scenario.
func incompleteHoles(f PlanForm, r TestPlanRecord, sf ScenarioForm, missing map[string]bool) []HoleID {
	var keys []string
	for _, st := range sf.Steps {
		keys = append(keys, st.Principal)
	}
	var unanswered []HoleID
	for _, h := range ScenarioHoles(sf) {
		a, answered := r.Holes[h.ID]
		switch {
		case answered:
			keys = append(keys, runsAs(a)...)
		case len(h.Accepts) > 0:
			unanswered = append(unanswered, h.ID)
		}
	}
	var out []HoleID
	for _, h := range f.Principals {
		if actor, _ := principalActor(h.ID); missing[actor] && slices.Contains(keys, actor) {
			out = append(out, h.ID)
		}
	}
	return append(out, unanswered...)
}

// runsAs is every principal or extra-subject key an answer runs a call as: a setup call's As, and the
// key of every principal option a Choose (a browser, a mint's or a probe's "as" hole) chooses, nested
// choices included.
func runsAs(a Fill) []string {
	switch v := a.(type) {
	case Setup:
		var out []string
		for _, c := range v.Calls {
			out = append(out, c.As)
		}
		return out
	case Choose:
		var out []string
		if key, ok := strings.CutPrefix(string(v.Option), "principal:"); ok {
			out = append(out, key)
		}
		for _, n := range v.Holes {
			out = append(out, runsAs(n)...)
		}
		return out
	case Literal, Ref, Omit, Returns, Fails, Succeeds, Principal, UIActions, UIObservations, Env, Subjects:
	}
	return nil
}

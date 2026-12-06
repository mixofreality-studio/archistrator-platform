package testplan

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// The sub-codes of phase 6 (SPEC §5.8, §5.11), the plan's DISC: the ∀ form of the evaluator whose ∃ form
// is DISC-E (CodeDiscNoKill, CodeDiscSeparate).
const (
	CodeDiscKill         = "DISC/kill"     // an op no assertion of the plan kills under its null
	CodeDiscSeparateFill = "DISC/separate" // a Separate pair the plan asserts identically at and after its step
)

// killed reports Kill(op) over a filled plan (SPEC §5.11): some step on op, in some scenario, has a
// decidable kill. An assertion the evaluator cannot decide (absent, of a kind its hole does not accept, an
// undecidable zero) kills nothing.
//   - k1: the step's expect is a Fails (the null returns a nil error).
//   - k2: the step's expect is a Returns its null result does not satisfy (returnsKill: the one predicate
//     DISC-E's ∃ shares).
//   - k3: the step's effect chooses one of its probes (the differential reads the unchanged state).
//   - k4: a browser step's replies observe something other than the gesture's own control state (the web
//     null nulls the server op; only what the server confirms can fail).
func killed(f PlanForm, r TestPlanRecord, op string) bool {
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			if st.Op == op && stepKillsOp(f, r, st) {
				return true
			}
		}
	}
	return false
}

func stepKillsOp(f PlanForm, r TestPlanRecord, st StepForm) bool {
	expect := r.Holes[st.Expect.ID]
	if _, ok := expect.(Fails); ok && slices.Contains(st.Expect.Accepts, FillFails) {
		return true // k1
	}
	if v, ok := expect.(Returns); ok && slices.Contains(st.Expect.Accepts, FillReturns) && returnsKill(f.Schemas[st.Expect.Schema], v.Value) {
		return true // k2
	}
	if _, ok := chosenProbe(r, st); ok {
		return true // k3
	}
	return repliesKill(r, st) // k4
}

// chosenProbe is the probe option step st's effect chooses, when it chooses one the hole offers.
func chosenProbe(r TestPlanRecord, st StepForm) (Option, bool) {
	if st.Effect == nil {
		return Option{}, false
	}
	ch, ok := r.Holes[st.Effect.ID].(Choose)
	if !ok {
		return Option{}, false
	}
	return optionIn(st.Effect.Options, ch.Option)
}

// repliesKill is k4: a reply of step st observes something the gesture alone does not make true. The
// gesture's own control state is what its actions show the instant they land (LayerAObservables).
func repliesKill(r TestPlanRecord, st StepForm) bool {
	own := gestureState(r, st)
	pastGesture := func(o methodcheck.UIObservable) bool {
		return !slices.ContainsFunc(own, func(x methodcheck.UIObservable) bool { return reflect.DeepEqual(x, o) })
	}
	return slices.ContainsFunc(st.Replies, func(h Hole) bool {
		obs, ok := r.Holes[h.ID].(UIObservations)
		return ok && observable(h) && slices.ContainsFunc(obs.Items, pastGesture)
	})
}

// gestureState is what step st's gesture (its act hole's actions) shows the instant it lands.
func gestureState(r TestPlanRecord, st StepForm) []methodcheck.UIObservable {
	var own []methodcheck.UIObservable
	for _, h := range st.Inputs {
		acts, ok := r.Holes[h.ID].(UIActions)
		if !ok || h.Kind != HoleKindAct {
			continue
		}
		for _, a := range acts.Items {
			own = append(own, methodcheck.LayerAObservables(a)...)
		}
	}
	return own
}

// separated reports Separate(A, B, d) over a filled plan (SPEC §5.11): at some step at or after From, an
// assertion of A and the same assertion of B differ as JSON values. Assertions are the step's own expect
// (a Returns value, a Fails code, or Succeeds against either: where the result cannot vary, the pair
// separates by Fails, as the witness does), its probe's expectation, and its replies' observations. An
// assertion one of them lacks is undecidable and separates nothing.
func separated(f PlanForm, r TestPlanRecord, s Separate) bool {
	a, okA := scenarioFormOf(f, s.A)
	b, okB := scenarioFormOf(f, s.B)
	if !okA || !okB {
		return false
	}
	for _, sa := range a.Steps {
		if sa.Seq < s.From {
			continue
		}
		if sb, ok := stepFormAt(b, sa.Seq); ok && assertionsDiffer(r, sa, sb) {
			return true
		}
	}
	return false
}

func scenarioFormOf(f PlanForm, id string) (ScenarioForm, bool) {
	i := slices.IndexFunc(f.Scenarios, func(sf ScenarioForm) bool { return sf.ID == id })
	if i < 0 {
		return ScenarioForm{}, false
	}
	return f.Scenarios[i], true
}

func stepFormAt(sf ScenarioForm, seq int) (StepForm, bool) {
	i := slices.IndexFunc(sf.Steps, func(st StepForm) bool { return st.Seq == seq })
	if i < 0 {
		return StepForm{}, false
	}
	return sf.Steps[i], true
}

// assertionsDiffer: steps a and b (one seq of a Separate pair) assert differently.
func assertionsDiffer(r TestPlanRecord, a, b StepForm) bool {
	if fillsDiffer(r.Holes[a.Expect.ID], r.Holes[b.Expect.ID]) {
		return true
	}
	if pa, okA := chosenProbe(r, a); okA {
		if pb, okB := chosenProbe(r, b); okB && fillsDiffer(chosenProbeExpect(r, a, pa), chosenProbeExpect(r, b, pb)) {
			return true
		}
	}
	for _, ha := range a.Replies { // the same reply node: the same suffix after each step's prefix
		suffix := strings.TrimPrefix(string(ha.ID), stepHolePrefix(a))
		i := slices.IndexFunc(b.Replies, func(hb Hole) bool { return string(hb.ID) == stepHolePrefix(b)+suffix })
		if i >= 0 && fillsDiffer(r.Holes[ha.ID], r.Holes[b.Replies[i].ID]) {
			return true
		}
	}
	return false
}

// stepHolePrefix is the hole-id prefix of step st (<scenario>/s<seq>), read off its expect hole.
func stepHolePrefix(st StepForm) string { return strings.TrimSuffix(string(st.Expect.ID), "/expect") }

// chosenProbeExpect is the fill of probe option o's expect, chosen at step st's effect.
func chosenProbeExpect(r TestPlanRecord, st StepForm, o Option) Fill {
	h, ok := optionExpect(o)
	if !ok {
		return nil
	}
	return r.Holes[st.Effect.ID].(Choose).Holes[h.ID]
}

// fillsDiffer: two present assertions with different wire forms (sameFill).
func fillsDiffer(a, b Fill) bool { return a != nil && b != nil && !sameFill(a, b) }

// ---- phase 6 in Check ----

// disc is phase 6: one DISC/kill per op of the plan no assertion kills, one DISC/separate per Separate
// pair asserted identically. It judges only obligations whose assertion holes earlier phases all admit:
// one with a refused (or missing) assertion hole is not reported, since that hole's finding comes first
// and its fix may meet it. killed and separated read only those holes, so the fill is judged as written.
func (c *checker) disc() {
	refused := c.refusedHoles()
	for _, o := range c.obs {
		c.judgeDisc(o, refused)
	}
}

// judgeDisc judges one DISC obligation; any other obligation is an earlier phase's.
func (c *checker) judgeDisc(o Obligation, refused func(HoleID) bool) {
	switch o := o.(type) {
	case Kill:
		if steps := c.stepsOn(o.Op); judgeable(steps, refused) && !killed(c.f, c.r, o.Op) {
			c.killFinding(o.Op, steps)
		}
	case Separate:
		if steps := c.separateSteps(o); judgeable(steps, refused) && !separated(c.f, c.r, o) {
			c.separateFinding(o, steps)
		}
	case ObserveEffect, ObserveReply, Precondition, RunAs:
	}
}

// judgeable: the obligation has steps, and no assertion hole of theirs is refused.
func judgeable(steps []StepForm, refused func(HoleID) bool) bool {
	return len(steps) > 0 && !slices.ContainsFunc(steps, func(st StepForm) bool { return slices.ContainsFunc(assertionHoles(st), refused) })
}

// refusedHoles is whether a top-level hole, or a hole nested in it, has an Error of phases 1–5.
func (c *checker) refusedHoles() func(HoleID) bool {
	at := c.refusedLoci()
	return func(id HoleID) bool {
		return slices.ContainsFunc(at, func(h HoleID) bool { return h == id || strings.HasPrefix(string(h), string(id)+"/") })
	}
}

// refusedLoci is the hole of every Error of phases 1–5.
func (c *checker) refusedLoci() []HoleID {
	fs := slices.Clone(c.dec.findings)
	for ph := range phaseDisc {
		for _, e := range c.out[ph] {
			fs = append(fs, e.f)
		}
	}
	var at []HoleID
	for _, f := range fs {
		if h, ok := f.at.(HoleLocus); ok && isError(f) {
			at = append(at, h.Hole)
		}
	}
	return at
}

// stepsOn is every step of the form on op, in form order.
func (c *checker) stepsOn(op string) []StepForm {
	var out []StepForm
	for _, sf := range c.f.Scenarios {
		for _, st := range sf.Steps {
			if st.Op == op {
				out = append(out, st)
			}
		}
	}
	return out
}

// separateSteps is the later scenario's steps at and after From, then the earlier one's.
func (c *checker) separateSteps(s Separate) []StepForm {
	var out []StepForm
	for _, id := range []string{s.B, s.A} {
		sf, _ := scenarioFormOf(c.f, id)
		for _, st := range sf.Steps {
			if st.Seq >= s.From {
				out = append(out, st)
			}
		}
	}
	return out
}

// assertionHoles is every hole of step st that states or drives an assertion: its expect, its effect,
// its replies and its gesture.
func assertionHoles(st StepForm) []HoleID {
	out := []HoleID{st.Expect.ID}
	if st.Effect != nil {
		out = append(out, st.Effect.ID)
	}
	for _, h := range st.Replies {
		out = append(out, h.ID)
	}
	for _, h := range st.Inputs {
		if h.Kind == HoleKindAct {
			out = append(out, h.ID)
		}
	}
	return out
}

// observable: reply hole h takes UI observations (the harness can observe the reply).
func observable(h Hole) bool { return slices.Contains(h.Accepts, FillUIObservations) }

// killFinding is DISC/kill on op, at its first step's expect: the plan may kill it at any of its steps.
func (c *checker) killFinding(op string, steps []StepForm) {
	zero := ZeroResult(c.f.Schemas[steps[0].Expect.Schema])
	null := "no result"
	if zero != nil {
		null = "the zero result " + string(zero)
	}
	var rs []PlanRemedy
	for _, st := range steps {
		rs = append(rs, killRemedies(st, zero)...)
	}
	if len(rs) == 0 { // the design admits no kill (DISC-E's to report): the expects are still the plan's to fill
		for _, st := range steps {
			rs = append(rs, FillHole{Hole: st.Expect.ID, Constraint: "an outcome its null does not satisfy"})
		}
	}
	msg := fmt.Sprintf("no assertion of the plan kills %s: under its null (%s, a nil error, no effect) every step on it still passes, so the plan cannot tell a broken %s from a working one; "+
		"assert, at one of its steps, a Returns the null does not satisfy, a Fails, an effect probe or a server-confirmed observation", op, null, op)
	c.out[phaseDisc] = append(c.out[phaseDisc], entry{f: planFinding(DISC, CodeDiscKill, steps[0].Expect.ID, msg, rs[0], rs[1:]...)})
}

// killRemedies is what kills op at step st: an expect that kills (k1, k2), a probe (k3), an observation
// past the gesture (k4).
func killRemedies(st StepForm, zero json.RawMessage) []PlanRemedy {
	var rs []PlanRemedy
	if kills := expectKills(st.Expect, zero); kills != "" {
		rs = append(rs, FillHole{Hole: st.Expect.ID, Constraint: kills})
	}
	if st.Effect != nil && len(st.Effect.Options) > 0 {
		rs = append(rs, PickOption{Hole: st.Effect.ID, Options: optionIDs(st.Effect.Options)})
	}
	for _, h := range st.Replies {
		if observable(h) {
			rs = append(rs, FillHole{Hole: h.ID, Constraint: "an observation the server confirms, not the gesture's own control state"})
		}
	}
	return rs
}

// expectKills is the outcomes of expect hole h that kill its op (k1, k2), or "" when it accepts none.
func expectKills(h Hole, zero json.RawMessage) string {
	var kills []string
	switch {
	case slices.Contains(h.Accepts, FillReturns) && zero != nil:
		kills = append(kills, "a Returns its null result "+string(zero)+" does not satisfy")
	case slices.Contains(h.Accepts, FillReturns):
		kills = append(kills, "a Returns its null result does not satisfy")
	}
	if slices.Contains(h.Accepts, FillFails) {
		kills = append(kills, "a Fails")
	}
	return strings.Join(kills, ", or ")
}

// separateFinding is DISC/separate at the later scenario's first step at or after From.
func (c *checker) separateFinding(s Separate, steps []StepForm) {
	var rs []PlanRemedy
	for _, st := range steps {
		if !strings.HasPrefix(string(st.Expect.ID), s.B+"/") {
			break // B's steps come first
		}
		rs = append(rs, separateRemedies(s, st)...)
	}
	if len(rs) == 0 { // the design admits no difference (DISC-E's to report): B's expect is still the plan's
		rs = append(rs, FillHole{Hole: steps[0].Expect.ID, Constraint: "an outcome that differs from " + s.A + "'s"})
	}
	msg := fmt.Sprintf("%s and %s take different branches of decision %s, but assert the same at and after step %d, so an implementation that ignores the decision passes both; "+
		"make an assertion of %s differ from %s's", s.A, s.B, s.Decision, s.From, s.B, s.A)
	c.out[phaseDisc] = append(c.out[phaseDisc], entry{f: planFinding(DISC, CodeDiscSeparateFill, steps[0].Expect.ID, msg, rs[0], rs[1:]...)})
}

// separateRemedies is what can make step st of the later scenario B assert differently from A's.
func separateRemedies(s Separate, st StepForm) []PlanRemedy {
	from := fmt.Sprintf(" differs from %s's at step %d", s.A, st.Seq)
	var rs []PlanRemedy
	if slices.ContainsFunc(st.Expect.Accepts, func(k FillKind) bool { return k == FillReturns || k == FillFails }) {
		rs = append(rs, FillHole{Hole: st.Expect.ID, Constraint: "an outcome that" + from})
	}
	if st.Effect != nil && len(st.Effect.Options) > 0 {
		rs = append(rs, FillHole{Hole: st.Effect.ID, Constraint: "a probe whose expectation" + from})
	}
	for _, h := range st.Replies {
		if observable(h) {
			rs = append(rs, FillHole{Hole: h.ID, Constraint: "observations: what the actor is shown" + from})
		}
	}
	return rs
}

package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// The sub-codes of phase 6 (SPEC §5.8, §5.11), the plan's DISC: the ∀ form of the evaluator whose ∃ form
// is DISC-E (CodeDiscNoKill, CodeDiscSeparate).
const (
	CodeDiscKill         = "DISC/kill"     // an op no assertion of the plan kills under its null
	CodeDiscSeparateFill = "DISC/separate" // a Separate pair the plan asserts identically at and after its step
)

// KillVerdicts is DISC's static verdict over r, a filled plan of contract, by op: for every op the plan owes
// a Kill, whether some step on it kills it under its null (killed: k1–k4, over the scenarios that run; an
// incomplete scenario kills nothing). An op the plan owes no Kill has no entry. The runtime discrimination
// (TP-DISCRIMINATE) is judged against it: gate 9 (SPEC §12.9) fails a release whose static verdict and
// runtime verdict disagree. A contract whose form or obligations the design cannot derive is an error.
func KillVerdicts(p methodcheck.Project, contract string, r TestPlanRecord) (map[string]bool, error) {
	d := newDesign(p)
	f, err := planFormWith(d, contract, d.capabilities())
	if err != nil {
		return nil, err
	}
	obs, err := planObligations(d, contract)
	if err != nil {
		return nil, err
	}
	incomplete := IncompleteScenarios(f, r)
	out := map[string]bool{}
	for _, o := range obs {
		if k, ok := o.(Kill); ok {
			out[k.Op] = killed(f, r, incomplete, k.Op)
		}
	}
	return out, nil
}

// killed reports Kill(op) over a filled plan (SPEC §5.11): some step on op, in some scenario, has a
// decidable kill. An assertion the evaluator cannot decide (absent, of a kind its hole does not accept, an
// undecidable zero) kills nothing.
//   - k1: the step's expect is a Fails (the null returns a nil error). A browser step's expect accepts
//     nothing (the page never returns), so k1 and k2 never kill a browser op.
//   - k2: the step's expect is a Returns its null result does not satisfy (returnsKill: the one predicate
//     DISC-E's ∃ shares).
//   - k3: the step's effect chooses one of its probes (the differential reads the unchanged state); a
//     probe that reads the step's own result has no differential, and kills only by k3′: its Returns
//     states a value the step wrote (k3Prime). Under the null nothing is written and each scenario starts
//     from fresh state, so the read cannot answer it.
//   - k4: a browser step's replies observe something other than the gesture's own state (ownState: the
//     web null nulls the server op, never the page; only what the server confirms can fail).
//
// A kill counts in every scenario, skipped (WaitsOn) or not: that derived skip (SPEC §8) is transient, the
// scenario waiting on another component's activity to integrate, so the plan is judged whole, and the
// runtime discrimination (TP-DISCRIMINATE) covers the scenario once it runs. An incomplete scenario
// (IncompleteScenarios, Task 6.12b) is the exception: it has no complete assertion set and never runs, so
// it kills nothing. incomplete is IncompleteScenarios(f, r), computed once by the caller for every
// obligation it judges.
func killed(f PlanForm, r TestPlanRecord, incomplete map[string][]HoleID, op string) bool {
	for _, sf := range f.Scenarios {
		if _, never := incomplete[sf.ID]; never {
			continue
		}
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
	if _, ok := chosenProbe(r, st); ok && (!probeReadsOwnStep(r, st) || k3Prime(f, r, st)) && !probeVacuous(f, r, st) {
		return true // k3, or k3′ for a probe of the step's own result; never a probe the plan says did not change
	}
	return repliesKill(r, st) // k4
}

// k3Prime is k3′ (RUN-047 review): the probe step st's effect chooses reads the step's own minted id
// (its own-result refs land only on minted-id parameters, Hole.Minted value), and its Returns states,
// at an answer member of the same identity as a step parameter (Option.Echoes), the value the step
// wrote there from a literal input. A written scalar counts only when fresh: none of the scenario's setup
// calls or earlier steps writes it too (under the step's null, they would still have written it).
func k3Prime(f PlanForm, r TestPlanRecord, st StepForm) bool {
	o, ok := chosenProbe(r, st)
	if !ok || !ownRefsOnMintedIDs(r, st, o) {
		return false
	}
	ret, ok := chosenProbeExpect(r, st, o).(Returns)
	if !ok {
		return false
	}
	stated, err := decodeJSON(ret.Value)
	if err != nil {
		return false
	}
	stale := staleWritten(f, r, st)
	return slices.ContainsFunc(slices.Sorted(maps.Keys(o.Echoes)), func(param string) bool {
		written, ok := stepLiteral(r, st, param)
		return ok && echoesWritten(o.Echoes[param], stated, written, stale)
	})
}

// echoesWritten: stated (a probe's Returns) holds, at one of the echo paths, a fresh value of written.
func echoesWritten(paths []string, stated, written any, stale map[string]bool) bool {
	return slices.ContainsFunc(paths, func(text string) bool {
		path, ok := mintedPath(text)
		return ok && slices.ContainsFunc(valuesAt(stated, path), func(v any) bool { return writtenIn(written, v, stale) })
	})
}

// ownRefsOnMintedIDs: every input of probe choice o that refs step st's own result is a minted-id
// parameter (its hole's Minted is value): the probe is keyed by the id the step minted.
func ownRefsOnMintedIDs(r TestPlanRecord, st StepForm, o Option) bool {
	ch := r.Holes[st.Effect.ID].(Choose)
	for _, h := range o.Holes {
		if ref, ok := ch.Holes[h.ID].(Ref); ok && refOfStep(ref, st.Seq) && !slices.Contains(h.Minted, mintedValue) {
			return false
		}
	}
	return true
}

// stepLiteral is the decoded literal step st answers its input param with.
func stepLiteral(r TestPlanRecord, st StepForm, param string) (any, bool) {
	for _, h := range st.Inputs {
		if lastSegment(h.ID) != param {
			continue
		}
		if lit, ok := r.Holes[h.ID].(Literal); ok {
			v, err := decodeJSON(lit.JSON)
			return v, err == nil
		}
	}
	return nil, false
}

// staleWritten is every non-zero scalar the scenario of step st writes before it: its setup calls' literal
// inputs and its earlier steps' literal inputs, as canonical JSON.
func staleWritten(f PlanForm, r TestPlanRecord, st StepForm) map[string]bool {
	out := map[string]bool{}
	for _, fill := range writtenBefore(f, r, st) {
		for _, s := range literalScalars(fill) {
			out[s] = true
		}
	}
	return out
}

// writtenBefore is every input fill of step st's scenario before it: its setup calls' and its earlier
// steps'.
func writtenBefore(f PlanForm, r TestPlanRecord, st StepForm) []Fill {
	scn, _, _ := strings.Cut(string(st.Expect.ID), "/")
	var fills []Fill
	if setup, ok := r.Holes[SetupHole(scn)].(Setup); ok {
		for _, c := range setup.Calls {
			fills = append(fills, slices.Collect(maps.Values(c.Inputs))...)
		}
	}
	i := slices.IndexFunc(f.Scenarios, func(sf ScenarioForm) bool { return sf.ID == scn })
	if i < 0 {
		return fills
	}
	for _, earlier := range f.Scenarios[i].Steps {
		if earlier.Seq >= st.Seq {
			break
		}
		for _, h := range earlier.Inputs {
			fills = append(fills, r.Holes[h.ID])
		}
	}
	return fills
}

// literalScalars is every non-zero scalar of a Literal fill (scalarLeaves); nothing for any other fill.
func literalScalars(fill Fill) []string {
	lit, ok := fill.(Literal)
	if !ok {
		return nil
	}
	v, err := decodeJSON(lit.JSON)
	if err != nil {
		return nil
	}
	return scalarLeaves(v)
}

// valuesAt is every value a decoded JSON value holds at path (an index stands for every element).
func valuesAt(v any, path []PathSeg) []any {
	if len(path) == 0 {
		return []any{v}
	}
	var next []any
	switch s := path[0].(type) {
	case Member:
		if m, ok := v.(map[string]any); ok {
			if x, has := m[s.Name]; has {
				next = []any{x}
			}
		}
	case Index:
		next, _ = v.([]any)
	}
	var out []any
	for _, x := range next {
		out = append(out, valuesAt(x, path[1:])...)
	}
	return out
}

// writtenIn: stated (a value the probe's Returns states) carries a fresh non-zero scalar of written at the
// same place: equal scalars, or, for objects, a shared member that does.
func writtenIn(written, stated any, stale map[string]bool) bool {
	if w, ok := written.(map[string]any); ok {
		st, ok := stated.(map[string]any)
		return ok && slices.ContainsFunc(slices.Collect(maps.Keys(w)), func(k string) bool {
			sv, has := st[k]
			return has && writtenIn(w[k], sv, stale)
		})
	}
	ws, ok := writtenScalar(written)
	ss, sok := writtenScalar(stated)
	return ok && sok && ws == ss && !stale[ws]
}

// scalarLeaves is every non-zero scalar of a decoded JSON value (a non-empty string, a non-zero number,
// true), as canonical JSON: what a null answer (zero values, empty lists) never carries.
func scalarLeaves(v any) []string {
	var out []string
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			out = append(out, scalarLeaves(x[k])...)
		}
	case []any:
		for _, e := range x {
			out = append(out, scalarLeaves(e)...)
		}
	default:
		if s, ok := writtenScalar(v); ok {
			out = append(out, s)
		}
	}
	return out
}

// writtenScalar is a scalar a write carries (a non-empty string, a non-zero number, true), as canonical JSON.
func writtenScalar(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		raw, err := json.Marshal(x)
		return string(raw), err == nil && x != ""
	case json.Number:
		f, err := x.Float64()
		return strconv.FormatFloat(f, 'g', -1, 64), err == nil && f != 0
	case bool:
		return "true", x
	}
	return "", false
}

// probeReadsOwnStep: the probe step st's effect chooses takes an input from st's own result or its own
// probe's. The generated test makes no differential of such a probe (testgen's stepProbe: it cannot read
// the state before a result it reads exists), so under the null it reads with a zero id and may pass:
// it kills nothing.
func probeReadsOwnStep(r TestPlanRecord, st StepForm) bool {
	ch, ok := r.Holes[st.Effect.ID].(Choose)
	if !ok {
		return false
	}
	for _, f := range ch.Holes {
		if ref, ok := f.(Ref); ok && refOfStep(ref, st.Seq) {
			return true
		}
	}
	return false
}

// refOfStep: ref names step seq's own result or its probe's.
func refOfStep(ref Ref, seq int) bool {
	from, _, err := ParseRefTargetID(ref.Target)
	if err != nil {
		return false
	}
	switch s := from.(type) {
	case StepResult:
		return s.Seq == seq
	case ProbeResult:
		return s.Seq == seq
	case SetupResult, PlanLiteral:
	}
	return false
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

// repliesKill is k4: a reply of step st observes something that is not the gesture's own state
// (ownState).
func repliesKill(r TestPlanRecord, st StepForm) bool {
	acts := gesture(r, st)
	pastGesture := func(o methodcheck.UIObservable) bool { return !ownState(acts, o) }
	return slices.ContainsFunc(st.Replies, func(h Hole) bool {
		obs, ok := r.Holes[h.ID].(UIObservations)
		return ok && observable(h) && slices.ContainsFunc(obs.Items, pastGesture)
	})
}

// gesture is step st's actions (its act hole's).
func gesture(r TestPlanRecord, st StepForm) []methodcheck.UIAction {
	var acts []methodcheck.UIAction
	for _, h := range st.Inputs {
		if a, ok := r.Holes[h.ID].(UIActions); ok && h.Kind == HoleKindAct {
			acts = append(acts, a.Items...)
		}
	}
	return acts
}

// separated reports Separate(A, B, d) over a filled plan (SPEC §5.11, with the 6.3 erratum ruled by the
// controller: "differ" is read under subset semantics): at some step at or after From, an assertion of A
// and the same assertion of B conflict, so no one outcome satisfies both (fillsConflict). Assertions are
// the step's own expect (a Returns value, a Fails code, or Succeeds: where the result cannot vary, the pair
// separates by Fails, as the witness does), the expectation of the probe both chose (different probes do
// not separate on their own), and its replies' observations. A superset, an added member or a reordered
// observation list conflicts with nothing. An assertion one of them lacks is undecidable and separates
// nothing. An incomplete scenario (incomplete: IncompleteScenarios(f, r), as killed takes it) never
// runs, so it separates from nothing.
func separated(f PlanForm, r TestPlanRecord, incomplete map[string][]HoleID, s Separate) bool {
	a, okA := scenarioFormOf(f, s.A)
	b, okB := scenarioFormOf(f, s.B)
	if !okA || !okB {
		return false
	}
	_, neverA := incomplete[s.A]
	_, neverB := incomplete[s.B]
	if neverA || neverB {
		return false
	}
	for _, sa := range a.Steps {
		if sa.Seq < s.From {
			continue
		}
		if sb, ok := stepFormAt(b, sa.Seq); ok && assertionsConflict(r, a, b, sa, sb) {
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

// assertionsConflict: steps a and b (one seq of a Separate pair, of scenarios sfA and sfB) assert in
// conflict.
func assertionsConflict(r TestPlanRecord, sfA, sfB ScenarioForm, a, b StepForm) bool {
	if fillsConflict(a.Expect.Codes, r.Holes[a.Expect.ID], r.Holes[b.Expect.ID]) {
		return true
	}
	pa, okA := chosenProbe(r, a)
	pb, okB := chosenProbe(r, b)
	if okA && okB && pa.ID == pb.ID && fillsConflict(optionCodes(pa), chosenProbeExpect(r, a, pa), chosenProbeExpect(r, b, pb)) {
		return true
	}
	return repliesConflict(r, sfA, sfB, a, b)
}

// repliesConflict: the replies of steps a and b cannot both be shown. Browser Separate is judged on the
// final pages only (finalShown): the observations of each step's replies after its last component call,
// which the emitter re-asserts once the step's calls have completed. One implementation that ignores the
// decision ends both runs on one page, so two final pages that cannot be one separate the steps. Every
// other reply assertion retries, and one run passing through every state satisfies them all ("Saved",
// then "Failed", then "Synced" passes A's "Saved" and B's "Failed"), so no earlier page separates.
func repliesConflict(r TestPlanRecord, sfA, sfB ScenarioForm, a, b StepForm) bool {
	fa, fb := finalShown(r, sfA, a), finalShown(r, sfB, b)
	return len(fa) > 0 && len(fb) > 0 && observationsConflict(fa, fb)
}

// finalShown is step st's final page: the observations of its replies the scenario marks Final (no
// component call between them and the next act), the page the step settles on.
func finalShown(r TestPlanRecord, sf ScenarioForm, st StepForm) []methodcheck.UIObservable {
	var out []methodcheck.UIObservable
	for _, h := range st.Replies {
		if obs, ok := r.Holes[h.ID].(UIObservations); ok && replyFinal(sf, h.ID) {
			out = append(out, obs.Items...)
		}
	}
	return out
}

// replyFinal: the reply hole's node is one the scenario marks Final on its rendered path.
func replyFinal(sf ScenarioForm, id HoleID) bool {
	r, ok := pathReply(sf, id)
	return ok && r.Final
}

// pathReply is the reply of the reply hole's node on the scenario's rendered path.
func pathReply(sf ScenarioForm, id HoleID) (scenario.Reply, bool) {
	node := lastSegment(id)
	i := slices.IndexFunc(sf.Path, func(v PathNodeView) bool { return v.Reply != nil && v.Reply.Node == node })
	if i < 0 {
		return scenario.Reply{}, false
	}
	return *sf.Path[i].Reply, true
}

// replyStage is the stage of the reply hole's node on the scenario's rendered path (scenario.Reply.Stage:
// the component-call nodes between the asking stimulus and the reply; 0 for an Immediate reply).
func replyStage(sf ScenarioForm, id HoleID) int {
	r, _ := pathReply(sf, id)
	return r.Stage
}

// chosenProbeExpect is the fill of probe option o's expect, chosen at step st's effect.
func chosenProbeExpect(r TestPlanRecord, st StepForm, o Option) Fill {
	h, ok := optionExpect(o)
	if !ok {
		return nil
	}
	return r.Holes[st.Effect.ID].(Choose).Holes[h.ID]
}

// optionCodes is the codes the call option o makes declares it fails with: its expect hole's (Hole.Codes).
func optionCodes(o Option) []string {
	h, _ := optionExpect(o)
	return h.Codes
}

// declaredCodesConflict: Fails{a} and Fails{b} separate: both are codes the callee declares (codes) and
// they conflict (codesConflict).
func declaredCodesConflict(codes []string, a, b string) bool {
	return codeIn(a, codes) && codeIn(b, codes) && codesConflict(a, b)
}

// fillsConflict: two present assertions no one outcome satisfies both of: a Fails against a success
// (Returns or Succeeds), two Fails with conflicting codes the callee declares (codes, Hole.Codes: a kind
// beside a modelled code, or a code it does not declare, may be the same error), two Returns values that
// conflict (valuesConflict), or two observation lists that conflict (observationsConflict).
func fillsConflict(codes []string, a, b Fill) bool {
	fa, aFails := a.(Fails)
	fb, bFails := b.(Fails)
	switch {
	case aFails && bFails:
		return declaredCodesConflict(codes, fa.Code, fb.Code)
	case aFails:
		return isSuccess(b)
	case bFails:
		return isSuccess(a)
	}
	if ra, ok := a.(Returns); ok {
		rb, ok := b.(Returns)
		return ok && valuesConflict(ra.Value, rb.Value)
	}
	if oa, ok := a.(UIObservations); ok {
		ob, ok := b.(UIObservations)
		return ok && observationsConflict(oa.Items, ob.Items)
	}
	return false
}

// isSuccess: an outcome stating the call succeeded.
func isSuccess(f Fill) bool {
	switch f.(type) {
	case Returns, Succeeds:
		return true
	case Literal, Ref, Omit, Fails, Choose, Principal, UIActions, UIObservations, Setup, Env, Subjects:
	}
	return false
}

// valuesConflict: two Returns values no one result satisfies (Satisfies): some member both state
// conflicts, an array both pin differs in length or at an index, or two scalars (or kinds) differ. A
// document that does not decode conflicts with nothing (undecidable).
func valuesConflict(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return jsonConflict(x, y)
}

// jsonConflict: two decoded expected values no one value satisfies as a superset: objects conflict at a
// member both state, arrays (pinned whole) by length or at an index, anything else by kind or value.
func jsonConflict(x, y any) bool {
	switch xv := x.(type) {
	case map[string]any:
		yv, ok := y.(map[string]any)
		return !ok || objectsConflict(xv, yv)
	case []any:
		yv, ok := y.([]any)
		return !ok || len(xv) != len(yv) || arraysConflict(xv, yv)
	}
	return !reflect.DeepEqual(x, y)
}

// objectsConflict: two objects conflict at some member both state.
func objectsConflict(xs, ys map[string]any) bool {
	for k, v := range xs {
		if w, both := ys[k]; both && jsonConflict(v, w) {
			return true
		}
	}
	return false
}

// arraysConflict: two arrays of one length conflict at some index.
func arraysConflict(xs, ys []any) bool {
	for i := range xs {
		if jsonConflict(xs[i], ys[i]) {
			return true
		}
	}
	return false
}

// ---- phase 6 in Check ----

// disc is phase 6: one DISC/kill per op of the plan no assertion kills, one DISC/separate per Separate
// pair asserted identically. It judges only obligations whose assertion holes earlier phases all admit:
// one with a refused (or missing) assertion hole is not reported, since that hole's finding comes first
// and its fix may meet it. killed and separated read only those holes, so the fill is judged as written.
// An incomplete scenario (IncompleteScenarios) never runs: its steps are no step of an obligation, so it
// neither kills, nor separates, nor is named by a finding.
func (c *checker) disc() {
	c.incomplete = IncompleteScenarios(c.f, c.r)
	if c.liftIncomplete {
		c.incomplete = map[string][]HoleID{}
	}
	refused := c.refusedHoles()
	for _, o := range c.obs {
		c.judgeDisc(o, refused)
	}
	c.vacuityFindings()
}

// judgeDisc judges one DISC obligation; any other obligation is an earlier phase's.
func (c *checker) judgeDisc(o Obligation, refused func(HoleID) bool) {
	switch o := o.(type) {
	case Kill:
		if steps := c.stepsOn(o.Op); judgeable(steps, refused) && !killed(c.f, c.r, c.incomplete, o.Op) {
			c.killFinding(o.Op, steps)
		}
	case Separate:
		if steps := c.separateSteps(o); judgeable(steps, refused) && !separated(c.f, c.r, c.incomplete, o) {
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
		if _, never := c.incomplete[sf.ID]; never {
			continue
		}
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
	_, neverA := c.incomplete[s.A]
	_, neverB := c.incomplete[s.B]
	if neverA || neverB {
		return nil // a pair one of which never runs separates nothing, and is judged once both run
	}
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

// heldDisc is one DISC finding phase 6 holds against a fill, by identity: key is its code and what it is
// about (a kill's op, a Separate's pair: "DISC/kill <op>", "DISC/separate <A> <B>"), and holes are the
// assertion holes of the steps it names (assertionHoles: expect, effect, replies, act). Gate 2 reads it.
type heldDisc struct {
	key   string
	holes []HoleID
}

// stepsAssertionHoles is every assertion hole of steps.
func stepsAssertionHoles(steps []StepForm) []HoleID {
	var out []HoleID
	for _, st := range steps {
		out = append(out, assertionHoles(st)...)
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
	fails := make([]string, len(steps))
	for i, st := range steps {
		fails[i] = c.failWay(st)
		rs = append(rs, killRemedies(st, zero, fails[i])...)
	}
	if len(rs) == 0 { // the design admits no kill (DISC-E's to report): the expects are still the plan's to fill
		for _, st := range steps {
			rs = append(rs, FillHole{Hole: st.Expect.ID, Constraint: "an outcome its null does not satisfy, of " + acceptsText(st.Expect)})
		}
	}
	c.held = append(c.held, heldDisc{key: CodeDiscKill + " " + op, holes: stepsAssertionHoles(steps)})
	msg := fmt.Sprintf("no assertion of the plan kills %s: under its null (%s, a nil error, no effect) every step on it still passes, so the plan cannot tell a broken %s from a working one; "+
		"assert, at one of its steps, %s", op, null, op, killWays(steps, fails))
	c.out[phaseDisc] = append(c.out[phaseDisc], entry{f: planFinding(DISC, CodeDiscKill, steps[0].Expect.ID, msg, rs[0], rs[1:]...)})
}

// killWays is the kinds of assertion that can kill an op at its steps, by what their holes accept: a Returns
// where an expect accepts one, a Fails only where the step can honestly fail (fails, failWay per step), an
// effect probe where a step offers one (k3′ for a probe keyed by the step's own minted id), a
// server-confirmed observation where a reply is observable.
func killWays(steps []StepForm, fails []string) string {
	var ways []string
	for _, w := range []struct {
		any  func(int, StepForm) bool
		text string
	}{
		{func(_ int, st StepForm) bool { return slices.Contains(st.Expect.Accepts, FillReturns) }, "a Returns the null does not satisfy"},
		{func(i int, st StepForm) bool { return fails[i] != "" }, "a Fails where the step can fail (" + strings.Join(nonEmpty(fails), "; ") + ")"},
		{func(_ int, st StepForm) bool { return st.Effect != nil && len(st.Effect.Options) > 0 }, k3PrimeWay},
		{func(_ int, st StepForm) bool { return slices.ContainsFunc(st.Replies, observable) }, "a server-confirmed observation"},
	} {
		for i, st := range steps {
			if w.any(i, st) {
				ways = append(ways, w.text)
				break
			}
		}
	}
	if len(ways) == 0 {
		return "an assertion its holes accept (none can kill it: the design's to cure)"
	}
	return strings.Join(ways, ", or ")
}

// k3PrimeWay is how an effect probe kills: a probe read with ids the step did not mint is a differential;
// one keyed by the step's own minted id kills only when its expectation states a value the step wrote.
const k3PrimeWay = "an effect probe (a probe keyed by the id the step itself mints kills only when its expectation states, at the member the option's echoes name for a step parameter, the literal the step wrote there and no earlier call wrote too, never the id)"

// killRemedies is what kills op at step st: an expect that kills (k1, k2), a probe (k3, k3′), an
// observation past the gesture (k4).
//
// failWay is how st can honestly fail (checker.failWay), "" when it cannot: no Fails is offered then.
func killRemedies(st StepForm, zero json.RawMessage, failWay string) []PlanRemedy {
	var rs []PlanRemedy
	if kills := expectKills(st.Expect, zero, failWay); kills != "" {
		rs = append(rs, FillHole{Hole: st.Expect.ID, Constraint: kills})
	}
	if st.Effect != nil && len(st.Effect.Options) > 0 {
		rs = append(rs, FillHole{Hole: st.Effect.ID, Constraint: k3PrimeWay}, PickOption{Hole: st.Effect.ID, Options: optionIDs(st.Effect.Options)})
	}
	for _, h := range st.Replies {
		if observable(h) {
			rs = append(rs, FillHole{Hole: h.ID, Constraint: "an observation of an element the gesture does not act on (not the URL it navigates to): what the server confirms"})
		}
	}
	return rs
}

// expectKills is the outcomes of expect hole h that kill its op (k1, k2), or "" when it accepts none. A
// Fails is one only where the step can honestly fail (failWay non-empty, said with it).
func expectKills(h Hole, zero json.RawMessage, failWay string) string {
	var kills []string
	switch {
	case slices.Contains(h.Accepts, FillReturns) && zero != nil:
		kills = append(kills, "a Returns its null result "+string(zero)+" does not satisfy")
	case slices.Contains(h.Accepts, FillReturns):
		kills = append(kills, "a Returns its null result does not satisfy")
	}
	if slices.Contains(h.Accepts, FillFails) && failWay != "" {
		kills = append(kills, "a Fails "+failWay)
	}
	return strings.Join(kills, ", or ")
}

// nonEmpty is ss without its empty strings, deduplicated in order.
func nonEmpty(ss []string) []string {
	var out []string
	for _, s := range ss {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// failWay says how step st can honestly be expected to fail (failCauseAt, the design gate's and the
// witness's own predicate, read on the step's contract), "" when no failure is reachable on its path.
func (c *checker) failWay(st StepForm) string {
	key := st.Contract
	if key == "" {
		key = c.key
	}
	u, ok := c.unsats[key]
	if !ok {
		if v, err := newUnsat(c.d, key, true); err == nil {
			u = &v
		}
		c.unsats[key] = u
	}
	if u == nil {
		return ""
	}
	at := StepRef{Scenario: strings.TrimSuffix(string(st.Expect.ID), string(ExpectHole("", st.Seq))), Seq: st.Seq}
	if _, projected := u.steps[at]; !projected {
		return ""
	}
	cause, target := u.failCauseAt(at)
	switch cause {
	case failBranch:
		return "on the refusing side of the decision at this step"
	case failNotFound:
		param, _ := u.notFoundInput(at)
		return "given an id no step minted at " + string(InputHole(at.Scenario, at.Seq, param)) + " (the not-found refusal)"
	case failInjected:
		return "under " + string(failNextOption(target.Component, target.Op)) + " in the scenario's env before it"
	case noFail:
	}
	return ""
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
	if len(rs) == 0 { // the design admits no conflict (DISC-E's to report): B's expect is still the plan's
		rs = append(rs, FillHole{Hole: steps[0].Expect.ID, Constraint: "an outcome that conflicts with " + s.A + "'s"})
	}
	c.held = append(c.held, heldDisc{key: CodeDiscSeparateFill + " " + s.A + " " + s.B, holes: stepsAssertionHoles(steps)})
	msg := fmt.Sprintf("%s and %s take different branches of decision %s, but no assertion at or after step %d conflicts between them (one outcome satisfies both), so an implementation that ignores the decision passes both; "+
		"make an assertion of %s conflict with %s's: another value at a member both state, an array of another length, a Fails against a success, or another error code (a superset or an added member does not conflict)",
		s.A, s.B, s.Decision, s.From, s.B, s.A)
	c.out[phaseDisc] = append(c.out[phaseDisc], entry{f: planFinding(DISC, CodeDiscSeparateFill, steps[0].Expect.ID, msg, rs[0], rs[1:]...)})
}

// separateRemedies is what can make step st of the later scenario B assert in conflict with A's.
func separateRemedies(s Separate, st StepForm) []PlanRemedy {
	with := fmt.Sprintf(" conflicts with %s's at step %d", s.A, st.Seq)
	var rs []PlanRemedy
	if slices.ContainsFunc(st.Expect.Accepts, func(k FillKind) bool { return k == FillReturns || k == FillFails }) {
		rs = append(rs, FillHole{Hole: st.Expect.ID, Constraint: "an outcome that" + with + " (another value at a member both state, or a Fails against a success, or another error code)"})
	}
	if st.Effect != nil && len(st.Effect.Options) > 0 {
		rs = append(rs, FillHole{Hole: st.Effect.ID, Constraint: "the same probe as " + s.A + "'s, with an expectation that" + with})
	}
	for _, h := range st.Replies {
		if observable(h) {
			rs = append(rs, FillHole{Hole: h.ID, Constraint: "an observation that" + with + " (the same element in another state)"})
		}
	}
	return rs
}

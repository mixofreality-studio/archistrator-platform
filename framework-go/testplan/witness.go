package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// Witness is a deterministic plan of contract contractKey: a TestPlanRecord that fills every hole of its
// form (Form) by the SPEC §12 gate 1 rules, valid against FormSchema. It proves the design admits a legal
// plan before any agent is dispatched. It gates on Unsatisfiable: a contract with any finding has no plan,
// and the error is ErrUnsatisfiable naming the findings. It judges the plan now, not the contract record's
// prediction: a read only drawn (not yet declared) cannot be called, and a browser surface's replies need
// its UI design (UIDesignScope).
//   - A Precondition takes its first satisfiable mint option (no cycle on its branch, every nested
//     Precondition satisfiable: mintSatisfiable); an effect takes, of the probes it can fill, the one its
//     variant picks (the first, for variant 0); a call runs as the first principal; the free setup and
//     environment lists stay empty.
//   - Every input is a Literal generated from its schema (witnessValue).
//   - An expect (step or probe) is Returns when the result admits a non-empty value that the null
//     decidably fails (returnsKill, over the hole's schema) or there is no error to fall back on; else
//     Fails when the op has an error; else Succeeds. A void step observed otherwise (an effect probe, a
//     browser reply) and every void probe prefer Succeeds at variant 0; a setup call whose result admits
//     nothing to state, Succeeds.
//   - For every Separate pair (A, B), B's values at and after the separating step are generated as a later
//     variant than A's (separateVariants). Where B's Returns cannot conflict with every earlier variant's
//     (variantsConflict), B fails with its variant's code when the op has an error.
//   - Principals are synthetic: subject "w-<actor>", the actor as its one role, and for an agent a
//     delegator (the first human principal, else "w-delegator").
//   - A browser step acts on (and observes) the first element of the surface's UI design.
//
// The acceptance plan's witness (AcceptanceKey) fills its form by the same rules, each step as the witness
// of the contract it lands on; the browser runs as the actor of the first browser step.
//
// Any other error is Form's, or an engine defect (a hole Unsatisfiable said could be filled).
func Witness(p methodcheck.Project, contractKey string) (TestPlanRecord, error) {
	d := newDesign(p)
	if contractKey == AcceptanceKey {
		return acceptanceWitness(d)
	}
	fs, r, err := analyze(d, contractKey, true)
	if err != nil {
		return TestPlanRecord{}, err
	}
	if len(fs) > 0 {
		return TestPlanRecord{}, ErrUnsatisfiable{Findings: fs}
	}
	return r, nil
}

// ErrNoCanonicalValue is a value the witness generator cannot make: a pattern, a format it does not know,
// or bounds no candidate meets. It is a platform gap (the generator's), never the design's.
type ErrNoCanonicalValue struct {
	Hole    HoleID
	Keyword string
	Detail  string
}

func (e ErrNoCanonicalValue) Error() string {
	return fmt.Sprintf("testplan: no canonical value for hole %s: %s %s", e.Hole, e.Keyword, e.Detail)
}

// ErrNoPrincipal is a principal hole with an empty catalog: a call no actor of the form runs as. It is never
// an underivable design: an actorless chain an act or a Client opened is RUNAS-E at its opener, and one a
// timer or an event opened needs a principal the harness gives (analyze).
type ErrNoPrincipal struct{ Hole HoleID }

func (e ErrNoPrincipal) Error() string {
	return fmt.Sprintf("testplan: hole %s: no principal to run as", e.Hole)
}

// buildWitness fills the form of u's contract. u has no finding.
func buildWitness(u unsat) (TestPlanRecord, error) {
	f, err := formWith(u.s.p, u.key, u.s.p.capabilities())
	if err != nil {
		return TestPlanRecord{}, err
	}
	w := witness{u: u, schemas: f.Schemas, variants: u.s.separateVariants(u.obs)}
	w.uiDesigns, w.entry = surfaceDesigns(u.s.p, u.key), u.h.BrowserEntry[u.key]
	r := TestPlanRecord{
		Contract: u.key, FormDigest: f.Digest,
		Principals: witnessPrincipals(u.obs), Subjects: map[string]ExtraSubject{}, Holes: map[HoleID]Fill{},
	}
	for _, sf := range f.Scenarios {
		if err := w.scenario(sf, r.Holes); err != nil {
			return TestPlanRecord{}, fmt.Errorf("testplan: witness %s: %w", u.key, err)
		}
	}
	return r, nil
}

// witness fills one form.
type witness struct {
	u         unsat
	schemas   map[SchemaKey]json.RawMessage
	variants  map[string][]variantFrom // per scenario
	uiDesigns []methodcheck.UIDesignRecord
	entry     string
}

// variantFrom: from step seq From on, a scenario's values are generated as variant V. A Branch entry holds
// at step From alone: the answer a decision read there, by the branch the scenario takes (branchVariants).
type variantFrom struct {
	From, V int
	Branch  bool
}

// separateVariants is the variants each scenario's values take, from a step on; the witness generates its
// values at them and DISC-E judges a Separate pair at them (one predicate).
//
// First, by branch (RUN-050): where a decision on a scenario's path reads the subject's step (readBranch:
// the decision branched on that step's answer), the scenario takes, at that step, the index of the branch
// its path takes. Every scenario down one branch then states the same
// answer there, and scenarios down different branches state answers that conflict where the result can: no
// witness answers "refused" on one scenario and "permitted" on another that took the same branch, nor one
// answer down both. Which answer means which branch is the guard's to say, and guards are prose (gate 7): the
// witness never reads them, so an agent reading the guards may swap the answers between branches, never
// merge them. A pair whose sides take two branches of a decision reading its step is then already apart.
//
// Any other Separate pair gives its later scenario a variant greater than every variant the earlier one has
// (at a read step too: down one branch, answers may differ within the branch's class, which the witness cannot
// know without reading the guard; it may then cross the class, as it did before branches were read).
// Pairs come in Obligations order (the earlier scenario first, by projection order), so a scenario's own
// variants are settled before it is the earlier one of a pair.
func (s subject) separateVariants(obs []Obligation) map[string][]variantFrom {
	out := s.branchVariants()
	// fresh is the last variant given: a pair's later side takes a variant no other scenario has, above every
	// branch variant and every pair variant given before, so it never lands on a side it must stay apart
	// from (a branch it does not take, or another pair's).
	fresh := highestVariant(out)
	for _, o := range obs {
		sp, ok := o.(Separate)
		if !ok {
			continue
		}
		ia, _, okA := s.readBranch(sp.A, sp.Decision, sp.From)
		ib, _, okB := s.readBranch(sp.B, sp.Decision, sp.From)
		if okA && okB && ia != ib {
			continue // apart by branch
		}
		v := fresh
		for _, a := range out[sp.A] {
			v = max(v, a.V)
		}
		fresh = v + 1
		out[sp.B] = append(out[sp.B], variantFrom{From: sp.From, V: fresh})
	}
	return out
}

// highestVariant is the highest variant of any scenario's in vs (0 when none).
func highestVariant(vs map[string][]variantFrom) int {
	m := 0
	for _, xs := range vs {
		for _, x := range xs {
			m = max(m, x.V)
		}
	}
	return m
}

// branchVariants is each scenario's variants by branch (separateVariants): at a step a decision reads, the
// index of the branch the scenario's path takes there (an entry holds at that step alone, so decisions need
// no separate runs, and a decision's first branch keeps the base variant 0).
func (s subject) branchVariants() map[string][]variantFrom {
	out := map[string][]variantFrom{}
	for _, sn := range s.scenarios {
		for k, id := range sn.Path {
			_, seq := lastStepAtOrBefore(sn, k)
			if i, _, ok := s.readBranch(sn.ID, id, seq); ok {
				out[sn.ID] = append(out[sn.ID], variantFrom{From: seq, V: i, Branch: true})
			}
		}
	}
	return out
}

// variant is the variant of scenario scn's values at step seq (variantAt).
func (w witness) variant(scn string, seq int) int { return variantAt(w.variants, scn, seq) }

// variantAt is the variant of scenario scn's values at step seq (0 before any separating step): the
// witness generates them so, and DISC-E judges a Separate pair at the variants its two sides take.
//
// At a step a decision reads, the scenario's branch variant holds, unless a Separate pair the branches do
// not already split gave the scenario a variant from that very step (separateVariants): a branch fixes the
// class of the answer, not its value, so two scenarios down one branch may still answer apart.
func variantAt(variants map[string][]variantFrom, scn string, seq int) int {
	v, exact := 0, false
	branch, hasBranch := 0, false
	for _, x := range variants[scn] {
		switch {
		case x.Branch && x.From == seq:
			branch, hasBranch = x.V, true
		case !x.Branch && seq >= x.From:
			v, exact = max(v, x.V), exact || x.From == seq
		}
	}
	if hasBranch && !exact {
		return branch
	}
	return v
}

// maxVariant is the highest variant the witness generates (0 with no Separate pair).
func (w witness) maxVariant() int { return highestVariant(w.variants) }

// witnessPrincipals is a synthetic principal per RunAs actor; an agent's delegator is the first human
// actor's principal, else a synthetic delegator.
func witnessPrincipals(obs []Obligation) map[string]Principal {
	var runs []RunAs
	for _, o := range obs {
		if r, ok := o.(RunAs); ok {
			runs = append(runs, r)
		}
	}
	return principalsFor(runs)
}

// principalsFor is witnessPrincipals over the RunAs actors, in order.
func principalsFor(runs []RunAs) map[string]Principal {
	delegator := "w-delegator"
	if i := slices.IndexFunc(runs, func(r RunAs) bool { return !r.Agent }); i >= 0 {
		delegator = "w-" + runs[i].Actor
	}
	out := map[string]Principal{}
	for _, r := range runs {
		pr := Principal{Subject: "w-" + r.Actor, Roles: []string{r.Actor}}
		if r.Agent {
			pr.OnBehalfOf = delegator
		}
		out[r.Actor] = pr
	}
	return out
}

// scenario fills every top-level hole of one scenario into holes.
func (w witness) scenario(sf ScenarioForm, holes map[HoleID]Fill) error {
	holes[sf.Setup.ID] = Setup{Calls: []SetupCall{}}
	holes[sf.Env.ID] = Env{Steps: []EnvStep{}}
	for _, h := range sf.Pre {
		d, err := w.stepPreDef(sf, h.ID)
		if err != nil {
			return err
		}
		f, err := w.pre(h, []Def{d})
		if err != nil {
			return err
		}
		holes[h.ID] = f
	}
	for _, st := range sf.Steps {
		if err := w.step(sf, st, holes); err != nil {
			return err
		}
	}
	return nil
}

// stepPreDef is the Def a step Precondition hole mints: its parameter's, on the step's op.
func (w witness) stepPreDef(sf ScenarioForm, id HoleID) (Def, error) {
	seq, param, ok := preHoleStep(sf.ID, id)
	i := slices.IndexFunc(sf.Steps, func(st StepForm) bool { return st.Seq == seq })
	if !ok || i < 0 {
		return "", fmt.Errorf("pre hole %s names no step", id)
	}
	return w.paramDef(w.u.s.contract, sf.Steps[i].Op, param, id)
}

// paramDef is the id Def that parameter param of op (in contract sc) takes.
func (w witness) paramDef(sc methodcheck.ServiceContract, op, param string, id HoleID) (Def, error) {
	o, _ := contractOp(sc, op)
	for _, prm := range o.Params {
		if d, isID := w.u.s.idParam(sc, prm); isID && prm.Name == param {
			return d, nil
		}
	}
	return "", fmt.Errorf("pre hole %s: %s.%s takes no id %s", id, sc.Interface.Name, op, param)
}

// step fills one step's holes with the scenario's variant there.
func (w witness) step(sf ScenarioForm, st StepForm, holes map[HoleID]Fill) error {
	v := w.variant(sf.ID, st.Seq)
	if err := w.inputs(st.Inputs, v, holes); err != nil {
		return err
	}
	// observed: something other than the expect kills the step (a probe, or a reply past the gesture), so a
	// void expect may be Succeeds.
	_, _, uiKills := killGesture(w.uiDesigns, w.entry)
	observed := uiKills && slices.ContainsFunc(st.Replies, func(h Hole) bool { return len(h.Accepts) > 0 })
	probed, err := w.stepEffect(st, v, holes)
	if err != nil {
		return err
	}
	if probed {
		w.unvacuous(sf, st, v, holes)
	}
	at := StepRef{Scenario: sf.ID, Seq: st.Seq}
	cause, target := w.u.failCauseAt(at)
	if err := w.stepExpect(st.Expect, v, observed || probed, cause != noFail, holes); err != nil {
		return err
	}
	if _, fails := holes[st.Expect.ID].(Fails); fails {
		w.arrangeFailure(sf, st, at, cause, target, holes)
	}
	for _, h := range st.Replies {
		f, err := w.observations(h, v, replyStage(sf, h.ID))
		if err != nil {
			return err
		}
		holes[h.ID] = f
	}
	return nil
}

// stepEffect fills a step's effect hole into holes, and reports whether a probe observes the step. An
// effect that accepts nothing (no probe to offer) is the design's to cure (OBS-E), not filled.
func (w witness) stepEffect(st StepForm, v int, holes map[HoleID]Fill) (bool, error) {
	if st.Effect == nil || len(st.Effect.Accepts) == 0 {
		return false, nil
	}
	f, err := w.effect(*st.Effect, v, st, holes)
	if err != nil {
		return false, err
	}
	holes[st.Effect.ID] = f
	return len(st.Effect.Options) > 0, nil
}

// unvacuous re-fills step st's probe when, as filled so far, it would state the answer the same probe
// stated after an earlier step with no write between (vacuousProbe, the static differential): the same
// options at later variants, in the hole's order, until one states an answer that changed. A probe the plan
// says did not change kills nothing, and the generated differential guard fails it; when none changes, the
// first choice stays (DISC/kill or OBS-E report it).
func (w witness) unvacuous(sf ScenarioForm, st StepForm, v int, holes map[HoleID]Fill) {
	i := slices.IndexFunc(sf.Steps, func(x StepForm) bool { return x.Seq == st.Seq })
	if i < 0 {
		return
	}
	if _, vacuous := vacuousProbe(TestPlanRecord{Holes: holes}, sf.Steps, i); !vacuous {
		return
	}
	first := holes[st.Effect.ID]
	for _, o := range st.Effect.Options {
		if w.refillProbe(sf, i, o, v, holes) {
			return
		}
	}
	holes[st.Effect.ID] = first
}

// refillProbe fills step i's effect with option o at the next variants after v until its statement is
// not vacuous; it reports whether one was.
func (w witness) refillProbe(sf ScenarioForm, i int, o Option, v int, holes map[HoleID]Fill) bool {
	st := sf.Steps[i]
	for k := 1; k <= 3; k++ {
		c, err := w.probe(o, v+k)
		if err != nil {
			return false
		}
		holes[st.Effect.ID], _ = w.withK3Prime(o, c, st, holes)
		if _, vacuous := vacuousProbe(TestPlanRecord{Holes: holes}, sf.Steps, i); !vacuous {
			return true
		}
	}
	return false
}

// stepExpect fills a step's expect hole into holes, unless it accepts nothing (a browser step's).
//
// A step is expected to fail only where it honestly can (failCauseAt, the design gate's own predicate);
// a hole that takes no other outcome still takes a Fails (its op's outcome is statable only so).
func (w witness) stepExpect(h Hole, v int, observed, canFail bool, holes map[HoleID]Fill) error {
	if len(h.Accepts) == 0 {
		return nil
	}
	f, err := w.expectAt(h, v, observed, canFail)
	if err != nil && !canFail {
		f, err = w.expectAt(h, v, observed, true)
	}
	if err != nil {
		return err
	}
	holes[h.ID] = f
	return nil
}

// arrangeFailure makes the step's Fails reachable by its cause (failCauseAt): a not-found refusal's input
// takes an id no step minted, an injected failure's failNext joins the scenario's env. A failure branch
// needs nothing: the scenario takes the refusing side of the decision.
func (w witness) arrangeFailure(sf ScenarioForm, st StepForm, at StepRef, cause failCause, target OpRef, holes map[HoleID]Fill) {
	switch cause {
	case failNotFound:
		if param, ok := w.u.notFoundInput(at); ok {
			id := InputHole(sf.ID, st.Seq, param)
			holes[id] = absentID(id)
		}
	case failInjected:
		env, _ := holes[sf.Env.ID].(Env)
		codes := failNextCodes(w.u.s.p, target.Component)
		if len(codes) > 0 {
			env.Steps = append(slices.Clone(env.Steps), FailNext{Component: target.Component, Op: target.Op, Code: codes[0]})
			holes[sf.Env.ID] = env
		}
	case noFail, failBranch:
	}
}

// inputs fills a step's input holes into holes.
func (w witness) inputs(hs []Hole, v int, holes map[HoleID]Fill) error {
	for _, h := range hs {
		f, err := w.input(h, v)
		if err != nil {
			return err
		}
		holes[h.ID] = f
	}
	return nil
}

// input answers a step or call input (an act hole is a browser step's input).
func (w witness) input(h Hole, v int) (Fill, error) {
	switch h.Kind {
	case HoleKindAct:
		return w.actions()
	case HoleKindInput:
		if slices.Contains(h.Minted, mintedValue) {
			if ref, ok := mintedRef(h); ok {
				return ref, nil
			}
			return nil, fmt.Errorf("hole %s: a minted id with no step result to ref", h.ID)
		}
		val, err := w.valueOf(h, v)
		if err != nil {
			return nil, err
		}
		return Literal{JSON: val}, nil
	case HoleKindExpect, HoleKindEffect, HoleKindReply, HoleKindPre, HoleKindSetup, HoleKindEnv, HoleKindPrincipal, HoleKindSubjects:
	}
	return nil, fmt.Errorf("hole %s: %q is not an input", h.ID, h.Kind)
}

// effect takes, of the probes whose holes it can fill, the one whose outcomes conflict on the most pairs of
// the variants the witness generates (bestProbe): the same probe at every variant, so a Separate pair
// separates on that probe's two expectations (different probes do not separate on their own).
//
// A probe that reads the step's own result (its minted id) is made to kill by k3′ (withK3Prime); one that
// cannot is kept only when no probe kills.
func (w witness) effect(h Hole, v int, st StepForm, holes map[HoleID]Fill) (Fill, error) {
	var filled, killing []Choose
	var scores, killScores []probeScore
	var firstErr error
	for _, o := range h.Options {
		c, err := w.probe(o, v)
		if err != nil {
			firstErr = cmpOr(firstErr, err)
			continue
		}
		c, kills := w.withK3Prime(o, c, st, holes)
		filled = append(filled, c)
		scores = append(scores, w.probeScore(o))
		if kills {
			killing = append(killing, c)
			killScores = append(killScores, w.probeScore(o))
		}
	}
	if len(killing) > 0 {
		return killing[bestProbe(killScores)], nil
	}
	if len(filled) == 0 {
		return nil, cmpOr(firstErr, fmt.Errorf("hole %s has no probe", h.ID))
	}
	return filled[bestProbe(scores)], nil
}

// probeScore is how well a probe separates: on how many pairs of the variants the witness generates (0 to
// max(maxVariant, 1)) its outcomes conflict, by DISC-E's own predicate (probeOutcomeVaries), and whether
// the pair (0, 1) is one of them.
type probeScore struct {
	pairs int
	first bool
}

func (w witness) probeScore(o Option) probeScore {
	pv, ok := o.Discharge.(ProbeVia)
	if !ok {
		return probeScore{}
	}
	var s probeScore
	top := max(w.maxVariant(), 1)
	for a := 0; a < top; a++ {
		for b := a + 1; b <= top; b++ {
			if probeOutcomeVaries(w.u.s.p, pv, a, b) {
				s.pairs++
				s.first = s.first || (a == 0 && b == 1)
			}
		}
	}
	return s
}

// bestProbe is the index of the probe that conflicts on the most variant pairs, on a tie one that
// conflicts on (0, 1), on a further tie the first. It is never stricter than DISC-E, which accepts a probe
// conflicting on the pair it judges: a probe that separates every pair wins outright, and otherwise the
// probe that separates the most pairs (above all the first pair, which every Separate obligation's first
// pair takes) is kept rather than the first listed.
func bestProbe(ss []probeScore) int {
	best := 0
	for i, s := range ss {
		b := ss[best]
		if s.pairs > b.pairs || (s.pairs == b.pairs && s.first && !b.first) {
			best = i
		}
	}
	return best
}

func cmpOr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// probe fills one probe option's holes: its inputs, its expect and the principal it runs as.
func (w witness) probe(o Option, v int) (Choose, error) {
	if _, ok := o.Discharge.(ProbeVia); !ok {
		return Choose{}, fmt.Errorf("option %s is no probe", o.ID)
	}
	return w.option(o, v, func(h Hole) (Fill, error) { return nil, fmt.Errorf("probe hole %s is a Precondition", h.ID) })
}

// option fills one option's own holes at variant v: every input a Literal (witnessValue), the expect as a
// probe's (preferring Succeeds), the principal the first of the catalog (runAs), and a nested
// Precondition by pre. It is the witness's one rule for the call an option makes: a probe's, a mint's,
// and the option a plan remedy picks (ApplyPlanRemedy).
func (w witness) option(o Option, v int, pre func(Hole) (Fill, error)) (Choose, error) {
	holes := map[HoleID]Fill{}
	for _, oh := range o.Holes {
		var f Fill
		var err error
		switch oh.Kind {
		case HoleKindExpect:
			f, err = w.expect(oh, v, true)
		case HoleKindPrincipal:
			f, err = runAs(oh)
		case HoleKindPre:
			f, err = pre(oh)
		case HoleKindInput, HoleKindEffect, HoleKindReply, HoleKindAct, HoleKindSetup, HoleKindEnv, HoleKindSubjects:
			f, err = w.input(oh, v)
		}
		if err != nil {
			return Choose{}, err
		}
		holes[oh.ID] = f
	}
	return Choose{Option: o.ID, Holes: holes}, nil
}

// pre takes the first mint option that is satisfiable under the Defs being minted (stack) and whose
// holes it can fill: the mint call's inputs, its principal and its nested Preconditions.
func (w witness) pre(h Hole, stack []Def) (Fill, error) {
	var firstErr error
	for _, o := range h.Options {
		c, err := w.mint(o, stack)
		if err == nil {
			return c, nil
		}
		firstErr = cmpOr(firstErr, err)
	}
	return nil, cmpOr(firstErr, fmt.Errorf("pre hole %s has no satisfiable mint option", h.ID))
}

func (w witness) mint(o Option, stack []Def) (Choose, error) {
	mb, ok := o.Discharge.(MintBySetup)
	if !ok {
		return Choose{}, fmt.Errorf("option %s is no mint", o.ID)
	}
	if ok, _ := w.u.s.optionSatisfiable(OpRef{Component: mb.Component, Op: mb.Op}, stack); !ok {
		return Choose{}, fmt.Errorf("option %s is not satisfiable", o.ID)
	}
	sc, _, _ := declaredContractOp(w.u.s.p, mb.Component, mb.Op)
	return w.option(o, 0, func(oh Hole) (Fill, error) {
		d, err := w.paramDef(sc, mb.Op, lastSegment(oh.ID), oh.ID)
		if err != nil {
			return nil, err
		}
		return w.pre(oh, append(slices.Clone(stack), d))
	})
}

// runAs is the first principal of the hole's catalog.
func runAs(h Hole) (Fill, error) {
	if len(h.Catalog) == 0 {
		return nil, ErrNoPrincipal{Hole: h.ID}
	}
	return Choose{Option: h.Catalog[0], Holes: map[HoleID]Fill{}}, nil
}

// expect states the outcome of the call whose expect hole h is, at variant v. Returns when the result
// admits a non-empty value that either kills the null (returnsKill over the hole's own schema, as DISC's
// k2 judges it) and differs from variant 0's, or has no error to fall back on; else Fails (with the
// variant's declared code, failCode over the hole's Codes) on an op with an error. A void call takes
// Succeeds when it may (preferSucceeds: it is observed otherwise, or it is a probe) at variant 0, or when
// it cannot fail.
func (w witness) expect(h Hole, v int, preferSucceeds bool) (Fill, error) {
	return w.expectAt(h, v, preferSucceeds, true)
}

// expectAt is expect with a Fails allowed only when allowFail (a step whose failure is reachable).
func (w witness) expectAt(h Hole, v int, preferSucceeds, allowFail bool) (Fill, error) {
	canFail := allowFail && holeTakesFails(h)
	fails := Fails{Code: failCode(h.Codes, v)}
	if slices.Contains(h.Accepts, FillReturns) {
		f, err := w.returnsOrFails(h, v, canFail, fails)
		if errors.Is(err, errNothingToState) && slices.Contains(h.Accepts, FillSucceeds) {
			return Succeeds{}, nil // a setup call whose result admits nothing to state
		}
		return f, err
	}
	succeeds := slices.Contains(h.Accepts, FillSucceeds)
	switch {
	case succeeds && (!canFail || (preferSucceeds && v == 0)):
		return Succeeds{}, nil
	case canFail:
		return fails, nil
	}
	return nil, fmt.Errorf("hole %s accepts no outcome", h.ID)
}

// holeTakesFails: expect hole h accepts a Fails and names a code to fail with.
func holeTakesFails(h Hole) bool {
	return slices.Contains(h.Accepts, FillFails) && len(h.Codes) > 0
}

// returnsOrFails is the outcome of a call with a result: Returns when its value is non-empty and either
// kills the null and differs from variant 0's, or there is no error to fall back on; else fails.
func (w witness) returnsOrFails(h Hole, v int, canFail bool, fails Fails) (Fill, error) {
	val, err := w.valueOf(h, v)
	if err != nil {
		return nil, err
	}
	statable := !emptyValue(val)
	if statable && (!canFail || (returnsKill(w.schemas[h.Schema], val) && (v == 0 || w.varies(h, v)))) {
		return Returns{Value: val}, nil
	}
	if canFail {
		return fails, nil
	}
	return nil, fmt.Errorf("hole %s: %w and the op cannot fail", h.ID, errNothingToState)
}

// errNothingToState: the result admits no non-empty value, so no Returns can state it.
var errNothingToState = errors.New("the result admits no non-empty value")

// varies: the hole's canonical value at variant v conflicts with every lower variant's (variantsConflict),
// so a Returns at v separates from whichever earlier variant the pair's other side takes.
func (w witness) varies(h Hole, v int) bool {
	schema, err := w.schemaOf(h)
	if err != nil {
		return false
	}
	for u := range v {
		if !variantsConflict(schema, u, v) {
			return false
		}
	}
	return true
}

// schemaOf is the hole's decoded schema with the parts the call mints left out (withoutParts over
// Hole.Minted: a Returns never states them); no schema is the empty schema. A schema nothing of which
// remains is errNothingToState.
func (w witness) schemaOf(h Hole) (any, error) {
	raw := w.schemas[h.Schema]
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	out, ok := withoutParts(v, mintedPathsOf(h))
	if !ok {
		return nil, errNothingToState
	}
	return out, nil
}

// valueOf is a value of the hole's schema, encoded.
func (w witness) valueOf(h Hole, v int) (json.RawMessage, error) {
	schema, err := w.schemaOf(h)
	if err != nil {
		return nil, err
	}
	val, err := witnessValue(schema, "w-"+string(h.ID), v)
	var noValue ErrNoCanonicalValue
	if errors.As(err, &noValue) {
		noValue.Hole = h.ID
		return nil, noValue
	}
	if err != nil {
		return nil, fmt.Errorf("hole %s: %w", h.ID, err)
	}
	return json.Marshal(val)
}

// actions is the killing gesture (killGesture) when the design admits one; else one action that is legal
// but kills nothing (ownState): a click on the surface's first design element, or the entry route when
// the design has no element. Such a reply leaves the kill to another assertion, or to DISC-E's report.
func (w witness) actions() (Fill, error) {
	if act, _, ok := killGesture(w.uiDesigns, w.entry); ok {
		return UIActions{Items: []methodcheck.UIAction{act}}, nil
	}
	if el, ok := w.firstElement(); ok {
		return UIActions{Items: []methodcheck.UIAction{methodcheck.UIClick{Target: methodcheck.UITarget{Element: el}}}}, nil
	}
	if w.entry == "" {
		return nil, fmt.Errorf("the surface has no UI-design element or entry route to act on")
	}
	return UIActions{Items: []methodcheck.UIAction{methodcheck.UINavigate{Route: w.entry}}}, nil
}

// observations is the text (variant v) of the killing gesture's observed element (killGesture); else,
// killing nothing, of the surface's first design element, or the entry route when the design has no
// element. The text is one per stage (replyText) and variant: a step's final replies (all of its last
// stage) agree, so its final page is one, and a Separate pair's variants differ, so their final pages
// conflict whatever their stages.
func (w witness) observations(h Hole, v int, stage int) (Fill, error) {
	if len(h.Accepts) == 0 {
		return nil, fmt.Errorf("hole %s accepts no fill", h.ID)
	}
	o, ok := witnessObserved(w.uiDesigns, w.entry, stage, v)
	if !ok {
		return nil, fmt.Errorf("hole %s: the surface has no UI-design element or entry route to observe", h.ID)
	}
	return UIObservations{Items: []methodcheck.UIObservable{o}}, nil
}

// witnessObserved is the witness's observation of a reply of one stage at variant v: the text of the
// killing gesture's observed element (killGesture), else of the surface's first design element, else the
// entry route. ok is false when the design has neither.
func witnessObserved(designs []methodcheck.UIDesignRecord, entry string, stage, v int) (methodcheck.UIObservable, bool) {
	el, ok := firstElementOf(designs)
	if _, observe, kills := killGesture(designs, entry); kills {
		el, ok = observe, true
	}
	if ok {
		return replyObservation(methodcheck.UITarget{Element: el}, stage, v), true
	}
	if entry == "" {
		return nil, false
	}
	return methodcheck.UIURL{Route: entry}, true
}

// witnessFinalPage is the witness's observations of a step's Final replies at variant v (witnessObserved);
// ok is false when one cannot be observed.
func witnessFinalPage(designs []methodcheck.UIDesignRecord, entry string, finals []scenario.Reply, v int) ([]methodcheck.UIObservable, bool) {
	out := make([]methodcheck.UIObservable, 0, len(finals))
	for _, r := range finals {
		o, ok := witnessObserved(designs, entry, r.Stage, v)
		if !ok {
			return nil, false
		}
		out = append(out, o)
	}
	return out, true
}

// replyText is the witness's text of a reply observation of one stage (0: the Immediate answer).
func replyText(stage int) string { return "w-reply-s" + strconv.Itoa(stage) }

// replyObservation is the witness's observation of target in a reply of one stage at variant v: its text.
func replyObservation(target methodcheck.UITarget, stage, v int) methodcheck.UIText {
	return methodcheck.UIText{Target: target, Text: variantString(replyText(stage), v)}
}

// firstElement is the id of the first element of the surface's first design that has one.
func (w witness) firstElement() (string, bool) { return firstElementOf(w.uiDesigns) }

// firstElementOf is the id of the first element of the first design that has one.
func firstElementOf(designs []methodcheck.UIDesignRecord) (string, bool) {
	for _, d := range designs {
		for _, s := range d.Screens {
			for _, e := range s.Elements {
				if e.ID != "" {
					return e.ID, true
				}
			}
		}
	}
	return "", false
}

// variantString is s, suffixed "-<v>" for a later variant.
func variantString(s string, v int) string {
	if v == 0 {
		return s
	}
	return s + "-" + strconv.Itoa(v)
}

// ---- canonical values ----

// witnessValue is the canonical value of schema (a decoded, inlined hole schema) for variant v:
//   - the const; the enum member v places after the first non-zero member (wrapping);
//   - of a oneOf or anyOf, branch v mod n, at variant v div n;
//   - by type (witnessType): null; true for variant 0 and false for 1 (wrapping); the least allowed number
//     at or above 1, plus v; seed (suffixed per variant), or the variant's canonical uuid, date-time, date,
//     email or uri for those formats; every property of an object (one "w" entry of a map); an array of
//     the least allowed length (at least 1), one longer per variant when its items cannot vary.
//
// Variants 0 and 1 differ exactly when admitsTwo holds; whether two variants conflict (what separates a
// pair) is variantsConflict's to say. A pattern, an unknown format, or bounds no
// candidate meets are an ErrNoCanonicalValue (a platform gap).
func witnessValue(schema any, seed string, v int) (any, error) {
	m, ok := schema.(map[string]any)
	if !ok {
		if schema == true {
			return variantString(seed, v), nil
		}
		return nil, fmt.Errorf("the schema admits no value")
	}
	if c, ok := m["const"]; ok {
		return c, nil
	}
	if e, ok := enumMembers(m); ok {
		if len(e) == 0 {
			return nil, ErrNoCanonicalValue{Keyword: "enum", Detail: "no member has the schema's type"}
		}
		start := max(slices.IndexFunc(e, func(x any) bool { return nullFails(m, x) }), 0)
		return e[(start+v)%len(e)], nil
	}
	if bs := branches(m); len(bs) > 0 {
		return witnessValue(bs[v%len(bs)], seed, v/len(bs))
	}
	return typedValue(m, seed, v)
}

// enumMembers is a schema's enum members that also have its type (both keywords constrain: a nullable
// enum whose type lists only "null" admits only null), and whether it has an enum.
func enumMembers(m map[string]any) ([]any, bool) {
	e, ok := m["enum"].([]any)
	if !ok {
		return nil, false
	}
	types := schemaTypes(m)
	if len(types) == 0 {
		return e, true
	}
	return slices.DeleteFunc(slices.Clone(e), func(x any) bool { return !typeMatchesValue(types, x) }), true
}

// typeMatchesValue: a decoded JSON value has one of the JSON Schema types.
func typeMatchesValue(types []string, x any) bool {
	return slices.ContainsFunc(types, func(t string) bool {
		switch y := x.(type) {
		case nil:
			return t == "null"
		case string:
			return t == "string"
		case bool:
			return t == "boolean"
		case json.Number:
			f, err := y.Float64()
			return t == "number" || (t == "integer" && err == nil && f == math.Trunc(f))
		case []any:
			return t == "array"
		case map[string]any:
			return t == "object"
		}
		return false
	})
}

// nullFails: enum member x of schema m (an inlined node) is a Returns the null decidably fails (k2,
// returnsKill over the one zero, ZeroResult): not null, and not the zero ("", 0, false) its type answers.
func nullFails(m map[string]any, x any) bool {
	schema, errS := json.Marshal(m)
	val, errV := json.Marshal(x)
	return errS == nil && errV == nil && returnsKill(schema, val)
}

// branches is a oneOf's branches, else an anyOf's.
func branches(m map[string]any) []any {
	for _, k := range []string{"oneOf", "anyOf"} {
		if bs, ok := m[k].([]any); ok && len(bs) > 0 {
			return bs
		}
	}
	return nil
}

// typedValue is the canonical value of the schema's type (witnessType).
func typedValue(m map[string]any, seed string, v int) (any, error) {
	switch witnessType(m) {
	case "null":
		return nil, nil
	case "boolean":
		return v%2 == 0, nil
	case "integer", "number":
		return witnessNumber(m, v)
	case "string":
		return witnessString(m, seed, v)
	case "array":
		return witnessArray(m, seed, v)
	case "object":
		return witnessObject(m, seed, v)
	}
	return variantString(seed, v), nil
}

// witnessType is the schema's first type that is not null ("null" when it is the only one); an untyped
// schema with properties is an object, else "".
func witnessType(m map[string]any) string {
	types := schemaTypes(m)
	for _, t := range types {
		if t != "null" {
			return t
		}
	}
	if len(types) > 0 {
		return "null"
	}
	if isObjectSchema(m) {
		return "object"
	}
	return ""
}

// leastNumber is the least number at or above 1 the schema's lower bounds allow.
func leastNumber(m map[string]any) float64 {
	n := 1.0
	if lo, ok := number(m["minimum"]); ok && lo > n {
		n = lo
	}
	if lo, ok := number(m["exclusiveMinimum"]); ok && lo >= n {
		n = math.Floor(lo) + 1
	}
	return n
}

func witnessNumber(m map[string]any, v int) (any, error) {
	n := leastNumber(m)
	if step, ok := number(m["multipleOf"]); ok && step > 0 {
		n = math.Ceil(n/step) * step
		n += float64(v) * step
	} else {
		n += float64(v)
	}
	if hi, ok := number(m["maximum"]); ok && n > hi {
		return nil, ErrNoCanonicalValue{Keyword: "maximum", Detail: fmt.Sprintf("%v leaves no number for variant %d", hi, v)}
	}
	if hi, ok := number(m["exclusiveMaximum"]); ok && n >= hi {
		return nil, ErrNoCanonicalValue{Keyword: "exclusiveMaximum", Detail: fmt.Sprintf("%v leaves no number for variant %d", hi, v)}
	}
	return json.Number(strconv.FormatFloat(n, 'f', -1, 64)), nil
}

// formatValue is the canonical value of a string format at variant v.
func formatValue(format string, v int) (string, bool) {
	day := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, v)
	switch format {
	case "uuid":
		return fmt.Sprintf("00000000-0000-4000-8000-%012x", v+1), true
	case "date-time":
		return day.Format(time.RFC3339), true
	case "date":
		return day.Format(time.DateOnly), true
	case "email":
		return fmt.Sprintf("w%d@example.com", v), true
	case "uri":
		return fmt.Sprintf("https://example.com/w%d", v), true
	}
	return "", false
}

func witnessString(m map[string]any, seed string, v int) (any, error) {
	if p, ok := m["pattern"]; ok {
		return nil, ErrNoCanonicalValue{Keyword: "pattern", Detail: fmt.Sprint(p)}
	}
	s := variantString(seed, v)
	_, formatted := m["format"]
	if f, ok := m["format"].(string); ok {
		if s, ok = formatValue(f, v); !ok {
			return nil, ErrNoCanonicalValue{Keyword: "format", Detail: f}
		}
	}
	if lo, ok := number(m["minLength"]); ok && float64(len(s)) < lo {
		s += strings.Repeat("x", int(lo)-len(s))
	}
	if hi, ok := number(m["maxLength"]); ok && float64(len(s)) > hi {
		return shortString(hi, v, formatted)
	}
	return s, nil
}

// shortString is the shortest string that still varies (the variant's digits), within maxLength hi; a
// formatted string cannot be shortened.
func shortString(hi float64, v int, formatted bool) (any, error) {
	s := strconv.Itoa(v)
	if formatted || float64(len(s)) > hi {
		return nil, ErrNoCanonicalValue{Keyword: "maxLength", Detail: fmt.Sprintf("%v leaves no string for variant %d", hi, v)}
	}
	return s, nil
}

// arrayLengths is an array schema's least length (at least 1) and, when bounded, its greatest.
func arrayLengths(m map[string]any) (lo, hi int, bounded bool) {
	lo = 1
	if n, ok := number(m["minItems"]); ok && int(n) > lo {
		lo = int(n)
	}
	if n, ok := number(m["maxItems"]); ok {
		return lo, int(n), true
	}
	return lo, 0, false
}

func witnessArray(m map[string]any, seed string, v int) (any, error) {
	items, ok := m["items"]
	if !ok {
		items = true
	}
	lo, hi, bounded := arrayLengths(m)
	if bounded && lo > hi {
		return nil, ErrNoCanonicalValue{Keyword: "maxItems", Detail: fmt.Sprintf("%d is below the least length %d", hi, lo)}
	}
	n, itemVariant := lo, v
	if !admitsTwo(items) { // the items cannot vary: the length does, within the bounds
		n, itemVariant = lo+v, 0
		if bounded {
			n = lo + v%(hi-lo+1)
		}
	}
	out := make([]any, 0, n)
	for range n {
		x, err := witnessValue(items, seed, itemVariant)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func witnessObject(m map[string]any, seed string, v int) (any, error) {
	out := map[string]any{}
	props, _ := m["properties"].(map[string]any)
	required, _ := m["required"].([]any)
	for _, name := range slices.Sorted(maps.Keys(props)) {
		x, err := witnessValue(props[name], seed, v)
		var noValue ErrNoCanonicalValue
		if errors.As(err, &noValue) && !slices.Contains(required, any(name)) {
			continue // an optional member the generator cannot make is left out
		}
		if err != nil {
			return nil, err
		}
		out[name] = x
	}
	if ap, isMap := m["additionalProperties"].(map[string]any); isMap && len(props) == 0 {
		x, err := witnessValue(ap, seed, v)
		if err != nil {
			return nil, err
		}
		out["w"] = x
	}
	return out, nil
}

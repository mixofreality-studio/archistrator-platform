package testgen

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// lower.go is the one lowering (SPEC §8): a contract's plan form and the engineer's fill of it become the
// plan every emitter walks. testgen never decodes a fill itself (testplan.DecodePlan does) and never reads
// a hand-written binding: every call, argument, expectation and principal below is an answer to a hole of
// the form, or is generated from the form (a mint's place in the setup, a Precondition's argument, the
// browser entry, the step's principal, a derived skip).

// LoweredPlan is a contract's form and fill lowered to what the emitters walk (SPEC §8).
type LoweredPlan struct {
	Contract string
	// Principals are the identities the plan's calls run as, by key: the fill's principals (one per RunAs
	// actor of the form) and its extra subjects.
	Principals map[string]methodcheck.TestPrincipal
	Scenarios  []LoweredScenario // in the form's order (scenario id)
}

// LoweredScenario is one scenario of the form, lowered.
type LoweredScenario struct {
	ID string
	// Entry is the route a browser scenario opens before its first step (ScenarioForm.Entry, the form's
	// generated precondition), "" for any other contract.
	Entry string
	// Browser is the principal key an acceptance variant's browser runs as (the answer of its
	// testplan.BrowserHole), "" for any other scenario.
	Browser string
	// Env is the environment list, taken after the setup and before the first step (setup before the
	// environment: a SPEC §5.7 addition, controller ruling at the 6.4 fix round 1).
	Env []testplan.EnvStep
	// Setup is the free setup calls in the fill's order, then one mint per Precondition in the form's
	// order, each nested mint before the mint it feeds. SetupResult{Index: i} is Setup[i-1]'s result.
	Setup []LoweredCall
	Steps []LoweredStep
	// Skip is the platform's: the form's (an acceptance variant it will not run, NoHost), else WaitsOn when
	// a setup call, a probe or an acceptance step calls a component whose building activity has not
	// integrated (PlanForm.Blocking). Nil when the scenario runs. The engineer never writes a skip.
	Skip testplan.DerivedSkip
}

// LoweredStep is one step, lowered.
type LoweredStep struct {
	Seq int
	Op  string
	// Contract is the contract the step lands on (testplan.StepForm.Contract): set on the acceptance
	// plan, whose steps land on several contracts; "" on a contract's own plan. Component is the System
	// component id it answers for (a facet's is its component's), which PlanForm.Blocking is keyed by.
	Contract, Component string
	// Principal is the principal key the step runs as (StepForm.Principal: testplan.PrincipalKey, the
	// actor behind the stimulus, the one function RUNAS keys on), "" for none.
	Principal string
	// Inputs are the step's arguments: an answer per input hole, then a generated ref to the mint for
	// each parameter a Precondition fixes. An omitted parameter has none.
	Inputs []LoweredArg
	// Expect is Returns | Fails | Succeeds, of a kind the form's expect hole takes; nil when the hole
	// accepts nothing (a browser step: the page shows, it never returns).
	Expect testplan.Fill
	Probes []LoweredProbe
	UI     *LoweredUI // a browser step's gesture and observations; nil for any other step
	// Asserts are the holes of the form whose answers assert this step: its expect hole when it takes
	// an answer, its effect hole and its reply holes, in that order. Discrimination names them when no
	// scenario kills the step's operation.
	Asserts []testplan.HoleID
}

// LoweredCall is one setup call: a free one of the fill's setup list, or a Precondition's mint.
type LoweredCall struct {
	Component, Op string // the System component id, as the form's options name it
	As            string // a principal or extra-subject key; "" when the callee carries no principal
	Inputs        []LoweredArg
	Expect        testplan.Fill // Returns | Succeeds; a mint's is Succeeds
}

// LoweredArg is one argument of a call: a literal or a reference to an earlier result.
//
//sumtype:decl
type LoweredArg interface{ loweredArg() }

// ArgLiteral is an argument written out.
type ArgLiteral struct {
	Name string
	JSON json.RawMessage
}

// ArgRef is an argument read from an earlier result at Path (explicit member and index steps).
type ArgRef struct {
	Name string
	From testplan.RefSource
	Path []testplan.PathSeg
}

func (ArgLiteral) loweredArg() {}
func (ArgRef) loweredArg()     {}

// argName is the parameter an argument fills.
func argName(a LoweredArg) string {
	switch v := a.(type) {
	case ArgLiteral:
		return v.Name
	case ArgRef:
		return v.Name
	}
	return ""
}

// LoweredProbe is the probe a step's effect chooses, read after the step.
type LoweredProbe struct {
	Component, Op string
	// As is the principal key the probe runs as (the probe option's "as" hole), "" when the probed
	// component carries no principal.
	As     string
	Inputs []LoweredArg
	Expect testplan.Fill
	// Differential: the probe is also read before the step, and the step fails as vacuous when its
	// expectation already held then. Always on, except for a probe that reads this step's own result
	// (it cannot be read before the step) and a probe after a step expected to fail (a refusal leaves
	// the state unchanged, which is what the probe asserts).
	Differential bool
}

// LoweredUI is a browser step's gesture and what the user is shown.
type LoweredUI struct {
	Actions []methodcheck.UIAction
	// Observations are the step's replies' observables, in reply order.
	Observations []methodcheck.UIObservable
	// Immediate[i] is whether observation i belongs to a reply the scenario marks Immediate: the step's
	// own answer to the asker, asserted right after the gesture.
	Immediate []bool
	// Final[i] is whether observation i belongs to a reply the scenario marks Final (no component call
	// after it before the next act): the step's final page, re-asserted together once the step's calls
	// have completed. Nil when the step's replies carry no stage (an acceptance step, a probe).
	Final []bool
}

// Lower turns contract form's fill rec into the plan the emitters walk. It reads every hole of the form
// and refuses a fill that does not answer one the emitters need (Check refuses such a fill long before:
// Tier 1 runs Lower on a checked fill), an answer of a kind the hole does not take, and an option the
// hole does not offer.
func Lower(form testplan.PlanForm, rec testplan.TestPlanRecord) (LoweredPlan, error) {
	if rec.Contract != form.Contract {
		return LoweredPlan{}, fmt.Errorf("testgen: lower: the fill is %q's, the form %q's", rec.Contract, form.Contract)
	}
	// A fill of the current form that leaves holes unanswered is committed legacy state (Check refuses it
	// at every write): its incomplete scenarios are skipped, visibly, and the rest run. A stale fill is
	// STALE's, so it is lowered strictly and its first unanswered hole is an error.
	current := rec.FormDigest == form.Digest
	principals, missing, err := lowerPrincipals(form, rec, current)
	if err != nil {
		return LoweredPlan{}, err
	}
	l := lowering{form: form, rec: rec, catalog: map[testplan.OptionID]testplan.Option{}, current: current, missing: missing}
	for _, o := range form.Catalog {
		l.catalog[o.ID] = o
	}
	lp := LoweredPlan{Contract: form.Contract, Principals: principals}
	for _, sf := range form.Scenarios {
		ls, err := l.scenario(sf)
		if err != nil {
			return LoweredPlan{}, fmt.Errorf("testgen: lower %s %s: %w", form.Contract, sf.ID, err)
		}
		lp.Scenarios = append(lp.Scenarios, ls)
	}
	return lp, nil
}

// lowerPrincipals is the fill's principals, one per RunAs hole of the form, and its extra subjects, by key.
// An actor the fill gives no principal fails the plan, unless the fill answers the current form (lenient):
// then its principal hole is returned in missing, by actor, and only the scenarios that run as it skip.
func lowerPrincipals(form testplan.PlanForm, rec testplan.TestPlanRecord, lenient bool) (map[string]methodcheck.TestPrincipal, map[string]testplan.HoleID, error) {
	out := map[string]methodcheck.TestPrincipal{}
	missing := map[string]testplan.HoleID{}
	for _, h := range form.Principals {
		actor := strings.TrimPrefix(string(h.ID), "principal/")
		p, ok := rec.Principals[actor]
		switch {
		case ok:
			out[actor] = methodcheck.TestPrincipal{Subject: p.Subject, Roles: p.Roles, OnBehalfOf: p.OnBehalfOf, Intents: p.Intents}
		case lenient:
			missing[actor] = h.ID
		default:
			return nil, nil, fmt.Errorf("testgen: lower %s: no principal for actor %q (%s)", form.Contract, actor, h.ID)
		}
	}
	for key, s := range rec.Subjects {
		_, taken := out[key]
		_, unanswered := missing[key]
		if taken || unanswered {
			return nil, nil, fmt.Errorf("testgen: lower %s: extra subject %q has a principal's key", form.Contract, key)
		}
		out[key] = methodcheck.TestPrincipal{Subject: s.Subject, Roles: s.Roles}
	}
	return out, missing, nil
}

// lowering is one Lower call's state.
type lowering struct {
	form    testplan.PlanForm
	rec     testplan.TestPlanRecord
	catalog map[testplan.OptionID]testplan.Option
	// current: the fill answers this form (its digest). Only then is a scenario skipped as Incomplete.
	current bool
	// missing is the principal hole of every actor the fill gives no principal, by actor (current only).
	missing map[string]testplan.HoleID
}

// scenario lowers one scenario of the form, or skips it: the form's skip (NoHost), Incomplete (the fill
// answers the current form but leaves a hole of it unanswered, or gives no principal to an actor it runs
// something as), else WaitsOn (derivedSkip).
func (l lowering) scenario(sf testplan.ScenarioForm) (LoweredScenario, error) {
	skipped := LoweredScenario{ID: sf.ID, Entry: sf.Entry, Skip: sf.Skip}
	if sf.Skip != nil {
		return skipped, nil // the platform does not run it: it has no holes
	}
	if holes := l.unanswered(sf); l.current && len(holes) > 0 {
		skipped.Skip = testplan.Incomplete{Holes: holes}
		return skipped, nil
	}
	ls, err := l.lowerScenario(sf)
	if err != nil {
		return ls, err
	}
	if holes := l.missingPrincipals(ls); len(holes) > 0 {
		skipped.Skip = testplan.Incomplete{Holes: holes}
		return skipped, nil
	}
	ls.Skip = l.derivedSkip(ls)
	return ls, nil
}

// lowerScenario lowers every answer of a scenario the platform runs.
func (l lowering) lowerScenario(sf testplan.ScenarioForm) (LoweredScenario, error) {
	ls := LoweredScenario{ID: sf.ID, Entry: sf.Entry}
	var err error
	if ls.Browser, err = l.browser(sf); err != nil {
		return ls, err
	}
	if sf.Entry == "" && browserScenario(sf) {
		return ls, fmt.Errorf("a browser scenario opens its surface's entry screen first (SPEC §8), and the surface's uiDesign records no screen route")
	}
	if err := l.setup(sf, &ls); err != nil {
		return ls, err
	}
	env, err := fillAs[testplan.Env](l.rec.Holes, sf.Env.ID)
	if err != nil {
		return ls, err
	}
	ls.Env = env.Steps
	fixed, err := l.mints(sf, &ls)
	if err != nil {
		return ls, err
	}
	for _, st := range sf.Steps {
		step, err := l.step(sf, st, fixed[st.Seq])
		if err != nil {
			return ls, fmt.Errorf("step %d: %w", st.Seq, err)
		}
		ls.Steps = append(ls.Steps, step)
	}
	return ls, nil
}

// unanswered is, in form order, the principal hole of every actor with no principal that a step of sf
// runs as, then every top-level hole of sf that takes an answer the fill does not give.
func (l lowering) unanswered(sf testplan.ScenarioForm) []testplan.HoleID {
	var keys []string
	for _, st := range sf.Steps {
		keys = append(keys, st.Principal)
	}
	out := l.principalHoles(keys)
	for _, h := range testplan.ScenarioHoles(sf) {
		if _, answered := l.rec.Holes[h.ID]; len(h.Accepts) > 0 && !answered {
			out = append(out, h.ID)
		}
	}
	return out
}

// missingPrincipals is the principal hole of every actor with no principal that the lowered scenario runs
// something as besides its steps (unanswered named theirs): its browser, a setup call or mint, a probe.
func (l lowering) missingPrincipals(ls LoweredScenario) []testplan.HoleID {
	keys := []string{ls.Browser}
	for _, c := range ls.Setup {
		keys = append(keys, c.As)
	}
	for _, st := range ls.Steps {
		for _, pr := range st.Probes {
			keys = append(keys, pr.As)
		}
	}
	return l.principalHoles(keys)
}

// principalHoles is the principal hole of each actor among keys the fill gives no principal, once each,
// in the form's order.
func (l lowering) principalHoles(keys []string) []testplan.HoleID {
	var out []testplan.HoleID
	for _, h := range l.form.Principals {
		actor := strings.TrimPrefix(string(h.ID), "principal/")
		if _, missing := l.missing[actor]; missing && slices.Contains(keys, actor) {
			out = append(out, h.ID)
		}
	}
	return out
}

// browser is the principal key an acceptance variant's browser hole chooses, "" when it has none.
func (l lowering) browser(sf testplan.ScenarioForm) (string, error) {
	if sf.Browser == nil {
		return "", nil
	}
	return l.as(l.rec.Holes, *sf.Browser)
}

// mints lowers the scenario's Precondition choices after its free setup, in Precondition order, and
// returns, by step seq, the generated argument each fixes.
func (l lowering) mints(sf testplan.ScenarioForm, ls *LoweredScenario) (map[int][]LoweredArg, error) {
	fixed := map[int][]LoweredArg{}
	for _, h := range sf.Pre {
		seq, param, ok := preHoleStep(sf.ID, h.ID)
		if !ok {
			return nil, fmt.Errorf("%s names no step parameter", h.ID)
		}
		ch, err := fillAs[testplan.Choose](l.rec.Holes, h.ID)
		if err != nil {
			return nil, err
		}
		arg, err := l.mint(h, ch, param, ls)
		if err != nil {
			return nil, err
		}
		fixed[seq] = append(fixed[seq], arg)
	}
	return fixed, nil
}

// setup lowers the free setup list, each call through its catalog option's holes.
func (l lowering) setup(sf testplan.ScenarioForm, ls *LoweredScenario) error {
	s, err := fillAs[testplan.Setup](l.rec.Holes, sf.Setup.ID)
	if err != nil {
		return err
	}
	for i, call := range s.Calls {
		lc, err := l.setupCall(sf.Setup, i+1, call)
		if err != nil {
			return fmt.Errorf("setup call %d (%s): %w", i+1, call.Op, err)
		}
		ls.Setup = append(ls.Setup, lc)
	}
	return nil
}

// setupCall lowers free setup call n (1-based): an option the setup hole offers, every input of its
// catalog option answered, and an expect.
func (l lowering) setupCall(h testplan.Hole, n int, call testplan.SetupCall) (LoweredCall, error) {
	if !slices.Contains(h.Catalog, call.Op) {
		return LoweredCall{}, fmt.Errorf("%s is not one of the setup options", call.Op)
	}
	component, op, ok := optionTarget(call.Op, "setup:")
	if !ok {
		return LoweredCall{}, fmt.Errorf("%s names no operation", call.Op)
	}
	lc := LoweredCall{Component: component, Op: op, As: call.As, Expect: call.Expect}
	holes := l.catalog[call.Op].Holes
	if call.As != "" && !slices.ContainsFunc(holes, func(h testplan.Hole) bool { return h.Kind == testplan.HoleKindPrincipal }) {
		return lc, fmt.Errorf("the callee carries no principal, so the call runs as none, not %q", call.As)
	}
	for _, ih := range holes {
		if err := l.setupHole(ih, call, n, &lc); err != nil {
			return lc, err
		}
	}
	return lc, nil
}

// setupInput appends free setup call n's answer to input hole ih of its catalog option.
func setupInput(args []LoweredArg, ih testplan.Hole, call testplan.SetupCall, n int) ([]LoweredArg, error) {
	param := lastSegment(ih.ID)
	f, ok := call.Inputs[param]
	if !ok {
		return nil, fmt.Errorf("no input %s", param)
	}
	return appendArg(args, param, f, setupOnly(n))
}

// setupHole judges free setup call n against one hole of its catalog option, lowering it into lc: an
// input is answered, its expect is of a kind the hole takes, and it runs as one of the principals (or a
// declared extra subject) its "as" hole offers. A call whose option has no "as" hole (its callee
// carries no principal) runs as none.
func (l lowering) setupHole(h testplan.Hole, call testplan.SetupCall, n int, lc *LoweredCall) error {
	switch h.Kind {
	case testplan.HoleKindInput:
		var err error
		lc.Inputs, err = setupInput(lc.Inputs, h, call, n)
		return err
	case testplan.HoleKindExpect:
		return answers(h, call.Expect)
	case testplan.HoleKindPrincipal:
		return l.asKey(h, call.As)
	case testplan.HoleKindEffect, testplan.HoleKindReply, testplan.HoleKindAct, testplan.HoleKindPre,
		testplan.HoleKindSetup, testplan.HoleKindEnv, testplan.HoleKindSubjects:
	}
	return nil
}

// mint lowers a Precondition choice: its nested mints first, then the mint call, appended to the setup.
// It returns the generated argument that takes the minted id: a ref to the mint's result at the option's
// path.
func (l lowering) mint(h testplan.Hole, ch testplan.Choose, param string, ls *LoweredScenario) (LoweredArg, error) {
	o, ok := optionOf(h.Options, ch.Option)
	if !ok {
		return nil, fmt.Errorf("%s: %s is not one of its options", h.ID, ch.Option)
	}
	mb, ok := o.Discharge.(testplan.MintBySetup)
	if !ok {
		return nil, fmt.Errorf("%s: option %s mints nothing", h.ID, o.ID)
	}
	lc := LoweredCall{Component: mb.Component, Op: mb.Op, Expect: testplan.Succeeds{}}
	var nested []LoweredArg
	for _, oh := range o.Holes {
		arg, err := l.mintHole(oh, ch, &lc, ls)
		if err != nil {
			return nil, err
		}
		if arg != nil {
			nested = append(nested, arg)
		}
	}
	lc.Inputs = append(lc.Inputs, nested...)
	ls.Setup = append(ls.Setup, lc)
	return ArgRef{Name: param, From: testplan.SetupResult{Index: len(ls.Setup)}, Path: mb.Path}, nil
}

// mintHole lowers one hole of a chosen mint option into its call lc: an input, the principal, or a
// nested Precondition, whose mint it lowers first and whose generated argument it returns.
func (l lowering) mintHole(oh testplan.Hole, ch testplan.Choose, lc *LoweredCall, ls *LoweredScenario) (LoweredArg, error) {
	switch oh.Kind {
	case testplan.HoleKindPre:
		nch, err := fillAs[testplan.Choose](ch.Holes, oh.ID)
		if err != nil {
			return nil, err
		}
		return l.mint(oh, nch, lastSegment(oh.ID), ls)
	case testplan.HoleKindPrincipal:
		var err error
		lc.As, err = l.as(ch.Holes, oh)
		return nil, err
	case testplan.HoleKindInput:
		f, ok := ch.Holes[oh.ID]
		if !ok {
			return nil, fmt.Errorf("%s: no answer", oh.ID)
		}
		var err error
		lc.Inputs, err = appendArg(lc.Inputs, lastSegment(oh.ID), f, setupOnly(len(ls.Setup)+1))
		return nil, err
	case testplan.HoleKindExpect, testplan.HoleKindEffect, testplan.HoleKindReply, testplan.HoleKindAct,
		testplan.HoleKindSetup, testplan.HoleKindEnv, testplan.HoleKindSubjects:
	}
	return nil, fmt.Errorf("%s: a mint has no %s hole", oh.ID, oh.Kind)
}

func (l lowering) step(sf testplan.ScenarioForm, st testplan.StepForm, fixed []LoweredArg) (LoweredStep, error) {
	ls := LoweredStep{Seq: st.Seq, Op: st.Op, Contract: st.Contract, Component: st.Component, Principal: st.Principal, Asserts: assertHoles(st)}
	if err := l.stepInputs(st, &ls); err != nil {
		return ls, err
	}
	ls.Inputs = append(ls.Inputs, fixed...)
	f, answered := l.rec.Holes[st.Expect.ID]
	switch {
	case answered:
		if err := answers(st.Expect, f); err != nil {
			return ls, err
		}
		ls.Expect = f
	case len(st.Expect.Accepts) > 0:
		return ls, fmt.Errorf("%s: no answer", st.Expect.ID)
	}
	if err := l.replies(sf, st, &ls); err != nil {
		return ls, err
	}
	return ls, l.stepProbe(st, &ls)
}

// stepInputs lowers a step's input holes: an argument per parameter, or a browser step's gesture.
func (l lowering) stepInputs(st testplan.StepForm, ls *LoweredStep) error {
	for _, h := range st.Inputs {
		f, ok := l.rec.Holes[h.ID]
		if !ok {
			return fmt.Errorf("%s: no answer", h.ID)
		}
		scope := beforeStep(st.Seq)
		if l.form.Contract == testplan.AcceptanceKey {
			scope = orPlanLiteral(scope)
		}
		var err error
		if h.Kind == testplan.HoleKindAct {
			ls.UI, err = gesture(f)
		} else {
			ls.Inputs, err = appendArg(ls.Inputs, lastSegment(h.ID), f, scope)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", h.ID, err)
		}
	}
	return nil
}

// gesture is a browser step's act answer: at least one UI action.
func gesture(f testplan.Fill) (*LoweredUI, error) {
	acts, ok := f.(testplan.UIActions)
	if !ok || len(acts.Items) == 0 {
		return nil, fmt.Errorf("the gesture has no action")
	}
	return &LoweredUI{Actions: acts.Items}, nil
}

// stepProbe lowers the probe the step's effect chooses, its differential on unless the probe reads the
// step's own result, the step is expected to fail, or the step writes nothing (an acceptance step whose
// answer is told to another actor reads: the state is the same before and after it).
func (l lowering) stepProbe(st testplan.StepForm, ls *LoweredStep) error {
	if st.Effect == nil || len(st.Effect.Options) == 0 {
		return nil
	}
	ch, err := fillAs[testplan.Choose](l.rec.Holes, st.Effect.ID)
	if err != nil {
		return err
	}
	pr, err := l.probe(*st.Effect, ch, st.Seq)
	if err != nil {
		return err
	}
	_, refused := ls.Expect.(testplan.Fails)
	_, writes := st.Access.(testplan.Writes)
	pr.Differential = writes && !refused && !readsStep(pr.Inputs, st.Seq)
	ls.Probes = []LoweredProbe{pr}
	return nil
}

// replies lowers a browser step's observed replies, each observation marked Immediate and Final when its
// reply is.
func (l lowering) replies(sf testplan.ScenarioForm, st testplan.StepForm, ls *LoweredStep) error {
	for _, h := range st.Replies {
		if len(h.Accepts) == 0 {
			continue // a reply the harness cannot observe takes no answer
		}
		obs, err := fillAs[testplan.UIObservations](l.rec.Holes, h.ID)
		if err != nil {
			return err
		}
		if len(obs.Items) == 0 {
			return fmt.Errorf("%s: the reply asserts nothing: a reply states at least one thing the user sees", h.ID)
		}
		ls.UI = observed(ls.UI, obs.Items, pathReply(sf, lastSegment(h.ID)))
	}
	return nil
}

// observed is ui with observations appended, each marked as reply r is (Immediate, Final).
func observed(ui *LoweredUI, obs []methodcheck.UIObservable, r scenario.Reply) *LoweredUI {
	if ui == nil {
		ui = &LoweredUI{}
	}
	for _, o := range obs {
		ui.Observations = append(ui.Observations, o)
		ui.Immediate = append(ui.Immediate, r.Immediate)
		ui.Final = append(ui.Final, r.Final)
	}
	return ui
}

// pathReply is the reply of node on the scenario's rendered path; the zero Reply (neither Immediate nor
// Final) when the path carries none.
func pathReply(sf testplan.ScenarioForm, node string) scenario.Reply {
	for _, v := range sf.Path {
		if v.Reply != nil && v.Reply.Node == node {
			return *v.Reply
		}
	}
	return scenario.Reply{}
}

// probe lowers the probe option an effect hole chooses.
func (l lowering) probe(h testplan.Hole, ch testplan.Choose, seq int) (LoweredProbe, error) {
	o, ok := optionOf(h.Options, ch.Option)
	if !ok {
		return LoweredProbe{}, fmt.Errorf("%s: %s is not one of its options", h.ID, ch.Option)
	}
	pv, ok := o.Discharge.(testplan.ProbeVia)
	if !ok {
		return LoweredProbe{}, fmt.Errorf("%s: option %s is no probe", h.ID, o.ID)
	}
	pr := LoweredProbe{Component: pv.Component, Op: pv.Op}
	for _, oh := range o.Holes {
		if err := l.probeHole(oh, ch, seq, &pr); err != nil {
			return pr, err
		}
	}
	return pr, nil
}

// probeHole lowers one hole of a chosen probe option into pr: an input, its expect, or its principal.
func (l lowering) probeHole(oh testplan.Hole, ch testplan.Choose, seq int, pr *LoweredProbe) error {
	var err error
	switch oh.Kind {
	case testplan.HoleKindInput, testplan.HoleKindExpect:
		f, ok := ch.Holes[oh.ID]
		if !ok {
			return fmt.Errorf("%s: no answer", oh.ID)
		}
		if oh.Kind == testplan.HoleKindExpect {
			pr.Expect = f
			return answers(oh, f)
		}
		pr.Inputs, err = appendArg(pr.Inputs, lastSegment(oh.ID), f, afterStep(seq))
		return err
	case testplan.HoleKindPrincipal:
		pr.As, err = l.as(ch.Holes, oh)
		return err
	case testplan.HoleKindEffect, testplan.HoleKindReply, testplan.HoleKindAct, testplan.HoleKindPre,
		testplan.HoleKindSetup, testplan.HoleKindEnv, testplan.HoleKindSubjects:
	}
	return fmt.Errorf("%s: a probe has no %s hole", oh.ID, oh.Kind)
}

// as is the principal or extra-subject key a call's "as" hole chooses.
func (l lowering) as(holes map[testplan.HoleID]testplan.Fill, h testplan.Hole) (string, error) {
	ch, err := fillAs[testplan.Choose](holes, h.ID)
	if err != nil {
		return "", err
	}
	if key, ok := strings.CutPrefix(string(ch.Option), "principal:"); ok && slices.Contains(h.Catalog, ch.Option) {
		return key, nil
	}
	if key, ok := strings.CutPrefix(string(ch.Option), "subject:"); ok {
		if _, declared := l.rec.Subjects[key]; declared {
			return key, nil
		}
	}
	return "", fmt.Errorf("%s: %s is neither one of its principals nor a declared extra subject", h.ID, ch.Option)
}

// asKey judges a setup call's As (a key, not a choice) against its option's "as" hole, as l.as judges a
// choice: one of the hole's principals or a declared extra subject.
func (l lowering) asKey(h testplan.Hole, key string) error {
	if key == "" {
		return fmt.Errorf("%s: the callee carries a principal, so the call names who it runs as", h.ID)
	}
	if _, declared := l.rec.Subjects[key]; declared || slices.Contains(h.Catalog, testplan.OptionID("principal:"+key)) {
		return nil
	}
	return fmt.Errorf("%s: %q is neither one of its principals nor a declared extra subject", h.ID, key)
}

// answers: fill f is of a kind hole h accepts (a hole that accepts nothing takes no answer).
func answers(h testplan.Hole, f testplan.Fill) error {
	if f == nil {
		return fmt.Errorf("%s: no answer", h.ID)
	}
	if k := fillKind(f); !slices.Contains(h.Accepts, k) {
		return fmt.Errorf("%s: a %s answer, but the hole takes %v", h.ID, k, h.Accepts)
	}
	return nil
}

// fillKind is the wire kind of fill f: its envelope's kind (testplan.MarshalFill).
func fillKind(f testplan.Fill) testplan.FillKind {
	raw, err := testplan.MarshalFill(f)
	if err != nil {
		return ""
	}
	var env struct {
		Kind testplan.FillKind `json:"kind"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return ""
	}
	return env.Kind
}

// browserScenario: a step of the scenario is a browser gesture (its input is an act hole).
func browserScenario(sf testplan.ScenarioForm) bool {
	return slices.ContainsFunc(sf.Steps, func(st testplan.StepForm) bool {
		return slices.ContainsFunc(st.Inputs, func(h testplan.Hole) bool { return h.Kind == testplan.HoleKindAct })
	})
}

// derivedSkip is the scenario's skip: the first setup call, then step of the acceptance plan (each
// lands on a contract of its own) or probe, that calls a component whose building activity has not
// integrated.
func (l lowering) derivedSkip(ls LoweredScenario) testplan.DerivedSkip {
	for _, c := range calledComponents(ls) {
		for id, act := range l.form.Blocking {
			if scenario.Normalize(id) == scenario.Normalize(c) {
				return testplan.WaitsOn{Blocking: act, Component: id}
			}
		}
	}
	return nil
}

// calledComponents is every component the scenario calls besides a contract's own subject, in order: its
// setup calls', then per step the component an acceptance step lands on (by its System id, so a facet's
// contract waits on its component's activity) and its probes'.
func calledComponents(ls LoweredScenario) []string {
	var calls []string
	for _, c := range ls.Setup {
		calls = append(calls, c.Component)
	}
	for _, st := range ls.Steps {
		if c := cmp.Or(st.Component, st.Contract); c != "" {
			calls = append(calls, c)
		}
		for _, pr := range st.Probes {
			calls = append(calls, pr.Component)
		}
	}
	return calls
}

// refScope is which earlier results an argument may read where it is used.
type refScope func(from testplan.RefSource) bool

// setupOnly: a setup call (or mint) numbered n reads only an earlier setup call's result.
func setupOnly(n int) refScope {
	return func(from testplan.RefSource) bool {
		s, ok := from.(testplan.SetupResult)
		return ok && s.Index < n
	}
}

// beforeStep: step seq reads any setup result and the results of earlier steps and their probes.
func beforeStep(seq int) refScope {
	return func(from testplan.RefSource) bool {
		switch f := from.(type) {
		case testplan.SetupResult:
			return true
		case testplan.StepResult:
			return f.Seq < seq
		case testplan.ProbeResult:
			return f.Seq < seq
		case testplan.PlanLiteral:
		}
		return false
	}
}

// orPlanLiteral is scope that also reads another plan's literal: an acceptance step's input may reuse the
// literal the plan of the contract it lands on answers the same input with (ResolvePlanLiterals inlines
// it); a contract's own plan stands alone.
func orPlanLiteral(scope refScope) refScope {
	return func(from testplan.RefSource) bool {
		_, ok := from.(testplan.PlanLiteral)
		return ok || scope(from)
	}
}

// afterStep: a probe of step seq also reads the step's own result (it runs after the step).
func afterStep(seq int) refScope {
	return func(from testplan.RefSource) bool {
		if f, ok := from.(testplan.StepResult); ok && f.Seq == seq {
			return true
		}
		return beforeStep(seq)(from)
	}
}

// appendArg appends the argument a parameter's fill lowers to: a Literal or a Ref; an Omit adds none.
func appendArg(args []LoweredArg, param string, f testplan.Fill, scope refScope) ([]LoweredArg, error) {
	switch v := f.(type) {
	case testplan.Literal:
		return append(args, ArgLiteral{Name: param, JSON: v.JSON}), nil
	case testplan.Ref:
		from, path, err := testplan.ParseRefTargetID(v.Target)
		if err != nil {
			return nil, err
		}
		if !scope(from) {
			return nil, fmt.Errorf("input %s reads %s, which has not run where it is used", param, v.Target)
		}
		return append(args, ArgRef{Name: param, From: from, Path: path}), nil
	case testplan.Omit:
		return args, nil
	case testplan.Returns, testplan.Fails, testplan.Succeeds, testplan.Choose, testplan.Principal,
		testplan.UIActions, testplan.UIObservations, testplan.Setup, testplan.Env, testplan.Subjects:
	}
	return nil, fmt.Errorf("input %s: a %T is no argument", param, f)
}

// readsStep reports whether arguments read a result of step seq: its own, or one of its probes'.
func readsStep(args []LoweredArg, seq int) bool {
	return slices.ContainsFunc(args, func(a LoweredArg) bool {
		ref, ok := a.(ArgRef)
		if !ok {
			return false
		}
		switch f := ref.From.(type) {
		case testplan.StepResult:
			return f.Seq == seq
		case testplan.ProbeResult:
			return f.Seq == seq
		case testplan.SetupResult, testplan.PlanLiteral:
		}
		return false
	})
}

// fillAs is hole id's answer as a T.
func fillAs[T testplan.Fill](holes map[testplan.HoleID]testplan.Fill, id testplan.HoleID) (T, error) {
	var zero T
	f, ok := holes[id]
	if !ok {
		return zero, fmt.Errorf("%s: no answer", id)
	}
	v, ok := f.(T)
	if !ok {
		return zero, fmt.Errorf("%s: a %T, want a %T", id, f, zero)
	}
	return v, nil
}

func optionOf(os []testplan.Option, id testplan.OptionID) (testplan.Option, bool) {
	i := slices.IndexFunc(os, func(o testplan.Option) bool { return o.ID == id })
	if i < 0 {
		return testplan.Option{}, false
	}
	return os[i], true
}

// optionTarget is the component and op an option id "<prefix><component>.<Op>" names.
func optionTarget(id testplan.OptionID, prefix string) (string, string, bool) {
	rest, ok := strings.CutPrefix(string(id), prefix)
	i := strings.LastIndex(rest, ".")
	if !ok || i <= 0 || i == len(rest)-1 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// lastSegment is a hole id's last segment: the parameter of an input or Precondition hole, the node of a
// reply hole.
func lastSegment(id testplan.HoleID) string { return string(id[strings.LastIndex(string(id), "/")+1:]) }

// preHoleStep is the step seq and parameter of a step Precondition hole <scn>/pre/s<seq>/<param>.
func preHoleStep(scn string, id testplan.HoleID) (int, string, bool) {
	rest, ok := strings.CutPrefix(string(id), scn+"/pre/s")
	if !ok {
		return 0, "", false
	}
	seqText, param, found := strings.Cut(rest, "/")
	seq, err := strconv.Atoi(seqText)
	if !found || err != nil || param == "" || strings.Contains(param, "/") {
		return 0, "", false
	}
	return seq, param, true
}

// assertHoles are the holes of st that assert it: expect (when it takes an answer), effect, replies.
func assertHoles(st testplan.StepForm) []testplan.HoleID {
	var ids []testplan.HoleID
	if len(st.Expect.Accepts) > 0 {
		ids = append(ids, st.Expect.ID)
	}
	if st.Effect != nil {
		ids = append(ids, st.Effect.ID)
	}
	for _, r := range st.Replies {
		ids = append(ids, r.ID)
	}
	return ids
}

// ResolvePlanLiterals is lp with every argument that reads a PlanLiteral (an acceptance plan's reuse of a
// literal of another plan) replaced by the literal it names: the answer of that plan's hole, recorded in
// plans by contract key. Nothing generated carries a reference to another plan. A PlanLiteral that names
// no Literal of a recorded plan is an error (Check refuses it first: VALUE/ref-target).
func ResolvePlanLiterals(lp LoweredPlan, plans map[string]testplan.TestPlanRecord) (LoweredPlan, error) {
	out := lp
	out.Scenarios = slices.Clone(lp.Scenarios)
	for i := range out.Scenarios {
		ls := &out.Scenarios[i]
		ls.Steps = slices.Clone(ls.Steps)
		for j := range ls.Steps {
			st := &ls.Steps[j]
			var err error
			if st.Inputs, err = resolvePlanLiterals(st.Inputs, plans); err != nil {
				return LoweredPlan{}, fmt.Errorf("testgen: %s %s step %d: %w", lp.Contract, ls.ID, st.Seq, err)
			}
		}
	}
	return out, nil
}

// resolvePlanLiterals is args with each PlanLiteral ref replaced by the literal it names (ResolvePlanLiterals).
func resolvePlanLiterals(args []LoweredArg, plans map[string]testplan.TestPlanRecord) ([]LoweredArg, error) {
	out := slices.Clone(args)
	for i, a := range out {
		ref, ok := a.(ArgRef)
		if !ok {
			continue
		}
		pl, ok := ref.From.(testplan.PlanLiteral)
		if !ok {
			continue
		}
		lit, ok := plans[pl.Component].Holes[pl.Hole].(testplan.Literal)
		if !ok || len(ref.Path) > 0 {
			return nil, fmt.Errorf("input %s reads plan %s hole %s, which records no literal there", ref.Name, pl.Component, pl.Hole)
		}
		out[i] = ArgLiteral{Name: ref.Name, JSON: lit.JSON}
	}
	return out, nil
}

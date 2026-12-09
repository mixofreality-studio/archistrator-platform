package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// acceptance.go is the acceptance plan on forms (SPEC §5.12). The acceptance plan is the plan keyed
// AcceptanceKey: a TestPlanRecord like any contract's, filling a PlanForm built by the same builder over
// the residual acceptance variants (scenario.AcceptanceResidual: "<scenario>@<client>", the paths no one
// client's plan covers). A variant walks several components, so each of its steps is laid out by the
// builder of the contract its stimulus lands on (StepForm.Contract): its inputs, its expect, its effect
// probes, its replies and its Preconditions are exactly what that contract's own plan gives the stimulus.
// On top of that:
//   - a step whose outcome is told to an actor who did not make it (the LaterOutcome that makes the variant
//     residual) is observed through a probe, read as whichever principal the engineer chooses: the step
//     owes an ObserveEffect even on a Client, and even when it reads. This deviates from a contract's own
//     plan, where only a write of a stateful component owes one: the other actor's view is what the variant
//     exists to prove. The probe of a read is not differential (the state is the same before and after).
//     A write is still judged per path, as there: a step calling a write whose segment on the variant's
//     source scenario is determined to write nothing (a refusal: the Manager segments its calls open,
//     actorSegmentWrites) owes none. An effect with no probe to offer is the design's to cure
//     (OBS-E/no-reader), not a hole;
//   - a step the variant shares with that contract's own plan offers, on each input, a PlanLiteral ref
//     target naming the same input of that plan, so the literal is reused, not restated (replaces the
//     binding model's planRef);
//   - the principal a variant's browser runs as is a choice hole of the variant, BrowserHole(variant), over
//     the principals of the actors its browser steps are made by (RUNAS: a variant
//     whose browser steps are made by two actors is RUNAS-E/browser-actors, the use case's to cure, since a
//     browser is one identity per launch); a probe's "as" is the same principal choice every probe of every
//     form has;
//   - a variant through an MCP App, when the harness has no MCP host to drive one (MCPAppAcceptanceHost),
//     is skipped by the platform (NoHost) and has no holes; Check warns of it (OBS/no-host).
//
// The acceptance variants are not null-discriminated (earmark E22): the form owes no Kill and no Separate.
//
// The key routes in one place: planFormWith and planObligations dispatch it, so Form, Obligations, Check
// and Witness reach the acceptance plan through them.

// AcceptanceKey is the acceptance plan's key (methodcheck.AcceptancePlanKey, which no contract may take:
// CONTRACT-KEY-RESERVED).
const AcceptanceKey = methodcheck.AcceptancePlanKey

// browserHoleSuffix ends a variant's browser hole id.
const browserHoleSuffix = "/principal/browser"

// BrowserHole is variant scn's choice of the principal its browser runs as, <scn>/principal/browser: every
// browser step of the variant is a gesture in that principal's page.
func BrowserHole(scn string) HoleID { return HoleID(scn + browserHoleSuffix) }

// BrowserHoleScenario is the variant browser hole id belongs to; false for any other hole.
func BrowserHoleScenario(id HoleID) (string, bool) {
	scn, ok := strings.CutSuffix(string(id), browserHoleSuffix)
	return scn, ok && scn != ""
}

// CapabilityMCPAppAcceptanceHost is the platform capability an acceptance variant through an MCP App waits
// on (HarnessCapabilities.MCPAppAcceptanceHost).
const CapabilityMCPAppAcceptanceHost = "mcpapp-acceptance-host"

// CapabilityOneBrowserIdentity is the platform capability browser variants whose actors share no identity
// wait on: the harness launches the app once per run, with one browser identity.
const CapabilityOneBrowserIdentity = "one-browser-identity-per-launch"

// CodeObsNoHost is the Warning Check raises on the acceptance plan when the platform skips variants it
// cannot run (NoHost): they are named, owned by the platform, and come back when the capability lands.
const CodeObsNoHost = "OBS/no-host"

// AcceptanceForm is the acceptance plan's form: Contract AcceptanceKey, one ScenarioForm per residual
// acceptance variant in id order. The error is an underivable project, or a variant's step landing on a
// component with no service contract.
func AcceptanceForm(p methodcheck.Project) (PlanForm, error) {
	d := newDesign(p)
	return acceptanceFormWith(d, d.capabilities())
}

// planKey: key names a plan of the project, a contract's or the acceptance plan's.
func planKey(d design, key string) bool {
	_, ok := d.ServiceContracts[key]
	return ok || key == AcceptanceKey
}

// planFormWith is the form of plan key over harness h: the one place a plan key routes to its builder.
func planFormWith(d design, key string, h HarnessCapabilities) (PlanForm, error) {
	if key == AcceptanceKey {
		return acceptanceFormWith(d, h)
	}
	return formWith(d, key, h)
}

// planObligations is the obligations of plan key, routed as planFormWith routes its form.
func planObligations(d design, key string) ([]Obligation, error) {
	if key == AcceptanceKey {
		a, err := newAcceptance(d, d.capabilities())
		if err != nil {
			return nil, err
		}
		return a.obligations(), nil
	}
	return obligations(d, key)
}

// acceptanceWitness is Witness of the acceptance plan.
func acceptanceWitness(d design) (TestPlanRecord, error) {
	a, err := newAcceptance(d, d.capabilities())
	if err != nil {
		return TestPlanRecord{}, err
	}
	return a.witness(d.capabilities())
}

func acceptanceFormWith(d design, h HarnessCapabilities) (PlanForm, error) {
	a, err := newAcceptance(d, h)
	if err != nil {
		return PlanForm{}, err
	}
	return a.form(h)
}

// acceptance is the design under the acceptance plan: its residual variants and, per step, the contract
// the step's stimulus lands on and that contract's subject.
type acceptance struct {
	d        design
	in       scenario.Input
	all      []scenario.Scenario
	variants []scenario.Scenario    // residual, in id order
	skip     map[string]DerivedSkip // the variants the platform will not run (NoHost), by id
	target   map[StepRef]string     // the contract key each step lands on
	subjects map[string]subject     // by contract key
	forms    map[string]*PlanForm   // each target's own plan form, built on first use (PlanLiteral targets)
}

func newAcceptance(d design, h HarnessCapabilities) (*acceptance, error) {
	in, r, err := d.derived()
	if err != nil {
		return nil, err
	}
	a := &acceptance{d: d, in: in, all: r.Scenarios, target: map[StepRef]string{}, subjects: map[string]subject{},
		skip: map[string]DerivedSkip{}, forms: map[string]*PlanForm{}}
	for _, v := range acceptanceVariants(in, r.Scenarios) {
		if err := a.addVariant(v, h); err != nil {
			return nil, err
		}
	}
	a.skipDivergentBrowsers()
	return a, nil
}

// skipDivergentBrowsers keeps the browser variants the platform runs to one identity: when the actors their
// browser steps are made by share none, the identity most of them can run as is kept (the first by name
// on a tie), and every browser variant that cannot run as it is skipped by the platform
// (NoHost one-browser-identity-per-launch) until the harness launches once per identity.
func (a *acceptance) skipDivergentBrowsers() {
	actors := map[string][]string{} // browser variant -> its browser actors
	surface := map[string]string{}
	count := map[string]int{}
	for _, v := range a.live() {
		if xs := a.browserActors(v); len(xs) > 0 {
			actors[v.ID], surface[v.ID] = xs, a.browserSurface(v)
			for _, x := range xs {
				count[x]++
			}
		}
	}
	keep := mostShared(count)
	if count[keep] == len(actors) {
		return // one identity every browser variant can run as
	}
	for id, xs := range actors {
		if !slices.Contains(xs, keep) {
			a.skip[id] = NoHost{Capability: CapabilityOneBrowserIdentity, Surface: surface[id]}
		}
	}
}

// mostShared is the actor most browser variants can run as, the first by name on a tie ("" for none).
func mostShared(count map[string]int) string {
	keep := ""
	for _, x := range slices.Sorted(maps.Keys(count)) {
		if count[x] > count[keep] {
			keep = x
		}
	}
	return keep
}

// browserActors is the actors variant v's browser steps are made by, as the form offers them (a principal
// of an authorizing browser surface), in step order.
func (a *acceptance) browserActors(v scenario.Scenario) []string {
	var out []string
	for _, st := range v.Stimuli {
		s := a.subjects[a.target[StepRef{Scenario: v.ID, Seq: st.Seq}]]
		if x := PrincipalKey(st); s.browser && authorizes(s.kind) && a.in.Actors[x] && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// browserSurface is the contract variant v's first browser step lands on.
func (a *acceptance) browserSurface(v scenario.Scenario) string {
	for _, st := range v.Stimuli {
		if key := a.target[StepRef{Scenario: v.ID, Seq: st.Seq}]; a.subjects[key].browser {
			return key
		}
	}
	return ""
}

// acceptanceDesign is the acceptance plan's design findings, plan or no plan (checker.designOnly over its
// form): nil when the design has no residual variant or its form cannot be derived (the plan's check
// reports that, once one is recorded).
func acceptanceDesign(d design) []Finding {
	a, err := newAcceptance(d, d.capabilities())
	if err != nil || len(a.variants) == 0 {
		return nil
	}
	f, err := a.form(d.capabilities())
	if err != nil {
		return nil
	}
	empty := TestPlanRecord{Contract: AcceptanceKey, Principals: map[string]Principal{}, Subjects: map[string]ExtraSubject{}, Holes: map[HoleID]Fill{}}
	c := newChecker(d, AcceptanceKey, f, empty, decoded{}, a.obligations())
	c.designOnly()
	var out []Finding
	for ph := range phaseCount {
		for _, e := range c.out[ph] {
			out = append(out, e.f)
		}
	}
	return out
}

// live is the variants the platform runs: every residual variant it does not skip.
func (a *acceptance) live() []scenario.Scenario {
	return slices.DeleteFunc(slices.Clone(a.variants), func(v scenario.Scenario) bool { return a.skip[v.ID] != nil })
}

// acceptanceVariants is the acceptance variants (scenario.ForAcceptance over every client contract) that
// are residual (scenario.AcceptanceResidual), in id order.
func acceptanceVariants(in scenario.Input, all []scenario.Scenario) []scenario.Scenario {
	var clients []string
	for key, c := range in.Contracts {
		if c.Client {
			clients = append(clients, key)
		}
	}
	slices.Sort(clients)
	residual := map[string]bool{}
	for _, rs := range scenario.AcceptanceResidual(all, clients) {
		residual[rs.Scenario] = true
	}
	out := slices.DeleteFunc(scenario.ForAcceptance(all, clients), func(v scenario.Scenario) bool { return !residual[v.ID] })
	slices.SortStableFunc(out, func(x, y scenario.Scenario) int { return strings.Compare(x.ID, y.ID) })
	return out
}

// addVariant records variant v: the contract each of its steps lands on, that contract's subject, and
// the platform's skip of a variant through an MCP App the harness cannot host (NoHost).
func (a *acceptance) addVariant(v scenario.Scenario, h HarnessCapabilities) error {
	for _, st := range v.Stimuli {
		key, ok := contractKeyOf(a.d, st.Input.To)
		if !ok {
			return fmt.Errorf("testplan: acceptance %s s%d lands on %q, which has no service contract", v.ID, st.Seq, st.Input.To)
		}
		if err := a.addSubject(key); err != nil {
			return err
		}
		a.target[StepRef{Scenario: v.ID, Seq: st.Seq}] = key
		if hostless(a.d, key, h) && a.skip[v.ID] == nil {
			a.skip[v.ID] = NoHost{Capability: CapabilityMCPAppAcceptanceHost, Surface: key}
		}
	}
	a.variants = append(a.variants, v)
	return nil
}

// addSubject records contract key's subject, once.
func (a *acceptance) addSubject(key string) error {
	if _, done := a.subjects[key]; done {
		return nil
	}
	s, err := newSubject(a.d, key)
	a.subjects[key] = s
	return err
}

// hostless: contract key is an MCP App and the harness has no MCP host an acceptance run can drive it in.
func hostless(d design, key string, h HarnessCapabilities) bool {
	_, s, ok := d.ClientSurface(key)
	return ok && s == methodcheck.SurfaceMCPApp && !h.MCPAppAcceptanceHost
}

// contractKeyOf is the contract a stimulus lands on: the key whose Normalize is to (as ForComponentAs
// projects a contract key), else the contract whose component's is.
func contractKeyOf(d design, to string) (string, bool) {
	keys := slices.Sorted(maps.Keys(d.ServiceContracts))
	for _, key := range keys {
		if to != "" && scenario.Normalize(key) == to {
			return key, true
		}
	}
	for _, key := range keys {
		if c := d.ServiceContracts[key].Component; to != "" && c != "" && scenario.Normalize(c) == to {
			return key, true
		}
	}
	return "", false
}

// sourceID is the id of the scenario an acceptance variant walks: the variant id without "@<client>".
func sourceID(variant string) string {
	if i := strings.LastIndex(variant, "@"); i >= 0 {
		return variant[:i]
	}
	return variant
}

// ---- obligations ----

// obligations is everything the acceptance plan must prove: per variant the platform runs (id order) and
// step (seq order) what the contract it lands on owes the stimulus, then a RunAs per originating actor. No
// Kill and no Separate: acceptance variants are not null-discriminated (E22).
func (a *acceptance) obligations() []Obligation {
	var out []Obligation
	for _, v := range a.live() {
		for i := range v.Stimuli {
			out = append(out, a.stepObligations(v, i)...)
		}
	}
	for _, r := range a.runAs() {
		out = append(out, r)
	}
	return out
}

// stepObligations is what step i of variant v owes: what the contract it lands on owes the stimulus in its
// own plan (subject.stepObligations over the variant's earlier steps on that contract, so a Precondition is
// raised exactly as there), plus an ObserveEffect when the step's outcome is told to an actor who did not
// make it and nothing else observes the step's effect.
func (a *acceptance) stepObligations(v scenario.Scenario, i int) []Obligation {
	st := v.Stimuli[i]
	at := StepRef{Scenario: v.ID, Seq: st.Seq}
	s := a.subjects[a.target[at]]
	own := v
	own.Stimuli = nil
	for _, e := range v.Stimuli[:i] {
		if e.Input.To == st.Input.To {
			own.Stimuli = append(own.Stimuli, e)
		}
	}
	own.Stimuli = append(own.Stimuli, st)
	out := s.stepObligations(own, len(own.Stimuli)-1)
	observed := slices.ContainsFunc(out, func(o Obligation) bool { _, ok := o.(ObserveEffect); return ok })
	toldElsewhere := slices.ContainsFunc(st.Replies, func(r scenario.Reply) bool { return scenario.IsLaterOutcome(st, r, s.isKind("client")) })
	if !observed && st.Input.Op != "" && toldElsewhere && a.stepWrites(s, v.ID, st) {
		out = slices.Insert(out, 0, Obligation(ObserveEffect{At: at}))
	}
	return out
}

// stepWrites: step st of variant is not a write the variant's source scenario is determined to leave
// undone. A Manager's own segment (subject.pathWrites); a Client's, the Manager segments its calls open
// (managerChains.actorSegmentWrites): those owe an effect when they write or are undetermined, and when
// they call only reads (the other actor's view of a read is what the variant proves). Any other subject
// fails closed.
func (a *acceptance) stepWrites(s subject, variant string, st scenario.Stimulus) bool {
	if !s.isKind("client") {
		return s.pathWrites(variant, st)
	}
	writes, determined, writeOp := a.d.managerChains().actorSegmentWrites(sourceID(variant), st)
	return writes || !determined || !writeOp
}

// runAs is one RunAs per actor originating a step that lands on a component that authorizes its caller,
// by actor.
func (a *acceptance) runAs() []RunAs {
	var actors []string
	for _, v := range a.live() {
		for _, st := range v.Stimuli {
			if s := a.subjects[a.target[StepRef{Scenario: v.ID, Seq: st.Seq}]]; authorizes(s.kind) {
				actors = append(actors, originators(st)...)
			}
		}
	}
	actors = slices.DeleteFunc(actors, func(x string) bool { return !a.in.Actors[x] })
	slices.Sort(actors)
	actors = slices.Compact(actors)
	agents := methodcheck.AgentActors(a.d.Project)
	out := make([]RunAs, 0, len(actors))
	for _, x := range actors {
		out = append(out, RunAs{Actor: x, Agent: agents[x]})
	}
	return out
}

// targets is every contract a step of a variant the platform runs lands on, by key.
func (a *acceptance) targets() []string {
	var out []string
	for _, v := range a.live() {
		for _, st := range v.Stimuli {
			out = append(out, a.target[StepRef{Scenario: v.ID, Seq: st.Seq}])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ---- the form ----

func (a *acceptance) form(h HarnessCapabilities) (PlanForm, error) {
	root := newFormBuilder(subject{p: a.d, in: a.in}, AcceptanceKey, h, a.obligations())
	if err := a.buildCatalog(&root); err != nil {
		return PlanForm{}, err
	}
	blocking, err := a.d.UnintegratedComponents()
	if err != nil {
		return PlanForm{}, err
	}
	f := PlanForm{
		Contract: AcceptanceKey, Context: a.context(), Catalog: root.catalog, Teach: teachTable(),
		Subjects:   newHole(SubjectsHole, HoleKindSubjects, []FillKind{FillSubjects}),
		Principals: []Hole{}, Scenarios: []ScenarioForm{}, Blocking: blocking,
	}
	for _, r := range root.runAs {
		hole := newHole(PrincipalHole(r.Actor), HoleKindPrincipal, []FillKind{FillPrincipal})
		hole.Schema = root.schemas.intern(nil, principalSchema(r.Agent))
		f.Principals = append(f.Principals, hole)
	}
	for _, v := range a.variants {
		sf, err := a.scenarioForm(root, v)
		if err != nil {
			return PlanForm{}, err
		}
		f.Scenarios = append(f.Scenarios, sf)
	}
	rename, table := root.schemas.finalKeys()
	f.Schemas = table
	f.rekeySchemas(rename)
	if err := f.checkUniqueHoleIDs(); err != nil {
		return PlanForm{}, err
	}
	f.Digest = digestOf(f)
	return f, nil
}

// on is the builder of the step a stimulus makes on contract key: the acceptance form's catalog,
// principals, schemas and obligations, with that contract as the subject.
func (a *acceptance) on(root formBuilder, key string) formBuilder {
	b := root
	b.s, b.key = a.subjects[key], key
	return b
}

// buildCatalog defines the form-level options: a principal option per RunAs actor, then every setup op
// any target's own form offers, then every environment step any of them offers (failNext by target, then
// advanceClock once), each once.
func (a *acceptance) buildCatalog(root *formBuilder) error {
	for _, r := range root.runAs {
		root.catalog = append(root.catalog, Option{ID: principalOption(r.Actor), Discharge: PrincipalFor{}})
		root.principals = append(root.principals, principalOption(r.Actor))
	}
	var setups, envs []Option
	for _, key := range a.targets() {
		opts, err := a.on(*root, key).setupOptions()
		if err != nil {
			return err
		}
		setups = append(setups, opts...)
	}
	for _, key := range a.targets() {
		for _, t := range a.on(*root, key).failNextTargets() {
			envs = append(envs, Option{ID: failNextOption(t.Component, t.Op)})
		}
	}
	// No advanceClock: the acceptance plan drives the launched app, which runs on its own clock until it
	// takes a controlled one (E17), so moving the harness clock would move nothing the app reads.
	root.setups = addOptions(root, setups)
	root.envs = addOptions(root, envs)
	return nil
}

// addOptions appends to the root's catalog each option not already in it, in order, and returns the ids
// of opts, once each.
func addOptions(root *formBuilder, opts []Option) []OptionID {
	var ids []OptionID
	for _, o := range opts {
		if !slices.Contains(ids, o.ID) {
			ids = append(ids, o.ID)
			root.catalog = append(root.catalog, o)
		}
	}
	return ids
}

// scenarioForm lays out one variant: each step by the builder of the contract it lands on, the
// PlanLiteral targets of its shared steps, its entry screen and browser choice when a step is a browser
// gesture. A variant the platform skips (NoHost) has no hole to fill: its setup and environment holes
// accept nothing, and it has no steps.
func (a *acceptance) scenarioForm(root formBuilder, v scenario.Scenario) (ScenarioForm, error) {
	sf := ScenarioForm{ID: v.ID, Title: v.Title, UseCase: v.UseCase, Guards: v.Guards, Path: root.pathView(v), Pre: []Hole{}, Steps: []StepForm{}, Targets: []RefTarget{}}
	if sk := a.skip[v.ID]; sk != nil {
		return skippedForm(sf, sk), nil
	}
	sf.Setup, sf.Env = root.setupHole(v.ID), root.envHole(v.ID)
	l := variantLayout{targets: map[RefTargetID]RefTarget{}}
	for _, st := range v.Stimuli {
		if err := a.layStep(root, v, st, &sf, &l); err != nil {
			return ScenarioForm{}, err
		}
	}
	sf.Browser = browserHole(root, v.ID, l.actors)
	for _, src := range l.earlier {
		for _, sub := range subSchemas(src.schema) {
			if t, ok := l.targets[refTargetID(src.from, sub.path)]; ok {
				sf.Targets = append(sf.Targets, t)
			}
		}
	}
	sf.Targets = append(sf.Targets, l.literals...)
	return sf, nil
}

// skippedForm is sf as a variant the platform skips (sk): no step, and setup and environment holes that
// accept nothing, so there is nothing to fill.
func skippedForm(sf ScenarioForm, sk DerivedSkip) ScenarioForm {
	sf.Skip = sk
	sf.Setup, sf.Env = newHole(SetupHole(sf.ID), HoleKindSetup, nil), newHole(EnvHole(sf.ID), HoleKindEnv, nil)
	return sf
}

// browserHole is variant scn's browser choice over actors (principal options), nil when it has none.
func browserHole(root formBuilder, scn string, actors []OptionID) *Hole {
	if len(actors) == 0 {
		return nil
	}
	b := root.asHole(BrowserHole(scn))
	b.Catalog = actors
	return &b
}

// variantLayout is what laying out one variant's steps accumulates: the ref targets referenced, the
// earlier results, the PlanLiteral targets offered, whether a step is a browser gesture, and the
// principal options of the actors that make the browser steps, in step order.
type variantLayout struct {
	targets  map[RefTargetID]RefTarget
	earlier  []resultSource
	literals []RefTarget
	browser  bool
	actors   []OptionID
}

// layStep lays out one step of variant v into sf, by the builder of the contract it lands on.
func (a *acceptance) layStep(root formBuilder, v scenario.Scenario, st scenario.Stimulus, sf *ScenarioForm, l *variantLayout) error {
	key := a.target[StepRef{Scenario: v.ID, Seq: st.Seq}]
	b := a.on(root, key)
	b.targets = l.targets
	step, pre, results, err := b.stepForm(v.ID, st, l.earlier)
	if err != nil {
		return err
	}
	step.Contract, step.Component = key, subjectComponentID(a.d, key)
	if b.s.browser && !l.browser {
		l.browser, sf.Entry = true, b.h.BrowserEntry[key]
	}
	if o := principalOption(step.Principal); b.s.browser && step.Principal != "" && !slices.Contains(l.actors, o) {
		l.actors = append(l.actors, o)
	}
	if step.Effect != nil && len(step.Effect.Options) == 0 {
		step.Effect.Accepts = []FillKind{} // nothing to choose: the design's to cure (Check: OBS-E/no-reader)
	}
	lits, err := a.planLiterals(root.h, v, st, key, &step)
	if err != nil {
		return err
	}
	l.literals = append(l.literals, lits...)
	sf.Steps = append(sf.Steps, step)
	sf.Pre = append(sf.Pre, pre...)
	l.earlier = append(l.earlier, results...)
	return nil
}

// planLiterals offers, on each input hole of a step the variant shares with the plan of the contract it
// lands on (key), a PlanLiteral naming the same input hole of that plan, and returns the targets offered.
// The step is shared when that plan projects the variant's source scenario with this stimulus (same node
// and op, in order); the input is offered when that plan's form has the hole (a parameter it fixes by a
// Precondition has none). The target's schema is the input's own: it is the same parameter.
func (a *acceptance) planLiterals(h HarnessCapabilities, v scenario.Scenario, st scenario.Stimulus, key string, step *StepForm) ([]RefTarget, error) {
	src := sourceID(v.ID)
	seq, ok := a.sharedSeq(v, st, key)
	if !ok {
		return nil, nil
	}
	have, err := a.ownInputs(key, h, src, seq)
	if err != nil {
		return nil, err
	}
	var out []RefTarget
	for i, ih := range step.Inputs {
		hole := InputHole(src, seq, lastSegment(ih.ID))
		if ih.Kind != HoleKindInput || !have[hole] {
			continue
		}
		id := refTargetID(PlanLiteral{Component: key, Scenario: src, Hole: hole}, nil)
		step.Inputs[i].RefTargets = append(step.Inputs[i].RefTargets, id)
		out = append(out, RefTarget{ID: id, Schema: ih.Schema})
	}
	return out, nil
}

// ownInputs is the input holes of step seq of scenario src in contract key's own plan form.
func (a *acceptance) ownInputs(key string, h HarnessCapabilities, src string, seq int) (map[HoleID]bool, error) {
	own, err := a.ownForm(key, h)
	if err != nil {
		return nil, err
	}
	have := map[HoleID]bool{}
	i := slices.IndexFunc(own.Scenarios, func(sf ScenarioForm) bool { return sf.ID == src })
	if i < 0 {
		return have, nil
	}
	for _, ost := range own.Scenarios[i].Steps {
		if ost.Seq != seq {
			continue
		}
		for _, ih := range ost.Inputs {
			have[ih.ID] = true
		}
	}
	return have, nil
}

// sharedSeq is the seq the stimulus has in contract key's own projection of the variant's source
// scenario: the variant's stimuli into key, matched in order to that projection's by node and op.
func (a *acceptance) sharedSeq(v scenario.Scenario, st scenario.Stimulus, key string) (int, bool) {
	own := a.ownStimuli(key, sourceID(v.ID))
	j := 0
	for _, vs := range v.Stimuli {
		if vs.Input.To != st.Input.To {
			continue
		}
		k := slices.IndexFunc(own[j:], func(o scenario.Stimulus) bool { return o.Node == vs.Node && o.Input.Op == vs.Input.Op })
		if k < 0 {
			return 0, false
		}
		j += k
		if vs.Seq == st.Seq {
			return own[j].Seq, true
		}
		j++
	}
	return 0, false
}

// ownStimuli is the stimuli of scenario src in contract key's own projection (ForComponentAs).
func (a *acceptance) ownStimuli(key, src string) []scenario.Stimulus {
	for _, sn := range scenario.ForComponentAs(a.all, key, a.subjects[key].isKind("client")) {
		if sn.ID == src {
			return sn.Stimuli
		}
	}
	return nil
}

// ownForm is contract key's own plan form, built once.
func (a *acceptance) ownForm(key string, h HarnessCapabilities) (PlanForm, error) {
	if f, ok := a.forms[key]; ok {
		return *f, nil
	}
	f, err := formWith(a.d, key, h)
	if err != nil {
		return PlanForm{}, fmt.Errorf("testplan: acceptance: the plan form of %s: %w", key, err)
	}
	a.forms[key] = &f
	return f, nil
}

// context is what the engineer reads values from: every contract a step lands on, by key, the glossary
// and the use cases' names.
func (a *acceptance) context() FormContext {
	c := FormContext{UseCases: map[string]string{}}
	contracts := map[string]methodcheck.ServiceContract{}
	for _, key := range a.targets() {
		contracts[key] = a.d.ServiceContracts[key]
	}
	if raw, err := json.Marshal(contracts); err == nil {
		c.Contract = raw
	}
	if g, ok := a.d.GlossaryModel(); ok {
		c.Glossary = g
	}
	names := map[string]string{}
	for _, dg := range a.in.Diagrams {
		names[dg.UseCaseID] = dg.Title
	}
	for _, v := range a.variants {
		if name, ok := names[v.UseCase]; ok {
			c.UseCases[v.UseCase] = name
		}
	}
	return c
}

// ---- the witness ----

// witness fills the acceptance form as Witness fills a contract's: each step by the witness of the
// contract it lands on, each variant's browser as the actor of its first browser step. A variant the
// platform skips has nothing to fill.
func (a *acceptance) witness(h HarnessCapabilities) (TestPlanRecord, error) {
	f, err := a.form(h)
	if err != nil {
		return TestPlanRecord{}, err
	}
	obs := a.obligations()
	r := TestPlanRecord{
		Contract: AcceptanceKey, FormDigest: f.Digest,
		Principals: witnessPrincipals(obs), Subjects: map[string]ExtraSubject{}, Holes: map[HoleID]Fill{},
	}
	for _, sf := range f.Scenarios {
		if err := a.witnessScenario(f, sf, h, obs, r.Holes); err != nil {
			return TestPlanRecord{}, fmt.Errorf("testplan: witness %s: %w", AcceptanceKey, err)
		}
	}
	return r, nil
}

// witnessScenario fills one variant's holes into holes: its browser as the actor of its first browser
// step, empty setup and environment lists, then each step. A variant the platform skips has none.
func (a *acceptance) witnessScenario(f PlanForm, sf ScenarioForm, h HarnessCapabilities, obs []Obligation, holes map[HoleID]Fill) error {
	if sf.Skip != nil {
		return nil
	}
	if sf.Browser != nil {
		b, err := runAs(*sf.Browser)
		if err != nil {
			return err
		}
		holes[sf.Browser.ID] = b
	}
	holes[sf.Setup.ID] = Setup{Calls: []SetupCall{}}
	holes[sf.Env.ID] = Env{Steps: []EnvStep{}}
	for _, st := range sf.Steps {
		if err := a.witnessStep(a.witnessOn(st.Contract, f.Schemas, h, obs), sf, st, holes); err != nil {
			return err
		}
	}
	return nil
}

// witnessStep fills the step's Precondition holes, then the step.
func (a *acceptance) witnessStep(w witness, sf ScenarioForm, st StepForm, holes map[HoleID]Fill) error {
	for _, ph := range sf.Pre {
		if seq, _, ok := preHoleStep(sf.ID, ph.ID); !ok || seq != st.Seq {
			continue
		}
		d, err := w.stepPreDef(sf, ph.ID)
		if err != nil {
			return err
		}
		fill, err := w.pre(ph, []Def{d})
		if err != nil {
			return err
		}
		holes[ph.ID] = fill
	}
	return w.step(sf, st, holes)
}

// witnessOn is the witness of the contract a step lands on, over the acceptance form's schemas.
func (a *acceptance) witnessOn(key string, schemas map[SchemaKey]json.RawMessage, h HarnessCapabilities, obs []Obligation) witness {
	u := unsat{s: a.subjects[key], key: key, h: h, obs: obs, steps: map[StepRef]string{}, strict: true}
	return witness{u: u, schemas: schemas, variants: map[string][]variantFrom{}, uiDesigns: surfaceDesigns(a.d, key), entry: h.BrowserEntry[key]}
}

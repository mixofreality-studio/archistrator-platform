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
//     owes an ObserveEffect even on a Client;
//   - a step the variant shares with that contract's own plan offers, on each input, a PlanLiteral ref
//     target naming the same input of that plan, so the literal is reused, not restated (replaces planRef
//     and ATP-REF);
//   - the principal the browser runs as is a choice hole, BrowserHole, over the form's principals (one
//     browser identity per launch; replaces browserActor and ATP-BROWSER); a probe's "as" is the same
//     principal choice every probe of every form has (replaces ATP-PROBE-AS).
//
// The acceptance variants are not null-discriminated (earmark E22): the form owes no Kill and no Separate.
//
// The key routes in one place: planFormWith and planObligations dispatch it, so Form, Obligations, Check
// and Witness reach the acceptance plan through them.

// AcceptanceKey is the acceptance plan's key (methodcheck.AcceptancePlanKey, which no contract may take:
// CONTRACT-KEY-RESERVED).
const AcceptanceKey = methodcheck.AcceptancePlanKey

// BrowserHole is the acceptance form's choice of the principal the browser runs as: every browser step of
// the plan is a gesture in that principal's page.
const BrowserHole HoleID = "principal/browser"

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
		a, err := newAcceptance(d)
		if err != nil {
			return nil, err
		}
		return a.obligations(), nil
	}
	return obligations(d, key)
}

// acceptanceWitness is Witness of the acceptance plan.
func acceptanceWitness(d design) (TestPlanRecord, error) {
	a, err := newAcceptance(d)
	if err != nil {
		return TestPlanRecord{}, err
	}
	return a.witness(d.capabilities())
}

func acceptanceFormWith(d design, h HarnessCapabilities) (PlanForm, error) {
	a, err := newAcceptance(d)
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
	variants []scenario.Scenario  // residual, in id order
	target   map[StepRef]string   // the contract key each step lands on
	subjects map[string]subject   // by contract key
	forms    map[string]*PlanForm // each target's own plan form, built on first use (PlanLiteral targets)
}

func newAcceptance(d design) (*acceptance, error) {
	in, r, err := d.derived()
	if err != nil {
		return nil, err
	}
	a := &acceptance{d: d, in: in, all: r.Scenarios, target: map[StepRef]string{}, subjects: map[string]subject{}, forms: map[string]*PlanForm{}}
	for _, v := range acceptanceVariants(in, r.Scenarios) {
		if err := a.addVariant(v); err != nil {
			return nil, err
		}
	}
	return a, nil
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

// addVariant records variant v: the contract each of its steps lands on, and that contract's subject.
func (a *acceptance) addVariant(v scenario.Scenario) error {
	for _, st := range v.Stimuli {
		key, ok := contractKeyOf(a.d, st.Input.To)
		if !ok {
			return fmt.Errorf("testplan: acceptance %s s%d lands on %q, which has no service contract", v.ID, st.Seq, st.Input.To)
		}
		if _, done := a.subjects[key]; !done {
			s, err := newSubject(a.d, key)
			if err != nil {
				return err
			}
			a.subjects[key] = s
		}
		a.target[StepRef{Scenario: v.ID, Seq: st.Seq}] = key
	}
	a.variants = append(a.variants, v)
	return nil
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

// obligations is everything the acceptance plan must prove: per variant (id order) and step (seq order)
// what the contract it lands on owes the stimulus, then a RunAs per originating actor. No Kill and no
// Separate: acceptance variants are not null-discriminated (E22).
func (a *acceptance) obligations() []Obligation {
	var out []Obligation
	for _, v := range a.variants {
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
	if !observed && st.Input.Op != "" && toldElsewhere(s, st) {
		out = slices.Insert(out, 0, Obligation(ObserveEffect{At: at}))
	}
	return out
}

// toldElsewhere: a reply of the stimulus is one no client plan asserts (scenario.LaterOutcome): it is
// addressed to an actor who did not make the stimulus, or the stimulus lands on no Client.
func toldElsewhere(s subject, st scenario.Stimulus) bool {
	return slices.ContainsFunc(st.Replies, func(r scenario.Reply) bool {
		return !s.isKind("client") || !st.Input.MadeBy(r.To)
	})
}

// runAs is one RunAs per actor originating a step that lands on a component that authorizes its caller,
// by actor.
func (a *acceptance) runAs() []RunAs {
	var actors []string
	for _, v := range a.variants {
		for _, st := range v.Stimuli {
			if s := a.subjects[a.target[StepRef{Scenario: v.ID, Seq: st.Seq}]]; authorizes(s.kind) {
				actors = append(append(actors, PrincipalKey(st)), st.Input.ViaActors...)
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

// targets is every contract some step lands on, by key.
func (a *acceptance) targets() []string {
	return slices.Sorted(maps.Keys(a.subjects))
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
		sf, browser, err := a.scenarioForm(root, v)
		if err != nil {
			return PlanForm{}, err
		}
		if browser && f.Browser == nil {
			b := root.asHole(BrowserHole)
			f.Browser = &b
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
	if root.h.Clock {
		envs = append(envs, Option{ID: advanceClockOption})
	}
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
// PlanLiteral targets of its shared steps, and its entry screen when a step is a browser gesture
// (browser reports that).
func (a *acceptance) scenarioForm(root formBuilder, v scenario.Scenario) (ScenarioForm, bool, error) {
	sf := ScenarioForm{ID: v.ID, Title: v.Title, Guards: v.Guards, Path: root.pathView(v), Pre: []Hole{}, Targets: []RefTarget{}}
	sf.Setup, sf.Env = root.setupHole(v.ID), root.envHole(v.ID)
	l := variantLayout{targets: map[RefTargetID]RefTarget{}}
	for _, st := range v.Stimuli {
		if err := a.layStep(root, v, st, &sf, &l); err != nil {
			return ScenarioForm{}, false, err
		}
	}
	for _, src := range l.earlier {
		for _, sub := range subSchemas(src.schema) {
			if t, ok := l.targets[refTargetID(src.from, sub.path)]; ok {
				sf.Targets = append(sf.Targets, t)
			}
		}
	}
	sf.Targets = append(sf.Targets, l.literals...)
	return sf, l.browser, nil
}

// variantLayout is what laying out one variant's steps accumulates: the ref targets referenced, the
// earlier results, the PlanLiteral targets offered, and whether a step is a browser gesture.
type variantLayout struct {
	targets  map[RefTargetID]RefTarget
	earlier  []resultSource
	literals []RefTarget
	browser  bool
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
	step.Contract = key
	if b.s.browser && !l.browser {
		l.browser, sf.Entry = true, b.h.BrowserEntry[key]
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
// contract it lands on, the browser as the actor of the first browser step (else the first principal).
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
	if f.Browser != nil {
		b, err := a.browserWitness(f)
		if err != nil {
			return TestPlanRecord{}, err
		}
		r.Holes[f.Browser.ID] = b
	}
	for _, sf := range f.Scenarios {
		r.Holes[sf.Setup.ID] = Setup{Calls: []SetupCall{}}
		r.Holes[sf.Env.ID] = Env{Steps: []EnvStep{}}
		for _, st := range sf.Steps {
			w := a.witnessOn(st.Contract, f.Schemas, h, obs)
			if err := a.witnessStep(w, sf, st, r.Holes); err != nil {
				return TestPlanRecord{}, fmt.Errorf("testplan: witness %s: %w", AcceptanceKey, err)
			}
		}
	}
	return r, nil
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

// browserWitness runs the browser as the actor of the form's first browser step, when that actor is one of
// the hole's principals; else as the first (runAs).
func (a *acceptance) browserWitness(f PlanForm) (Fill, error) {
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			if a.subjects[st.Contract].browser && slices.Contains(f.Browser.Catalog, principalOption(st.Principal)) {
				return Choose{Option: principalOption(st.Principal), Holes: map[HoleID]Fill{}}, nil
			}
		}
	}
	return runAs(*f.Browser)
}

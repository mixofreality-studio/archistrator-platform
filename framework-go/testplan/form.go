package testplan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/sumwire"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// PlanForm is a contract's plan form (SPEC §5.8): the generated, typed document the test engineer fills.
// It lays out one hole per required value or choice against the generated scenarios; the engineer never
// writes structure. It is a pure function of committed state and is never stored.
//
// Catalog is a recorded erratum to the SPEC §5.8 shape (controller ruling, Task 4.5 fix round 1): the
// options that are the same in every scenario (the setup op catalog, the environment steps, the
// principals a call runs as) are defined once here, and the holes that offer them reference them by id
// (Hole.Catalog) instead of embedding a copy per scenario, so the form an agent reads stays small.
//
// Schemas is a second recorded erratum to the SPEC §5.6/§5.8 shape (controller ruling, Task 4.5 fix
// round 2): every JSON Schema of the form is interned once in Schemas, and a Hole's Schema and a
// RefTarget's Schema are its key there (SchemaKey), not the schema inline.
//
// Three more recorded errata to the SPEC §5.6/§5.8 shape (controller ruling, Task 4.5 fix round 3):
// a RefTarget is {ID, Schema}, its source and path parsed from its ID (ParseRefTargetID) rather than
// stored beside it; each scenario defines its ref targets once (ScenarioForm.Targets) and an input hole
// lists target ids (Hole.RefTargets); and teaching is one form-level line per FillKind (Teach), not a
// line per hole.
type PlanForm struct {
	Contract string `json:"contract"`
	// Digest is the hex sha256 of the form's structure (formStructure), which the fill stores.
	Digest string `json:"digest"`
	// Context is what the engineer reads values from. It is not structure: it never moves the Digest.
	Context    FormContext    `json:"context"`
	Principals []Hole         `json:"principals"` // one RunAs hole per originating actor
	Subjects   Hole           `json:"subjects"`   // the extra-subjects map
	Scenarios  []ScenarioForm `json:"scenarios"`  // one per projected scenario, in id order
	// Catalog is every option a hole references by id: the principals a call runs as, then the setup
	// calls, then the environment steps, each in its own order. It is structure.
	Catalog []Option `json:"catalog"`
	// Schemas is every schema of the form, once, by its content-derived key. It is structure.
	Schemas map[SchemaKey]json.RawMessage `json:"schemas"`
	// Teach is one line of teaching per fill kind. It is not structure: it never moves the Digest.
	Teach map[FillKind]string `json:"teach"`
	// Blocking is, by System component id, every other component whose building activity has not
	// integrated yet (methodcheck UnintegratedComponents), with that activity. A scenario whose lowered
	// setup or probe calls one is skipped until it lands (testgen.Lower's DerivedSkip): which components a
	// scenario calls is the fill's choice, so the skip is derived there, never here. It is not structure.
	Blocking map[string]string `json:"blocking,omitempty"`
}

// FormContext is what the engineer reads values from: the contract ($defs, op descriptions), the
// component's SRS, the glossary and the use cases' names.
type FormContext struct {
	Contract json.RawMessage   `json:"contract"`
	SRS      json.RawMessage   `json:"srs,omitempty"`
	Glossary json.RawMessage   `json:"glossary,omitempty"`
	UseCases map[string]string `json:"useCases"`
}

// ScenarioForm is one projected scenario of the form.
type ScenarioForm struct {
	ID     string           `json:"id"`
	Title  string           `json:"title"`
	Guards []scenario.Guard `json:"guards"`
	// Path is the scenario's path rendered for reading: lanes, actions, decisions with the guard taken,
	// replies and the step markers. It is not structure.
	Path  []PathNodeView `json:"path"`
	Setup Hole           `json:"setup"` // the free setup list
	Env   Hole           `json:"env"`   // the environment list
	Pre   []Hole         `json:"pre"`   // the Precondition choices
	Steps []StepForm     `json:"steps"`
	// Targets is every earlier result (or part of one) some input hole of the scenario may reference,
	// once, in source order (step seq, then its probe options) and, within a source, depth first.
	Targets []RefTarget `json:"targets"`
	// RefTargetLists is set on the wire only (form_reftargets.go): per hole schema, the source-ordered
	// ref targets its input holes draw their catalog's prefix from (Hole.RefTargetCount). Nil in memory.
	RefTargetLists map[SchemaKey][]RefTargetID `json:"refTargetLists,omitempty"`
	// UseCase is the use case the scenario walks: set on the acceptance form (a design finding of a variant
	// names it); "" on a contract's own form, whose use cases are its Context's. It is not structure.
	UseCase string `json:"useCase,omitempty"`
	// Browser is, on the acceptance form, the variant's choice of the principal its browser runs as
	// (BrowserHole): over the principals of the actors its browser steps are made by. Nil on any other
	// form and on a variant with no browser step made by a principal.
	Browser *Hole `json:"browser,omitempty"`
	// Skip is set by the platform on an acceptance variant it will not run (NoHost): such a variant has no
	// holes to fill. Nil otherwise. It is structure (it moves the digest when the harness gains the host).
	Skip DerivedSkip `json:"skip,omitempty"`
	// Entry is, for a browser surface, the route every scenario opens before its first step
	// (HarnessCapabilities.BrowserEntry): the generated "open the entry screen" precondition. It is ""
	// for any other contract. It is not structure.
	Entry string `json:"entry,omitempty"`
}

// DerivedSkip is why the platform skips a scenario; the engineer never writes one (SPEC §8). Every switch
// over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type DerivedSkip interface{ derivedSkip() }

// WaitsOn: a scenario whose fill calls (in setup, a probe or an acceptance step) a component whose
// building activity has not integrated is skipped until that activity integrates, and its assertions
// still count toward the plan.
//
// The scenario calls Component, whose building activity Blocking has not integrated (testgen.Lower
// derives it from PlanForm.Blocking and the fill's setup, probes and acceptance steps).
type WaitsOn struct {
	Blocking  string `json:"blocking"`
	Component string `json:"component"`
}

// NoHost: an acceptance variant the harness cannot host (an MCP App with no acceptance host) is skipped,
// and the form lays out no hole for it.
//
// The harness lacks Capability to run the variant through Surface (an MCP App, with no
// MCPAppAcceptanceHost).
type NoHost struct {
	Capability string `json:"capability"`
	Surface    string `json:"surface"`
}

// Incomplete: a scenario a committed fill leaves holes of unanswered is skipped, never run, and kills
// nothing; a plan you record cannot be incomplete, because the record refuses every unanswered hole.
//
// The fill, answering the current form, leaves Holes unanswered (in form order): the scenario's
// own top-level holes, and the principal hole of an actor it runs something as (IncompleteScenarios;
// testgen.Lower derives it). Check refuses every unanswered hole when a plan is written (no waiver covers a
// plan write), so an incomplete plan is committed legacy state; it is skipped visibly rather than failing
// every other scenario's generation. A stale fill is never Incomplete: STALE owns it.
type Incomplete struct {
	Holes []HoleID `json:"holes"`
}

// IncompleteShown is how many unanswered holes Reason names; its count covers the rest.
const IncompleteShown = 5

// Reason is the bounded message of the skip, for a generated test and the plan view alike: the count of
// unanswered holes and the first IncompleteShown of them.
func (v Incomplete) Reason() string {
	shown := make([]string, 0, IncompleteShown)
	for _, h := range v.Holes[:min(len(v.Holes), IncompleteShown)] {
		shown = append(shown, string(h))
	}
	more := ""
	if len(v.Holes) > IncompleteShown {
		more = ", …"
	}
	return fmt.Sprintf("incomplete plan: %d unanswered hole(s): %s%s", len(v.Holes), strings.Join(shown, ", "), more)
}

func (WaitsOn) derivedSkip()    {}
func (NoHost) derivedSkip()     {}
func (Incomplete) derivedSkip() {}

// UnmarshalDerivedSkip decodes a DerivedSkip from its {"kind","model"} envelope strictly: an unknown kind
// or an unknown, missing or empty field is refused (GC-2).
func UnmarshalDerivedSkip(raw []byte) (DerivedSkip, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, fmt.Errorf("testplan: derived skip: %w", err)
	}
	switch kind {
	case "waitsOn":
		return decodeSkip(kind, model, "a blocking activity and its component", func(v WaitsOn) bool { return v.Blocking != "" && v.Component != "" })
	case "noHost":
		return decodeSkip(kind, model, "a capability and a surface", func(v NoHost) bool { return v.Capability != "" && v.Surface != "" })
	case "incomplete":
		return decodeSkip(kind, model, "the unanswered holes", func(v Incomplete) bool { return len(v.Holes) > 0 && !slices.Contains(v.Holes, "") })
	}
	return nil, fmt.Errorf("testplan: derived skip: unknown kind %q (want waitsOn | noHost | incomplete)", kind)
}

// decodeSkip decodes one DerivedSkip variant strictly and refuses it unless complete (what it wants).
func decodeSkip[V DerivedSkip](kind string, model json.RawMessage, wants string, complete func(V) bool) (DerivedSkip, error) {
	var v V
	if err := sumwire.StrictDecode(model, &v); err != nil || !complete(v) {
		return nil, fmt.Errorf("testplan: derived skip %s: want %s (%v)", kind, wants, err)
	}
	return v, nil
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v WaitsOn) MarshalJSON() ([]byte, error) {
	type w WaitsOn
	return sumwire.MarshalEnvelope("waitsOn", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v NoHost) MarshalJSON() ([]byte, error) {
	type w NoHost
	return sumwire.MarshalEnvelope("noHost", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v Incomplete) MarshalJSON() ([]byte, error) {
	type w Incomplete
	return sumwire.MarshalEnvelope("incomplete", w(v))
}

// PathNodeView is one node of a scenario's path, rendered.
type PathNodeView struct {
	Node  string          `json:"node"`
	Kind  string          `json:"kind"`
	Lane  string          `json:"lane,omitempty"`
	Label string          `json:"label,omitempty"`
	Guard string          `json:"guard,omitempty"`
	Step  *int            `json:"step,omitempty"`
	Reply *scenario.Reply `json:"reply,omitempty"`
}

// StepForm is one projected stimulus: its seq and op are given and fixed.
type StepForm struct {
	Seq    int    `json:"seq"`
	Op     string `json:"op"`
	Access Access `json:"access"`
	// Contract is the contract the step's stimulus lands on, whose builder laid the step out: set on the
	// acceptance form, whose variants walk several contracts; "" on a contract's own form (its contract).
	Contract string `json:"contract,omitempty"`
	// Component is the System component id Contract answers for (a facet's is its component's); set with
	// Contract. It is not structure.
	Component string `json:"component,omitempty"`
	// Principal is the principal key the step runs as: its PrincipalKey, the actor behind the stimulus,
	// when the form has a RunAs hole for that actor; "" when the call carries no principal. It is not
	// structure: the principal holes are.
	Principal string `json:"principal,omitempty"`
	// Inputs are one hole per parameter not fixed by a Precondition (a browser step: one act hole).
	Inputs  []Hole `json:"inputs"`
	Expect  Hole   `json:"expect"`
	Effect  *Hole  `json:"effect,omitempty"` // present iff ObserveEffect
	Replies []Hole `json:"replies"`          // one per ObserveReply on a Browser surface
}

// Form is the plan form of contract contractKey over the platform harness (DefaultCapabilities); the key
// AcceptanceKey is the acceptance plan's (AcceptanceForm). The error is an unknown contract, an
// underivable project or a recursive $def.
func Form(p methodcheck.Project, contractKey string) (PlanForm, error) {
	d := newDesign(p)
	return planFormWith(d, contractKey, d.capabilities())
}

// formWith builds the form over harness h: the discharge constructors (Discharges) and the
// environment options consult it, so nothing the harness cannot execute is offered.
func formWith(p design, contractKey string, h HarnessCapabilities) (PlanForm, error) {
	s, err := newSubject(p, contractKey)
	if err != nil {
		return PlanForm{}, err
	}
	obs, err := obligations(p, contractKey)
	if err != nil {
		return PlanForm{}, err
	}
	b := newFormBuilder(s, contractKey, h, obs)
	if err := b.buildCatalog(); err != nil {
		return PlanForm{}, err
	}
	blocking, err := s.blocking()
	if err != nil {
		return PlanForm{}, err
	}
	f := PlanForm{
		Contract: contractKey, Context: b.context(), Catalog: b.catalog, Teach: teachTable(),
		Subjects:   newHole(SubjectsHole, HoleKindSubjects, []FillKind{FillSubjects}),
		Principals: []Hole{}, Scenarios: []ScenarioForm{}, Blocking: blocking,
	}
	for _, r := range b.runAs {
		hole := newHole(PrincipalHole(r.Actor), HoleKindPrincipal, []FillKind{FillPrincipal})
		hole.Schema = b.schemas.intern(nil, principalSchema(r.Agent))
		f.Principals = append(f.Principals, hole)
	}
	scenarios := slices.Clone(s.scenarios)
	slices.SortStableFunc(scenarios, func(a, b scenario.Scenario) int { return strings.Compare(a.ID, b.ID) })
	for _, sn := range scenarios {
		sf, err := b.scenarioForm(sn)
		if err != nil {
			return PlanForm{}, err
		}
		f.Scenarios = append(f.Scenarios, sf)
	}
	rename, table := b.schemas.finalKeys()
	f.Schemas = table
	f.rekeySchemas(rename)
	if err := f.checkUniqueHoleIDs(); err != nil {
		return PlanForm{}, err
	}
	f.Digest = digestOf(f)
	return f, nil
}

// blocking is every component other than the subject whose building activity has not integrated
// (methodcheck UnintegratedComponents), by component id, with that activity. The subject's own activity
// is the one its tests integrate, so it never blocks them.
func (s subject) blocking() (map[string]string, error) {
	all, err := s.p.UnintegratedComponents()
	if err != nil {
		return nil, err
	}
	self := scenario.Normalize(s.component)
	if sys, committed, err := s.p.System(); err == nil && committed {
		if c, found := findComponent(sys, s.component); found {
			self = scenario.Normalize(c.ID)
		}
	}
	out := map[string]string{}
	for id, act := range all {
		if scenario.Normalize(id) != self {
			out[id] = act
		}
	}
	return out, nil
}

// checkUniqueHoleIDs refuses a form in which two holes share an id: a witness is a map by hole id,
// so a duplicate would collapse silently into one fill and the record and the form would disagree.
// The holes of one scope must differ: the form's principals, each scenario's, and each option's own
// holes (alternatives of a choice, or entries of a catalog, are separate scopes: only one is taken).
func (f PlanForm) checkUniqueHoleIDs() error {
	if err := uniqueHoleIDs(f.Contract, f.Principals); err != nil {
		return err
	}
	for _, o := range f.Catalog {
		if err := uniqueHoleIDs(f.Contract, o.Holes); err != nil {
			return err
		}
	}
	for _, sf := range f.Scenarios {
		if err := uniqueHoleIDs(f.Contract, sf.holes()); err != nil {
			return err
		}
	}
	return nil
}

// holes is every hole of the scenario outside an option: its setup and env lists, Preconditions and
// each step's inputs, expect, effect and replies.
func (sf ScenarioForm) holes() []Hole {
	scope := []Hole{sf.Setup, sf.Env}
	if sf.Browser != nil {
		scope = append(scope, *sf.Browser)
	}
	scope = append(scope, sf.Pre...)
	for _, st := range sf.Steps {
		scope = append(scope, st.Inputs...)
		scope = append(scope, st.Expect)
		if st.Effect != nil {
			scope = append(scope, *st.Effect)
		}
		scope = append(scope, st.Replies...)
	}
	return scope
}

// uniqueHoleIDs checks one scope, then each option of its holes as a scope of its own.
func uniqueHoleIDs(contract string, hs []Hole) error {
	seen := map[HoleID]bool{}
	for _, h := range hs {
		if seen[h.ID] {
			return fmt.Errorf("form of %s: duplicate hole id %q", contract, h.ID)
		}
		seen[h.ID] = true
		for _, o := range h.Options {
			if err := uniqueHoleIDs(contract, o.Holes); err != nil {
				return err
			}
		}
	}
	return nil
}

// rekeySchemas replaces every provisional schema key of the form by its final key.
func (f *PlanForm) rekeySchemas(rename map[SchemaKey]SchemaKey) {
	rekeyHoles(f.Principals, rename)
	for i := range f.Catalog {
		rekeyHoles(f.Catalog[i].Holes, rename)
	}
	for i := range f.Scenarios {
		sf := &f.Scenarios[i] // its setup, env and browser holes carry no schema
		for j := range sf.Targets {
			sf.Targets[j].Schema = rename[sf.Targets[j].Schema]
		}
		rekeyHoles(sf.Pre, rename)
		for j := range sf.Steps {
			st := &sf.Steps[j]
			rekeyHoles(st.Inputs, rename)
			rekeyHoles(st.Replies, rename)
			rekeyHole(&st.Expect, rename)
			if st.Effect != nil {
				rekeyHole(st.Effect, rename)
			}
		}
	}
}

func rekeyHoles(hs []Hole, rename map[SchemaKey]SchemaKey) {
	for i := range hs {
		rekeyHole(&hs[i], rename)
	}
}

// rekeyHole rekeys the hole's schema and its options' holes'.
func rekeyHole(h *Hole, rename map[SchemaKey]SchemaKey) {
	h.Schema = rename[h.Schema]
	for j := range h.Options {
		rekeyHoles(h.Options[j].Holes, rename)
	}
}

// formBuilder lays out one contract's form.
type formBuilder struct {
	s       subject
	key     string
	h       HarnessCapabilities
	effect  map[StepRef]bool
	replies map[StepRef][]ObserveReply
	pre     map[string][]Precondition // by the locus that owes them (locusKey)
	runAs   []RunAs
	// catalog is the form-level options; principals, setups and envs are their ids by role.
	catalog                  []Option
	principals, setups, envs []OptionID
	schemas                  *schemaTable
	targets                  map[RefTargetID]RefTarget // the current scenario's referenced targets
}

// buildCatalog defines, once per form, the options that are the same in every scenario: a principal
// option per RunAs actor, the setup op catalog, and the environment steps.
func (b *formBuilder) buildCatalog() error {
	for _, r := range b.runAs {
		b.catalog = append(b.catalog, Option{ID: principalOption(r.Actor), Discharge: PrincipalFor{}})
		b.principals = append(b.principals, principalOption(r.Actor))
	}
	setups, err := b.setupOptions()
	if err != nil {
		return err
	}
	for _, o := range setups {
		b.catalog = append(b.catalog, o)
		b.setups = append(b.setups, o.ID)
	}
	for _, o := range b.envOptions() {
		b.catalog = append(b.catalog, o)
		b.envs = append(b.envs, o.ID)
	}
	return nil
}

func newFormBuilder(s subject, key string, h HarnessCapabilities, obs []Obligation) formBuilder {
	b := formBuilder{
		s: s, key: key, h: h, schemas: newSchemaTable(),
		effect: map[StepRef]bool{}, replies: map[StepRef][]ObserveReply{}, pre: map[string][]Precondition{},
	}
	for _, o := range obs {
		switch o := o.(type) {
		case ObserveEffect:
			b.effect[o.At] = true
		case ObserveReply:
			b.replies[o.At] = append(b.replies[o.At], o)
		case Precondition:
			k := locusKey(o.At, o.Nested)
			b.pre[k] = append(b.pre[k], o)
		case RunAs:
			b.runAs = append(b.runAs, o)
		case Kill, Separate:
			// DISC is discharged by evaluating the plan's assertions, not by a hole (SPEC §5.5).
		}
	}
	return b
}

// locusKey names the call that owes a Precondition: the step At, or the chain of mint setups under it.
func locusKey(at StepRef, l *SetupRef) string {
	if l == nil {
		return at.Scenario + "#" + strconv.Itoa(at.Seq)
	}
	return locusKey(at, l.Parent) + "|" + l.Param + "@" + l.Via.Component + "." + l.Via.Op
}

// context attaches what the engineer reads values from.
func (b formBuilder) context() FormContext {
	c := FormContext{SRS: b.srs(), UseCases: b.useCaseNames()}
	if raw, err := json.Marshal(b.s.contract); err == nil {
		c.Contract = raw
	}
	if g, ok := b.s.p.GlossaryModel(); ok {
		c.Glossary = g
	}
	return c
}

// srs is the component's SRS, stored under the contract key or the component's name.
func (b formBuilder) srs() json.RawMessage {
	pa := b.s.p.PhaseArtifacts
	if pa == nil {
		return nil
	}
	if srs, ok := pa.SRS[b.key]; ok {
		return srs
	}
	return pa.SRS[b.s.component]
}

// useCaseNames is the name of every use case a projected scenario walks, by id.
func (b formBuilder) useCaseNames() map[string]string {
	names := map[string]string{}
	for _, d := range b.s.in.Diagrams {
		names[d.UseCaseID] = d.Title
	}
	out := map[string]string{}
	for _, sn := range b.s.scenarios {
		if name, ok := names[sn.UseCase]; ok {
			out[sn.UseCase] = name
		}
	}
	return out
}

// resultSource is an earlier result an input may reference: its source, its inlined schema, and the $def
// each part of it is (defsAt, by rendered path), which a ref target keeps (refTargets).
type resultSource struct {
	from   RefSource
	schema any
	defs   map[string]string
}

func (b formBuilder) scenarioForm(sn scenario.Scenario) (ScenarioForm, error) {
	sf := ScenarioForm{ID: sn.ID, Title: sn.Title, Guards: sn.Guards, Path: b.pathView(sn), Pre: []Hole{}, Targets: []RefTarget{}}
	sf.Setup, sf.Env = b.setupHole(sn.ID), b.envHole(sn.ID)
	if b.s.browser {
		sf.Entry = b.h.BrowserEntry[b.key]
	}
	b.targets = map[RefTargetID]RefTarget{} // this scenario's; b is this call's copy
	var earlier []resultSource
	for _, st := range sn.Stimuli {
		step, pre, results, err := b.stepForm(sn.ID, st, earlier)
		if err != nil {
			return ScenarioForm{}, err
		}
		sf.Steps = append(sf.Steps, step)
		sf.Pre = append(sf.Pre, pre...)
		earlier = append(earlier, results...)
	}
	// The referenced targets, in source order and depth first within a source.
	for _, src := range earlier {
		for _, sub := range subSchemas(src.schema) {
			if t, ok := b.targets[refTargetID(src.from, sub.path)]; ok {
				sf.Targets = append(sf.Targets, t)
			}
		}
	}
	return sf, nil
}

// stepForm lays out one step: its holes, the Precondition holes it owes, and the results it makes
// available to later steps (its own, then its probe options', 1-based).
func (b formBuilder) stepForm(scn string, st scenario.Stimulus, earlier []resultSource) (StepForm, []Hole, []resultSource, error) {
	at := StepRef{Scenario: scn, Seq: st.Seq}
	access, _ := accessOf(b.s.p, b.s.component, st.Input.Op, nil)
	step := StepForm{Seq: st.Seq, Op: st.Input.Op, Access: access, Principal: b.stepPrincipal(st)}
	op, hasOp := contractOp(b.s.contract, st.Input.Op)

	pres, fixed, err := b.stepPreconditions(at)
	if err != nil {
		return StepForm{}, nil, nil, err
	}
	if step.Inputs, err = b.stepInputs(at, op, hasOp, fixed, earlier); err != nil {
		return StepForm{}, nil, nil, err
	}
	var responseIsReply bool
	step.Replies, responseIsReply = b.stepReplies(at)
	if step.Expect, err = b.stepExpect(at, op, hasOp, !responseIsReply); err != nil {
		return StepForm{}, nil, nil, err
	}

	var results []resultSource
	if hasOp && hasResult(op) {
		schema, err := inlineDecoded(b.s.contract.Defs, op.Result)
		if err != nil {
			return StepForm{}, nil, nil, err
		}
		results = append(results, resultSource{from: StepResult{Seq: st.Seq}, schema: schema, defs: defsAt(op.Result, b.s.contract.Defs)})
	}
	if b.effect[at] {
		// A probe is read after the step: its inputs may reference the step's own result too.
		e, probes, err := b.effectHole(EffectHole(scn, st.Seq), at, st.Input.Op, append(slices.Clone(earlier), results...))
		if err != nil {
			return StepForm{}, nil, nil, err
		}
		step.Effect = &e
		results = append(results, probes...)
	}
	return step, pres, results, nil
}

// stepExpect is a step's own outcome. A browser step's accepts nothing: the page shows what the user sees
// and never returns the operation's result or error, so a browser op is asserted (and killed) only
// through its replies' observations past the gesture (k4) and its effect probe (k3), never its expect.
func (b formBuilder) stepExpect(at StepRef, op methodcheck.ContractOperation, hasOp, allowSucceeds bool) (Hole, error) {
	if b.s.browser {
		return newHole(ExpectHole(at.Scenario, at.Seq), HoleKindExpect, nil), nil
	}
	return b.expectHole(ExpectHole(at.Scenario, at.Seq), b.s.component, b.s.contract, op, hasOp, allowSucceeds)
}

// stepPrincipal is the principal key a step runs as: its PrincipalKey (the actor behind the stimulus),
// when the form has a RunAs hole for that actor; else "".
func (b formBuilder) stepPrincipal(st scenario.Stimulus) string {
	actor := PrincipalKey(st)
	if slices.ContainsFunc(b.runAs, func(r RunAs) bool { return r.Actor == actor }) {
		return actor
	}
	return ""
}

// stepPreconditions is the pre hole of every Precondition the step owes, and the parameters they fix.
func (b formBuilder) stepPreconditions(at StepRef) ([]Hole, map[string]bool, error) {
	fixed := map[string]bool{}
	var holes []Hole
	for _, pr := range b.pre[locusKey(at, nil)] {
		fixed[pr.Param] = true
		h, err := b.preHole(PreHole(at.Scenario, at.Seq, pr.Param), pr, nil)
		if err != nil {
			return nil, nil, err
		}
		holes = append(holes, h)
	}
	return holes, fixed, nil
}

// stepInputs is one input hole per parameter not in fixed, in parameter order; a browser step has one
// act hole instead.
func (b formBuilder) stepInputs(at StepRef, op methodcheck.ContractOperation, hasOp bool, fixed map[string]bool, earlier []resultSource) ([]Hole, error) {
	if b.s.browser {
		return []Hole{newHole(ActHole(at.Scenario, at.Seq), HoleKindAct, []FillKind{FillUIActions})}, nil
	}
	out := []Hole{}
	if !hasOp {
		return out, nil
	}
	for _, prm := range op.Params {
		if fixed[prm.Name] {
			continue
		}
		h, err := b.inputHole(InputHole(at.Scenario, at.Seq, prm.Name), b.s.contract, prm, earlier)
		if err == nil && slices.Contains(h.Minted, mintedValue) {
			// A step's own minted-id input also takes a literal: an id no step minted, to reach a not-found
			// refusal (the step expects fails; Check refuses it on any other step).
			h.Accepts = append([]FillKind{FillLiteral}, h.Accepts...)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// stepReplies is one reply hole per ObserveReply on a Browser surface (accepting UI observations when
// the harness can observe them), and whether a Machine reply IS the response (ResponseIsReply), which
// takes Succeeds away from the step's expect.
func (b formBuilder) stepReplies(at StepRef) ([]Hole, bool) {
	holes := []Hole{}
	responseIsReply := false
	for _, r := range b.replies[at] {
		ds := discharges(b.s.p, b.key, r, b.h)
		responseIsReply = responseIsReply || slices.ContainsFunc(ds, isResponseIsReply)
		if r.Surface != Browser {
			continue
		}
		var accepts []FillKind
		if len(ds) > 0 {
			accepts = []FillKind{FillUIObservations}
		}
		holes = append(holes, newHole(ReplyHole(at.Scenario, at.Seq, r.Reply.Node), HoleKindReply, accepts))
	}
	return holes, responseIsReply
}

func isResponseIsReply(d Discharge) bool {
	switch d.(type) {
	case ResponseIsReply:
		return true
	case ProbeVia, UIObserve, MintBySetup, PrincipalFor:
	}
	return false
}

// effectHole is the ObserveEffect choice: one option per ProbeVia, each with the probe call's holes.
// It also returns each option's result, as ProbeResult{Seq, N} with N the 1-based option index.
func (b formBuilder) effectHole(id HoleID, at StepRef, stepOp string, targets []resultSource) (Hole, []resultSource, error) {
	h := newHole(id, HoleKindEffect, []FillKind{FillChoose})
	var results []resultSource
	for _, d := range discharges(b.s.p, b.key, ObserveEffect{At: at}, b.h) {
		pv, ok := d.(ProbeVia)
		if !ok {
			continue
		}
		sc, op, _ := declaredContractOp(b.s.p, pv.Component, pv.Op)
		o, err := b.probeOptionOf(id, at, stepOp, pv, sc, op, targets)
		if err != nil {
			return Hole{}, nil, err
		}
		h.Options = append(h.Options, o)
		if hasResult(op) {
			schema, err := inlineDecoded(sc.Defs, op.Result)
			if err != nil {
				return Hole{}, nil, err
			}
			results = append(results, resultSource{from: ProbeResult{Seq: at.Seq, N: len(h.Options)}, schema: schema, defs: defsAt(op.Result, sc.Defs)})
		}
	}
	return h, results, nil
}

// probeOptionOf is the option of probe pv at step at (on stepOp): the probe call's holes, less the
// parameters the step's own Precondition fixes (Option.Fixed), and where its answer echoes the step's
// parameters (Option.Echoes).
func (b formBuilder) probeOptionOf(id HoleID, at StepRef, stepOp string, pv ProbeVia, sc methodcheck.ServiceContract, op methodcheck.ContractOperation, targets []resultSource) (Option, error) {
	fixed := probeFixed(b.pre[locusKey(at, nil)], op)
	skip := map[string]bool{}
	for prm := range fixed {
		skip[prm] = true
	}
	holes, err := b.callHoles(id, pv.Component, sc, op, skip, targets, probeExpect)
	if err != nil {
		return Option{}, err
	}
	o := Option{ID: probeOption(pv.Component, pv.Op), Discharge: pv, Holes: holes}
	if len(fixed) > 0 {
		o.Fixed = fixed
	}
	if so, ok := contractOp(b.s.contract, stepOp); ok {
		o.Echoes = echoes(b.s.contract, so, sc, op)
	}
	return o, nil
}

// preHole is a Precondition choice: one option per MintBySetup.
func (b formBuilder) preHole(id HoleID, pr Precondition, parent *SetupRef) (Hole, error) {
	h := newHole(id, HoleKindPre, []FillKind{FillChoose})
	for _, d := range discharges(b.s.p, b.key, pr, b.h) {
		mb, ok := d.(MintBySetup)
		if !ok {
			continue
		}
		holes, err := b.mintHoles(id, pr, mb, parent)
		if err != nil {
			return Hole{}, err
		}
		h.Options = append(h.Options, Option{ID: mintOption(mb.Component, mb.Op, mb.Path), Discharge: mb, Holes: holes})
	}
	return h, nil
}

// mintHoles is a mint option's holes: the mint call's inputs not fixed by a nested Precondition, its
// principal, and a nested pre hole per nested Precondition the option owes. A mint has no expect: it
// must succeed and hand out the id.
func (b formBuilder) mintHoles(id HoleID, pr Precondition, mb MintBySetup, parent *SetupRef) ([]Hole, error) {
	locus := &SetupRef{Scenario: pr.At.Scenario, Param: pr.Param, Via: OpRef{Component: mb.Component, Op: mb.Op}, Parent: parent}
	nested := b.pre[locusKey(pr.At, locus)]
	fixed := map[string]bool{}
	for _, n := range nested {
		fixed[n.Param] = true
	}
	sc, op, _ := declaredContractOp(b.s.p, mb.Component, mb.Op)
	holes, err := b.callHoles(id, mb.Component, sc, op, fixed, nil, noExpect)
	if err != nil {
		return nil, err
	}
	for _, n := range nested {
		nh, err := b.preHole(id.pre(n.Param), n, locus)
		if err != nil {
			return nil, err
		}
		holes = append(holes, nh)
	}
	return holes, nil
}

// setupHole is a scenario's free setup list: it references the catalog's setup options.
func (b formBuilder) setupHole(scn string) Hole {
	h := newHole(SetupHole(scn), HoleKindSetup, []FillKind{FillSetup})
	h.Catalog = slices.Clone(b.setups)
	return h
}

// setupOptions is the closed op catalog of Surface(c) (setupCallable), each option with the call's
// holes under the scenario-free parent "setup".
func (b formBuilder) setupOptions() ([]Option, error) {
	var out []Option
	for _, so := range b.s.surface {
		sc, op, ok := declaredContractOp(b.s.p, so.Component, so.Op)
		if !ok || !setupCallable(so) || !b.setupEmittable(so) {
			continue
		}
		holes, err := b.callHoles(catalogSetupParent, so.Component, sc, op, nil, nil, setupExpect)
		if err != nil {
			return nil, err
		}
		out = append(out, Option{ID: setupOption(so.Component, so.Op), Holes: holes})
	}
	return out, nil
}

// setupEmittable: the harness can make the setup call from the subject's test. A browser surface's
// operations are UI gestures with no route, so no test sets state up through one (the subject's own or
// another surface's); a machine client's test reaches the components below the clients through its own
// tools only, so it sets nothing up through another client.
func (b formBuilder) setupEmittable(so SurfaceOp) bool {
	sys, committed, err := b.s.p.System()
	if err != nil || !committed {
		return true
	}
	c, found := findComponent(sys, so.Component)
	if !found {
		return true
	}
	if isBrowserSurface(c) || (b.s.browser && isMCPTools(c)) {
		return false
	}
	return b.s.browser || !b.s.isKind("client") || c.Kind != "client" || b.isSelf(sys, c)
}

// isSelf: c is the subject's own component (or no System component answers for the subject).
func (b formBuilder) isSelf(sys methodcheck.System, c methodcheck.Component) bool {
	self, found := findComponent(sys, b.s.component)
	return !found || sameComponent(c, self)
}

// isMCPTools: c is an MCP tools client. A browser spec makes its setup calls on the routes beside the
// page: an MCP client's tool answers its result under "result", which the route a browser spec requests
// does not, so a browser plan sets up through its REST sibling, which answers the Manager's result as is.
func isMCPTools(c methodcheck.Component) bool {
	return c.Kind == "client" && c.Surface == methodcheck.SurfaceMCPTools
}

// setupCallable: a declared Writes operation, or a declared non-blocking Reads operation (to fetch an
// id). A blocking read would wait on an effect no setup has caused, and a drawn, uncontracted op cannot
// be called.
func setupCallable(so SurfaceOp) bool {
	if !so.Declared {
		return false
	}
	switch a := so.Access.(type) {
	case Reads:
		return !a.Blocking
	case Writes:
		return true
	}
	return false
}

// envHole is a scenario's environment list: it references the catalog's environment options.
func (b formBuilder) envHole(scn string) Hole {
	h := newHole(EnvHole(scn), HoleKindEnv, []FillKind{FillEnv})
	h.Catalog = slices.Clone(b.envs)
	return h
}

// envOptions is a FailNext per failNextTargets entry, then AdvanceClock when the harness controls the
// clock the subject runs on (onHostClock).
func (b formBuilder) envOptions() []Option {
	var out []Option
	for _, c := range b.failNextTargets() {
		out = append(out, Option{ID: failNextOption(c.Component, c.Op)})
	}
	if b.h.Clock && b.onHostClock() {
		out = append(out, Option{ID: advanceClockOption})
	}
	return out
}

// onHostClock: the subject is composed in the test's own process, whose clock the harness controls. A
// browser surface and a machine client are reached through the launched app, which runs on its own
// clock until it takes a controlled one (E17), so an advanceClock would move nothing they read.
func (b formBuilder) onHostClock() bool {
	if b.s.browser {
		return false
	}
	c, ok := systemComponent(b.s.p, b.s.component)
	return !ok || !isMachineSurface(c)
}

// failNextTargets is every declared op with Error that the subject is drawn calling on another,
// non-Engine component with a fault seam (HarnessCapabilities), by component id then declaration order.
func (b formBuilder) failNextTargets() []OpRef {
	callees, drawn := b.seamedCallees()
	var out []OpRef
	for _, c := range callees {
		for _, op := range b.errorOps(c.ID) {
			ref := OpRef{Component: c.ID, Op: op}
			if drawn[c.ID][op] && !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}
	return out
}

// errorOps is the component's declared ops with Error, in contract-key then declaration order.
func (b formBuilder) errorOps(component string) []string {
	var out []string
	for _, sc := range contractsOf(b.s.p, component) {
		for _, op := range sc.Interface.Operations {
			if op.Error {
				out = append(out, op.Name)
			}
		}
	}
	return out
}

// drawnCalls is every call of every dynamic view, in view order.
func drawnCalls(sys methodcheck.System) []methodcheck.TraceCall {
	var out []methodcheck.TraceCall
	for _, v := range sys.DynamicViews {
		for _, st := range v.Steps {
			out = append(out, st.Calls...)
		}
	}
	return out
}

// seamedCallees is the components the subject is drawn calling, other than itself, that are not
// Engines and have a fault seam, by id; and per callee the op names the drawn calls into it name.
func (b formBuilder) seamedCallees() ([]methodcheck.Component, map[string]map[string]bool) {
	drawn := map[string]map[string]bool{}
	sys, committed, err := b.s.p.System()
	if err != nil || !committed {
		return nil, drawn
	}
	self, found := findComponent(sys, b.s.component)
	if !found {
		return nil, drawn
	}
	var callees []methodcheck.Component
	for _, call := range drawnCalls(sys) {
		to, ok := b.seamedCallee(sys, self, call)
		if !ok {
			continue
		}
		if drawn[to.ID] == nil {
			drawn[to.ID] = map[string]bool{}
			callees = append(callees, to)
		}
		for _, name := range call.OpNames() {
			drawn[to.ID][name] = true
		}
	}
	return byID(callees), drawn
}

// seamedCallee is the callee of a drawn call the subject makes, when FailNext may target it: never the
// subject itself, never an Engine, only where the harness has a fault seam.
func (b formBuilder) seamedCallee(sys methodcheck.System, self methodcheck.Component, call methodcheck.TraceCall) (methodcheck.Component, bool) {
	from, okF := findComponent(sys, call.From)
	to, okT := findComponent(sys, call.To)
	if !okF || !okT || !sameComponent(from, self) || sameComponent(to, self) {
		return methodcheck.Component{}, false
	}
	return to, !strings.EqualFold(to.Kind, "engine") && b.h.FaultSeam[to.ID]
}

// expectRule says which outcomes a call's expect hole accepts.
type expectRule int

const (
	noExpect    expectRule = iota // a mint call: it must succeed and hand out the id; no expect hole
	probeExpect                   // a probe: Returns on a result, Fails on an op with Error, Succeeds on a void op
	setupExpect                   // a setup call: Returns on a result, always Succeeds, never Fails
)

// callHoles is the holes of one call an option makes, under parent: an input hole per parameter not in
// fixed (parameter order), its expect (per rule), and the principal it runs as when the callee
// authorizes (a Manager or a Client).
func (b formBuilder) callHoles(parent HoleID, component string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation, fixed map[string]bool, targets []resultSource, rule expectRule) ([]Hole, error) {
	var out []Hole
	for _, prm := range op.Params {
		if fixed[prm.Name] {
			continue
		}
		h, err := b.inputHole(parent.in(prm.Name), sc, prm, targets)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	expect, err := b.callExpect(parent.expect(), component, sc, op, rule)
	if err != nil {
		return nil, err
	}
	out = append(out, expect...)
	if b.calleeAuthorizes(component, op.Name) {
		out = append(out, b.asHole(parent.as()))
	}
	return out, nil
}

// callExpect is the expect hole a call has under rule, if any.
func (b formBuilder) callExpect(id HoleID, component string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation, rule expectRule) ([]Hole, error) {
	switch rule {
	case noExpect:
		return nil, nil
	case probeExpect:
		h, err := b.expectHole(id, component, sc, op, true, true)
		return []Hole{h}, err
	case setupExpect:
		h, err := b.setupExpectHole(id, sc, op)
		return []Hole{h}, err
	}
	return nil, fmt.Errorf("testplan: unknown expect rule %d", rule)
}

// calleeAuthorizes: the Surface says the callee carries a principal.
func (b formBuilder) calleeAuthorizes(component, op string) bool {
	return slices.ContainsFunc(b.s.surface, func(so SurfaceOp) bool {
		return so.Component == component && so.Op == op && so.Authorizes
	})
}

// asHole is the principal a call runs as: the catalog's principal option per RunAs actor of the form.
func (b formBuilder) asHole(id HoleID) Hole {
	h := newHole(id, HoleKindPrincipal, []FillKind{FillChoose})
	h.Catalog = slices.Clone(b.principals)
	return h
}

// inputHole is one parameter's value: a Literal or a Ref (Omit too when the parameter is a pointer),
// with the parameter's schema inlined and the closed catalog of earlier results that fit it.
func (b formBuilder) inputHole(id HoleID, sc methodcheck.ServiceContract, prm methodcheck.ContractParam, earlier []resultSource) (Hole, error) {
	accepts := []FillKind{FillLiteral, FillRef}
	_, minted := mintedInput(b.s.ids, sc, prm)
	if minted { // an id a write mints is an earlier call's result: a ref, never a literal
		accepts = []FillKind{FillRef}
	}
	if prm.Pointer {
		accepts = append(accepts, FillOmit)
	}
	h := newHole(id, HoleKindInput, accepts)
	if minted {
		h.Minted = []string{mintedValue}
	}
	schema, err := inlineSchema(sc.Defs, prm.Schema)
	if err != nil {
		return Hole{}, err
	}
	h.Schema = b.schemas.intern(prm.Schema, schema)
	def, _ := pureDefRef(prm.Schema)
	h.RefTargets, err = b.refTargets(schema, def, earlier)
	return h, err
}

// valueSchema interns a call's inlined result (or parameter) schema.
func (b formBuilder) valueSchema(sc methodcheck.ServiceContract, raw json.RawMessage) (SchemaKey, error) {
	schema, err := inlineSchema(sc.Defs, raw)
	if err != nil {
		return "", err
	}
	return b.schemas.intern(raw, schema), nil
}

// expectHole is a call's own outcome: Returns on an op with a result it does not mint whole, Fails on an
// op with Error, and Succeeds on an op with no result when allowSucceeds (a machine reply IS the response,
// so it is never a bare Succeeds) or on an op that mints its whole result (mintsWholeResult: no Returns
// can state an id before the call; its write's effect probe proves the write, and a later call refs it).
// Minted names the parts of the result the call mints. An unresolved op accepts nothing.
func (b formBuilder) expectHole(id HoleID, component string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation, hasOp, allowSucceeds bool) (Hole, error) {
	if !hasOp {
		return newHole(id, HoleKindExpect, nil), nil
	}
	whole := mintsWholeResult(sc, op)
	var accepts []FillKind
	if hasResult(op) && !whole {
		accepts = append(accepts, FillReturns)
	}
	if op.Error {
		accepts = append(accepts, FillFails)
	}
	if (!hasResult(op) && allowSucceeds) || whole || mintsNumberID(sc, op) {
		accepts = append(accepts, FillSucceeds)
	}
	h := newHole(id, HoleKindExpect, accepts)
	if op.Error {
		h.Codes = declaredCodes(b.s.p, component, sc)
	}
	h.Minted = mintedTexts(sc, op)
	var err error
	h.Schema, err = b.valueSchema(sc, op.Result)
	return h, err
}

// setupExpectHole is a setup call's outcome: Returns on an op with a result it does not mint whole, and
// Succeeds; never Fails. Minted names the parts of the result the call mints.
func (b formBuilder) setupExpectHole(id HoleID, sc methodcheck.ServiceContract, op methodcheck.ContractOperation) (Hole, error) {
	accepts := []FillKind{FillSucceeds}
	if hasResult(op) && !mintsWholeResult(sc, op) {
		accepts = []FillKind{FillReturns, FillSucceeds}
	}
	h := newHole(id, HoleKindExpect, accepts)
	h.Minted = mintedTexts(sc, op)
	var err error
	h.Schema, err = b.valueSchema(sc, op.Result)
	return h, err
}

// refTargets is every part of an earlier result that is what param is: the same $def (def, "" for a
// parameter that is no pure $def reference) as the part (defsAt), and a schema that fits param's. A
// parameter that merely looks like a $def (an inline string an id's Def equals once its annotations are
// stripped) is not that $def, so it is offered no such id, and a $def parameter no part of another kind.
// In source order and, within a source, depth first (members by name, items at Index 0), by id. Each is
// recorded once in the scenario's target table, its schema interned under its $def.
func (b formBuilder) refTargets(param json.RawMessage, def string, earlier []resultSource) ([]RefTargetID, error) {
	var out []RefTargetID
	for _, src := range earlier {
		for _, sub := range subSchemas(src.schema) {
			id, ok, err := b.refTarget(param, def, src, sub)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

// refTarget is the target one part of an earlier result is for a parameter of $def def and schema param,
// recorded in the scenario's target table; ok is false when the part is another $def's or does not fit.
func (b formBuilder) refTarget(param json.RawMessage, def string, src resultSource, sub subSchema) (RefTargetID, bool, error) {
	partDef := src.defs[renderPath(sub.path)]
	if partDef != def {
		return "", false, nil
	}
	raw, err := json.Marshal(sub.schema)
	if err != nil || !schemaFits(param, raw) {
		return "", false, err
	}
	id := refTargetID(src.from, sub.path)
	b.targets[id] = RefTarget{ID: id, Schema: b.schemas.intern(defRef(partDef), raw)}
	return id, true, nil
}

// pathView renders the scenario's path for reading.
func (b formBuilder) pathView(sn scenario.Scenario) []PathNodeView {
	out := make([]PathNodeView, 0, len(sn.Path))
	for _, id := range sn.Path {
		v := PathNodeView{Node: id, Step: stepAt(sn, id), Reply: replyAt(sn, id)}
		if n, ok := b.s.node(sn.UseCase, id); ok {
			v.Kind, v.Lane, v.Label = n.Kind, n.RoleName, n.Label
		}
		if i := slices.IndexFunc(sn.Guards, func(g scenario.Guard) bool { return g.At == id }); i >= 0 {
			v.Guard = sn.Guards[i].Guard
		}
		out = append(out, v)
	}
	return out
}

// stepAt is the seq of the first step made at path node id, or nil.
func stepAt(sn scenario.Scenario, id string) *int {
	i := slices.IndexFunc(sn.Stimuli, func(st scenario.Stimulus) bool { return st.Node == id })
	if i < 0 {
		return nil
	}
	seq := sn.Stimuli[i].Seq
	return &seq
}

// replyAt is the first reply sent at path node id, or nil.
func replyAt(sn scenario.Scenario, id string) *scenario.Reply {
	for _, st := range sn.Stimuli {
		if i := slices.IndexFunc(st.Replies, func(r scenario.Reply) bool { return r.Node == id }); i >= 0 {
			r := st.Replies[i]
			return &r
		}
	}
	return nil
}

// principalSchema is the principal record's schema; an agent's must carry its delegator.
func principalSchema(agent bool) json.RawMessage {
	required := []string{"subject", "roles"}
	if agent {
		required = append(required, "onBehalfOf")
	}
	str := map[string]any{"type": "string", "minLength": 1}
	s := map[string]any{
		"type": "object", "additionalProperties": false, "required": required,
		"properties": map[string]any{
			"subject":    str,
			"roles":      map[string]any{"type": "array", "items": str},
			"onBehalfOf": str,
			"intents":    map[string]any{"type": "array", "items": str},
		},
	}
	raw, _ := json.Marshal(s)
	return raw
}

// ---- the digest ----

// formStructure is the structure of a form, the one input of its Digest [preflight F-09]: the contract;
// each scenario's id; each step's seq and op; every hole's id, kind, accepts, schema, options, catalog
// references and ref targets, in form order; and the form-level catalog. Teach, Context (contract prose,
// SRS, glossary, use-case names) and the rendered Path are left out, so regenerated teaching or an SRS or
// glossary edit never changes the digest. A digest mismatch alone is not a finding: SPEC §5.8 phase 2
// re-derives and diffs hole ids.
type formStructure struct {
	Contract   string              `json:"contract"`
	Principals []holeStructure     `json:"principals"`
	Subjects   holeStructure       `json:"subjects"`
	Scenarios  []scenarioStructure `json:"scenarios"`
	Catalog    []optionStructure   `json:"catalog"`
	// Schemas marshals with its keys sorted, so the table hashes deterministically.
	Schemas map[SchemaKey]json.RawMessage `json:"schemas"`
}

type scenarioStructure struct {
	ID      string          `json:"id"`
	Browser *holeStructure  `json:"browser,omitempty"`
	Skip    DerivedSkip     `json:"skip,omitempty"`
	Setup   holeStructure   `json:"setup"`
	Env     holeStructure   `json:"env"`
	Pre     []holeStructure `json:"pre"`
	Steps   []stepStructure `json:"steps"`
	Targets []RefTarget     `json:"targets"`
}

type stepStructure struct {
	Seq      int             `json:"seq"`
	Op       string          `json:"op"`
	Contract string          `json:"contract,omitempty"`
	Inputs   []holeStructure `json:"inputs"`
	Expect   holeStructure   `json:"expect"`
	Effect   *holeStructure  `json:"effect"`
	Replies  []holeStructure `json:"replies"`
}

type holeStructure struct {
	ID         HoleID            `json:"id"`
	Kind       HoleKind          `json:"kind"`
	Accepts    []FillKind        `json:"accepts"`
	Schema     SchemaKey         `json:"schema"`
	Options    []optionStructure `json:"options"`
	Catalog    []OptionID        `json:"catalog"`
	RefTargets []RefTargetID     `json:"refTargets"`
}

type optionStructure struct {
	ID        OptionID          `json:"id"`
	Discharge Discharge         `json:"discharge"`
	Holes     []holeStructure   `json:"holes"`
	Fixed     map[string]string `json:"fixed,omitempty"`
}

func structureOf(h Hole) holeStructure {
	return holeStructure{
		ID: h.ID, Kind: h.Kind, Accepts: h.Accepts, Schema: h.Schema,
		Options: optionStructures(h.Options), Catalog: h.Catalog, RefTargets: h.RefTargets,
	}
}

func optionStructures(os []Option) []optionStructure {
	out := make([]optionStructure, 0, len(os))
	for _, o := range os {
		out = append(out, optionStructure{ID: o.ID, Discharge: o.Discharge, Holes: structuresOf(o.Holes), Fixed: o.Fixed})
	}
	return out
}

func structuresOf(hs []Hole) []holeStructure {
	out := make([]holeStructure, 0, len(hs))
	for _, h := range hs {
		out = append(out, structureOf(h))
	}
	return out
}

func formStructureOf(f PlanForm) formStructure {
	out := formStructure{
		Contract: f.Contract, Principals: structuresOf(f.Principals), Subjects: structureOf(f.Subjects),
		Catalog: optionStructures(f.Catalog), Schemas: f.Schemas,
	}
	for _, sf := range f.Scenarios {
		ss := scenarioStructure{ID: sf.ID, Skip: sf.Skip, Setup: structureOf(sf.Setup), Env: structureOf(sf.Env), Pre: structuresOf(sf.Pre), Targets: sf.Targets}
		if sf.Browser != nil {
			b := structureOf(*sf.Browser)
			ss.Browser = &b
		}
		for _, st := range sf.Steps {
			step := stepStructure{Seq: st.Seq, Op: st.Op, Contract: st.Contract, Inputs: structuresOf(st.Inputs), Expect: structureOf(st.Expect), Replies: structuresOf(st.Replies)}
			if st.Effect != nil {
				e := structureOf(*st.Effect)
				step.Effect = &e
			}
			ss.Steps = append(ss.Steps, step)
		}
		out.Scenarios = append(out.Scenarios, ss)
	}
	return out
}

// digestOf is the hex sha256 of json.Marshal(formStructure(f)).
func digestOf(f PlanForm) string {
	raw, err := json.Marshal(formStructureOf(f))
	if err != nil {
		// Every value of the structure marshals; a failure here is a programming error.
		panic(fmt.Sprintf("testplan: marshal form structure: %v", err))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

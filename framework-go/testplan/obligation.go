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

// Family is the rule family a finding belongs to. The plan families (∀) are OBS, PRE, RUNAS and DISC;
// VALUE and STALE judge a fill; the design twins (∃) carry the -E suffix.
type Family string

const (
	OBS    Family = "OBS"
	PRE    Family = "PRE"
	RUNAS  Family = "RUNAS"
	DISC   Family = "DISC"
	VALUE  Family = "VALUE"
	STALE  Family = "STALE"
	OBSE   Family = "OBS-E"
	PREE   Family = "PRE-E"
	RUNASE Family = "RUNAS-E"
	DISCE  Family = "DISC-E"
)

// SurfaceKind is where an actor is shown a reply: a browser surface (web, mcpApp) shows it in its UI; a
// machine client answers with its response.
type SurfaceKind int

const (
	Browser SurfaceKind = iota + 1
	Machine
)

// Obligation is one thing a component's plan must prove, derived from the projected scenarios and the
// contracts alone. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type Obligation interface {
	obligation()
	Family() Family
}

// StepRef names one projected step: its scenario and its projected seq.
type StepRef struct {
	Scenario string
	Seq      int
}

// SetupRef is a nested mint's locus: the setup call Via (one mint option, MintOptions) that mints Param
// for the step a Precondition is At, or for the setup Parent names, in scenario Scenario. Nested
// Preconditions are derived per mint option: each option's own parameters raise their own.
type SetupRef struct {
	Scenario, Param string
	Via             OpRef
	Parent          *SetupRef
}

// ObserveEffect (OBS): a stimulus on a Writes operation of a stateful component (anything but an Engine)
// is followed by a non-blocking Reads operation of the surface, whose answer the engineer states and which
// must differ from its answer before the step (the generated differential).
type ObserveEffect struct{ At StepRef }

// ObserveReply (OBS): on a Client projection, an actor-originated stimulus whose Replies are non-empty.
// What the actor is shown is asserted at the surface that asked.
type ObserveReply struct {
	At      StepRef
	Reply   scenario.Reply
	Surface SurfaceKind
}

// Precondition (PRE): a step's parameter is an id, an id-shaped Def (a string or integer, no enum:
// isIDSchema) that some component of the subject's own layer mints (SPEC §10.2: an id is created by a
// call drawn in the same layer; an id only another layer mints is the caller's key, not a
// precondition), and no earlier step of the scenario mints it. The parameter's value is then the minted id; the
// engineer does not write it. Its mint options are MintOptions (the Surface ops that mint it); a
// Precondition with none still stands, and PRE-E reports it. Recursive: each mint option's own
// parameters can raise further Preconditions, located by Nested (nil for a step parameter).
type Precondition struct {
	At     StepRef
	Nested *SetupRef
	Param  string
	Def    string
}

// RunAs (RUNAS): an originating actor of a projected stimulus on a component that authorizes its caller
// needs a principal. Agent is true when the actor is an agent, which then needs a delegator.
type RunAs struct {
	Actor string
	Agent bool
}

// Kill (DISC): every operation the plan stimulates is killed by some assertion in the plan.
type Kill struct{ Op string }

// Separate (DISC): two projected scenarios of one use case that a component-decided decision separates,
// and whose projected op sequences are equal, assert differently at or after the separating step.
type Separate struct {
	A, B     string
	Decision string
	From     int // the separating step's seq
}

func (ObserveEffect) obligation() {}
func (ObserveReply) obligation()  {}
func (Precondition) obligation()  {}
func (RunAs) obligation()         {}
func (Kill) obligation()          {}
func (Separate) obligation()      {}

func (ObserveEffect) Family() Family { return OBS }
func (ObserveReply) Family() Family  { return OBS }
func (Precondition) Family() Family  { return PRE }
func (RunAs) Family() Family         { return RUNAS }
func (Kill) Family() Family          { return DISC }
func (Separate) Family() Family      { return DISC }

// ErrMintCycle is a mint chain that returns to a Def already being minted: minting Defs[0] needs
// Defs[1], …, which needs Defs[0] again (the last element closes the cycle).
type ErrMintCycle struct{ Defs []Def }

func (e ErrMintCycle) Error() string {
	names := make([]string, 0, len(e.Defs))
	for _, d := range e.Defs {
		names = append(names, string(d))
	}
	return "testplan: cyclic mint chain " + strings.Join(names, " → ")
}

// Obligations is everything the plan of contract contractKey must prove, derived from its projected
// scenarios (scenario.DeriveReport, ForComponentAs) and the contracts. The order is fixed: per scenario
// (id order) and step (seq order) its ObserveEffect, ObserveReplies and Preconditions; then RunAs by
// actor; then Kill by op; then Separate by pair. A cyclic mint chain contributes its acyclic prefix and
// no error (PRE-E reports the cycle). The key AcceptanceKey is the acceptance plan's (acceptance.go). The
// error is an unknown contract or an underivable project.
func Obligations(p methodcheck.Project, contractKey string) ([]Obligation, error) {
	return planObligations(newDesign(p), contractKey)
}

// obligations is Obligations over a design.
func obligations(p design, contractKey string) ([]Obligation, error) {
	s, err := newSubject(p, contractKey)
	if err != nil {
		return nil, err
	}
	var out []Obligation
	for _, sn := range s.scenarios {
		for i := range sn.Stimuli {
			out = append(out, s.stepObligations(sn, i)...)
		}
	}
	for _, r := range s.runAs() {
		out = append(out, r)
	}
	for _, k := range s.kills() {
		out = append(out, k)
	}
	for _, sp := range s.separates() {
		out = append(out, sp)
	}
	return out, nil
}

// preconditions is every Precondition of the plan, in Obligations order, and the first cyclic mint chain
// met while deriving them (an ErrMintCycle), or nil.
func preconditions(p design, contractKey string) ([]Precondition, error) {
	s, err := newSubject(p, contractKey)
	if err != nil {
		return nil, err
	}
	var out []Precondition
	var cycles []ErrMintCycle
	for _, sn := range s.scenarios {
		for i := range sn.Stimuli {
			pre, cyc := s.stepPreconditions(sn, i)
			out = append(out, pre...)
			cycles = append(cycles, cyc...)
		}
	}
	if len(cycles) > 0 {
		return out, cycles[0]
	}
	return out, nil
}

// subject is a contract under derivation: its component, the component's layer and surface, what it
// may call, the ids of the system, and its projected scenarios.
type subject struct {
	p         design
	contract  methodcheck.ServiceContract
	component string // the component the contract answers for (its `component`, else its key)
	kind      string // the System component's kind, else the contract's layer
	browser   bool
	ids       map[Def]bool // every Def some component of the subject's layer mints (layerMinted)
	surface   []SurfaceOp
	options   map[Def][]OpRef // mintOptions cache
	in        scenario.Input
	scenarios []scenario.Scenario
}

func newSubject(p design, contractKey string) (subject, error) {
	sc, ok := p.ServiceContracts[contractKey]
	if !ok {
		return subject{}, fmt.Errorf("testplan: no service contract %q", contractKey)
	}
	s := subject{p: p, contract: sc, component: sc.Component, kind: sc.Layer}
	if s.component == "" {
		s.component = contractKey
	}
	if sys, committed, err := p.System(); err == nil && committed {
		if c, found := findComponent(sys, s.component); found {
			s.kind, s.browser = c.Kind, isBrowserSurface(c)
		}
	}
	s.ids, s.surface, s.options = p.layerMinted(s.kind), p.surface(contractKey), map[Def][]OpRef{}
	in, r, err := p.derived()
	if err != nil {
		return subject{}, err
	}
	s.in = in
	s.scenarios = scenario.ForComponentAs(r.Scenarios, contractKey, s.isKind("client"))
	return s, nil
}

func (s subject) isKind(kind string) bool { return strings.EqualFold(s.kind, kind) }

// stepObligations is step i's ObserveEffect, its ObserveReplies and its Preconditions (acyclic prefix).
func (s subject) stepObligations(sn scenario.Scenario, i int) []Obligation {
	st := sn.Stimuli[i]
	at := StepRef{Scenario: sn.ID, Seq: st.Seq}
	var out []Obligation
	if s.observesEffect(sn.ID, st) {
		out = append(out, ObserveEffect{At: at})
	}
	for _, r := range s.observedReplies(st) {
		out = append(out, ObserveReply{At: at, Reply: r, Surface: s.surfaceKind()})
	}
	pre, _ := s.stepPreconditions(sn, i)
	for _, x := range pre {
		out = append(out, x)
	}
	return out
}

// observesEffect: a resolved Writes stimulus of a stateful component, on a path that writes. A Client's
// obligation is ObserveReply instead, and an Engine holds no state. An effect is owed per path: a
// Manager's stimulus owes one unless the segment it opens on this scenario's path (its calls up to the
// next actor stimulus: the access chain's walk) is determined to write nothing, e.g. the branch that
// keeps nothing. A segment with no drawn call, or one the chain does not decide, fails closed: the
// effect is owed (a ResourceAccess or Utility subject draws no calls of its own, so it always owes one).
//
// One exception (RUN-053): a Manager's stimulus of an alternation (scenario.InputEv.Alternation: one drawn call
// naming several ops, one request among them) whose segment the next alternative of the same call closes
// at once draws no call of its own on this path: none of the path's writes is its. It owes no effect.
func (s subject) observesEffect(scn string, st scenario.Stimulus) bool {
	if st.Input.Op == "" || s.isKind("engine") || s.isKind("client") || s.closedBySibling(scn, st) {
		return false
	}
	a, _ := accessOf(s.p, s.component, st.Input.Op, nil)
	switch a.(type) {
	case Writes:
		return s.pathWrites(scn, st)
	case Reads:
	}
	return false
}

// closedBySibling: st, a Manager subject's stimulus, is an alternative of a multi-op call and the stimulus
// that follows it on scn's full path is the next alternative of the same call: the segment st opens holds
// no call.
func (s subject) closedBySibling(scn string, st scenario.Stimulus) bool {
	if st.Input.Alternation == "" || !s.isKind("manager") {
		return false // only a Manager's stimulus opens a segment; a leaf's every op writes its own state
	}
	full, ok := s.fullScenario(sourceID(scn))
	if !ok {
		return false
	}
	i := slices.IndexFunc(full.Stimuli, func(x scenario.Stimulus) bool { return x.Input.Call == st.Input.Call && x.Node == st.Node })
	return i >= 0 && i+1 < len(full.Stimuli) && full.Stimuli[i+1].Input.Alternation == st.Input.Alternation
}

// probeCanChange: probe pv can show what step at writes on its path (RUN-053: a probe that cannot change
// kills nothing, and the generated differential guard fails a step it is the only answer of). It cannot
// when the subject is a Manager, the segment the step opens on the path is determined, and the leaves it
// writes are disjoint from the leaves the probe reads from (the probe's own drawn chain, determined as a
// read on every path; a leaf probe reads itself). Anything the drawing does not decide can change: an
// existential gate never fires on what the drawing does not decide.
func (s subject) probeCanChange(at StepRef, pv ProbeVia) bool {
	if !s.isKind("manager") {
		return true
	}
	sys, committed, err := s.p.System()
	if err != nil || !committed {
		return true
	}
	pc, ok := findComponent(sys, pv.Component)
	if !ok {
		return true
	}
	writes, ok := s.stepWritesTo(sys, at)
	if !ok || len(writes) == 0 {
		return true
	}
	reads, ok := s.probeReadsFrom(pc, pv.Op)
	return !ok || overlaps(reads, writes)
}

// stepWritesTo is the leaves the segment step at opens on its path writes (segmentWritesTo); ok is false
// when the step or the segment is not determined.
func (s subject) stepWritesTo(sys methodcheck.System, at StepRef) (map[string]bool, bool) {
	sn, ok := s.scenarioOf(at.Scenario)
	c, okC := findComponent(sys, s.component)
	i := slices.IndexFunc(sn.Stimuli, func(st scenario.Stimulus) bool { return st.Seq == at.Seq })
	if !ok || !okC || i < 0 {
		return nil, false
	}
	return s.p.managerChains().segmentWritesTo(c, sourceID(at.Scenario), sn.Stimuli[i])
}

// overlaps: a and b share a key.
func overlaps(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// probeReadsFrom is the leaves a probe of component pc's op reads from: a leaf's own state, or a Manager
// op's determined read chain (opReadsFrom); ok is false otherwise.
func (s subject) probeReadsFrom(pc methodcheck.Component, op string) (map[string]bool, bool) {
	switch {
	case strings.EqualFold(pc.Kind, "resourceAccess") || strings.EqualFold(pc.Kind, "utility"):
		return map[string]bool{scenario.Normalize(pc.ID): true}, true
	case strings.EqualFold(pc.Kind, "manager"):
		return s.p.managerChains().opReadsFrom(pc, op)
	}
	return nil, false
}

// pathWrites: the segment st opens on scenario scn (an acceptance variant's source scenario) writes, or
// is not determined to write nothing.
func (s subject) pathWrites(scn string, st scenario.Stimulus) bool {
	if !s.isKind("manager") {
		return true
	}
	sys, committed, err := s.p.System()
	if err != nil || !committed {
		return true
	}
	c, ok := findComponent(sys, s.component)
	if !ok {
		return true
	}
	// An acceptance variant ("<scenario>@<client>") walks its source scenario's path: its segment is
	// that scenario's.
	writes, determined := s.p.managerChains().segmentWrites(c, sourceID(scn), st)
	return writes || !determined
}

// observedReplies is, on a Client projection, the replies of an actor-originated stimulus that are
// addressed to an actor who made it. A reply to anyone else is not shown at the surface that asked
// (scenario.LaterOutcome); no Client projection asserts it.
func (s subject) observedReplies(st scenario.Stimulus) []scenario.Reply {
	if !s.isKind("client") || st.Input.Kind == "call" {
		return nil
	}
	var out []scenario.Reply
	for _, r := range st.Replies {
		if st.Input.MadeBy(r.To) {
			out = append(out, r)
		}
	}
	return out
}

func (s subject) surfaceKind() SurfaceKind {
	if s.browser {
		return Browser
	}
	return Machine
}

// stepPreconditions is the Preconditions step i of sn raises, each followed depth-first by those its
// mint options raise, and the cycles cut short on the way.
func (s subject) stepPreconditions(sn scenario.Scenario, i int) ([]Precondition, []ErrMintCycle) {
	st := sn.Stimuli[i]
	op, ok := contractOp(s.contract, st.Input.Op)
	if !ok {
		return nil, nil
	}
	at := StepRef{Scenario: sn.ID, Seq: st.Seq}
	var out []Precondition
	var cycles []ErrMintCycle
	for _, prm := range op.Params {
		d, isID := s.idParam(s.contract, prm)
		if !isID || s.mintedEarlier(sn.Stimuli[:i], d) {
			continue
		}
		out = append(out, Precondition{At: at, Param: prm.Name, Def: string(d)})
		w := mintWalk{s: s, at: at}
		w.nested(prm.Name, nil, []Def{d})
		out = append(out, w.out...)
		cycles = append(cycles, w.cycles...)
	}
	return out, cycles
}

// idParam is the Def a parameter of contract sc is (its schema is a $ref to it) when that Def is an id:
// some component of the subject's layer mints it (layerMinted) and, in sc, it is an id-shaped scalar
// (isIDSchema).
func (s subject) idParam(sc methodcheck.ServiceContract, prm methodcheck.ContractParam) (Def, bool) {
	name, ok := methodcheck.SchemaRefTail(prm.Schema)
	if !ok || !s.ids[Def(name)] || !isIDSchema(sc.Defs[name]) {
		return "", false
	}
	return Def(name), true
}

// isIDSchema is the one id-shape predicate: a Def whose own schema is a string or an integer with no
// enum. The value of a Precondition's parameter is the minted id; an object (a value the engineer
// authors) or an enum member (a choice, not a handle) is not one.
func isIDSchema(schema json.RawMessage) bool {
	var n struct {
		Type any             `json:"type"`
		Enum json.RawMessage `json:"enum"`
	}
	if json.Unmarshal(schema, &n) != nil || len(n.Enum) > 0 {
		return false
	}
	return n.Type == "string" || n.Type == "integer"
}

// mintedEarlier: some earlier projected step mints d, so the step can take that step's result.
func (s subject) mintedEarlier(earlier []scenario.Stimulus, d Def) bool {
	return slices.ContainsFunc(earlier, func(st scenario.Stimulus) bool {
		op, ok := contractOp(s.contract, st.Input.Op)
		return ok && slices.Contains(mintedBy(s.contract, op), d)
	})
}

// mintWalk raises the nested Preconditions of one step parameter's mint.
type mintWalk struct {
	s      subject
	at     StepRef
	out    []Precondition
	cycles []ErrMintCycle
}

// nested raises, for each mint option of stack's last Def (the setup that mints param, under parent),
// a Precondition per id parameter of that option, located at the option, and recurses. A Def already
// on the stack closes a cycle: it is recorded and not followed.
//
// The walk is not memoised per (Def, option): what a subtree yields depends on the Defs already on the
// stack (where a cycle is cut), and every node it emits is its own hole (its locus chain differs), so
// the output is the unfolded tree and a memo could not shrink it. The per-Def option lookup, the one
// repeated scan, is cached (subject.options).
func (w *mintWalk) nested(param string, parent *SetupRef, stack []Def) {
	for _, via := range w.s.mintOptions(stack[len(stack)-1]) {
		locus := &SetupRef{Scenario: w.at.Scenario, Param: param, Via: via, Parent: parent}
		sc, op, _ := declaredContractOp(w.s.p, via.Component, via.Op)
		for _, prm := range op.Params {
			d, isID := w.s.idParam(sc, prm)
			if !isID {
				continue
			}
			if i := slices.Index(stack, d); i >= 0 {
				w.cycles = append(w.cycles, ErrMintCycle{Defs: append(slices.Clone(stack[i:]), d)})
				continue
			}
			w.out = append(w.out, Precondition{At: w.at, Nested: locus, Param: prm.Name, Def: string(d)})
			w.nested(prm.Name, locus, append(slices.Clone(stack), d))
		}
	}
}

// MintOptions is the operations of Surface(p, contractKey) that mint d, in Surface order: the declared
// Writes operations whose result carries d and that take no parameter of it. A Precondition on d is
// discharged by one of them (SPEC §5.5 MintBySetup); none is a PRE-E finding.
func MintOptions(p methodcheck.Project, contractKey string, d Def) []OpRef {
	return mintOptionsOf(newDesign(p), contractKey, d)
}

// mintOptionsOf is MintOptions over a design.
func mintOptionsOf(p design, contractKey string, d Def) []OpRef {
	return mintOptionsIn(p, p.surface(contractKey), d)
}

// mintOptions is MintOptions over the subject's Surface, cached per Def.
func (s subject) mintOptions(d Def) []OpRef {
	if o, ok := s.options[d]; ok {
		return o
	}
	o := mintOptionsIn(s.p, s.surface, d)
	s.options[d] = o
	return o
}

// mintOptionsIn keeps the surface ops a contract declares and that mint d. A drawn, uncontracted op has
// no declaring contract, so declaredContractOp already leaves it out.
func mintOptionsIn(p design, surface []SurfaceOp, d Def) []OpRef {
	var out []OpRef
	for _, so := range surface {
		if sc, op, ok := declaredContractOp(p, so.Component, so.Op); ok && slices.Contains(mintedBy(sc, op), d) {
			out = append(out, OpRef{Component: so.Component, Op: so.Op})
		}
	}
	return out
}

// layerMintedOf is every Def that the contract of some component of layer kind mints and declares
// id-shaped (isIDSchema): an id of that layer. A contract's layer is its System component's kind, else its
// own layer. Built as a set, so the map order of the contracts does not matter.
func layerMintedOf(p design, kind string) map[Def]bool {
	out := map[Def]bool{}
	sys, committed, err := p.System()
	hasSystem := err == nil && committed
	for key, sc := range p.ServiceContracts {
		layer := sc.Layer
		if c, found := findComponent(sys, subjectTarget(key, sc)); hasSystem && found {
			layer = c.Kind
		}
		if strings.EqualFold(layer, kind) {
			for _, d := range mintedIDs(sc) {
				out[d] = true
			}
		}
	}
	return out
}

// mintedIDs is every id-shaped (isIDSchema) Def an operation of contract sc mints.
func mintedIDs(sc methodcheck.ServiceContract) []Def {
	var out []Def
	for _, op := range sc.Interface.Operations {
		for _, d := range mintedBy(sc, op) {
			if isIDSchema(sc.Defs[string(d)]) {
				out = append(out, d)
			}
		}
	}
	return out
}

// subjectTarget is the component a contract answers for: its `component`, else its key.
func subjectTarget(key string, sc methodcheck.ServiceContract) string {
	if sc.Component != "" {
		return sc.Component
	}
	return key
}

// contractOp is the operation named op in the contract.
func contractOp(sc methodcheck.ServiceContract, op string) (methodcheck.ContractOperation, bool) {
	for _, o := range sc.Interface.Operations {
		if o.Name == op {
			return o, true
		}
	}
	return methodcheck.ContractOperation{}, false
}

// runAs is one RunAs per actor originating a projected stimulus (its Actor or ViaActors), by actor, when
// the component authorizes its caller.
func (s subject) runAs() []RunAs {
	if !authorizes(s.kind) {
		return nil
	}
	actors := s.originatingActors()
	agents := methodcheck.AgentActors(s.p.Project)
	out := make([]RunAs, 0, len(actors))
	for _, a := range actors {
		out = append(out, RunAs{Actor: a, Agent: agents[a]})
	}
	return out
}

// originatingActors is the use-case actors behind the projected stimuli (originators),
// sorted.
func (s subject) originatingActors() []string {
	var actors []string
	for _, sn := range s.scenarios {
		for _, st := range sn.Stimuli {
			actors = append(actors, originators(st)...)
		}
	}
	actors = slices.DeleteFunc(actors, func(a string) bool { return !s.in.Actors[a] })
	slices.Sort(actors)
	return slices.Compact(actors)
}

// kills is one Kill per distinct resolved operation the plan stimulates, by op name.
func (s subject) kills() []Kill {
	var ops []string
	for _, sn := range s.scenarios {
		for _, st := range sn.Stimuli {
			if st.Input.Op != "" && !slices.Contains(ops, st.Input.Op) {
				ops = append(ops, st.Input.Op)
			}
		}
	}
	slices.Sort(ops)
	out := make([]Kill, 0, len(ops))
	for _, op := range ops {
		out = append(out, Kill{Op: op})
	}
	return out
}

// separates is every Separate pair, in scenario id order: two projected scenarios of one use case with
// equal projected op sequences whose paths agree up to a decision (or switch) that a component decides
// or nobody is recorded as deciding, and then part.
func (s subject) separates() []Separate {
	var out []Separate
	for i, a := range s.scenarios {
		for _, b := range s.scenarios[i+1:] {
			if a.UseCase != b.UseCase || !slices.Equal(opSequence(a), opSequence(b)) {
				continue
			}
			if d, k, ok := s.separatingDecision(a, b); ok {
				out = append(out, Separate{A: a.ID, B: b.ID, Decision: d, From: fromSeq(a, k)})
			}
		}
	}
	return out
}

// separatingDecision is the last node a's and b's paths share before they part, and its path index,
// when it is a decision or switch no actor decides.
func (s subject) separatingDecision(a, b scenario.Scenario) (string, int, bool) {
	k := commonPrefix(a.Path, b.Path)
	if k == 0 || k == len(a.Path) || k == len(b.Path) {
		return "", 0, false
	}
	n, ok := s.node(a.UseCase, a.Path[k-1])
	if !ok || !s.componentDecided(n) || !s.affects(a.ID, n, k-1) {
		return "", 0, false
	}
	return n.ID, k - 1, true
}

// affects: the subject can affect decision n, at path index k of scenario scn (SPEC §5.11: Separate reads
// the step "whose answer the decision read"). It can when
//   - (i) the component deciding n (its lane's, else its decider's) is the subject;
//   - (ii) the decider is reached from the subject before n: a call the subject makes, or one a component
//     it reached makes, goes into the decider (a Client or a Manager upstream of the decision);
//   - (iii) the decider's last drawn call before n goes into the subject (the answer it decides on), and
//     the subject's step is n's nearest read (readConsumed: no other decision lies between them).
//
// (iii) reads a drawing convention, which use-case authors (and the 6.13 prompt) must keep: the call
// whose answer a decision reads is drawn last before it. A decider that calls the subject and then
// some other component before deciding is read as deciding on that other component's answer, so the
// subject owes no Separate there; draw the read call last, or the decision is not held to it. Likewise
// a decision drawn after another decision with no call between them (RUN-050: `which-settlement` after
// `permitted`) reads what the decider already holds (the request, prior data), not the subject's answer,
// which the earlier decision consumed.
//
// A decision whose decider resolves to no component fails closed, by the same reading: the subject is
// bound unless another decision consumed its answer first.
func (s subject) affects(scn string, n scenario.Node, k int) bool {
	decider := s.decider(n)
	if decider == "" {
		return !s.readConsumed(scn, k)
	}
	self := s.selfKeys()
	if self[decider] {
		return true // (i)
	}
	full, ok := s.fullScenario(scn)
	if !ok {
		return true
	}
	reached, last := callsBefore(full, k, self, decider)
	return reached[decider] || (self[last] && !s.readConsumed(scn, k)) // (ii), (iii)
}

// readConsumed: another decision or switch lies on scenario scn's path between the subject's last step at
// or before path index k (that step's own node included: a call drawn on a decision node is read by that
// decision) and the decision at k, so that decision is not the one that read the step's answer (the nearer
// decision did). A scenario with no subject step before k consumes nothing.
func (s subject) readConsumed(scn string, k int) bool {
	sn, ok := s.scenarioOf(scn)
	if !ok {
		return false
	}
	p, _ := lastStepAtOrBefore(sn, k)
	if p < 0 || p >= k {
		return false // no step before k, or the step is drawn at the decision itself
	}
	for _, id := range sn.Path[p:k] { // the step's own node counts: a decision drawn there read it first
		if n, ok := s.node(sn.UseCase, id); ok && (n.Kind == "decision" || n.Kind == "switch") {
			return true
		}
	}
	return false
}

// readBranch is, when decision (or switch) d of projected scenario scn read the subject's step seq
// (decidesOnSubject; and no other decision lies between them, readConsumed), the
// index of the branch scn's path takes at d among d's out-edges (diagram order: typed, the edge's target)
// and how many out-edges d has.
func (s subject) readBranch(scn, d string, seq int) (int, int, bool) {
	sn, n, k, ok := s.decisionOnPath(scn, d)
	if !ok {
		return 0, 0, false
	}
	if p, last := lastStepAtOrBefore(sn, k); p < 0 || last != seq || s.readConsumed(scn, k) || !s.decidesOnSubject(scn, n, k) {
		return 0, 0, false
	}
	targets := s.outTargets(sn.UseCase, d)
	i := slices.Index(targets, sn.Path[k+1])
	return i, len(targets), i >= 0
}

// decisionOnPath is projected scenario scn, its node d and d's path index, when d is a decision or switch
// on scn's path that the path leaves (a branch is taken there).
func (s subject) decisionOnPath(scn, d string) (scenario.Scenario, scenario.Node, int, bool) {
	sn, ok := s.scenarioOf(scn)
	k := slices.Index(sn.Path, d)
	if !ok || k < 0 || k+1 >= len(sn.Path) {
		return scenario.Scenario{}, scenario.Node{}, 0, false
	}
	n, found := s.node(sn.UseCase, d)
	return sn, n, k, found && (n.Kind == "decision" || n.Kind == "switch")
}

// decidesOnSubject: decision n (at path index k of scn) is decided on the subject's answer by someone else:
// no component decides it, or its decider is another component, not reached from the subject, whose last
// drawn call before n goes into the subject. A decision the subject makes itself is not: its own answer can
// carry every branch it takes, so no one decision's branch fixes it.
func (s subject) decidesOnSubject(scn string, n scenario.Node, k int) bool {
	decider := s.decider(n)
	if decider == "" {
		return true
	}
	self := s.selfKeys()
	full, ok := s.fullScenario(scn)
	if self[decider] || !ok {
		return false
	}
	reached, last := callsBefore(full, k, self, decider)
	return !reached[decider] && self[last]
}

// outTargets is the targets of decision d's out-edges in use case uc, in diagram order.
func (s subject) outTargets(uc, d string) []string {
	var out []string
	for _, dg := range s.in.Diagrams {
		if dg.UseCaseID != uc {
			continue
		}
		for _, e := range dg.Edges {
			if e.From == d {
				out = append(out, e.To)
			}
		}
	}
	return out
}

// lastStepAtOrBefore is the path index and seq of projected scenario sn's last step drawn at or before path
// index k; index -1 when it has none.
func lastStepAtOrBefore(sn scenario.Scenario, k int) (int, int) {
	p, seq := -1, 0
	for _, st := range sn.Stimuli {
		if i := slices.Index(sn.Path, st.Node); i >= 0 && i <= k && i >= p {
			p, seq = i, st.Seq
		}
	}
	return p, seq
}

// callsBefore walks the calls of full drawn at or before path index k: the components reached from
// from (and from every component a call of a reached one goes into), and where decider's last call went.
func callsBefore(full scenario.Scenario, k int, from map[string]bool, decider string) (reached map[string]bool, last string) {
	reached = maps.Clone(from)
	for _, st := range full.Stimuli {
		if st.Input.Kind != "call" || slices.Index(full.Path, st.Node) > k {
			continue
		}
		caller := scenario.Normalize(st.Input.From)
		if reached[caller] {
			reached[st.Input.To] = true
		}
		if caller == decider {
			last = st.Input.To
		}
	}
	return reached, last
}

// decider is the component deciding n, normalized: its lane's when the lane is a component, else the
// component it is recorded as decided by; "" when neither is a component. A component is a contract's, or
// a System component whose contract is not designed yet (RUN-047 review, run010: ListManager deciding d1
// before its contract exists is still ListManager, not "no component", so a component that cannot affect
// its decision owes it no Separate).
func (s subject) decider(n scenario.Node) string {
	for _, id := range []string{n.RoleName, n.DecidedBy} {
		if c := s.componentNamed(id); c != "" {
			return c
		}
	}
	return ""
}

// componentNamed is id normalized when it names a contract of the input, else the normalized id of the
// System component (no Client) it names; "" when it names neither.
func (s subject) componentNamed(id string) string {
	if id == "" {
		return ""
	}
	want := scenario.Normalize(id)
	for k := range s.in.Contracts {
		if scenario.Normalize(k) == want {
			return want
		}
	}
	sys, committed, err := s.p.System()
	if c, found := findComponent(sys, id); err == nil && committed && found && c.Kind != "client" {
		return scenario.Normalize(c.ID)
	}
	return ""
}

// selfKeys is the subject's identities as a stimulus names them: its component and every contract key
// that answers for it, normalized.
func (s subject) selfKeys() map[string]bool {
	out := map[string]bool{scenario.Normalize(s.component): true}
	for k, sc := range s.p.ServiceContracts {
		if scenario.Normalize(k) == scenario.Normalize(s.component) || scenario.Normalize(sc.Component) == scenario.Normalize(s.component) {
			out[scenario.Normalize(k)] = true
		}
	}
	return out
}

// fullScenario is the derived scenario scn, unprojected: every stimulus of its path.
func (s subject) fullScenario(scn string) (scenario.Scenario, bool) {
	_, r, err := s.p.derived()
	if err != nil {
		return scenario.Scenario{}, false
	}
	i := slices.IndexFunc(r.Scenarios, func(x scenario.Scenario) bool { return x.ID == scn })
	if i < 0 {
		return scenario.Scenario{}, false
	}
	return r.Scenarios[i], true
}

// componentDecided: a decision or switch that a component decides, or nobody is recorded as deciding.
func (s subject) componentDecided(n scenario.Node) bool {
	return (n.Kind == "decision" || n.Kind == "switch") && !s.in.Actors[n.DecidedBy]
}

// commonPrefix is the length of the longest common prefix of a and b.
func commonPrefix(a, b []string) int {
	k := 0
	for k < len(a) && k < len(b) && a[k] == b[k] {
		k++
	}
	return k
}

// node is the activity node id of use case uc.
func (s subject) node(uc, id string) (scenario.Node, bool) {
	for _, d := range s.in.Diagrams {
		if d.UseCaseID != uc {
			continue
		}
		for _, n := range d.Nodes {
			if n.ID == id {
				return n, true
			}
		}
	}
	return scenario.Node{}, false
}

// fromSeq is the seq of the last projected step at or before path index k (the step whose answer the
// decision read), or of the first step after it when there is none.
func fromSeq(sn scenario.Scenario, k int) int {
	pos, from := 0, 0
	for _, st := range sn.Stimuli {
		for pos < len(sn.Path) && sn.Path[pos] != st.Node {
			pos++
		}
		if pos > k {
			if from == 0 {
				return st.Seq
			}
			return from
		}
		from = st.Seq
	}
	return from
}

func opSequence(sn scenario.Scenario) []string {
	out := make([]string, 0, len(sn.Stimuli))
	for _, st := range sn.Stimuli {
		out = append(out, st.Input.Op)
	}
	return out
}

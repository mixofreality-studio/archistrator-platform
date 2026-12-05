package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// Scope is where an existential design gate runs (SPEC §6 "Where the gates run"). Every switch over it is
// exhaustive (gochecksumtype).
//
//sumtype:decl
type Scope interface{ scope() }

// ArchitectureScope is the architecture record: every drawn op of the System, classified by its name and
// layer (AccessOf, SourceDrawn), whether or not a contract declares it.
type ArchitectureScope struct{}

// ContractScope is a contract record: the contract's declared ops, plus the drawn ops of its
// uncontracted peers (a prediction the peer's own record later bounds, CONTRACT-OP-REACHED).
type ContractScope struct{ Contract string }

// UIDesignScope is a UI-design record of a browser surface (a contract key): its replies.
type UIDesignScope struct{ Surface string }

func (ArchitectureScope) scope() {}
func (ContractScope) scope()     {}
func (UIDesignScope) scope()     {}

// The codes of the existential findings (Finding.Code), one per fire condition of SPEC §6.
const (
	CodeObsNoReader      = "OBS-E/no-reader"      // a write no non-blocking read observes
	CodeObsReplyUnstated = "OBS-E/reply-unstated" // a machine reply with neither a result nor an error
	CodeObsNoUIEntry     = "OBS-E/no-ui-entry"    // a browser reply with no UI-design entry route
	CodePreNoMint        = "PRE-E/no-mint"        // a Precondition with no mint option
	CodePreCycle         = "PRE-E/cycle"          // every mint option of a Precondition is cyclic
	CodePreNoWriter      = "PRE-E/no-writer"      // a stateful surface whose asserted reads have no writer
	CodeRunAsNoActor     = "RUNAS-E/no-actor"     // an actor-originated stimulus with no actor
	CodeRunAsPlatform    = "RUNAS-E/platform"     // the harness cannot give a principal
	CodeDiscNoOutcome    = "DISC-E/no-outcome"    // an op whose outcome cannot be stated
	CodeDiscNoKill       = "DISC-E/no-kill"       // an op no assertion can kill
	CodeDiscSeparate     = "DISC-E/separate"      // a Separate pair that cannot assert differently
	CodeUnresolvedOp     = "DISC-E/unresolved-op" // a drawn call naming no declared op
	CodeUnderivable      = "DISC-E/underivable"   // the obligations cannot be derived at all
	CodeValueAdmitsNone  = "VALUE/admits-none"    // a schema of the contract admits no value
	CodeValuePlatform    = "VALUE/platform"       // a value the witness generator cannot spell
)

// ErrUnsatisfiable is Witness's error for a contract with findings: no legal plan exists.
type ErrUnsatisfiable struct{ Findings []Finding }

func (e ErrUnsatisfiable) Error() string {
	msgs := make([]string, 0, len(e.Findings))
	for _, f := range e.Findings {
		msgs = append(msgs, f.Code+": "+f.message)
	}
	return "testplan: no legal plan: " + strings.Join(msgs, "; ")
}

// Unsatisfiable is the existential design gate (SPEC §6): every reason no legal plan can exist, as typed
// findings with an owner and remedies, over scope:
//   - ArchitectureScope: per System component, over its drawn ops (no contract is read): OBS-E on a
//     stimulated write with no drawn non-blocking read in its layer's surface (Architecture, DrawRead);
//     PRE-E on a stateful component whose stimulated reads have no drawn writer (Architecture, DrawMint);
//     RUNAS-E on an actor-originated stimulus with no actor (UseCases, LinkActor). Ids are not drawn, so
//     the mint chain is judged at contract record only, and results are not drawn, so DISC-E is too.
//   - ContractScope: the contract's obligations (Obligations), an exact ∃ over the discharge
//     constructors (Discharges) with the drawn ops of uncontracted peers counting as reads to come: OBS-E
//     (no reader: AddReadOp / MarkNonBlocking; a machine reply that cannot be stated: WidenResult); PRE-E
//     (a Precondition with no satisfiable mint option, once per Def: AddMintOp; a stateful surface with
//     asserted reads and no writer: AddWriterOp); RUNAS-E (as above); DISC-E (an op admitting no kill:
//     WidenResult, plus AddReadOp for a stateful write; a Separate pair that cannot differ: WidenResult); a
//     step whose drawn label names no declared op (Architecture: Relabel); a schema of the contract that
//     admits no value (VALUE, the contract's: WidenParam / WidenResult). With none, the witness is built
//     and a value its generator cannot spell is a platform finding. Browser replies are the UI design's.
//   - UIDesignScope: a browser surface's replies with no UI-design entry route (AddEntryRoute).
//
// A derivation error is one platform finding naming it (CodeUnderivable), never an empty result.
// Findings that share family, code and locus are one finding, its remedies merged.
func Unsatisfiable(p methodcheck.Project, scope Scope) []Finding {
	switch s := scope.(type) {
	case ArchitectureScope:
		return architectureFindings(p)
	case ContractScope:
		fs, _, _ := analyze(p, s.Contract, false)
		return fs
	case UIDesignScope:
		u, err := newUnsat(p, s.Surface, false)
		if err != nil {
			return []Finding{underivable(s.Surface, err)}
		}
		return u.uiFindings()
	}
	return nil
}

// underivable is the platform finding of a contract whose obligations cannot be derived.
func underivable(contractKey string, err error) Finding {
	return platformFinding(DISCE, CodeUnderivable, ContractLocus{Contract: contractKey},
		"the obligations of "+contractKey+" cannot be derived: "+err.Error(), PlatformGap{Capability: "derive: " + err.Error()})
}

// analyze is contract contractKey's findings and, when there are none, its witness. Strict is the plan
// now (Witness): only declared ops can be called and a browser reply needs its UI design; otherwise the
// contract record's prediction (ContractScope). err is a witness failure that is no finding (an engine
// defect); a derivation error is a finding.
func analyze(p methodcheck.Project, contractKey string, strict bool) ([]Finding, TestPlanRecord, error) {
	u, err := newUnsat(p, contractKey, strict)
	if err != nil {
		return []Finding{underivable(contractKey, err)}, TestPlanRecord{}, nil
	}
	fs := u.findings()
	if strict {
		fs = mergeFindings(append(fs, u.uiFindings()...))
	}
	if len(fs) > 0 {
		return fs, TestPlanRecord{}, nil
	}
	u.strict = true
	r, err := buildWitness(u)
	var noValue ErrNoCanonicalValue
	if errors.As(err, &noValue) {
		return []Finding{platformFinding(VALUE, CodeValuePlatform, HoleLocus{Hole: noValue.Hole}, noValue.Error(), PlatformGap{Capability: "witness-value"})}, TestPlanRecord{}, nil
	}
	if err != nil && !strict {
		return nil, TestPlanRecord{}, nil // a predicted read is not yet callable: the contract record admits it
	}
	return nil, r, err
}

// unsat judges one contract's obligations.
type unsat struct {
	s      subject
	key    string
	h      HarnessCapabilities
	obs    []Obligation
	steps  map[StepRef]string // every projected step's op
	strict bool
}

func newUnsat(p methodcheck.Project, contractKey string, strict bool) (unsat, error) {
	s, err := newSubject(p, contractKey)
	if err != nil {
		return unsat{}, err
	}
	obs, err := Obligations(p, contractKey)
	if err != nil {
		return unsat{}, err
	}
	u := unsat{s: s, key: contractKey, h: DefaultCapabilities(p), obs: obs, steps: map[StepRef]string{}, strict: strict}
	for _, sn := range s.scenarios {
		for _, st := range sn.Stimuli {
			u.steps[StepRef{Scenario: sn.ID, Seq: st.Seq}] = st.Input.Op
		}
	}
	return u, nil
}

// findings is the contract's design findings, in Obligations order, then the unresolved steps, the
// actorless stimuli, a surface with no writer and the schemas that admit no value.
func (u unsat) findings() []Finding {
	var fs []Finding
	preDefs := map[string]bool{}
	for _, o := range u.obs {
		if pre, ok := o.(Precondition); ok {
			if preDefs[pre.Def] {
				continue // one finding per (contract, Def): the first step that takes it locates it
			}
			if f, ok := u.preFinding(pre); ok {
				preDefs[pre.Def] = true
				fs = append(fs, f)
			}
			continue
		}
		fs = append(fs, u.obligationFindings(o)...)
	}
	fs = append(fs, u.unresolvedFindings()...)
	fs = append(fs, runAsFindings(u.s.p, u.s.in, u.s.scenarios)...)
	fs = append(fs, u.noWriterFindings()...)
	fs = append(fs, valueFindings(u.key, u.s.contract)...)
	return mergeFindings(fs)
}

// obligationFindings is o's findings (a Precondition is preFinding's). One exhaustive switch: a new
// Obligation variant must say.
func (u unsat) obligationFindings(o Obligation) []Finding {
	switch o := o.(type) {
	case ObserveEffect:
		if len(u.usableProbes(o)) > 0 {
			return nil
		}
		op := u.steps[o.At]
		return []Finding{u.contractFinding(OBSE, CodeObsNoReader, op,
			"no non-blocking read on the surface whose outcome can be stated observes the effect of "+op,
			AddReadOp{Over: u.stateOver(op)})}
	case ObserveReply:
		return u.replyFindings(o)
	case Precondition:
		return nil
	case RunAs:
		if u.discharged(o) {
			return nil
		}
		return []Finding{platformFinding(RUNASE, CodeRunAsPlatform, ContractLocus{Contract: u.key},
			"the harness cannot give a principal for actor "+o.Actor, PlatformGap{Capability: "principal"})}
	case Kill:
		return u.killFindings(o)
	case Separate:
		return u.separateFindings(o)
	}
	return nil
}

// contractFinding is a finding owned by this contract's detailed design, at op, with one AmendContract per
// change (in order). An OBS-E no-reader finding also offers to make each blocking read of the surface
// non-blocking, in Surface order.
func (u unsat) contractFinding(fam Family, code, op, message string, changes ...ContractChange) Finding {
	rs := make([]AmendContract, 0, len(changes))
	for _, c := range changes {
		rs = append(rs, AmendContract{Contract: u.key, Op: op, Change: c})
	}
	if code == CodeObsNoReader {
		rs = append(rs, u.markNonBlocking()...)
	}
	return contractFinding(fam, code, ContractLocus{Contract: u.key, Op: op}, DetailedDesign{Component: u.key}, message, rs[0], rs[1:]...)
}

// markNonBlocking is one MarkNonBlocking per declared blocking read of the surface.
func (u unsat) markNonBlocking() []AmendContract {
	var out []AmendContract
	for _, so := range u.s.surface {
		if r, ok := so.Access.(Reads); ok && r.Blocking && so.Declared {
			if key, ok := contractKeyDeclaring(u.s.p, so.Component, so.Op); ok {
				out = append(out, AmendContract{Contract: key, Op: so.Op, Change: MarkNonBlocking{}})
			}
		}
	}
	return out
}

// contractKeyDeclaring is the key of the contract (of the component's, in key order) that declares op.
func contractKeyDeclaring(p methodcheck.Project, component, op string) (string, bool) {
	want := scenario.Normalize(component)
	for _, k := range sortedContractKeys(p) {
		sc := p.ServiceContracts[k]
		target := sc.Component
		if target == "" {
			target = k
		}
		if scenario.Normalize(k) != want && scenario.Normalize(target) != want {
			continue
		}
		if _, ok := contractOp(sc, op); ok {
			return k, true
		}
	}
	return "", false
}

func sortedContractKeys(p methodcheck.Project) []string {
	keys := make([]string, 0, len(p.ServiceContracts))
	for k := range p.ServiceContracts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// stateOver is the state op touches, named for a remedy: the first Def its result reaches that is not an
// id, else the first its parameters reach, else the contract's interface name (its key when unnamed).
func (u unsat) stateOver(op string) string {
	return stateOf(u.key, u.s.contract, op)
}

func stateOf(key string, sc methodcheck.ServiceContract, op string) string {
	o, _ := contractOp(sc, op)
	schemas := []json.RawMessage{o.Result}
	for _, prm := range o.Params {
		schemas = append(schemas, prm.Schema)
	}
	for _, raw := range schemas {
		if isAbsent(raw) {
			continue
		}
		for _, d := range methodcheck.DefsReached(raw, sc.Defs) {
			if !isIDSchema(sc.Defs[d]) {
				return d
			}
		}
	}
	if sc.Interface.Name != "" {
		return sc.Interface.Name
	}
	return key
}

func (u unsat) discharged(o Obligation) bool { return len(Discharges(u.s.p, u.key, o, u.h)) > 0 }

// usableProbes is the effect's probes whose outcome can be stated, in Discharges order; at a contract
// record (not strict), then every drawn, uncontracted non-blocking read of the surface (a read to come).
func (u unsat) usableProbes(o ObserveEffect) []ProbeVia {
	var out []ProbeVia
	for _, d := range Discharges(u.s.p, u.key, o, u.h) {
		pv, ok := d.(ProbeVia)
		if !ok {
			continue
		}
		if sc, op, ok := declaredContractOp(u.s.p, pv.Component, pv.Op); ok && outcomeStatable(sc, op, true) {
			out = append(out, pv)
		}
	}
	if u.strict {
		return out
	}
	return append(out, u.drawnReads()...)
}

// drawnReads is every drawn, uncontracted non-blocking read of the surface, in Surface order.
func (u unsat) drawnReads() []ProbeVia {
	var out []ProbeVia
	for _, so := range u.s.surface {
		if r, ok := so.Access.(Reads); ok && !r.Blocking && !so.Declared {
			out = append(out, ProbeVia{Component: so.Component, Op: so.Op})
		}
	}
	return out
}

// replyFindings: a machine reply IS the response, so its op's outcome must be statable without Succeeds.
// A browser reply is judged at UI-design record (uiFindings).
func (u unsat) replyFindings(o ObserveReply) []Finding {
	if o.Surface != Machine {
		return nil
	}
	name := u.steps[o.At]
	op, ok := contractOp(u.s.contract, name)
	if !ok || outcomeStatable(u.s.contract, op, false) {
		return nil
	}
	return []Finding{u.contractFinding(OBSE, CodeObsReplyUnstated, name, name+" carries a reply but has neither an error nor a result that can state it", WidenResult{})}
}

// uiFindings: on a browser surface, every reply needs the surface's UI-design entry route (UIObserve).
func (u unsat) uiFindings() []Finding {
	var fs []Finding
	for _, o := range u.obs {
		r, ok := o.(ObserveReply)
		if !ok || r.Surface != Browser || u.discharged(r) {
			continue
		}
		op := u.steps[r.At]
		fs = append(fs, u.contractFinding(OBSE, CodeObsNoUIEntry, op,
			"the browser surface "+u.key+" has no UI-design entry route, so the replies of "+op+" cannot be observed", AddEntryRoute{}))
	}
	return mergeFindings(fs)
}

// preFinding: a step Precondition needs a satisfiable mint option (mintSatisfiable). A nested one is
// judged through its step's.
func (u unsat) preFinding(o Precondition) (Finding, bool) {
	if o.Nested != nil {
		return Finding{}, false
	}
	d := Def(o.Def)
	ok, cycles := u.s.mintSatisfiable(d, []Def{d})
	if ok {
		return Finding{}, false
	}
	op := u.steps[o.At]
	code, why := CodePreNoMint, "no declared write on the surface mints "+o.Def+", which "+op+" takes as "+o.Param
	if len(u.s.mintOptions(d)) > 0 {
		code, why = CodePreCycle, "every mint option of "+o.Def+" is cyclic or needs an id no option mints"
		var msgs []string
		for _, c := range cycles {
			if m := c.Error(); !slices.Contains(msgs, m) {
				msgs = append(msgs, m)
			}
		}
		if len(msgs) > 0 {
			why += ": " + strings.Join(msgs, "; ")
		}
	}
	return u.contractFinding(PREE, code, op, why, AddMintOp{Def: o.Def}), true
}

// mintSatisfiable: some mint option of d (Surface order) is satisfiable under the Defs being minted
// (stack, d last). When none is, the cycles met on the way.
func (s subject) mintSatisfiable(d Def, stack []Def) (bool, []ErrMintCycle) {
	var cycles []ErrMintCycle
	for _, via := range s.mintOptions(d) {
		ok, c := s.optionSatisfiable(via, stack)
		if ok {
			return true, nil
		}
		cycles = append(cycles, c...)
	}
	return false, cycles
}

// optionSatisfiable: the mint call via takes no id already being minted on stack (no cycle on its
// branch), and every id it takes is itself satisfiably minted.
func (s subject) optionSatisfiable(via OpRef, stack []Def) (bool, []ErrMintCycle) {
	sc, op, ok := declaredContractOp(s.p, via.Component, via.Op)
	if !ok {
		return false, nil
	}
	for _, prm := range op.Params {
		e, isID := s.idParam(sc, prm)
		if !isID {
			continue
		}
		if i := slices.Index(stack, e); i >= 0 {
			return false, []ErrMintCycle{{Defs: append(slices.Clone(stack[i:]), e)}}
		}
		if ok, c := s.mintSatisfiable(e, append(slices.Clone(stack), e)); !ok {
			return false, c
		}
	}
	return true, nil
}

// noWriterFindings: a stateful surface (the component's drawn chains reach a Resource) whose scenarios
// assert reads of the contract, with no write anywhere on the surface (declared or drawn), can only ever
// be read empty. One finding, at the first such read.
func (u unsat) noWriterFindings() []Finding {
	if u.s.isKind("engine") || !u.s.stateful() {
		return nil
	}
	if slices.ContainsFunc(u.s.surface, func(so SurfaceOp) bool { _, w := so.Access.(Writes); return w }) {
		return nil
	}
	for _, sn := range u.s.scenarios {
		for _, st := range sn.Stimuli {
			if op, ok := contractOp(u.s.contract, st.Input.Op); ok && op.ReadOnly {
				return []Finding{u.contractFinding(PREE, CodePreNoWriter, op.Name,
					"the scenarios assert "+op.Name+", but nothing on the surface of "+u.key+" writes the state it reads", AddWriterOp{Over: u.stateOver(op.Name)})}
			}
		}
	}
	return nil
}

// stateful: the component's drawn call chains reach a Resource.
func (s subject) stateful() bool {
	sys, committed, err := s.p.System()
	if err != nil || !committed {
		return false
	}
	c, found := findComponent(sys, s.component)
	return found && len(newChains(sys).resourcesFrom(c.ID)) > 0
}

// killFindings: every step on the op can state its outcome, and some assertion kills it. An undeclared op
// is reported per drawn call (unresolvedFindings).
func (u unsat) killFindings(o Kill) []Finding {
	op, ok := contractOp(u.s.contract, o.Op)
	if !ok {
		return nil
	}
	changes := []ContractChange{WidenResult{}}
	if !op.ReadOnly && !u.s.isKind("engine") && !u.s.isKind("client") {
		changes = append(changes, AddReadOp{Over: u.stateOver(o.Op)})
	}
	if !outcomeStatable(u.s.contract, op, true) {
		return []Finding{u.contractFinding(DISCE, CodeDiscNoOutcome, o.Op, o.Op+" cannot state its outcome: no error, and its result admits no non-empty value", changes...)}
	}
	if u.killable(op) {
		return nil
	}
	return []Finding{u.contractFinding(DISCE, CodeDiscNoKill, o.Op, o.Op+" admits no kill: no error, no result the null decidably fails, no effect probe and no observable reply", changes...)}
}

// killable: some assertion on op can fail under its null (SPEC §5.11): an error (k1), a Returns the null
// decidably fails (k2, resultKills), or a step on op with an effect probe (k3) or an observable browser
// reply (k4).
func (u unsat) killable(op methodcheck.ContractOperation) bool {
	if op.Error || resultKills(u.s.contract, op) {
		return true
	}
	return slices.ContainsFunc(u.obs, func(o Obligation) bool {
		at, ok := u.observedAt(o)
		return ok && u.steps[at] == op.Name
	})
}

// observedAt is the step an obligation observes when the harness can observe it: an ObserveEffect with a
// usable probe, or a browser ObserveReply with UIObserve (at a contract record, the UI design is to come).
func (u unsat) observedAt(o Obligation) (StepRef, bool) {
	switch o := o.(type) {
	case ObserveEffect:
		return o.At, len(u.usableProbes(o)) > 0
	case ObserveReply:
		return o.At, u.browserObserved(o)
	case Precondition, RunAs, Kill, Separate:
	}
	return StepRef{}, false
}

// browserObserved: a browser reply's UI observation can be made (strict), or will be (a contract record).
func (u unsat) browserObserved(o ObserveReply) bool {
	return o.Surface == Browser && (!u.strict || u.discharged(o))
}

// separateFindings: some step of A or B at or after From has an assertion able to differ between them. A
// pair with an unresolved step there is reported by that step alone (unresolvedFindings).
func (u unsat) separateFindings(sp Separate) []Finding {
	var steps []StepRef
	for at := range u.steps {
		if (at.Scenario == sp.A || at.Scenario == sp.B) && at.Seq >= sp.From {
			steps = append(steps, at)
		}
	}
	if slices.ContainsFunc(steps, func(at StepRef) bool { _, ok := contractOp(u.s.contract, u.steps[at]); return !ok }) {
		return nil
	}
	if slices.ContainsFunc(steps, func(at StepRef) bool { return u.canDiffer(at, u.steps[at]) }) {
		return nil
	}
	op := u.steps[StepRef{Scenario: sp.A, Seq: sp.From}]
	return []Finding{u.contractFinding(DISCE, CodeDiscSeparate, op, fmt.Sprintf(
		"%s and %s cannot assert differently at or after step %d (%s): no error, no result admitting two values, no varying probe and no observable reply",
		sp.A, sp.B, sp.From, op), WidenResult{})}
}

// canDiffer: step at (on op) has an assertion able to differ between two scenarios: an error (the later
// variant fails with its own code), a result admitting two values, an effect with two usable probes (the
// later variant picks another) or one whose own outcome can differ, or an observable browser reply (its
// text varies).
func (u unsat) canDiffer(at StepRef, op string) bool {
	if o, ok := contractOp(u.s.contract, op); ok && (o.Error || resultVaries(u.s.contract, o)) {
		return true
	}
	return slices.ContainsFunc(u.obs, func(o Obligation) bool {
		switch o := o.(type) {
		case ObserveEffect:
			return o.At == at && u.probesCanDiffer(o)
		case ObserveReply:
			return o.At == at && u.browserObserved(o)
		case Precondition, RunAs, Kill, Separate:
		}
		return false
	})
}

// probesCanDiffer: two usable probes, or one whose outcome can differ (a read to come can be designed to).
func (u unsat) probesCanDiffer(o ObserveEffect) bool {
	probes := u.usableProbes(o)
	return len(probes) >= 2 || slices.ContainsFunc(probes, func(pv ProbeVia) bool {
		sc, op, declared := declaredContractOp(u.s.p, pv.Component, pv.Op)
		return !declared || op.Error || resultVaries(sc, op)
	})
}

// unresolvedFindings is one finding per drawn call into the contract whose label names no operation the
// contract declares: its expect accepts nothing, so nothing about the step can be asserted. The
// architecture owns the label.
func (u unsat) unresolvedFindings() []Finding {
	var out []Finding
	for _, sn := range u.s.scenarios {
		for _, st := range sn.Stimuli {
			if _, ok := contractOp(u.s.contract, st.Input.Op); ok {
				continue
			}
			at := ViewLocus{UseCase: sn.UseCase, Node: st.Node}
			out = append(out, viewFinding(DISCE, CodeUnresolvedOp, at, fmt.Sprintf(
				"the call %q into %s names no operation its contract declares (op %q): nothing about the step can be asserted",
				st.Input.Call, u.key, st.Input.Op), AmendView{UseCase: at.UseCase, Node: at.Node, Change: Relabel{Call: st.Input.Call}}))
		}
	}
	return out
}

// mergeFindings keeps one finding per (family, code, locus), in first-seen order, its remedies the union
// in first-seen order.
func mergeFindings(fs []Finding) []Finding {
	type key struct {
		fam  Family
		code string
		at   Locus
	}
	var out []Finding
	index := map[key]int{}
	for _, f := range fs {
		k := key{f.Family, f.Code, f.at}
		i, seen := index[k]
		if !seen {
			index[k] = len(out)
			f.remedies = slices.Clone(f.remedies)
			out = append(out, f)
			continue
		}
		for _, r := range f.remedies {
			if !slices.ContainsFunc(out[i].remedies, func(x Remedy) bool { return reflect.DeepEqual(x, r) }) {
				out[i].remedies = append(out[i].remedies, r)
			}
		}
	}
	return out
}

// ---- the outcome rules, shared by Unsatisfiable and the witness ----

// canonicalResult is the canonical value of op's result (witnessValue over the inlined result) at
// variant v, encoded. A value the generator cannot make is an ErrNoCanonicalValue.
func canonicalResult(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, seed string, v int) (json.RawMessage, error) {
	schema, err := inlineDecoded(sc.Defs, op.Result)
	if err != nil {
		return nil, err
	}
	val, err := witnessValue(schema, seed, v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(val)
}

// returnsKills is k2 for one value: the null's result (methodcheck.ZeroResult) is decidable and does not
// satisfy the non-empty Returns value val. The one predicate the Kill ∃ and the witness's expect share.
func returnsKills(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, val json.RawMessage) bool {
	if methodcheck.EmptyValue(val) {
		return false
	}
	zero, ok := methodcheck.ZeroResult(op.Result, sc.Defs)
	if !ok {
		return false
	}
	var want any
	if json.Unmarshal(val, &want) != nil {
		return false
	}
	return !methodcheck.ZeroSatisfies(want, zero)
}

// resultKills: the op's result admits a value the null decidably fails. The candidate is the canonical
// value at variant 0, which the generator makes as far from the zero as the schema allows (every member,
// non-zero scalars, the first non-zero enum member). A value the platform cannot spell (a platform gap,
// reported by the witness) is judged by the design: such a scalar still differs from the zero.
func resultKills(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) bool {
	if !hasResult(op) {
		return false
	}
	val, err := canonicalResult(sc, op, "w", 0)
	var noValue ErrNoCanonicalValue
	if errors.As(err, &noValue) {
		return true
	}
	return err == nil && returnsKills(sc, op, val)
}

// returnsStatable: the op's result admits a non-empty Returns value (an object with no members admits
// only {}, which asserts nothing).
func returnsStatable(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) bool {
	if !hasResult(op) {
		return false
	}
	val, err := canonicalResult(sc, op, "w", 0)
	var noValue ErrNoCanonicalValue
	return errors.As(err, &noValue) || (err == nil && !methodcheck.EmptyValue(val))
}

// outcomeStatable: a call's expect can be filled: Fails (an error), a non-empty Returns, or Succeeds (no
// result, where allowed).
func outcomeStatable(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, allowSucceeds bool) bool {
	return op.Error || returnsStatable(sc, op) || (!hasResult(op) && allowSucceeds)
}

// resultVaries: the op's result admits two different canonical values (admitsTwo).
func resultVaries(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) bool {
	if !hasResult(op) {
		return false
	}
	v, err := inlineDecoded(sc.Defs, op.Result)
	return err == nil && admitsTwo(v)
}

// admitsTwo: the canonical values of a schema (inlined) at variants 0 and 1 differ (witnessValue), so a
// Separate pair can assert differently on it. It is an ∃ over what the generator varies: the const pins
// one value; an enum needs two members; a choice varies when it has two branches (the variant picks the
// branch) or its one branch does; then by type (witnessType): a scalar varies, null does not, an array
// when its items do or a second length is allowed, and an object when a member (or a map's value) does.
func admitsTwo(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return v == true // the schema true admits anything; false admits nothing
	}
	if _, pinned := m["const"]; pinned {
		return false
	}
	if e, ok := enumMembers(m); ok {
		return len(e) >= 2
	}
	if bs := branches(m); len(bs) > 0 {
		return len(bs) >= 2 || admitsTwo(bs[0])
	}
	switch witnessType(m) {
	case "null":
		return false
	case "object":
		return objectAdmitsTwo(m)
	case "array":
		return arrayAdmitsTwo(m)
	}
	return true // string, integer, number, boolean, untyped
}

// objectAdmitsTwo: a member (or, for a map, its value) admits two values.
func objectAdmitsTwo(m map[string]any) bool {
	props, _ := m["properties"].(map[string]any)
	if ap, isMap := m["additionalProperties"].(map[string]any); isMap && len(props) == 0 {
		return admitsTwo(ap)
	}
	for _, p := range props {
		if admitsTwo(p) {
			return true
		}
	}
	return false
}

// arrayAdmitsTwo: the items vary, or a second length is allowed.
func arrayAdmitsTwo(m map[string]any) bool {
	items, ok := m["items"]
	if !ok || admitsTwo(items) {
		return true
	}
	lo, hi, bounded := arrayLengths(m)
	return !bounded || hi > lo
}

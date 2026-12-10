package testplan

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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
	CodeObsNoReader        = "OBS-E/no-reader"        // a write no non-blocking read observes
	CodeObsReplyUnstated   = "OBS-E/reply-unstated"   // a machine reply with neither a result nor an error
	CodeObsNoUIEntry       = "OBS-E/no-ui-entry"      // a browser reply with no UI-design entry route
	CodePreNoMint          = "PRE-E/no-mint"          // a Precondition with no mint option
	CodePreCycle           = "PRE-E/cycle"            // every mint option of a Precondition is cyclic
	CodePreNoWriter        = "PRE-E/no-writer"        // a stateful surface whose asserted reads have no writer
	CodeRunAsNoActor       = "RUNAS-E/no-actor"       // an actor-originated stimulus with no actor
	CodeRunAsPlatform      = "RUNAS-E/platform"       // the harness cannot give a principal
	CodeRunAsBrowserActors = "RUNAS-E/browser-actors" // an acceptance variant whose browser steps two actors make
	CodeDiscNoOutcome      = "DISC-E/no-outcome"      // an op whose outcome cannot be stated
	CodeDiscNoKill         = "DISC-E/no-kill"         // an op no assertion can kill
	CodeDiscSeparate       = "DISC-E/separate"        // a Separate pair that cannot assert differently
	CodeUnresolvedOp       = "DISC-E/unresolved-op"   // a drawn call naming an op the contract does not declare
	CodeProseLabel         = "DISC-E/prose-label"     // a drawn call whose label names no op at all
	CodeUnderivable        = "DISC-E/underivable"     // the obligations cannot be derived at all
	CodeValueAdmitsNone    = "VALUE/admits-none"      // a schema of the contract admits no value
	CodeValuePlatform      = "VALUE/platform"         // a value the witness generator cannot spell
	CodeValueSchemaInvalid = "VALUE/schema-invalid"   // a schema of the contract that cannot be read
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
//     PRE-E on a stateful component whose stimulated reads have no drawn writer (Architecture, DrawWriter);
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
	return NewAnalysis(p).Unsatisfiable(scope)
}

// unsatisfiable is Unsatisfiable over a design.
func unsatisfiable(p design, scope Scope) []Finding {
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
func analyze(p design, contractKey string, strict bool) ([]Finding, TestPlanRecord, error) {
	u, err := newUnsat(p, contractKey, strict)
	if err != nil {
		return []Finding{underivable(contractKey, err)}, TestPlanRecord{}, nil
	}
	fs := u.findings()
	if strict {
		fs = Merge(append(fs, u.uiFindings()...))
	}
	if len(fs) > 0 {
		return fs, TestPlanRecord{}, nil
	}
	if !strict && u.predicted() {
		return nil, TestPlanRecord{}, nil // what the plan needs is still to come: the contract record admits it
	}
	u.strict = true
	r, err := buildWitness(u)
	var noValue ErrNoCanonicalValue
	if errors.As(err, &noValue) {
		return []Finding{platformFinding(VALUE, CodeValuePlatform, HoleLocus{Hole: noValue.Hole}, noValue.Error(), PlatformGap{Capability: "witness-value"})}, TestPlanRecord{}, nil
	}
	// A call with no principal to run as is never underivable: an actorless chain an act or a Client opened
	// is RUNAS-E at its opener (findings, above); one a timer or an event opened needs the harness to give a
	// principal of its own.
	var noPrincipal ErrNoPrincipal
	if errors.As(err, &noPrincipal) {
		return []Finding{platformFinding(RUNASE, CodeRunAsPlatform, HoleLocus(noPrincipal), noPrincipal.Error(), PlatformGap{Capability: "principal"})}, TestPlanRecord{}, nil
	}
	if err != nil && !strict {
		return []Finding{underivable(contractKey, err)}, TestPlanRecord{}, nil
	}
	return nil, r, err
}

// predicted: the contract record admits the plan only by prediction, so no witness can be built yet: an
// effect whose only usable probes are drawn reads not yet declared, or a browser reply with no UI-design
// entry route (UIDesignScope judges it), or a step whose prose label names no op (ArchitectureScope
// judges it).
func (u unsat) predicted() bool {
	for _, op := range u.steps {
		if _, ok := contractOp(u.s.contract, op); !ok {
			return true
		}
	}
	return slices.ContainsFunc(u.obs, func(o Obligation) bool {
		switch o := o.(type) {
		case ObserveEffect:
			return len(u.declaredProbes(o)) == 0 && len(u.drawnReads()) > 0
		case ObserveReply:
			return o.Surface == Browser && !u.discharged(o)
		case Precondition, RunAs, Kill, Separate:
		}
		return false
	})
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

func newUnsat(p design, contractKey string, strict bool) (unsat, error) {
	s, err := newSubject(p, contractKey)
	if err != nil {
		return unsat{}, err
	}
	obs, err := obligations(p, contractKey)
	if err != nil {
		return unsat{}, err
	}
	u := unsat{s: s, key: contractKey, h: p.capabilities(), obs: obs, steps: map[StepRef]string{}, strict: strict}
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
	runAs, actorlessOps := u.runAsFindings()
	for _, o := range u.obs {
		if pre, ok := o.(Precondition); ok {
			fs = append(fs, u.preOnce(pre, preDefs)...)
			continue
		}
		if k, ok := o.(Kill); ok && actorlessOps[k.Op] {
			continue // run as nobody, its replies are observed by no one: RUNAS-E's, judged once it has an actor
		}
		fs = append(fs, u.obligationFindings(o)...)
	}
	fs = append(fs, u.readAsWriteFindings()...)
	fs = append(fs, u.unresolvedFindings()...)
	fs = append(fs, runAs...)
	fs = append(fs, u.noWriterFindings()...)
	fs = append(fs, valueFindings(u.key, u.s.contract)...)
	return Merge(fs)
}

// runAsFindings is the contract's RUNAS-E (runAsFindings over the full derived scenarios) and the ops whose
// Kill waits for it: an op every stimulus of which (in the contract's scenarios) is one it reports. A Kill
// is one obligation per op, so an op that also has a stimulus with an actor is judged now, on what that
// stimulus can observe (a kill only its actorless stimuli could give is then reported as DISC-E: the bound
// of judging per op).
func (u unsat) runAsFindings() ([]Finding, map[string]bool) {
	if !authorizes(u.s.kind) {
		return nil, nil
	}
	sys, _, err := u.s.p.System()
	_, r, derr := u.s.p.derived()
	if err != nil || derr != nil {
		return nil, nil // newSubject derived these already: unreachable
	}
	ops := map[string]bool{}
	for _, h := range actorless(sys, r.Scenarios, u.key) {
		ops[h.st.Input.Op] = true
	}
	for op := range actorBearingOps(u.s.scenarios) {
		delete(ops, op) // an actor-bearing stimulus on it: its Kill is judged now
	}
	return runAsFindings(u.s.p, sys, u.s.in, r.Scenarios, u.key, true), ops
}

// actorBearingOps is the ops of the stimuli of scns that resolve an actor (originators).
func actorBearingOps(scns []scenario.Scenario) map[string]bool {
	out := map[string]bool{}
	for _, sn := range scns {
		for _, st := range sn.Stimuli {
			if len(originators(st)) > 0 {
				out[st.Input.Op] = true
			}
		}
	}
	return out
}

// obligationFindings is o's findings (a Precondition is preFinding's). One exhaustive switch: a new
// Obligation variant must say.
func (u unsat) obligationFindings(o Obligation) []Finding {
	switch o := o.(type) {
	case ObserveEffect:
		if len(u.usableProbes(o)) > 0 {
			return nil
		}
		return u.noReaderFinding(u.steps[o.At])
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

// noReaderFinding is OBS-E no-reader on op. A Manager op its drawn chain determines a read is remedied by
// MarkReadOnly alone; a leaf op that may be a read (a structural guess) offers MarkReadOnly first and keeps
// the reader remedies (AddReadOp, then MarkNonBlocking per blocking read of the surface).
func (u unsat) noReaderFinding(op string) []Finding {
	const why = "no non-blocking read on the surface whose outcome can be stated observes the effect of "
	read, certain := u.readDeclaredAsWrite(op)
	if read && certain {
		return []Finding{u.contractFinding(OBSE, CodeObsNoReader, op, why+op+", which reads by its drawn call chain: it is declared a write", MarkReadOnly{Op: op})}
	}
	rs := append(u.amend(op, AddReadOp{Over: u.stateOver(op)}), u.markNonBlocking()...)
	msg := why + op
	if read {
		rs = append(u.amend(op, MarkReadOnly{Op: op}), rs...)
		msg += ", which may be a read declared as a write (its component holds no state)"
	} else if u.markingKeepsTheDesign(op) {
		// The stateful-component guess is a guess: when op holds no state, MarkReadOnly is the honest cure,
		// so it is offered beside the reader; the designer picks.
		rs = append(rs, u.amend(op, MarkReadOnly{Op: op})...)
		msg += "; if it changes no state, mark it readOnly"
	} else {
		msg += u.markingCostText(op)
	}
	return u.ownedFindings(OBSE, CodeObsNoReader, op, msg, rs)
}

// markingKeepsTheDesign: marking op readOnly takes nothing else away: it mints nothing (a read mints no
// id, so a Precondition on it would lose its mint: PRE-E) and the contract keeps another write (else the
// state op's reads assert has no writer: PRE-E).
func (u unsat) markingKeepsTheDesign(op string) bool {
	o, ok := contractOp(u.s.contract, op)
	if !ok || len(mintedBy(u.s.contract, o)) > 0 {
		return false
	}
	return slices.ContainsFunc(u.s.contract.Interface.Operations, func(x methodcheck.ContractOperation) bool {
		return x.Name != op && isWrites(declaredAccess(x))
	})
}

// markingCostText says, where MarkReadOnly is not offered (markingKeepsTheDesign false), that marking op
// readOnly is still possible when it changes no state, and what that then needs: a mint for the ids it
// mints, a writer for the state its reads assert.
func (u unsat) markingCostText(op string) string {
	o, ok := contractOp(u.s.contract, op)
	if !ok {
		return ""
	}
	var needs []string
	if ids := mintedTexts(u.s.contract, o); len(ids) > 0 {
		needs = append(needs, "the ids it mints ("+strings.Join(ids, ", ")+") then need another op that mints them")
	}
	if !slices.ContainsFunc(u.s.contract.Interface.Operations, func(x methodcheck.ContractOperation) bool {
		return x.Name != op && isWrites(declaredAccess(x))
	}) {
		needs = append(needs, "the state its reads assert then needs another writer")
	}
	if len(needs) == 0 {
		return ""
	}
	return "; if it changes no state it can be marked readOnly, but " + strings.Join(needs, ", and ")
}

// readAsWriteFindings is OBS-E no-reader, remedied by MarkReadOnly alone, for each stimulated op declared
// a write whose drawn call chain determines a read. Since an effect is owed per path (observesEffect), no
// ObserveEffect obligation reaches such an op, so the declaration is judged here directly (Merge drops
// the copy an ObserveEffect of a path the chain does not decide also raises).
func (u unsat) readAsWriteFindings() []Finding {
	var out []Finding
	seen := map[string]bool{}
	for _, at := range slices.SortedFunc(maps.Keys(u.steps), func(a, b StepRef) int {
		return cmp.Or(cmp.Compare(a.Scenario, b.Scenario), cmp.Compare(a.Seq, b.Seq))
	}) {
		op := u.steps[at]
		if seen[op] {
			continue
		}
		seen[op] = true
		if len(u.usableProbes(ObserveEffect{At: at})) > 0 {
			continue // as before per-path OBS: a stated read on the surface leaves the declaration be
		}
		if read, certain := u.readDeclaredAsWrite(op); read && certain {
			out = append(out, u.noReaderFinding(op)...)
		}
	}
	return out
}

// contractFinding is a finding at op with the one AmendContract of change, owned by the detailed design of
// the contract that remedy amends (ownedFindings).
func (u unsat) contractFinding(fam Family, code, op, message string, change ContractChange) Finding {
	return u.ownedFindings(fam, code, op, message, u.amend(op, change))[0]
}

// ownedFindings is the finding at op with remedies rs (at least one), owned by this contract's detailed design.
// The remedies amend redirected to the Manager op a machine Client's op mirrors (redirected) are that
// Manager contract's to make, so its detailed design owns them: when every remedy was redirected the one
// finding is the Manager's; when only some were, it splits in two, this contract's own remedies and the
// Manager's, each owned by its contract and both at op.
func (u unsat) ownedFindings(fam Family, code, op, message string, rs []AmendContract) []Finding {
	at := ContractLocus{Contract: u.key, Op: op}
	var own, moved []AmendContract
	for _, r := range rs {
		if u.redirected(op, r) {
			moved = append(moved, r)
		} else {
			own = append(own, r)
		}
	}
	var out []Finding
	if len(own) > 0 {
		out = append(out, contractFinding(fam, code, at, DetailedDesign{Component: u.key}, message, own[0], own[1:]...))
	}
	if len(moved) > 0 {
		out = append(out, contractFinding(fam, code, at, DetailedDesign{Component: moved[0].Contract}, message, moved[0], moved[1:]...))
	}
	return out
}

// redirected: amend moved r, a change that declares an op, from this machine Client's op op to the Manager
// op it mirrors (fronted).
func (u unsat) redirected(op string, r AmendContract) bool {
	if _, adds := addedOp(r.Change); !adds || r.Contract == u.key {
		return false
	}
	m, ok := u.fronted(op)
	return ok && r.Contract == m.Contract && r.Op == m.Op
}

// amend is one AmendContract of op per change. A change that declares an op (addedOp) on a machine
// Client's contract amends the Manager op the Client's op mirrors instead (fronted): the app derives a
// machine Client's contract from the Manager ops the views reach through it, so an op declared on the
// Client alone mirrors no Manager op (CLIENT-MACHINE-MIRROR); declared on the Manager and drawn through the
// Client, the Client's mirror follows (requested, declareMirror). A change to the Client's own op stays its.
func (u unsat) amend(op string, changes ...ContractChange) []AmendContract {
	rs := make([]AmendContract, 0, len(changes))
	for _, c := range changes {
		r := AmendContract{Contract: u.key, Op: op, Change: c}
		if _, adds := addedOp(c); adds {
			if m, ok := u.fronted(op); ok {
				r.Contract, r.Op = m.Contract, m.Op
			}
		}
		rs = append(rs, r)
	}
	return rs
}

// fronted is the Manager op a machine Client's op op mirrors (scenario.ManagerOpsThrough: the Manager ops
// the views reach through the Client, by the name the Client exposes each under). False when this
// contract is no machine Client's, or op mirrors none.
func (u unsat) fronted(op string) (scenario.ManagerOp, bool) {
	c, ok := systemComponent(u.s.p, u.s.component)
	if !ok || !isMachineSurface(c) {
		return scenario.ManagerOp{}, false
	}
	through := scenario.ManagerOpsThrough(u.s.in, c.ID)
	for _, key := range slices.Sorted(maps.Keys(through)) {
		for _, m := range through[key] {
			if m.Name() == op {
				return m, true
			}
		}
	}
	return scenario.ManagerOp{}, false
}

// readDeclaredAsWrite: op is declared a write but is a read, and whether that is certain. Certain: a
// Manager's op whose drawn call chain determines a read (managerChains). A structural guess: a leaf's
// (Utility, ResourceAccess) op on a component that holds no state at all (its chains reach no Resource,
// its contract declares no read, and op touches no state Def). An op that mints an id (mintedBy) is never
// a read: a read only echoes what is stored, and flagging it readOnly would leave its id unminted (PRE-E).
func (u unsat) readDeclaredAsWrite(op string) (read, certain bool) {
	o, ok := contractOp(u.s.contract, op)
	if !ok || !isWrites(declaredAccess(o)) || len(mintedBy(u.s.contract, o)) > 0 {
		return false, false
	}
	if u.s.isKind("manager") {
		c, ok := systemComponent(u.s.p, u.s.component)
		if !ok {
			return false, false
		}
		a, src := u.s.p.managerChains().access(c, op)
		return src == SourceDrawn && !isWrites(a), true
	}
	return u.leafReadGuess(op), false
}

// leafReadGuess: op is a leaf's (Utility, ResourceAccess) on a component that holds no state at all.
func (u unsat) leafReadGuess(op string) bool {
	if !u.s.isKind("utility") && !u.s.isKind("resourceAccess") {
		return false
	}
	_, touches := stateDef(u.s.contract, op)
	return !touches && !u.s.stateful() && !slices.ContainsFunc(u.s.contract.Interface.Operations, func(x methodcheck.ContractOperation) bool { return !isWrites(declaredAccess(x)) })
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
func contractKeyDeclaring(p design, component, op string) (string, bool) {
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

func sortedContractKeys(p design) []string {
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
	if d, ok := stateDef(sc, op); ok {
		return d
	}
	if sc.Interface.Name != "" {
		return sc.Interface.Name
	}
	return key
}

// stateDef is the first Def op's result reaches that is not an id, else the first its parameters reach.
func stateDef(sc methodcheck.ServiceContract, op string) (string, bool) {
	o, _ := contractOp(sc, op)
	schemas := []json.RawMessage{o.Result}
	for _, prm := range o.Params {
		schemas = append(schemas, prm.Schema)
	}
	for _, raw := range schemas {
		if isAbsent(raw) {
			continue
		}
		for _, d := range defsReached(raw, sc.Defs) {
			if !isIDSchema(sc.Defs[d]) {
				return d, true
			}
		}
	}
	return "", false
}

func (u unsat) discharged(o Obligation) bool { return len(discharges(u.s.p, u.key, o, u.h)) > 0 }

// usableProbes is the effect's declared probes (declaredProbes); at a contract record (not strict), then
// every drawn, uncontracted non-blocking read of the surface (a read to come).
func (u unsat) usableProbes(o ObserveEffect) []ProbeVia {
	out := u.declaredProbes(o)
	if u.strict {
		return out
	}
	return append(out, u.drawnReads()...)
}

// declaredProbes is the effect's probes whose outcome can be stated and that can be called honestly (every
// minted id they take has a source: probeIDs), in Discharges order.
func (u unsat) declaredProbes(o ObserveEffect) []ProbeVia {
	var out []ProbeVia
	for _, d := range discharges(u.s.p, u.key, o, u.h) {
		pv, ok := d.(ProbeVia)
		if !ok {
			continue
		}
		if sc, op, ok := declaredContractOp(u.s.p, pv.Component, pv.Op); ok && outcomeStatable(sc, op, true) {
			if available, _ := u.probeIDs(o.At, pv); available && u.s.probeCanChange(o.At, pv) {
				out = append(out, pv)
			}
		}
	}
	return out
}

// drawnReads is every drawn, uncontracted non-blocking read of the surface, in Surface order. An
// undetermined drawn op (a Manager op its drawn chain does not decide) counts too: it may be the read,
// and an existential gate never fires on what the drawing does not decide.
func (u unsat) drawnReads() []ProbeVia {
	var out []ProbeVia
	for _, so := range u.s.surface {
		if so.Declared {
			continue
		}
		if r, ok := so.Access.(Reads); (ok && !r.Blocking) || so.Undetermined {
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
	return Merge(fs)
}

// preFinding: a step Precondition needs a satisfiable mint option (mintSatisfiable). A nested one is
// judged through its step's.
//
// One cause, one finding, whose remedy clears it: with no mint option at all, no-mint on the Def; with a
// cyclic chain, cycle on the Def (AddMintOp gives it an acyclic option); otherwise every option needs an
// id nothing mints, and the finding is no-mint on that innermost Def (cause is the Def it names, so a step
// Precondition on that Def is the same finding).
func (u unsat) preFinding(o Precondition) (f Finding, cause string, ok bool) {
	if o.Nested != nil {
		return Finding{}, "", false
	}
	d := Def(o.Def)
	sat, cycles := u.s.mintSatisfiable(d, []Def{d})
	if sat {
		return Finding{}, "", false
	}
	op := u.steps[o.At]
	if len(u.s.mintOptions(d)) == 0 {
		return u.contractFinding(PREE, CodePreNoMint, op, "no declared write on the surface mints "+o.Def+", which "+op+" takes as "+o.Param, AddMintOp{Def: o.Def}), o.Def, true
	}
	var msgs []string
	for _, c := range cycles {
		if m := c.Error(); !slices.Contains(msgs, m) {
			msgs = append(msgs, m)
		}
	}
	if len(msgs) > 0 {
		return u.contractFinding(PREE, CodePreCycle, op, "every mint option of "+o.Def+" is cyclic: "+strings.Join(msgs, "; "), AddMintOp{Def: o.Def}), o.Def, true
	}
	leaf, found := u.s.unmintedLeaf(d, []Def{d})
	if !found {
		leaf = d // unreachable: an unsatisfiable option with no cycle needs an unminted id
	}
	return u.contractFinding(PREE, CodePreNoMint, op, fmt.Sprintf(
		"every mint option of %s (which %s takes as %s) needs a %s, and no declared write on the surface mints %s", o.Def, op, o.Param, leaf, leaf),
		AddMintOp{Def: string(leaf)}), string(leaf), true
}

// preOnce is a step Precondition's finding, once per (contract, Def): the first step that takes a Def
// locates it, and a finding whose cause is a Def already reported is that Def's (seen).
func (u unsat) preOnce(pre Precondition, seen map[string]bool) []Finding {
	if seen[pre.Def] {
		return nil
	}
	f, cause, ok := u.preFinding(pre)
	if !ok {
		return nil
	}
	dup := seen[cause]
	seen[pre.Def], seen[cause] = true, true
	if dup {
		return nil
	}
	return []Finding{f}
}

// unmintedLeaf is the first id (depth first, in option order) that some mint option of d needs, off the
// stack, and that no option mints.
func (s subject) unmintedLeaf(d Def, stack []Def) (Def, bool) {
	for _, via := range s.mintOptions(d) {
		if leaf, ok := s.optionLeaf(via, stack); ok {
			return leaf, true
		}
	}
	return "", false
}

// optionLeaf is unmintedLeaf over the ids one mint option takes.
func (s subject) optionLeaf(via OpRef, stack []Def) (Def, bool) {
	sc, op, _ := declaredContractOp(s.p, via.Component, via.Op)
	for _, prm := range op.Params {
		e, isID := s.idParam(sc, prm)
		if !isID || slices.Contains(stack, e) {
			continue
		}
		if len(s.mintOptions(e)) == 0 {
			return e, true
		}
		if leaf, ok := s.unmintedLeaf(e, append(slices.Clone(stack), e)); ok {
			return leaf, true
		}
	}
	return "", false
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
			if op, ok := contractOp(u.s.contract, st.Input.Op); ok && !isWrites(declaredAccess(op)) {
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
	return found && len(s.p.chains().resourcesFrom(c.ID)) > 0
}

// killFindings: every step on the op can state its outcome, and some assertion kills it. An undeclared op
// is reported per drawn call (unresolvedFindings).
func (u unsat) killFindings(o Kill) []Finding {
	op, ok := contractOp(u.s.contract, o.Op)
	if !ok {
		return nil
	}
	if u.s.browser {
		return u.browserKillFindings(op)
	}
	changes := u.killChanges(op)
	if !u.stepOutcomesStatable(op) {
		return u.ownedFindings(DISCE, CodeDiscNoOutcome, o.Op, o.Op+" cannot state its outcome: "+u.noFailText(op)+", and its result admits no non-empty value", u.amend(o.Op, WidenResult{}))
	}
	if u.killable(op) {
		return nil
	}
	msg := o.Op + " admits no kill: " + u.noFailText(op) + ", no result the null decidably fails, no effect probe and no observable reply"
	if mintsWholeResult(u.s.contract, op) {
		msg = o.Op + " admits no kill: " + u.noFailText(op) + ", and its result is an id it mints (" + strings.Join(mintedTexts(u.s.contract, op), ", ") +
			"), which no expectation states; a probe keyed by that id kills it only by stating a value the step writes, and none can. " +
			"Add a read whose answer carries a value the step writes; or, when the read's answer already echoes a parameter under another name, " +
			"give the parameter and that answer member one $def; or, when the result only echoes an input, type that parameter with the result's $def so the result is no longer minted"
	}
	return u.ownedFindings(DISCE, CodeDiscNoKill, o.Op, msg, u.amend(o.Op, changes...))
}

// killChanges is the contract changes that can make op killable: a result the null decidably fails, and,
// for a write that is no Engine's or Client's, a read of its state (or, for a read declared as a write,
// its readOnly flag).
func (u unsat) killChanges(op methodcheck.ContractOperation) []ContractChange {
	changes := []ContractChange{WidenResult{}}
	if !isWrites(declaredAccess(op)) || u.s.isKind("engine") || u.s.isKind("client") {
		return changes
	}
	read, certain := u.readDeclaredAsWrite(op.Name)
	if read {
		changes = append(changes, MarkReadOnly{Op: op.Name})
	}
	if !read || !certain { // a leaf's read is a structural guess: the reader remedy stays
		changes = append(changes, AddReadOp{Over: u.stateOver(op.Name)})
	}
	return changes
}

// browserKillFindings is killFindings on a browser surface, whose step states no outcome of its own (its
// expect accepts nothing): the op is killed only by an observation past the gesture (k4) or an effect
// probe (k3), so an error or a result never makes it killable.
func (u unsat) browserKillFindings(op methodcheck.ContractOperation) []Finding {
	if u.observedKill(op) {
		return nil
	}
	return u.ownedFindings(DISCE, CodeDiscNoKill, op.Name, op.Name+" admits no kill: a browser step states no outcome of its own, and no reply's observation past the gesture and no effect probe observes it", u.amend(op.Name, AddEntryRoute{}))
}

// noFailText says why no Fails kills op: it declares no error, or none of its steps can honestly fail.
func (u unsat) noFailText(op methodcheck.ContractOperation) string {
	if !op.Error {
		return "no error"
	}
	return "it declares an error, but no step on it can honestly fail (no decision it can affect refuses there, no minted id it takes can be unknown, and no failNext the env offers lands on it)"
}

// stepOutcomesStatable: every step on op can state its outcome (outcomeStatable without the error), or,
// when it can only fail, fail honestly (failCauseAt): a Fails is never a success path's outcome.
func (u unsat) stepOutcomesStatable(op methodcheck.ContractOperation) bool {
	if returnsStatable(u.s.contract, op) || mintsWholeResult(u.s.contract, op) || !hasResult(op) {
		return true
	}
	for at, name := range u.steps {
		if c, _ := u.failCauseAt(at); name == op.Name && c == noFail {
			return false
		}
	}
	return op.Error
}

// killable: some assertion on op can fail under its null (SPEC §5.11): an honest failure (k1, failCauseAt), a Returns the null
// decidably fails (k2, resultKills), or a step on op with an effect probe (k3) or a browser reply whose
// UI design admits an observation past the gesture (k4, browserKills).
func (u unsat) killable(op methodcheck.ContractOperation) bool {
	return u.honestFailOn(op.Name) || resultKills(u.s.contract, op) || u.observedKill(op)
}

// observedKill: a step on op has an effect probe (k3) or a browser reply that can kill (k4).
func (u unsat) observedKill(op methodcheck.ContractOperation) bool {
	return slices.ContainsFunc(u.obs, func(o Obligation) bool {
		at, ok := u.observedAt(o)
		return ok && u.steps[at] == op.Name
	})
}

// observedAt is the step an obligation observes in a way that kills: an ObserveEffect with a usable probe
// that kills (probeKills: k3, or k3′ for a probe keyed by the step's own minted id), or a browser
// ObserveReply that can kill (browserKills).
func (u unsat) observedAt(o Obligation) (StepRef, bool) {
	switch o := o.(type) {
	case ObserveEffect:
		return o.At, slices.ContainsFunc(u.usableProbes(o), func(pv ProbeVia) bool { return u.probeKills(o.At, pv) })
	case ObserveReply:
		return o.At, u.browserKills(o)
	case Precondition, RunAs, Kill, Separate:
	}
	return StepRef{}, false
}

// browserObserved: a browser reply's UI observation can be made (strict), or will be (a contract record).
func (u unsat) browserObserved(o ObserveReply) bool {
	return o.Surface == Browser && (!u.strict || u.discharged(o))
}

// browserKills: a browser reply can kill its step (k4): its UI design admits a gesture and an observation
// that is not the gesture's own state (killGesture, the witness's choice too). Without the design (it is to
// come) a contract record predicts it can.
func (u unsat) browserKills(o ObserveReply) bool {
	if o.Surface != Browser {
		return false
	}
	if !u.discharged(o) {
		return !u.strict
	}
	_, _, ok := killGesture(surfaceDesigns(u.s.p, u.key), u.h.BrowserEntry[u.key])
	return ok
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
	variants := u.s.separateVariants(u.obs)
	if slices.ContainsFunc(steps, func(at StepRef) bool {
		a, b := variantAt(variants, sp.A, at.Seq), variantAt(variants, sp.B, at.Seq)
		return u.canDiffer(at, u.steps[at], a, b) || u.repliesCanDiffer(sp, at, a, b)
	}) {
		return nil
	}
	op := u.steps[StepRef{Scenario: sp.A, Seq: sp.From}]
	return []Finding{u.contractFinding(DISCE, CodeDiscSeparate, op, fmt.Sprintf(
		"%s and %s cannot assert in conflict at or after step %d (%s): no error, no result whose values for the pair conflict, no probe whose outcome can conflict and no final page that can",
		sp.A, sp.B, sp.From, op), WidenResult{})}
}

// canDiffer: step at (on op) has an assertion able to conflict between the pair's two scenarios, which the
// witness generates as variants a and b (separateVariants), under the plan's own conflict rules
// (separated): the op's outcomes conflict (outcomeConflicts: a Fails code each, or result values that
// conflict, not merely differ), or an effect has a usable probe whose outcome can conflict (both scenarios
// choose that probe). A browser reply is judged for the pair (repliesCanDiffer).
func (u unsat) canDiffer(at StepRef, op string, a, b int) bool {
	if o, ok := contractOp(u.s.contract, op); ok && !u.s.browser && outcomeConflicts(declaredCodes(u.s.p, u.s.component, u.s.contract), u.s.contract, o, a, b) {
		return true
	}
	return slices.ContainsFunc(u.obs, func(o Obligation) bool {
		switch o := o.(type) {
		case ObserveEffect:
			return o.At == at && u.probesCanDiffer(o, a, b)
		case ObserveReply, Precondition, RunAs, Kill, Separate:
		}
		return false
	})
}

// repliesCanDiffer: at step at of pair sp, the final pages the witness observes for A (variant a) and B
// (variant b) conflict (observationsConflict, the plan's repliesConflict). Only Final replies count: the
// emitter asserts them once the step's calls have completed, while any other reply is asserted with
// retries, which one run passing through every state satisfies. A contract record whose UI design is still
// to come predicts the pages can conflict.
func (u unsat) repliesCanDiffer(sp Separate, at StepRef, a, b int) bool {
	if at.Scenario != sp.A {
		return false
	}
	ra, rb := finalReplies(u.observedReplies(at)), finalReplies(u.observedReplies(StepRef{Scenario: sp.B, Seq: at.Seq}))
	if len(ra) == 0 || len(rb) == 0 {
		return false
	}
	designs, entry := surfaceDesigns(u.s.p, u.key), u.h.BrowserEntry[u.key]
	pa, okA := witnessFinalPage(designs, entry, ra, a)
	pb, okB := witnessFinalPage(designs, entry, rb, b)
	if !okA || !okB {
		return !u.strict
	}
	return observationsConflict(pa, pb)
}

// finalReplies is the replies the scenario marks Final.
func finalReplies(rs []scenario.Reply) []scenario.Reply {
	return slices.DeleteFunc(slices.Clone(rs), func(r scenario.Reply) bool { return !r.Final })
}

// observedReplies is the replies at step at whose UI observation can be made (browserObserved).
func (u unsat) observedReplies(at StepRef) []scenario.Reply {
	var out []scenario.Reply
	for _, o := range u.obs {
		if r, ok := o.(ObserveReply); ok && r.At == at && u.browserObserved(r) {
			out = append(out, r.Reply)
		}
	}
	return out
}

// probesCanDiffer: a usable probe whose outcome at variants a and b can conflict (a read to come can be
// designed to). Two different probes do not separate on their own: a pair separates on one probe's two
// expectations.
func (u unsat) probesCanDiffer(o ObserveEffect, a, b int) bool {
	return slices.ContainsFunc(u.usableProbes(o), func(pv ProbeVia) bool { return probeOutcomeVaries(u.s.p, pv, a, b) })
}

// unresolvedFindings is one finding per drawn call into the contract whose label names no operation the
// contract declares: its expect accepts nothing, so nothing about the step can be asserted. The
// architecture owns the label.
//
// A call whose label leads with no operation name at all (prose) is the architecture record's
// (CodeProseLabel, ArchitectureScope); the contract record judges it only when strict (the witness needs
// every step now).
func (u unsat) unresolvedFindings() []Finding {
	sys, _, _ := u.s.p.System()
	var out []Finding
	for _, sn := range u.s.scenarios {
		for _, st := range sn.Stimuli {
			if _, ok := contractOp(u.s.contract, st.Input.Op); !ok {
				out = append(out, u.unresolvedFinding(sys, sn.UseCase, st)...)
			}
		}
	}
	return out
}

// unresolvedFinding is one unresolved step's finding: CodeUnresolvedOp when its label names ops, else
// (prose) CodeProseLabel when strict.
func (u unsat) unresolvedFinding(sys methodcheck.System, uc string, st scenario.Stimulus) []Finding {
	at := ViewLocus{UseCase: uc, Node: st.Node}
	call, _ := drawnCall(sys, st.Input.Call)
	relabel, more, placeholder := relabelRemedies(u.s.p, nil, at, st.Input.Call, call)
	switch {
	case len(call.OpNames()) > 0:
		return []Finding{viewFinding(DISCE, CodeUnresolvedOp, at, fmt.Sprintf(
			"the call %q into %s is %s, which names no operation its contract declares: nothing about the step can be asserted%s",
			st.Input.Call, u.key, labelled(call), relabelAdvice(placeholder)), relabel, more...)}
	case u.strict:
		return []Finding{viewFinding(DISCE, CodeProseLabel, at, fmt.Sprintf(
			"the call %q into %s is %s, which names no operation: nothing about the step can be asserted%s", st.Input.Call, u.key, labelled(call), relabelAdvice(placeholder)), relabel, more...)}
	}
	return nil
}

// Merge keeps one finding per (family, code, locus), in first-seen order, its remedies the union
// in first-seen order. One cause raised at several scopes (RUNAS-E at the architecture and at every
// contract record it reaches) is one finding: validate.Run merges its union of scopes through it.
func Merge(fs []Finding) []Finding {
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

// canonicalResult is the canonical value of what a Returns may state of op's result (witnessValue over
// statableResult: the inlined result with its minted parts left out) at variant v, encoded; nil when
// nothing of it may be stated. A value the generator cannot make is an ErrNoCanonicalValue.
func canonicalResult(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, seed string, v int) (json.RawMessage, error) {
	schema, ok, err := statableResult(sc, op)
	if err != nil || !ok {
		return nil, err
	}
	val, err := witnessValue(schema, seed, v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(val)
}

// returnsKills is k2 for one value of op's result: returnsKill over the contract's result schema. The Kill
// ∃ and the witness's expect judge through it, and the plan's Kill (killed) through returnsKill itself.
func returnsKills(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, val json.RawMessage) bool {
	return returnsKill(withDefs(op.Result, sc.Defs), val)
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
	return err == nil && !emptyValue(val) && returnsKills(sc, op, val)
}

// returnsStatable: the op's result admits a non-empty Returns value (an object with no members admits
// only {}, which asserts nothing).
func returnsStatable(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) bool {
	if !hasResult(op) {
		return false
	}
	val, err := canonicalResult(sc, op, "w", 0)
	var noValue ErrNoCanonicalValue
	return errors.As(err, &noValue) || (err == nil && !emptyValue(val))
}

// outcomeStatable: a call's expect can be filled: Fails (an error), a non-empty Returns of what it does not
// mint, or Succeeds (no result, where allowed; a result the call mints whole, always).
func outcomeStatable(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, allowSucceeds bool) bool {
	return op.Error || returnsStatable(sc, op) || mintsWholeResult(sc, op) || (!hasResult(op) && allowSucceeds)
}

// admitsTwo: the canonical values of a schema (inlined) at variants 0 and 1 differ (witnessValue): a
// necessary condition of variantsConflict, and its whole judgement where the generator cannot spell a value.
// It is an ∃ over what the generator varies: the const pins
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

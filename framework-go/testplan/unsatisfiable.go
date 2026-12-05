package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// Gap is one obligation of a contract's plan that no legal plan can meet (the report form of the
// existential design gates, SPEC §6): Family is the obligation family's design twin (OBS-E, PRE-E,
// RUNAS-E, DISC-E) and Why says what is missing. A platform gap is the generator's, never the design's:
// Platform names the capability ("witness-value"), Family is VALUE and Obligation is nil. Task 5.2
// replaces Gap with the typed Finding (a platform gap becomes Owner Platform{Capability}).
type Gap struct {
	Family     Family
	Obligation Obligation
	Why        string
	Platform   string
}

// ErrUnsatisfiable is Witness's error for a contract whose plan has gaps: no legal plan exists.
type ErrUnsatisfiable struct{ Gaps []Gap }

func (e ErrUnsatisfiable) Error() string {
	whys := make([]string, 0, len(e.Gaps))
	for _, g := range e.Gaps {
		whys = append(whys, string(g.Family)+": "+g.Why)
	}
	return "testplan: no legal plan: " + strings.Join(whys, "; ")
}

// Unsatisfiable is every obligation of contract contractKey's plan that admits no legal discharge, over
// the platform harness (DefaultCapabilities): an exact ∃ over the same discharge constructors the form
// offers (Discharges) and the same outcome and value rules the witness fills by, so a contract with no
// gap has a plan (Witness), and one with a gap has none. In Obligations order:
//   - an ObserveEffect with no usable probe (a declared, non-blocking read whose outcome can be stated:
//     outcomeStatable);
//   - an ObserveReply on a browser surface with no UIObserve (no UI-design entry); on a machine surface,
//     on an op whose outcome cannot be stated without Succeeds (no error, no non-empty result);
//   - a step Precondition none of whose mint options is satisfiable (mintSatisfiable: no cycle on its
//     branch and every nested Precondition satisfiable), once per step Precondition;
//   - a RunAs with no principal;
//   - a Kill whose op no step can state the outcome of, or that admits no kill (SPEC §5.11 k1–k4: an
//     error, a Returns the null decidably fails (returnsKills), an effect probe or an observable browser
//     reply). Kill and Separate have no discharge choice: their empty Discharges set is never a gap;
//   - a Separate whose steps at or after From have no assertion able to differ (canDiffer);
//
// then a DISC-E gap per step whose op the contract does not declare (an unresolved drawn label): nothing
// about it can be asserted. With no design gap, the witness is built: a value its generator cannot make
// (a pattern, an unknown format) is a platform gap.
//
// A contract whose obligations cannot be derived (unknown, or an underivable project) reports nothing
// here; Form and Witness return that error. (I-7, carried to Task 5.2, whose Finding can carry it.)
func Unsatisfiable(p methodcheck.Project, contractKey string) []Gap {
	gaps, _, _ := analyze(p, contractKey)
	return gaps
}

// analyze is the contract's gaps and, when there are none, its witness. err is a derivation error, or a
// witness failure that is no gap (a defect of the engine).
func analyze(p methodcheck.Project, contractKey string) ([]Gap, TestPlanRecord, error) {
	u, err := newUnsat(p, contractKey)
	if err != nil {
		return nil, TestPlanRecord{}, err
	}
	var gaps []Gap
	for _, o := range u.obs {
		gaps = append(gaps, u.gaps(o)...)
	}
	gaps = append(gaps, u.unresolvedSteps()...)
	if len(gaps) > 0 {
		return gaps, TestPlanRecord{}, nil
	}
	r, err := buildWitness(u)
	var noValue ErrNoCanonicalValue
	if errors.As(err, &noValue) {
		return []Gap{{Family: VALUE, Why: noValue.Error(), Platform: "witness-value"}}, TestPlanRecord{}, nil
	}
	return nil, r, err
}

// unsat judges one contract's obligations.
type unsat struct {
	s     subject
	key   string
	h     HarnessCapabilities
	obs   []Obligation
	steps map[StepRef]string // every projected step's op
}

func newUnsat(p methodcheck.Project, contractKey string) (unsat, error) {
	s, err := newSubject(p, contractKey)
	if err != nil {
		return unsat{}, err
	}
	obs, err := Obligations(p, contractKey)
	if err != nil {
		return unsat{}, err
	}
	u := unsat{s: s, key: contractKey, h: DefaultCapabilities(p), obs: obs, steps: map[StepRef]string{}}
	for _, sn := range s.scenarios {
		for _, st := range sn.Stimuli {
			u.steps[StepRef{Scenario: sn.ID, Seq: st.Seq}] = st.Input.Op
		}
	}
	return u, nil
}

// gaps is obligation o's gaps. One exhaustive switch: a new Obligation variant must say.
func (u unsat) gaps(o Obligation) []Gap {
	switch o := o.(type) {
	case ObserveEffect:
		return gapUnless(len(u.usableProbes(o)) > 0, OBSE, o, "no declared, non-blocking read on the surface whose outcome can be stated observes the effect of "+u.steps[o.At])
	case ObserveReply:
		return u.replyGaps(o)
	case Precondition:
		return u.preGaps(o)
	case RunAs:
		return gapUnless(u.discharged(o), RUNASE, o, "no principal can be given for actor "+o.Actor)
	case Kill:
		return u.killGaps(o)
	case Separate:
		return gapUnless(u.separable(o), DISCE, o, fmt.Sprintf("%s and %s cannot assert differently at or after step %d: no error, no result admitting two values, no varying probe and no observable reply", o.A, o.B, o.From))
	}
	return nil
}

// gapUnless is one gap, unless ok.
func gapUnless(ok bool, fam Family, o Obligation, why string) []Gap {
	if ok {
		return nil
	}
	return []Gap{{Family: fam, Obligation: o, Why: why}}
}

func (u unsat) discharged(o Obligation) bool { return len(Discharges(u.s.p, u.key, o, u.h)) > 0 }

// usableProbes is the effect's probes whose outcome can be stated, in Discharges order.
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
	return out
}

// replyGaps: a browser reply needs the surface's UI entry (UIObserve); a machine reply IS the response,
// so its op's outcome must be statable without Succeeds.
func (u unsat) replyGaps(o ObserveReply) []Gap {
	if !u.discharged(o) {
		return []Gap{{Family: OBSE, Obligation: o, Why: "the browser surface " + u.key + " has no UI-design entry route, so its replies cannot be observed"}}
	}
	if o.Surface != Machine {
		return nil
	}
	op, ok := contractOp(u.s.contract, u.steps[o.At])
	return gapUnless(!ok || outcomeStatable(u.s.contract, op, false), OBSE, o,
		u.steps[o.At]+" carries a reply but has neither an error nor a result that can state it")
}

// preGaps: a step Precondition needs a satisfiable mint option (mintSatisfiable). A nested one is judged
// through its step's.
func (u unsat) preGaps(o Precondition) []Gap {
	if o.Nested != nil {
		return nil
	}
	d := Def(o.Def)
	ok, cycles := u.s.mintSatisfiable(d, []Def{d})
	if ok {
		return nil
	}
	why := "no declared write on the surface mints " + o.Def
	if len(u.s.mintOptions(d)) > 0 {
		why = "every mint option of " + o.Def + " is cyclic or needs an id no option mints"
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
	return []Gap{{Family: PREE, Obligation: o, Why: why}}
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

// killGaps: every step on the op can state its outcome, and some assertion kills it. An undeclared op is
// reported per step (unresolvedSteps).
func (u unsat) killGaps(o Kill) []Gap {
	op, ok := contractOp(u.s.contract, o.Op)
	if !ok {
		return nil
	}
	if !outcomeStatable(u.s.contract, op, true) {
		return []Gap{{Family: DISCE, Obligation: o, Why: o.Op + " cannot state its outcome: no error, and its result admits no non-empty value"}}
	}
	return gapUnless(u.killable(op), DISCE, o, o.Op+" admits no kill: no error, no result the null decidably fails, no effect probe and no observable reply")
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
// usable probe, or a browser ObserveReply with UIObserve.
func (u unsat) observedAt(o Obligation) (StepRef, bool) {
	switch o := o.(type) {
	case ObserveEffect:
		return o.At, len(u.usableProbes(o)) > 0
	case ObserveReply:
		return o.At, o.Surface == Browser && u.discharged(o)
	case Precondition, RunAs, Kill, Separate:
	}
	return StepRef{}, false
}

// separable: some step of A or B at or after From has an assertion able to differ between them.
func (u unsat) separable(sp Separate) bool {
	for at, op := range u.steps {
		if (at.Scenario == sp.A || at.Scenario == sp.B) && at.Seq >= sp.From && u.canDiffer(at, op) {
			return true
		}
	}
	return false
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
			return o.At == at && o.Surface == Browser && u.discharged(o)
		case Precondition, RunAs, Kill, Separate:
		}
		return false
	})
}

// probesCanDiffer: two usable probes, or one whose outcome can differ.
func (u unsat) probesCanDiffer(o ObserveEffect) bool {
	probes := u.usableProbes(o)
	return len(probes) >= 2 || slices.ContainsFunc(probes, func(pv ProbeVia) bool {
		sc, op, _ := declaredContractOp(u.s.p, pv.Component, pv.Op)
		return op.Error || resultVaries(sc, op)
	})
}

// unresolvedSteps is a DISC-E gap per projected step whose op the contract does not declare: its expect
// accepts nothing, so nothing about the step can be asserted.
func (u unsat) unresolvedSteps() []Gap {
	var out []Gap
	for _, sn := range u.s.scenarios {
		for _, st := range sn.Stimuli {
			if _, ok := contractOp(u.s.contract, st.Input.Op); ok {
				continue
			}
			out = append(out, Gap{Family: DISCE, Obligation: Kill{Op: st.Input.Op}, Why: fmt.Sprintf(
				"step s%d of %s (call %q) names no operation the contract declares (op %q): nothing can be asserted",
				st.Seq, sn.ID, st.Input.Call, st.Input.Op)})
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

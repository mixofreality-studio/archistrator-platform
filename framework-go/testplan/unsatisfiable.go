package testplan

import (
	"fmt"
	"slices"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// Gap is one obligation of a contract's plan that no legal plan can meet (the report form of the
// existential design gates, SPEC §6): Family is the obligation family's design twin (OBS-E, PRE-E,
// RUNAS-E, DISC-E) and Why says what is missing. Task 5.2 replaces it with the typed Finding.
type Gap struct {
	Family     Family
	Obligation Obligation
	Why        string
}

// Unsatisfiable is every obligation of contract contractKey's plan that admits no legal discharge, over
// the platform harness (DefaultCapabilities): ∃ over the same discharge constructors the form offers
// (Discharges), so a contract with no gap has a plan (Witness). In Obligations order:
//   - an ObserveEffect, an ObserveReply, a Precondition or a RunAs with zero discharges;
//   - a machine ObserveReply on an op with neither a result nor an error (the response cannot be the
//     reply: ResponseIsReply needs a Returns or a Fails);
//   - a top-level Precondition whose mint chain is cyclic (ErrMintCycle), once per cycle;
//   - a Kill whose op admits no kill (SPEC §5.11 k1–k4): no result, no error, and no step on it with an
//     effect probe or an observable browser reply (Kill and Separate have no discharge choice, so their
//     empty Discharges set is never a gap by itself);
//   - a Separate whose steps at or after From have no assertion able to differ: no result admitting two
//     values, no error, no effect probe and no observable browser reply.
//
// A contract whose obligations cannot be derived (unknown, or an underivable project) reports nothing
// here; Form and Witness return that error.
func Unsatisfiable(p methodcheck.Project, contractKey string) []Gap {
	s, err := newSubject(p, contractKey)
	if err != nil {
		return nil
	}
	obs, err := Obligations(p, contractKey)
	if err != nil {
		return nil
	}
	u := unsat{s: s, key: contractKey, h: DefaultCapabilities(p), obs: obs, steps: map[StepRef]string{}}
	for _, sn := range s.scenarios {
		for _, st := range sn.Stimuli {
			u.steps[StepRef{Scenario: sn.ID, Seq: st.Seq}] = st.Input.Op
		}
	}
	var gaps []Gap
	for _, o := range obs {
		gaps = append(gaps, u.gaps(o)...)
	}
	return gaps
}

// unsat judges one contract's obligations.
type unsat struct {
	s     subject
	key   string
	h     HarnessCapabilities
	obs   []Obligation
	steps map[StepRef]string // every projected step's op
}

// gaps is obligation o's gaps. One exhaustive switch: a new Obligation variant must say.
func (u unsat) gaps(o Obligation) []Gap {
	switch o := o.(type) {
	case ObserveEffect:
		return gapUnless(u.discharged(o), OBSE, o, "no declared, non-blocking read on the surface observes the effect of "+u.steps[o.At])
	case ObserveReply:
		return u.replyGaps(o)
	case Precondition:
		return append(gapUnless(u.discharged(o), PREE, o, "no declared write on the surface mints "+o.Def), u.cycleGaps(o)...)
	case RunAs:
		return gapUnless(u.discharged(o), RUNASE, o, "no principal can be given for actor "+o.Actor)
	case Kill:
		return gapUnless(u.killable(o.Op), DISCE, o, o.Op+" admits no kill: no result, no error, no effect probe and no observable reply")
	case Separate:
		return gapUnless(u.separable(o), DISCE, o, fmt.Sprintf("%s and %s cannot assert differently at or after step %d: no result admitting two values, no error, no effect probe and no observable reply", o.A, o.B, o.From))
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

// replyGaps: a browser reply needs the surface's UI entry (UIObserve); a machine reply needs a response
// that can carry it, a result or an error.
func (u unsat) replyGaps(o ObserveReply) []Gap {
	if !u.discharged(o) {
		return []Gap{{OBSE, o, "the browser surface " + u.key + " has no UI-design entry route, so its replies cannot be observed"}}
	}
	if o.Surface == Machine {
		op, ok := contractOp(u.s.contract, u.steps[o.At])
		if !ok || (!hasResult(op) && !op.Error) {
			return []Gap{{OBSE, o, fmt.Sprintf("%s carries a reply but has neither a result nor an error", u.steps[o.At])}}
		}
	}
	return nil
}

// cycleGaps is one PRE-E gap per distinct cyclic mint chain under a step Precondition (a nested one is
// reported through its step's).
func (u unsat) cycleGaps(o Precondition) []Gap {
	if o.Nested != nil {
		return nil
	}
	w := mintWalk{s: u.s, at: o.At}
	w.nested(o.Param, nil, []Def{Def(o.Def)})
	var out []Gap
	var seen []string
	for _, c := range w.cycles {
		if msg := c.Error(); !slices.Contains(seen, msg) {
			seen = append(seen, msg)
			out = append(out, Gap{PREE, o, msg})
		}
	}
	return out
}

// killable: some assertion on op can fail under its null (SPEC §5.11): a result (k2) or an error (k1) of
// the declared op, or a step on op with an effect probe (k3) or an observable browser reply (k4).
func (u unsat) killable(op string) bool {
	if o, ok := contractOp(u.s.contract, op); ok && (hasResult(o) || o.Error) {
		return true
	}
	return slices.ContainsFunc(u.obs, func(o Obligation) bool {
		at, ok := u.observedAt(o)
		return ok && u.steps[at] == op
	})
}

// observedAt is the step an obligation observes when the harness can observe it: an ObserveEffect with a
// probe, or a browser ObserveReply with UIObserve.
func (u unsat) observedAt(o Obligation) (StepRef, bool) {
	switch o := o.(type) {
	case ObserveEffect:
		return o.At, u.discharged(o)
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

// canDiffer: step at (on op) has an assertion able to differ between two scenarios: an error, a result
// admitting two values, an effect probe or an observable browser reply.
func (u unsat) canDiffer(at StepRef, op string) bool {
	if o, ok := contractOp(u.s.contract, op); ok && (o.Error || u.resultVaries(o)) {
		return true
	}
	return slices.ContainsFunc(u.obs, func(o Obligation) bool {
		obsAt, ok := u.observedAt(o)
		return ok && obsAt == at
	})
}

// resultVaries: the op's result admits two different Returns assertions.
func (u unsat) resultVaries(op methodcheck.ContractOperation) bool {
	if !hasResult(op) {
		return false
	}
	v, err := inlineDecoded(u.s.contract.Defs, op.Result)
	return err == nil && admitsTwo(v)
}

// admitsTwo: the canonical values of a schema (inlined) differ between two variants (witnessValue), so a
// Separate pair can assert differently on it. It follows the generator: the const pins one value; an
// enum needs two members; a choice is judged by its first branch; then by type (witnessType): a scalar
// varies, null does not, an array varies with its items, and an object when a member (or a map's value)
// does.
func admitsTwo(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return v == true // the schema true admits anything; false admits nothing
	}
	if _, pinned := m["const"]; pinned {
		return false
	}
	if e, ok := m["enum"].([]any); ok {
		return len(e) >= 2
	}
	if b, ok := firstBranch(m); ok {
		return admitsTwo(b)
	}
	switch witnessType(m) {
	case "null":
		return false
	case "object":
		return objectAdmitsTwo(m)
	case "array":
		items, ok := m["items"]
		return !ok || admitsTwo(items)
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

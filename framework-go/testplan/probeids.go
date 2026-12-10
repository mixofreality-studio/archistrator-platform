package testplan

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// ---- a probe keyed by a minted id (RUN-047 review C1) ----
//
// A probe parameter that is a string id a write mints (mintedInput) takes a ref, never a literal. Its
// value comes from the step's own Precondition (probeFixed: no hole), from an earlier step's result (a
// differential probe, k3), or from the step's own result: such a probe has no before-state, and kills the
// step's op only by k3′, stating a value the step wrote (k3Prime). The design gate (probeKills), the
// witness (mintedRef, withK3Prime) and DISC (k3Prime) judge it the same way.

// probeIDs is where the minted-id parameters of probe pv at step at take their values: available is false
// when one has no source at all (the probe cannot be called honestly), own is true when one comes only
// from the step's own result. An undeclared probe is judged available (an existential gate never fires on
// what the drawing does not decide).
func (u unsat) probeIDs(at StepRef, pv ProbeVia) (available, own bool) {
	sc, op, ok := declaredContractOp(u.s.p, pv.Component, pv.Op)
	if !ok {
		return true, false
	}
	fixed := probeFixed(u.stepPres(at), op)
	for _, prm := range op.Params {
		d, minted := mintedInput(u.s.ids, sc, prm)
		if !minted || fixed[prm.Name] != "" {
			continue
		}
		switch {
		case u.stepCarries(at, d, false):
		case u.stepCarries(at, d, true):
			own = true
		default:
			return false, false
		}
	}
	return true, own
}

// stepPres is the Preconditions step at owes itself (not a mint's nested ones).
func (u unsat) stepPres(at StepRef) []Precondition {
	var out []Precondition
	for _, o := range u.obs {
		if p, ok := o.(Precondition); ok && p.At == at && p.Nested == nil {
			out = append(out, p)
		}
	}
	return out
}

// stepCarries: a step of at's scenario before at (own false), or at itself (own true), answers with a
// result that carries Def d (mintPaths), which the form offers as a ref target.
func (u unsat) stepCarries(at StepRef, d Def, own bool) bool {
	i := slices.IndexFunc(u.s.scenarios, func(sn scenario.Scenario) bool { return sn.ID == at.Scenario })
	if i < 0 {
		return false
	}
	return slices.ContainsFunc(u.s.scenarios[i].Stimuli, func(st scenario.Stimulus) bool {
		if (own && st.Seq != at.Seq) || (!own && st.Seq >= at.Seq) {
			return false
		}
		op, ok := contractOp(u.s.contract, st.Input.Op)
		return ok && len(mintPaths(u.s.contract, op.Result, d)) > 0
	})
}

// probeKills: probe pv at step at can kill the step's op: it can be called (probeIDs) and either reads
// with ids the step did not mint (a differential, k3) or can state a value the step writes (k3′,
// k3PrimeFeasible).
func (u unsat) probeKills(at StepRef, pv ProbeVia) bool {
	available, own := u.probeIDs(at, pv)
	return available && (!own || u.k3PrimeFeasible(at, pv))
}

// k3PrimeFeasible: some parameter of the step's op that takes a literal (no minted id, no Precondition)
// has an echo in probe pv's answer (echoPaths: a member of its identity), and the witness spells it
// non-zero (a string, a number, a boolean or an object). The witness states that literal there
// (withK3Prime), and DISC's k3Prime counts it.
func (u unsat) k3PrimeFeasible(at StepRef, pv ProbeVia) bool {
	sc, op, ok := declaredContractOp(u.s.p, pv.Component, pv.Op)
	stepOp, stepOK := contractOp(u.s.contract, u.steps[at])
	if !ok || !stepOK {
		return !ok
	}
	fixed := map[string]bool{}
	for _, pr := range u.stepPres(at) {
		fixed[pr.Param] = true
	}
	return slices.ContainsFunc(stepOp.Params, func(prm methodcheck.ContractParam) bool {
		if _, minted := mintedInput(u.s.ids, u.s.contract, prm); minted || fixed[prm.Name] {
			return false
		}
		raw, err := inlineSchema(u.s.contract.Defs, prm.Schema)
		if err != nil || !slices.Contains([]string{"string", "integer", "number", "boolean", "object"}, witnessTypeOf(raw)) {
			return false
		}
		return len(echoPaths(u.s.contract, prm, sc, op)) > 0
	})
}

// echoPaths is every member of probe op's answer (its minted ids left out: statableResult) that holds what
// step parameter prm of contract stepSC holds: one of the same $def as prm when prm is a pure $ref, else
// (prm inline) one named as prm, no $def, whose schema is prm's (the identity a ref target keeps, F5). It
// is where k3′ reads back what the step wrote.
func echoPaths(stepSC methodcheck.ServiceContract, prm methodcheck.ContractParam, probeSC methodcheck.ServiceContract, op methodcheck.ContractOperation) [][]PathSeg {
	schema, ok, err := statableResult(probeSC, op)
	if err != nil || !ok {
		return nil
	}
	own, err := inlineDecoded(stepSC.Defs, prm.Schema)
	if err != nil {
		return nil
	}
	defs := defsAt(op.Result, probeSC.Defs)
	var out [][]PathSeg
	for _, sub := range subSchemas(schema) {
		if sameIdentity(prm, own, sub, defs[renderPath(sub.path)]) {
			out = append(out, sub.path)
		}
	}
	return out
}

// sameIdentity: answer member sub (its $def partDef, "" for none) is what parameter prm (inlined: own) is:
// the same $def when prm is a pure $ref, else no $def, prm's name and prm's schema.
func sameIdentity(prm methodcheck.ContractParam, own any, sub subSchema, partDef string) bool {
	if def, isDef := pureDefRef(prm.Schema); isDef {
		return partDef == def
	}
	return partDef == "" && len(sub.path) > 0 && sub.path[len(sub.path)-1] == Member{Name: prm.Name} && jsonEqual(sub.schema, own)
}

// echoes is Option.Echoes of probe op after a step on stepOp: by step parameter, the rendered paths of
// its echoes (echoPaths), for every parameter with one.
func echoes(stepSC methodcheck.ServiceContract, stepOp methodcheck.ContractOperation, probeSC methodcheck.ServiceContract, op methodcheck.ContractOperation) map[string][]string {
	out := map[string][]string{}
	for _, prm := range stepOp.Params {
		for _, path := range echoPaths(stepSC, prm, probeSC, op) {
			out[prm.Name] = append(out[prm.Name], mintedText(path))
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// witnessTypeOf is witnessType of an encoded schema ("" when it does not decode to an object).
func witnessTypeOf(raw json.RawMessage) string {
	v, err := decodeJSON(raw)
	if err != nil {
		return ""
	}
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	return witnessType(m)
}

// mintedRef is the witness's answer to an input whose parameter is a minted id: a ref to the first step
// result the hole offers (an earlier step's before the step's own, in the form's target order), as the
// design gate counts them (stepCarries).
func mintedRef(h Hole) (Fill, bool) {
	for _, t := range h.RefTargets {
		if from, _, err := ParseRefTargetID(t); err == nil {
			if _, step := from.(StepResult); step {
				return Ref{Target: t}, true
			}
		}
	}
	return nil, false
}

// choiceReadsStep: a probe choice takes an input from step seq's own result or its own probe's.
func choiceReadsStep(c Choose, seq int) bool {
	for _, f := range c.Holes {
		if ref, ok := f.(Ref); ok && refOfStep(ref, seq) {
			return true
		}
	}
	return false
}

// withK3Prime makes probe choice c of option o, made after step st, kill by k3′ when it reads the step's
// own result: its expectation states, at an echo of a step parameter (Option.Echoes), the literal the step
// wrote there (holes). ok is false when it reads the own result and no echo takes a non-zero literal of
// the step; a probe that does not read it is returned as it is.
func (w witness) withK3Prime(o Option, c Choose, st StepForm, holes map[HoleID]Fill) (Choose, bool) {
	if !choiceReadsStep(c, st.Seq) {
		return c, true
	}
	eh, ok := optionExpect(o)
	if !ok || !slices.Contains(eh.Accepts, FillReturns) {
		return c, false
	}
	value, ok := k3PrimeReturns(o.Echoes, st, holes, w.schemas[eh.Schema])
	if !ok {
		return c, false
	}
	out := Choose{Option: c.Option, Holes: maps.Clone(c.Holes)}
	out.Holes[eh.ID] = Returns{Value: value}
	return out, true
}

// k3PrimeReturns is the smallest Returns of a probe's answer (schema, subset) that states, at an echo of a
// step parameter, the non-zero literal step st wrote there (holes); ok is false when none fits.
func k3PrimeReturns(echoes map[string][]string, st StepForm, holes map[HoleID]Fill, schema json.RawMessage) (json.RawMessage, bool) {
	for _, param := range slices.Sorted(maps.Keys(echoes)) {
		if lit, ok := stepLiteralFill(st, holes, param); ok {
			if value, ok := echoValue(echoes[param], lit, schema); ok {
				return value, true
			}
		}
	}
	return nil, false
}

// echoValue is the smallest value carrying lit at the first of the echo paths where the answer's schema
// (subset) admits it.
func echoValue(paths []string, lit Literal, schema json.RawMessage) (json.RawMessage, bool) {
	for _, text := range paths {
		path, ok := mintedPath(text)
		if !ok {
			continue
		}
		value, err := json.Marshal(atPath(path, lit.JSON))
		if _, bad := validateValue(schema, value, true); err == nil && !bad {
			return value, true
		}
	}
	return nil, false
}

// stepLiteralFill is step st's literal answer (holes) to its input param, when it carries a non-zero scalar.
func stepLiteralFill(st StepForm, holes map[HoleID]Fill, param string) (Literal, bool) {
	for _, h := range st.Inputs {
		if lastSegment(h.ID) != param {
			continue
		}
		lit, ok := holes[h.ID].(Literal)
		if !ok {
			return Literal{}, false
		}
		v, err := decodeJSON(lit.JSON)
		return lit, err == nil && len(scalarLeaves(v)) > 0
	}
	return Literal{}, false
}

// atPath is the smallest value carrying v at path: an object per member, a one-element array per index.
func atPath(path []PathSeg, v json.RawMessage) any {
	if len(path) == 0 {
		return v
	}
	switch s := path[0].(type) {
	case Member:
		return map[string]any{s.Name: atPath(path[1:], v)}
	case Index:
		return []any{atPath(path[1:], v)}
	}
	return v
}

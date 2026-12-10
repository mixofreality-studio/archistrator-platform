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

// k3PrimeFeasible: probe pv's answer (its minted parts left out, statableResult) has a scalar member a
// string the step writes fits (schemaFits): a string parameter of the step's op that takes a literal. The
// witness states that literal there (withK3Prime).
func (u unsat) k3PrimeFeasible(at StepRef, pv ProbeVia) bool {
	sc, op, ok := declaredContractOp(u.s.p, pv.Component, pv.Op)
	stepOp, stepOK := contractOp(u.s.contract, u.steps[at])
	if !ok || !stepOK {
		return !ok
	}
	schema, statable, err := statableResult(sc, op)
	if err != nil || !statable {
		return false
	}
	written := u.writtenStrings(stepOp)
	return slices.ContainsFunc(scalarLeafSchemas(schema), func(leaf leafSchema) bool {
		return slices.ContainsFunc(written, func(raw json.RawMessage) bool { return schemaFits(leaf.raw, raw) })
	})
}

// writtenStrings is the inlined schema of every string parameter of the step's op that takes a literal (no
// minted id): a value the step writes that the witness spells non-zero.
func (u unsat) writtenStrings(stepOp methodcheck.ContractOperation) []json.RawMessage {
	var out []json.RawMessage
	for _, prm := range stepOp.Params {
		if _, minted := mintedInput(u.s.ids, u.s.contract, prm); minted {
			continue
		}
		if raw, err := inlineSchema(u.s.contract.Defs, prm.Schema); err == nil && witnessTypeOf(raw) == "string" {
			out = append(out, raw)
		}
	}
	return out
}

// leafSchema is one scalar member of a schema, at its path.
type leafSchema struct {
	path []PathSeg
	raw  json.RawMessage
}

// scalarLeafSchemas is every scalar (string, number, integer, boolean) member of an inlined schema, by
// path (subSchemas order).
func scalarLeafSchemas(schema any) []leafSchema {
	var out []leafSchema
	for _, sub := range subSchemas(schema) {
		m, ok := sub.schema.(map[string]any)
		if !ok {
			continue
		}
		switch witnessType(m) {
		case "string", "integer", "number", "boolean":
		default:
			continue
		}
		raw, err := json.Marshal(m)
		if err == nil {
			out = append(out, leafSchema{path: sub.path, raw: raw})
		}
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
// own result: its expectation states, at a scalar member of the probe's answer (its minted parts left
// out), a value one of the step's literal inputs (holes) writes. ok is false when it reads the own result
// and no such member and value exist; a probe that does not read it is returned as it is.
func (w witness) withK3Prime(o Option, c Choose, st StepForm, holes map[HoleID]Fill) (Choose, bool) {
	if !choiceReadsStep(c, st.Seq) {
		return c, true
	}
	eh, ok := optionExpect(o)
	if !ok || !slices.Contains(eh.Accepts, FillReturns) {
		return c, false
	}
	schema, err := w.schemaOf(eh)
	if err != nil {
		return c, false
	}
	value, ok := k3PrimeValue(schema, stepLiteralScalars(st, holes))
	if !ok {
		return c, false
	}
	out := Choose{Option: c.Option, Holes: maps.Clone(c.Holes)}
	out.Holes[eh.ID] = Returns{Value: value}
	return out, true
}

// k3PrimeValue is the smallest answer of a probe's (statable) schema that states one of the written values
// at a scalar member it validates against; ok is false when none fits any member.
func k3PrimeValue(schema any, written []json.RawMessage) (json.RawMessage, bool) {
	for _, leaf := range scalarLeafSchemas(schema) {
		for _, val := range written {
			if _, bad := validateValue(leaf.raw, val, false); bad {
				continue
			}
			if value, err := json.Marshal(atPath(leaf.path, val)); err == nil {
				return value, true
			}
		}
	}
	return nil, false
}

// stepLiteralScalars is every non-zero scalar of step st's literal inputs (holes), encoded.
func stepLiteralScalars(st StepForm, holes map[HoleID]Fill) []json.RawMessage {
	var out []json.RawMessage
	for _, h := range st.Inputs {
		lit, ok := holes[h.ID].(Literal)
		if !ok {
			continue
		}
		v, err := decodeJSON(lit.JSON)
		if err != nil {
			continue
		}
		for _, s := range scalarLeaves(v) {
			out = append(out, json.RawMessage(s))
		}
	}
	return out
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

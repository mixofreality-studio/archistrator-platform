package testplan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ---- the static differential (RUN-053) ----
//
// The generated test asserts, around every step it probes, that the probe's answer changed: a step whose
// probe already answered the same before it proves nothing (differential(), "vacuous: every probe
// expectation already held before the step ran … probe an observation this step changes"). Check judged k3
// as "any probe kills", so it admitted plans the runtime guard rejects. The static counterpart: a step's
// probe is vacuous when the plan itself already stated, for the same probe called the same way, the same
// answer after an earlier step of the scenario, and no step between them writes (the state the probe reads
// before the step is that earlier step's). Such a probe is no kill (k3 requires one that can change: here
// it states it did not), and it is a finding: probe an observation this step changes.

// vacuousProbe is, when step i of steps (one scenario's, in order) chooses a probe whose stated answer the
// plan already stated for the same probe after an earlier step with no write between, that earlier step.
func vacuousProbe(r TestPlanRecord, steps []StepForm, i int) (StepForm, bool) {
	if !differentialHolds(r, steps[i]) {
		return StepForm{}, false
	}
	key, val, ok := stepStatement(r, steps[i])
	if !ok {
		return StepForm{}, false
	}
	for j := i - 1; j >= 0; j-- {
		prev := steps[j]
		if k, v, ok := stepStatement(r, prev); ok && k == key {
			return prev, bytes.Equal(v, val)
		}
		if isWrites(prev.Access) {
			return StepForm{}, false // a write between: the state before step i is not prev's
		}
	}
	return StepForm{}, false
}

// differentialHolds: the generated test reads step st's probe before the step too and fails the step as
// vacuous when its expectation already held (testgen's LoweredProbe.Differential, the same three
// conditions): the step writes, is not expected to fail (a refusal leaves the state the probe asserts
// unchanged), and its probe does not read the step's own result (which cannot be read before it).
func differentialHolds(r TestPlanRecord, st StepForm) bool {
	if st.Effect == nil {
		return false
	}
	_, refused := r.Holes[st.Expect.ID].(Fails)
	return isWrites(st.Access) && !refused && !probeReadsOwnStep(r, st)
}

// stepStatement is step st's chosen probe statement (probeStatement); ok is false with no probe chosen.
func stepStatement(r TestPlanRecord, st StepForm) (string, []byte, bool) {
	o, ok := chosenProbe(r, st)
	if !ok {
		return "", nil, false
	}
	return probeStatement(r, st, o)
}

// probeStatement is the probe o step st chooses, as a key (its option and its inputs' fills, canonical)
// and its stated answer (a Returns value, canonical); ok is false when the probe states no answer.
func probeStatement(r TestPlanRecord, st StepForm, o Option) (string, []byte, bool) {
	ch, ok := r.Holes[st.Effect.ID].(Choose)
	if !ok {
		return "", nil, false
	}
	ret, ok := chosenProbeExpect(r, st, o).(Returns)
	if !ok {
		return "", nil, false
	}
	val, err := canonicalJSON(ret.Value)
	if err != nil {
		return "", nil, false
	}
	expect, _ := optionExpect(o)
	var key strings.Builder
	key.WriteString(string(o.ID))
	for _, h := range slices.Sorted(maps.Keys(ch.Holes)) {
		if h == expect.ID {
			continue
		}
		raw, err := json.Marshal(ch.Holes[h])
		if err != nil {
			return "", nil, false
		}
		fmt.Fprintf(&key, "|%s=%s", lastSegment(h), raw)
	}
	return key.String(), val, true
}

// canonicalJSON re-encodes raw with sorted object members.
func canonicalJSON(raw json.RawMessage) ([]byte, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// vacuityFindings is the static differential's findings: one per step whose chosen probe is vacuous
// (vacuousProbe), at its effect hole. The plan's when the hole offers another probe (pick one this step
// changes, or state the answer the step leaves); the detailed design's when it offers none other
// (OBS-E/no-reader: the only read on offer cannot show this step's write here, so a read that can is owed).
func (c *checker) vacuityFindings() {
	for _, sf := range c.f.Scenarios {
		if _, never := c.incomplete[sf.ID]; never || sf.Skip != nil {
			continue
		}
		for i, st := range sf.Steps {
			prev, ok := vacuousProbe(c.r, sf.Steps, i)
			if !ok {
				continue
			}
			o, _ := chosenProbe(c.r, st)
			c.out[phaseDisc] = append(c.out[phaseDisc], entry{f: c.vacuityFinding(st, prev, o)})
		}
	}
}

// vacuityFinding is step st's finding: its probe o answers what it answered after step prev, with no
// write between.
func (c *checker) vacuityFinding(st, prev StepForm, o Option) Finding {
	msg := fmt.Sprintf("the probe %s at step %d states the answer it stated after step %d, and no step between writes: "+
		"at runtime the step changes nothing it observes, so the generated differential guard fails it as vacuous; "+
		"probe an observation this step changes", o.ID, st.Seq, prev.Seq)
	others := slices.DeleteFunc(optionIDs(st.Effect.Options), func(id OptionID) bool { return id == o.ID })
	if len(others) > 0 {
		return planFinding(OBS, CodeObsUnchanged, st.Effect.ID, msg+
			" (another probe the hole offers, or, if this step does change what this one reads, the answer it gives after it)",
			PickOption{Hole: st.Effect.ID, Options: others},
			FillHole{Hole: st.Effect.ID, Constraint: "a probe whose answer after this step differs from its answer after step " + fmt.Sprint(prev.Seq)})
	}
	sc := c.d.ServiceContracts[c.key]
	return contractFinding(OBSE, CodeObsNoReader, ContractLocus{Contract: c.key, Op: st.Op}, DetailedDesign{Component: c.component},
		msg+": the hole offers no other probe, so no read on the surface can show this step's write here; add one",
		AmendContract{Contract: c.key, Op: st.Op, Change: AddReadOp{Over: stateOf(c.key, sc, st.Op)}})
}

// probeVacuous: step st's chosen probe is vacuous (vacuousProbe) in its scenario of f.
func probeVacuous(f PlanForm, r TestPlanRecord, st StepForm) bool {
	for _, sf := range f.Scenarios {
		for i, x := range sf.Steps {
			if x.Expect.ID == st.Expect.ID {
				_, ok := vacuousProbe(r, sf.Steps, i)
				return ok
			}
		}
	}
	return false
}

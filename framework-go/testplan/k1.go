package testplan

import (
	"slices"
	"strconv"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// ---- where a step can honestly fail (k1, RUN-047 review B1) ----
//
// A declared error says an op can fail, not that a scenario of it does: asserting a Fails on a path that
// succeeds is a wrong plan (SKILL "never contort a fill"). A Fails is an honest kill (k1) only where the
// step's failure is reachable on its path, for one of three causes, and the design gate (killable), the
// witness (it writes exactly that Fails, and arranges its cause) and the plan's kill remedies (they offer a
// Fails only there) all read this one predicate.

// failCause is why step at can honestly be expected to fail; noFail when it cannot.
type failCause int

const (
	noFail failCause = iota
	// failBranch: a decision the subject can affect splits the scenario's path at the step (a Separate
	// pair's From): one side of it is the refusal.
	failBranch
	// failNotFound: the step takes a minted id as an input it can be given unminted (N1: a literal id no
	// step minted reaches the not-found refusal).
	failNotFound
	// failInjected: the env offers a failNext on a call the step makes (a seamed callee's op with an
	// error), which no earlier step of the scenario makes, so the one-shot fault lands on the step.
	failInjected
)

// failCauseAt is the first cause (failBranch, failNotFound, failInjected, in that order) for which step at
// can honestly be expected to fail, with the failNext target for failInjected; noFail when the op declares
// no error or no cause holds.
func (u unsat) failCauseAt(at StepRef) (failCause, OpRef) {
	op, ok := contractOp(u.s.contract, u.steps[at])
	if !ok || !op.Error {
		return noFail, OpRef{}
	}
	if slices.ContainsFunc(u.obs, func(o Obligation) bool {
		sp, ok := o.(Separate)
		return ok && (sp.A == at.Scenario || sp.B == at.Scenario) && sp.From == at.Seq
	}) {
		return failBranch, OpRef{}
	}
	if _, ok := u.notFoundInput(at); ok {
		return failNotFound, OpRef{}
	}
	if t, ok := u.injectableAt(at); ok {
		return failInjected, t
	}
	return noFail, OpRef{}
}

// notFoundInput is the parameter of step at that is a minted id the step takes as an input (no
// Precondition fixes it), which a literal id no step minted can be given.
func (u unsat) notFoundInput(at StepRef) (string, bool) {
	op, ok := contractOp(u.s.contract, u.steps[at])
	if !ok {
		return "", false
	}
	fixed := map[string]bool{}
	for _, pr := range u.stepPres(at) {
		fixed[pr.Param] = true
	}
	for _, prm := range op.Params {
		if _, minted := mintedInput(u.s.ids, u.s.contract, prm); minted && !fixed[prm.Name] {
			return prm.Name, true
		}
	}
	return "", false
}

// injectableAt is a failNext target the env offers (failNextTargets) that the step at's scenario calls from
// the subject at the step's own node, and at no node before it.
func (u unsat) injectableAt(at StepRef) (OpRef, bool) {
	targets := formBuilder{s: u.s, h: u.h}.failNextTargets()
	if len(targets) == 0 {
		return OpRef{}, false
	}
	sn, ok := u.s.scenarioOf(at.Scenario)
	if !ok {
		return OpRef{}, false
	}
	full, ok := u.s.fullScenario(at.Scenario)
	if !ok {
		return OpRef{}, false
	}
	node := scenarioStepNode(sn, at.Seq)
	for _, t := range targets {
		if callsAt(full, u.s.selfKeys(), t, node) && !callsBefore2(full, u.s.selfKeys(), t, node) {
			return t, true
		}
	}
	return OpRef{}, false
}

// scenarioOf is the projected scenario id.
func (s subject) scenarioOf(id string) (scenario.Scenario, bool) {
	i := slices.IndexFunc(s.scenarios, func(sn scenario.Scenario) bool { return sn.ID == id })
	if i < 0 {
		return scenario.Scenario{}, false
	}
	return s.scenarios[i], true
}

// scenarioStepNode is the path node of step seq of a projected scenario.
func scenarioStepNode(sn scenario.Scenario, seq int) string {
	for _, st := range sn.Stimuli {
		if st.Seq == seq {
			return st.Node
		}
	}
	return ""
}

// callsAt: full calls target t from the subject (self) at node.
func callsAt(full scenario.Scenario, self map[string]bool, t OpRef, node string) bool {
	return slices.ContainsFunc(full.Stimuli, func(st scenario.Stimulus) bool {
		return st.Node == node && subjectCalls(st, self, t)
	})
}

// callsBefore2: full calls target t from the subject at a path node before node.
func callsBefore2(full scenario.Scenario, self map[string]bool, t OpRef, node string) bool {
	k := slices.Index(full.Path, node)
	return slices.ContainsFunc(full.Stimuli, func(st scenario.Stimulus) bool {
		return slices.Index(full.Path, st.Node) < k && subjectCalls(st, self, t)
	})
}

// subjectCalls: stimulus st is the subject (self) calling target t.
func subjectCalls(st scenario.Stimulus, self map[string]bool, t OpRef) bool {
	return self[scenario.Normalize(st.Input.From)] && scenario.Normalize(st.Input.To) == scenario.Normalize(t.Component) && st.Input.Op == t.Op
}

// honestFailOn: some projected step on op can honestly be expected to fail (failCauseAt).
func (u unsat) honestFailOn(op string) bool {
	for at, name := range u.steps {
		if name != op {
			continue
		}
		if c, _ := u.failCauseAt(at); c != noFail {
			return true
		}
	}
	return false
}

// absentID is the witness's literal id for a not-found refusal: one no step minted.
func absentID(h HoleID) Literal {
	return Literal{JSON: []byte(strconv.Quote("absent-" + string(h)))}
}

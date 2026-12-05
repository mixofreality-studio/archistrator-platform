package testgen

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// emitArrange emits the binding's typed setup, in the plan's order, ahead of its first step. Every
// ArrangeCall variant is one of three things a scenario host already does; none is code an agent wrote.
//
// The switch is exhaustive over the sealed ArrangeCall and has no default, so gochecksumtype fails the
// build of a fifth kind nobody emits.
//
// A contract call whose result some arrangeRef reads keeps it in a scenario-scoped variable
// (arrangeVar), declared only then: Go refuses an unused one.
func (g *goEmit) emitArrange(plan componentPlan, bs boundScenario) {
	read, err := g.arrangeReads(plan, bs)
	if err != nil {
		g.fail(err)
		return
	}
	for i, a := range bs.Binding.Arrange {
		n := i + 1
		label := fmt.Sprintf("%s arrange %d", bs.Scenario.ID, n)
		fmt.Fprintf(&g.body, "\t\t// arrange %d: %s\n", n, a.Kind())
		switch v := a.(type) {
		case methodcheck.ContractCall:
			keep := ""
			if read[i] {
				keep = arrangeVar(i)
				fmt.Fprintf(&g.body, "\t\tvar %s any\n", keep)
			}
			g.arrangeContractCall(plan, label, n, v, keep)
		case methodcheck.AdvanceClock:
			g.arrangeAdvanceClock(label, v)
		case methodcheck.FailNext:
			fmt.Fprintf(&g.body, "\t\th.FailNext(t, %q, %q, %q)\n", v.Component, v.Operation, v.ErrorCode)
		}
	}
}

// arrangeReads is the set of arrange calls (0-based) whose result an input of the binding reads
// through an arrangeRef. A ref that reaches no earlier contractCall with a result is an error: the
// gate (TP-ARG-REF) should have refused the plan.
func (g *goEmit) arrangeReads(plan componentPlan, bs boundScenario) (map[int]bool, error) {
	read := map[int]bool{}
	for _, list := range argLists(bs) {
		for _, in := range list.inputs {
			v, ok := in.Value.(methodcheck.ArrangeRef)
			if !ok {
				continue
			}
			if problem := g.arrangeRefProblem(plan, bs.Binding.Arrange, v.Arrange, list.arranged); problem != "" {
				return nil, fmt.Errorf("testgen: %s: %s %s: input %s is an arrangeRef to arrange %d, %s (TP-ARG-REF)", plan.Key, bs.Scenario.ID, list.where, in.Name, v.Arrange, problem)
			}
			read[v.Arrange] = true
		}
	}
	return read, nil
}

// argList is one input list of a bound scenario and how many arrange calls have run when it is used.
type argList struct {
	where    string
	arranged int
	inputs   []methodcheck.TestArg
}

// argLists is every input list of a scenario: its arrange contract calls, its steps and their probes.
func argLists(bs boundScenario) []argList {
	var out []argList
	arrange := bs.Binding.Arrange
	for i, a := range arrange {
		if c, ok := a.(methodcheck.ContractCall); ok {
			out = append(out, argList{fmt.Sprintf("arrange %d", i+1), i, c.Inputs})
		}
	}
	for _, st := range bs.Steps {
		out = append(out, argList{fmt.Sprintf("step %d", st.Bind.Seq), len(arrange), st.Bind.Inputs})
		for i, pr := range st.Bind.Probes {
			out = append(out, argList{fmt.Sprintf("step %d probe %d", st.Bind.Seq, i+1), len(arrange), pr.Inputs})
		}
	}
	return out
}

// arrangeRefProblem is why arrange call i has no result to read once the first ran calls have run,
// or "" when it has one.
func (g *goEmit) arrangeRefProblem(plan componentPlan, arrange []methodcheck.ArrangeCall, i, ran int) string {
	if i < 0 || i >= len(arrange) {
		return "which the binding does not have"
	}
	if i >= ran {
		return "which does not run before it"
	}
	call, ok := arrange[i].(methodcheck.ContractCall)
	if !ok {
		return fmt.Sprintf("a %s, which returns no result", arrange[i].Kind())
	}
	sc := plan.Contract
	if !sameComponent(plan, call.Component) {
		_, sc, ok = g.findContract(call.Component)
		if !ok {
			return fmt.Sprintf("a call of %s, which has no service contract", call.Component)
		}
	}
	op, ok := operationNamed(sc, call.Operation)
	if !ok || !hasResult(op) {
		return fmt.Sprintf("a call of %s.%s, which has no result", call.Component, call.Operation)
	}
	return ""
}

// realSubjectVar is the variable holding plan's REAL component (scenariocompose.NewReal<Iface>: no
// fault seam). The scenario's `subject` is the fault-seamed component run through nullSubject<Iface>,
// so a null-subject run replaces the stimulus operations and a failNext fires on the stimulus; setup is
// a real contract call and must never meet either, so an arrange call on the plan's own component is
// made on this variable and never on `subject`.
func realSubjectVar(plan componentPlan) string { return "real" + ifaceName(plan) }

// arrangesOwn reports a binding whose setup calls the plan's own component, which then needs
// realSubjectVar declared (Go refuses an unused variable).
func (g *goEmit) arrangesOwn(plan componentPlan, bs boundScenario) bool {
	for _, a := range bs.Binding.Arrange {
		if c, ok := a.(methodcheck.ContractCall); ok && sameComponent(plan, c.Component) {
			return true
		}
	}
	return false
}

// arrangeTarget is the component an arrange call is made on and the expression calling it: the plan's
// real subject (realSubjectVar) when it is the plan's own, the generated compose package's NewReal
// constructor otherwise. Setup is real in both runtimes: neither the null wrapper nor the fault seam
// applies to it, so a failNext is consumed only by the stimulus.
func (g *goEmit) arrangeTarget(plan componentPlan, component string) (target, string, error) {
	if sameComponent(plan, component) {
		if g.tools {
			return target{}, "", errors.New("a machine client's arrange calls the components below it, not its own tools")
		}
		return g.ownTarget(plan), realSubjectVar(plan), nil
	}
	tgt, err := g.targetFor(component)
	if err != nil {
		return target{}, "", err
	}
	return tgt, tgt.constructReal(), nil
}

// arrangeContractCall calls a contract operation to build up state, as the plan principal the call
// names (`as`): the call is made on the component the plan names (built by scenariocompose, sharing
// the subject's collaborators) with that principal's call context, and its outcome is asserted like a
// step's. A Manager authorizes its caller, so a call into one carries its `as` (TP-ARRANGE); a call
// with none, into a layer that reads no principal, runs anonymously. keep, when set, is the variable
// the call's result is left in for later arrangeRefs.
func (g *goEmit) arrangeContractCall(plan componentPlan, label string, n int, v methodcheck.ContractCall, keep string) {
	tgt, recv, err := g.arrangeTarget(plan, v.Component)
	if err != nil {
		g.fail(fmt.Errorf("testgen: %s: %s: %w", plan.Key, label, err))
		return
	}
	op, ok := operationNamed(tgt.sc, v.Operation)
	if !ok {
		g.fail(fmt.Errorf("testgen: %s: %s: operation %q is not on %s", plan.Key, label, v.Operation, tgt.key))
		return
	}
	_, refs, err := inputsJSON(tgt.sc, op, v.Inputs)
	if err != nil {
		g.fail(err)
		return
	}
	for _, r := range refs {
		if !r.arranged {
			g.fail(fmt.Errorf("testgen: %s: %s: argument %q reads the result of %s, which has not run: arrange runs before the first step", plan.Key, label, r.param, r.reads))
			return
		}
	}
	call := directCall{
		recv: recv, alias: tgt.alias, sc: tgt.sc, op: op, inputs: v.Inputs,
		ctx:   g.ctxExpr(hostRecv, tgt.layer, v.As, "arrange-"+strconv.Itoa(n)),
		inVar: "in", scenario: label,
	}
	g.body.WriteString("\t\t{\n\t\t\tvar aout any\n\t\t\tvar aerr error\n")
	// A setup call is outside the stimulus scope: while it runs the host consumes no failNext, at any
	// depth, so an armed fault stays pending for the stimulus (scenariohost.Host.BeginNonStimulus).
	// The scope is closed by a defer inside a closure, so a panic or t.Fatal between its open and the
	// end of the call cannot leak it: the host is one per package process and a leak would suppress
	// every later failNext.
	g.body.WriteString("\t\t\tfunc() {\n\t\t\t\tdefer h.BeginNonStimulus()()\n")
	for _, l := range g.directLines(call, func(c string) string { return assignStmt(op, c, "aout", "aerr") }) {
		fmt.Fprintf(&g.body, "\t\t\t\t%s\n", l)
	}
	g.body.WriteString("\t\t\t}()\n")
	fmt.Fprintf(&g.body, "\t\t\texpect(t, %q, 0, aout, aerr, %s)\n", label, rawString(expectSpec(v.Expect)))
	if keep != "" {
		fmt.Fprintf(&g.body, "\t\t\t%s = aout\n", keep)
	}
	g.body.WriteString("\t\t}\n")
}

// arrangeAdvanceClock moves the host clock forward; the duration is parsed here so a bad one is a
// generation error, never a test that fatals at run time.
func (g *goEmit) arrangeAdvanceClock(label string, v methodcheck.AdvanceClock) {
	d, err := time.ParseDuration(v.Duration)
	if err != nil {
		g.fail(fmt.Errorf("testgen: %s: advanceClock duration %q: %w", label, v.Duration, err))
		return
	}
	g.usesTime = true
	fmt.Fprintf(&g.body, "\t\th.AdvanceClock(t, time.Duration(%d)) // %s\n", int64(d), v.Duration)
}

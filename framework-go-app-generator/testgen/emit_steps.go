package testgen

import (
	"fmt"
	"strings"
)

// stepDialect is how a scenario's stimuli reach the subject: a direct Go call (emit_go.go) or a tool or
// route of a machine client (emit_mcp.go). The step shell around it - result variables, probe closures,
// the pre/post differential - is the same for both and lives in emitStep.
type stepDialect interface {
	// stepComment is the comment line above a step.
	stepComment(st boundStep, bs boundScenario) string
	// stepCall is the statements that run the step and leave its outcome in out / errVar.
	stepCall(plan componentPlan, bs boundScenario, st boundStep, out, errVar string) []string
	// probeBody is the statements of the closure that runs probe n of the step and returns (any, error).
	probeBody(plan componentPlan, bs boundScenario, st boundStep, n int, pr LoweredProbe) []string
}

// emitStep emits one lowered step. Every probe is a closure, so the same code reads the world before the
// step (the differential's pre-state) and after it (the assertion). The differential is mandatory: a step
// whose every differential probe's expectation already held before it ran fails as vacuous, since an
// assertion that was true already proves nothing about the step. The lowering turns it off only where it
// cannot hold (LoweredProbe.Differential): a probe that reads this step's own result cannot be read
// before it, and a probe after a step expected to fail asserts the state it leaves unchanged.
func (g *goEmit) emitStep(d stepDialect, plan componentPlan, bs boundScenario, st boundStep) {
	id, seq := bs.Scenario.ID, st.Low.Seq
	if st.Low.Expect == nil {
		g.fail(fmt.Errorf("testgen: %s scenario %q step %d: %s states no outcome (its expect hole accepts nothing), so the step asserts nothing", plan.Key, id, seq, st.Op.Name))
		return
	}
	line := func(format string, args ...any) { fmt.Fprintf(&g.body, "\t\t"+format+"\n", args...) }
	line("// %s", d.stepComment(st, bs))
	line("var out%d any", seq)
	line("var err%d error", seq)
	g.emitProbeClosures(d, plan, bs, st)
	pre := g.emitPreState(id, st)
	for _, l := range d.stepCall(plan, bs, st, fmt.Sprintf("out%d", seq), fmt.Sprintf("err%d", seq)) {
		line("%s", l)
	}
	line("expect(t, %q, %d, out%d, err%d, %s)", id, seq, seq, seq, rawString(expectSpec(st.Low.Expect)))
	for i, pr := range st.Low.Probes {
		n := i + 1
		line("pout%d_%d, perr%d_%d = run%d_%d()", seq, n, seq, n, seq, n)
		line("expectProbe(t, %q, %d, pout%d_%d, perr%d_%d, %s)", fmt.Sprintf("%s probe %d.%d", id, seq, n), seq, seq, n, seq, n, rawString(expectSpec(pr.Expect)))
	}
	if len(pre) > 0 {
		line("differential(t, %q, %d, %s)", id, seq, strings.Join(pre, ", "))
	}
}

// emitProbeClosures declares each probe's result variables and the closure that runs it.
func (g *goEmit) emitProbeClosures(d stepDialect, plan componentPlan, bs boundScenario, st boundStep) {
	seq := st.Low.Seq
	line := func(format string, args ...any) { fmt.Fprintf(&g.body, "\t\t"+format+"\n", args...) }
	for i, pr := range st.Low.Probes {
		n := i + 1
		line("// probe %d.%d: %s.%s", seq, n, pr.Component, pr.Op)
		line("var pout%d_%d any", seq, n)
		line("var perr%d_%d error", seq, n)
		line("run%d_%d := func() (any, error) {", seq, n)
		// A probe reads outside the stimulus scope: no failNext is consumed while it runs (Host.BeginNonStimulus).
		line("\tdefer h.BeginNonStimulus()()")
		for _, l := range d.probeBody(plan, bs, st, n, pr) {
			line("\t%s", l)
		}
		line("}")
	}
}

// emitPreState reads each differential probe before the step runs and returns, per such probe, the
// variable holding whether its expectation already held.
func (g *goEmit) emitPreState(id string, st boundStep) []string {
	seq := st.Low.Seq
	var pre []string
	for i, pr := range st.Low.Probes {
		if !pr.Differential {
			continue
		}
		n := i + 1
		name := fmt.Sprintf("pre%d_%d", seq, n)
		fmt.Fprintf(&g.body, "\t\t%s := held(%q, %d, run%d_%d, %s)\n", name, fmt.Sprintf("%s probe %d.%d before", id, seq, n), seq, seq, n, rawString(expectSpec(pr.Expect)))
		pre = append(pre, name)
	}
	return pre
}

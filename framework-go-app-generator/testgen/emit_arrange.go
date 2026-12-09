package testgen

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/composegen"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// emitArrange emits the scenario's setup calls, in the lowered order (the fill's free setup, then the
// Precondition mints), then its environment, ahead of the first step. Setup before the environment is a
// SPEC §5.7 addition (controller ruling, 6.4 fix round 1): a clock advances over the state the setup
// built, and a failNext is armed only once every setup call has run. Every setup call is a real
// contract call and every environment step is one the scenario host already performs; none is code an
// agent wrote.
//
// A setup call whose result some argument reads keeps it in a scenario-scoped variable (setupVar),
// declared only then: Go refuses an unused one.
func (g *goEmit) emitArrange(plan componentPlan, bs boundScenario) {
	read, err := g.setupReads(plan, bs)
	if err != nil {
		g.fail(err)
		return
	}
	for i, c := range bs.Low.Setup {
		n := i + 1
		fmt.Fprintf(&g.body, "\t\t// setup %d: %s.%s\n", n, c.Component, c.Op)
		keep := ""
		if read[n] {
			keep = setupVar(n)
			fmt.Fprintf(&g.body, "\t\tvar %s any\n", keep)
		}
		g.setupCall(plan, fmt.Sprintf("%s setup %d", bs.Scenario.ID, n), n, c, keep)
	}
	for _, e := range bs.Low.Env {
		g.envStep(bs.Scenario.ID, e)
	}
}

// envStep emits one environment step. The switch is exhaustive over the sealed EnvStep and has no
// default, so gochecksumtype fails the build of a step nobody emits. A failNext names the System
// component; the fault seam the generated compose wraps it in takes the fault by its contract key.
func (g *goEmit) envStep(scenarioID string, e testplan.EnvStep) {
	switch v := e.(type) {
	case testplan.AdvanceClock:
		g.advanceClock(scenarioID, v)
	case testplan.FailNext:
		key, _, ok := g.findContract(v.Component)
		if !ok {
			g.fail(fmt.Errorf("testgen: %s: failNext %s.%s: the component has no service contract, so no fault seam takes it", scenarioID, v.Component, v.Op))
			return
		}
		if v.Every {
			fmt.Fprintf(&g.body, "\t\t// env: failNext every\n\t\th.FailEvery(t, %q, %q, %q)\n", key, v.Op, v.Code)
			return
		}
		fmt.Fprintf(&g.body, "\t\t// env: failNext\n\t\th.FailNext(t, %q, %q, %q)\n", key, v.Op, v.Code)
	}
}

// setupReads is the set of setup calls (1-based) whose result an argument of the scenario reads. A
// reference to a setup call the scenario does not have, or to one with no result, is an error: no
// generated code could read it.
func (g *goEmit) setupReads(plan componentPlan, bs boundScenario) (map[int]bool, error) {
	read := map[int]bool{}
	for _, list := range argLists(bs) {
		for _, a := range list.args {
			ref, n, ok := setupRef(a)
			if !ok {
				continue
			}
			if problem := g.setupRefProblem(bs.Low.Setup, n); problem != "" {
				return nil, fmt.Errorf("testgen: %s: %s %s: input %s reads setup %d, %s", plan.Key, bs.Scenario.ID, list.where, ref.Name, n, problem)
			}
			read[n] = true
		}
	}
	return read, nil
}

// setupRef is a, when it is a reference to a setup call's result, and that call's number.
func setupRef(a LoweredArg) (ArgRef, int, bool) {
	ref, ok := a.(ArgRef)
	if !ok {
		return ArgRef{}, 0, false
	}
	from, ok := ref.From.(testplan.SetupResult)
	return ref, from.Index, ok
}

// argList is one argument list of a lowered scenario.
type argList struct {
	where string
	args  []LoweredArg
}

// argLists is every argument list of a scenario: its setup calls, its steps and their probes.
func argLists(bs boundScenario) []argList {
	var out []argList
	for i, c := range bs.Low.Setup {
		out = append(out, argList{fmt.Sprintf("setup %d", i+1), c.Inputs})
	}
	for _, st := range bs.Steps {
		out = append(out, argList{fmt.Sprintf("step %d", st.Low.Seq), st.Low.Inputs})
		for i, pr := range st.Low.Probes {
			out = append(out, argList{fmt.Sprintf("step %d probe %d", st.Low.Seq, i+1), pr.Inputs})
		}
	}
	return out
}

// setupRefProblem is why setup call n (1-based) has no result to read, or "" when it has one.
func (g *goEmit) setupRefProblem(setup []LoweredCall, n int) string {
	if n < 1 || n > len(setup) {
		return "which the scenario does not have"
	}
	call := setup[n-1]
	_, sc, ok := g.findContract(call.Component)
	if !ok {
		return fmt.Sprintf("a call of %s, which has no service contract", call.Component)
	}
	op, ok := operationNamed(sc, call.Op)
	if !ok || !hasResult(op) {
		return fmt.Sprintf("a call of %s.%s, which has no result", call.Component, call.Op)
	}
	return ""
}

// realSubjectVar is the variable holding plan's REAL component (scenariocompose.NewReal<Iface>: no
// fault seam). The scenario's `subject` is the fault-seamed component run through nullSubject<Iface>,
// so a null-subject run replaces the stimulus operations and a failNext fires on the stimulus; setup is
// a real contract call and must never meet either, so a setup call on the plan's own component is
// made on this variable and never on `subject`.
func realSubjectVar(plan componentPlan) string { return "real" + ifaceName(plan) }

// arrangesOwn reports a scenario whose setup calls the plan's own component, which then needs
// realSubjectVar declared (Go refuses an unused variable).
func (g *goEmit) arrangesOwn(plan componentPlan, bs boundScenario) bool {
	for _, c := range bs.Low.Setup {
		if sameComponent(plan, c.Component) {
			return true
		}
	}
	return false
}

// arrangeTarget is the contract a setup call of op is made on (facetKey: a sibling facet of the plan's
// own component is its own contract) and the expression calling it: the plan's real subject
// (realSubjectVar) when it is the plan's own (a machine client's own tools are called over
// its session instead: toolSetupCall), the generated compose package's NewReal constructor otherwise. Setup is real in both runtimes: neither the null wrapper nor the fault seam
// applies to it, so a failNext is consumed only by the stimulus.
func (g *goEmit) arrangeTarget(plan componentPlan, component, op string) (target, string, error) {
	key := facetKey(g.contracts, component, op)
	if key == plan.Key || key == "" && sameComponent(plan, component) {
		return g.ownTarget(plan), realSubjectVar(plan), nil
	}
	if key == "" {
		key = component
	}
	tgt, err := g.targetFor(key)
	if err != nil {
		return target{}, "", err
	}
	return tgt, tgt.constructReal(), nil
}

// setupCall calls a contract operation to build up state, as the principal the call names (`as`): the
// call is made on the component the setup names (built by scenariocompose, sharing the subject's
// collaborators) with that principal's call context, and its outcome is asserted like a step's. A call
// with no principal, into a layer that reads none, runs anonymously. keep, when set, is the variable
// the call's result is left in for later references.
func (g *goEmit) setupCall(plan componentPlan, label string, n int, c LoweredCall, keep string) {
	if g.tools {
		// A file that reaches the app over the wire (a machine client's, the acceptance plan's) makes a
		// setup call on a machine client (its own, or a sibling its Surface offers) through that client's
		// tool: a Go test never constructs a client.
		if key, sc, ok := g.findContract(c.Component); ok && isClient(sc) {
			g.toolSetupCall(key, sc, label, n, c, keep)
			return
		}
	}
	tgt, recv, err := g.arrangeTarget(plan, c.Component, c.Op)
	if err != nil {
		g.fail(fmt.Errorf("testgen: %s: %s: %w", plan.Key, label, err))
		return
	}
	op, ok := operationNamed(tgt.sc, c.Op)
	if !ok {
		g.fail(fmt.Errorf("testgen: %s: %s: operation %q is not on %s", plan.Key, label, c.Op, tgt.key))
		return
	}
	call := directCall{
		recv: recv, alias: tgt.alias, sc: tgt.sc, op: op, inputs: c.Inputs,
		ctx:   g.ctxExpr(hostRecv, tgt.layer, c.As, "setup-"+strconv.Itoa(n)),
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
	fmt.Fprintf(&g.body, "\t\t\texpect(t, %q, 0, aout, aerr, %s)\n", label, rawString(expectSpec(c.Expect)))
	if keep != "" {
		fmt.Fprintf(&g.body, "\t\t\t%s = aout\n", keep)
	}
	g.body.WriteString("\t\t}\n")
}

// toolSetupCall is a setup call on a machine client's tool (key, sc). Setup runs against the real
// components (SPEC §5.7), never the launched process's nulled operations, so it requests the Manager
// route the tool fronts under the arrange prefix (composegen.ArrangeContractPrefix: the generated routes
// over the real components, outside the null-operation middleware, the same mount a browser spec's setup
// calls), as the principal it names, outside the stimulus scope; its outcome is asserted like a step's.
//
// The route answers with the Manager's own result. An MCP client's tool answers with that result under
// "result" (the generated tool's output, mcpgen), the shape its contract states, and so the shape the
// plan's expectation of the call and any reference into its result are written in: the answer is put
// in that shape before it is asserted or kept.
func (g *goEmit) toolSetupCall(key string, sc methodcheck.ServiceContract, label string, n int, c LoweredCall, keep string) {
	op, ok := operationNamed(sc, c.Op)
	if !ok {
		g.fail(fmt.Errorf("testgen: %s: %s: operation %q is not on the contract", key, label, c.Op))
		return
	}
	name, toolShaped, err := g.arrangeRoute(key, sc, op)
	if err != nil {
		g.fail(fmt.Errorf("testgen: %s: %s: %w", key, label, err))
		return
	}
	args := fmt.Sprintf("setupArgs%d", n)
	lines, err := g.toolArgs(sc, op, c.Inputs, args, label, 0)
	if err != nil {
		g.fail(err)
		return
	}
	who := anonymousPrincipal
	if c.As != "" {
		g.usesAs = true
		who = "principal(" + strconv.Quote(c.As) + ")"
	}
	call := fmt.Sprintf("aout, aerr = scenariohost.RESTClient(t, app, %s, setupRoutes).Call(h.Context(t), %q, %s)", who, name, args)
	g.body.WriteString("\t\t{\n\t\t\tvar aout any\n\t\t\tvar aerr error\n")
	g.body.WriteString("\t\t\tfunc() {\n\t\t\t\tdefer h.BeginNonStimulus()()\n")
	lines = append(lines, call)
	if toolShaped {
		lines = append(lines, `if aerr == nil { aout = map[string]any{"result": aout} } // the tool's output shape`)
	}
	for _, l := range lines {
		fmt.Fprintf(&g.body, "\t\t\t\t%s\n", l)
	}
	g.body.WriteString("\t\t\t}()\n")
	fmt.Fprintf(&g.body, "\t\t\texpect(t, %q, 0, aout, aerr, %s)\n", label, rawString(expectSpec(c.Expect)))
	if keep != "" {
		fmt.Fprintf(&g.body, "\t\t\t%s = aout\n", keep)
	}
	g.body.WriteString("\t\t}\n")
}

// arrangeRoute is the arrange-mount route a call on machine client key's operation op requests when it
// is no stimulus (a setup call, an acceptance probe): the Manager route op fronts under
// composegen.ArrangeContractPrefix, over the real components and outside the null-operation middleware
// and the fault seam. It is registered in setupRoutes under the returned name, keyed by the client and
// the tool (two clients' tools of one name front their own routes). toolShaped reports that the answer
// is to be put in an MCP tool's output shape ({"result": …}) before it is matched or kept. The route is
// served behind the same auth edge as the stimulus routes, so the call runs as the principal it names
// (composegen's TestComposegen_ArrangeRouteServesAsTheNamedPrincipal). A client operation that fronts
// no generated Manager route is refused at generation, by intent: there is nothing real outside the
// stimulus to call, and calling the client's own surface instead would let a null run or an armed fault
// reach a setup or a probe.
func (g *goEmit) arrangeRoute(key string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation) (name string, toolShaped bool, err error) {
	route, ok := g.routes[op.Name]
	if !ok {
		return "", false, fmt.Errorf("%s is no Manager's generated route, so a call outside the stimulus cannot reach the real component", op.Name)
	}
	d, err := clientDialect(key, sc)
	if err != nil {
		return "", false, err
	}
	name = key + "." + toolName(op)
	g.setupRoutes[name] = route
	return name, d == dialectMCP && hasResult(op), nil
}

// setupRouteTable is the generated table of the arrange routes a machine client's setup calls (and an
// acceptance probe of a client) request:
// each Manager route under composegen.ArrangeContractPrefix, by tool.
func setupRouteTable(routes map[string]restRoute) string {
	var b strings.Builder
	b.WriteString("// setupRoutes is the route each setup call requests: the Manager's generated route over the real\n")
	b.WriteString("// components, outside the null-operation middleware.\nvar setupRoutes = map[string]scenariohost.Route{\n")
	for _, tool := range sortedKeys(routes) {
		fmt.Fprintf(&b, "\t%q: {Verb: %q, Path: %q},\n", tool, routes[tool].Verb, composegen.ArrangeContractPrefix+routes[tool].Path)
	}
	b.WriteString("}\n\n")
	return b.String()
}

// advanceClock moves the host clock forward; the duration is parsed here so a bad one is a generation
// error, never a test that fatals at run time.
func (g *goEmit) advanceClock(scenarioID string, v testplan.AdvanceClock) {
	d, err := time.ParseDuration(v.Duration)
	if err != nil {
		g.fail(fmt.Errorf("testgen: %s: advanceClock duration %q: %w", scenarioID, v.Duration, err))
		return
	}
	g.usesTime = true
	fmt.Fprintf(&g.body, "\t\t// env: advanceClock\n\t\th.AdvanceClock(t, time.Duration(%d)) // %s\n", int64(d), v.Duration)
}

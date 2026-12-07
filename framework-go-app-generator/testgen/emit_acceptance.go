package testgen

import (
	"bytes"
	"fmt"
	"go/format"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// emit_acceptance.go emits the use-case acceptance tests (FPC plan 4, Amendment C; SPEC §5.12) from
// `.phaseArtifacts.acceptancePlan`: a fill of the acceptance form (testplan.Form under
// testplan.AcceptanceKey), lowered by the one lowering every plan takes (Lower), its PlanLiterals
// inlined from the recorded client plans (ResolvePlanLiterals). The form's scenarios are the acceptance
// variants no single client projection covers (scenario.AcceptanceResidual); each is one use-case path
// walked through one client, every step addressed to the contract its stimulus lands on
// (LoweredStep.Contract). Nothing here binds a plan: every call, argument, expectation and principal is
// the lowering's.
//
// Two targets, chosen by the variant:
//
//   - a variant with a browser step is one Playwright spec, <UITestsDir>/acceptance/<variant>.spec.gen.ts
//     (emit_acceptance_playwright.go): a step that is not a browser gesture is an mcpCall or contractCall
//     as its actor; the browser runs as the plan's browser principal (LoweredPlan.Browser);
//   - every other variant is a Go test in internal/acceptance (this file): the app is launched once with
//     every principal of the plan allowlisted, and each (client, actor) the variant uses is a session on
//     it, over MCP (emit_acceptance_mcpwire.go) or REST (emit_acceptance_http.go).
//
// Acceptance variants are not null-discriminated (earmark E22).

// acceptanceKey names the acceptance plan wherever a component's key would appear: the scenario
// host's verdict key, the results directory, the Playwright directory and the Go package's TestMain.
const acceptanceKey = testplan.AcceptanceKey

const (
	acceptanceGoPackage = "internal/acceptance"
	acceptanceGoFile    = "acceptance_scenarios.gen_test.go"
)

// accTarget is the component one step's stimulus lands on: the contract its operation resolves on,
// and, for a client, the dialect its steps are driven in.
type accTarget struct {
	key     string
	sc      methodcheck.ServiceContract
	client  bool
	dialect dialect // meaningful when client
}

// accBound is one lowered acceptance variant paired with its projected variant: the target of each
// step, and the browser surface it drives.
type accBound struct {
	boundScenario
	targets map[int]accTarget // by step seq
	// surface is the contract key of the one browser surface the variant drives, "" when it needs no
	// browser; surfaceSC is its contract.
	surface   string
	surfaceSC methodcheck.ServiceContract
}

func (ab accBound) web() bool { return ab.surface != "" }

// isWeb: the target is a browser surface, whose steps are page actions.
func (t accTarget) isWeb() bool { return t.client && t.dialect == dialectWeb }

// emitAcceptance emits the acceptance tests of the recorded plan rec: its form lowered, its PlanLiterals
// inlined from the recorded plans.
func emitAcceptance(out *Output, cfg Config, web webEnv, routes map[string]restRoute, p methodcheck.Project, all []scenario.Scenario, rec testplan.TestPlanRecord, plans map[string]testplan.TestPlanRecord) error {
	form, err := testplan.Form(p, acceptanceKey)
	if err != nil {
		return fmt.Errorf("testgen: %s: plan form: %w", acceptanceKey, err)
	}
	lp, err := Lower(form, rec)
	if err != nil {
		return err
	}
	if lp, err = ResolvePlanLiterals(lp, plans); err != nil {
		return err
	}
	return emitAcceptanceLowered(out, cfg, web, routes, p, all, lp)
}

// emitAcceptanceLowered emits the lowered acceptance plan: the Go file of the machine-only variants and
// one Playwright spec per browser-bearing variant.
func emitAcceptanceLowered(out *Output, cfg Config, web webEnv, routes map[string]restRoute, p methodcheck.Project, all []scenario.Scenario, lp LoweredPlan) error {
	bound, err := acceptanceBound(p, all, lp)
	if err != nil {
		return err
	}
	var machine, browser []accBound
	for _, ab := range bound {
		if ab.web() {
			browser = append(browser, ab)
		} else {
			machine = append(machine, ab)
		}
	}
	if len(machine) > 0 {
		if err := emitAcceptanceGo(out, cfg, p, lp.Principals, machine, routes); err != nil {
			return err
		}
	}
	if len(browser) > 0 {
		return emitAcceptancePlaywright(out, cfg, web, routes, p, lp.Principals, browser)
	}
	return nil
}

// clientKeys is the key of every Client contract, sorted: the cover clients of the acceptance variants.
func clientKeys(contracts map[string]methodcheck.ServiceContract) []string {
	var keys []string
	for key, sc := range contracts {
		if isClient(sc) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// acceptanceBound pairs every lowered variant with the acceptance variant it is (the form's scenarios
// are those variants, in id order) and resolves each step's target.
func acceptanceBound(p methodcheck.Project, all []scenario.Scenario, lp LoweredPlan) ([]accBound, error) {
	variants := map[string]scenario.Scenario{}
	for _, v := range scenario.ForAcceptance(all, clientKeys(p.ServiceContracts)) {
		variants[v.ID] = v
	}
	out := make([]accBound, 0, len(lp.Scenarios))
	for _, ls := range lp.Scenarios {
		v, ok := variants[ls.ID]
		if !ok {
			return nil, fmt.Errorf("testgen: acceptance: the form's scenario %q is no acceptance variant of this design", ls.ID)
		}
		ab, err := bindAcceptance(p, lp, v, ls)
		if err != nil {
			return nil, err
		}
		out = append(out, ab)
	}
	return out, nil
}

// bindAcceptance pairs one lowered variant with its projection: each step with its stimulus, the
// contract operation it drives and the target it lands on, a browser step run as the plan's browser
// principal. A variant whose lowering derives a skip, or that drives an MCP App (no acceptance host
// drives one yet, earmark E28), is skipped.
func bindAcceptance(p methodcheck.Project, lp LoweredPlan, v scenario.Scenario, ls LoweredScenario) (accBound, error) {
	ab := accBound{boundScenario: boundScenario{Scenario: v, Low: ls, skip: derivedSkipReason(ls.Skip)}, targets: map[int]accTarget{}}
	if ab.skipped() {
		return ab, nil
	}
	for _, st := range ls.Steps {
		bs, t, err := bindAcceptanceStep(p, v, st)
		if err != nil {
			return ab, err
		}
		if hosted := mcpAppTarget(p, t); hosted != "" {
			return accBound{boundScenario: boundScenario{Scenario: v, Low: ls, skip: hosted}, targets: map[int]accTarget{}}, nil
		}
		if err := ab.useSurface(t, &bs, lp.Browser); err != nil {
			return ab, err
		}
		ab.Steps = append(ab.Steps, bs)
		ab.targets[st.Seq] = t
	}
	return ab, nil
}

// useSurface records the browser surface a browser step lands on (t) as the one the variant drives,
// refusing a second (the app serves one browser identity per launch), and runs the step as the plan's
// browser principal. Any other step is left as it is.
func (ab *accBound) useSurface(t accTarget, bs *boundStep, browser string) error {
	if !t.isWeb() {
		return nil
	}
	if ab.surface != "" && ab.surface != t.key {
		return fmt.Errorf("testgen: acceptance %s step %d: the variant drives two browser surfaces, %s and %s: one browser identity per launch", ab.Scenario.ID, bs.Low.Seq, ab.surface, t.key)
	}
	ab.surface, ab.surfaceSC = t.key, t.sc
	bs.Low.Principal = browser
	return nil
}

// bindAcceptanceStep pairs one lowered step with the variant's stimulus at its seq, the contract it lands
// on and the operation it drives there.
func bindAcceptanceStep(p methodcheck.Project, v scenario.Scenario, st LoweredStep) (boundStep, accTarget, error) {
	stim, ok := stimulusAt(v, st.Seq)
	if !ok {
		return boundStep{}, accTarget{}, fmt.Errorf("testgen: acceptance %s: the projection has no step %d", v.ID, st.Seq)
	}
	sc, ok := p.ServiceContracts[st.Contract]
	if !ok {
		return boundStep{}, accTarget{}, fmt.Errorf("testgen: acceptance %s step %d lands on %q, which has no service contract", v.ID, st.Seq, st.Contract)
	}
	op, ok := operationNamed(sc, st.Op)
	if !ok {
		return boundStep{}, accTarget{}, fmt.Errorf("testgen: acceptance %s step %d: operation %q is not on %s", v.ID, st.Seq, st.Op, st.Contract)
	}
	t := accTarget{key: st.Contract, sc: sc, client: isClient(sc)}
	if t.client {
		d, err := clientDialect(st.Contract, sc)
		if err != nil {
			return boundStep{}, accTarget{}, err
		}
		t.dialect = d
	}
	return boundStep{Stim: stim, Low: st, Op: op}, t, nil
}

// mcpAppTarget is why a variant whose browser surface is an MCP App is skipped ("" for any other
// surface). The acceptance Playwright spec drives the surface's own page; an MCP App has none outside a
// host, and no acceptance host drives one yet, so the spec would run the App against nothing (earmark
// E28). The platform derives the skip; the engineer never writes one.
func mcpAppTarget(p methodcheck.Project, t accTarget) string {
	if !t.isWeb() {
		return ""
	}
	if _, s, ok := p.ClientSurface(t.key); ok && inHost(s) {
		return fmt.Sprintf("runs through the MCP App %s, which no acceptance host drives yet (earmark E28)", t.key)
	}
	return ""
}

// probeTarget is the client a probe's component names, with its dialect; ok is false for a component
// that is no client (or has no contract).
func probeTarget(contracts map[string]methodcheck.ServiceContract, component string) (accTarget, bool, error) {
	key, sc, ok := findContractIn(contracts, component)
	if !ok || !isClient(sc) {
		return accTarget{}, false, nil
	}
	d, err := clientDialect(key, sc)
	return accTarget{key: key, sc: sc, client: true, dialect: d}, err == nil, err
}

// ---- the Go half ----

// accGoEmit is the emission of the machine-only variants: a machine client's file shape, whose
// subject is the launched app, with the steps addressed per client.
type accGoEmit struct {
	*goEmit
	plan componentPlan
	rest map[string]bool // the REST clients the file calls, for their route tables
	mcp  map[string]bool
}

// emitAcceptanceGo emits internal/acceptance/acceptance_scenarios.gen_test.go: one test per variant.
func emitAcceptanceGo(out *Output, cfg Config, p methodcheck.Project, principals map[string]methodcheck.TestPrincipal, variants []accBound, routes map[string]restRoute) error {
	plan := componentPlan{Key: acceptanceKey, Principals: principals}
	for _, ab := range variants {
		plan.Scenarios = append(plan.Scenarios, ab.boundScenario)
	}
	g, err := newGoEmit(cfg, acceptanceGoPackage, []componentPlan{plan}, p.ServiceContracts)
	if err != nil {
		return err
	}
	g.tools = true
	// The file reaches the app over the wire and never imports its own package.
	delete(g.aliases, g.pkg)
	if err := g.claimPlan(plan); err != nil {
		return err
	}
	a := &accGoEmit{goEmit: g, plan: plan, rest: map[string]bool{}, mcp: map[string]bool{}}
	for _, ab := range variants {
		if !ab.skipped() {
			g.subject = true
		}
		a.emitScenario(ab)
	}
	if g.err != nil {
		return g.err
	}
	src, err := a.file(routes)
	if err != nil {
		return err
	}
	out.Generated[path.Join(acceptanceGoPackage, acceptanceGoFile)] = src
	return nil
}

// emitScenario emits one variant as a test: launch the app with every principal of the plan
// allowlisted, open one session per (client, actor) the variant uses, run the setup and environment,
// then each step and its probes.
func (a *accGoEmit) emitScenario(ab accBound) {
	g, bs := a.goEmit, ab.boundScenario
	name := g.testName(a.plan, bs.Scenario.ID)
	fmt.Fprintf(&g.body, "// %s — %s (use case %s; path %s).\n", name, bs.Scenario.Title, bs.Scenario.UseCase, strings.Join(bs.Scenario.Path, " → "))
	fmt.Fprintf(&g.body, "func %s(t *testing.T) {\n", name)
	g.body.WriteString("\th := scenariohost.Start(t)\n")
	fmt.Fprintf(&g.body, "\th.RunScenario(t, %q, %q, func(t *testing.T) {\n", acceptanceKey, bs.Scenario.ID)
	if bs.skipped() {
		fmt.Fprintf(&g.body, "\t\tt.Skip(%q)\n", bs.skip)
		g.body.WriteString("\t})\n}\n\n")
		return
	}
	fmt.Fprintf(&g.body, "\t\tapp := h.LaunchDevstack(t, \"\"%s)\n", g.launchArgs(a.plan, bs))
	sessions := a.sessionsOf(ab)
	if len(sessions) == 0 {
		g.body.WriteString("\t\t_ = app // no step or probe goes through a client\n")
	}
	for _, s := range sessions {
		a.openSession(s)
	}
	g.emitArrange(a.plan, bs)
	d := accDialect{a: a, ab: ab}
	for _, st := range bs.Steps {
		g.emitStep(d, a.plan, bs, st)
	}
	g.body.WriteString("\t})\n}\n\n")
}

// accSession is one session on the launched app: a client reached as an actor ("" is the anonymous
// identity).
type accSession struct {
	client  string
	sc      methodcheck.ServiceContract
	dialect dialect
	actor   string
}

func (s accSession) variable() string {
	v := "session" + exportName(ident(s.client))
	if s.actor != "" {
		v += "As" + exportName(ident(s.actor))
	}
	return v
}

// sessionsOf is every session the variant's steps and probes call through, in first-use order.
func (a *accGoEmit) sessionsOf(ab accBound) []accSession {
	var out []accSession
	seen := map[string]bool{}
	add := func(s accSession) {
		if !seen[s.variable()] {
			seen[s.variable()] = true
			out = append(out, s)
		}
	}
	for _, st := range ab.Steps {
		if t := ab.targets[st.Low.Seq]; t.client {
			add(accSession{client: t.key, sc: t.sc, dialect: t.dialect, actor: st.Low.Principal})
		}
		for _, pr := range st.Low.Probes {
			if s, ok := a.probeSession(pr); ok {
				add(s)
			}
		}
	}
	return out
}

// probeSession is the session a probe of a client calls through, as the actor it runs as.
func (a *accGoEmit) probeSession(pr LoweredProbe) (accSession, bool) {
	t, ok, err := probeTarget(a.contracts, pr.Component)
	if err != nil {
		a.fail(err)
	}
	if !ok {
		return accSession{}, false
	}
	return accSession{client: t.key, sc: t.sc, dialect: t.dialect, actor: pr.As}, true
}

// who is the Principal expression a session is opened as.
func (a *accGoEmit) who(actor string) string {
	if actor == "" {
		return anonymousPrincipal
	}
	a.usesAs = true
	return "principal(" + strconv.Quote(actor) + ")"
}

// openSession emits the session's declaration: the client's own dialect, over the launched app.
func (a *accGoEmit) openSession(s accSession) {
	switch s.dialect {
	case dialectREST:
		a.rest[s.client] = true
		fmt.Fprintf(&a.body, "\t\t%s\n", restSessionLine(s, a.who(s.actor)))
	case dialectMCP:
		a.mcp[s.client] = true
		fmt.Fprintf(&a.body, "\t\t%s\n", mcpSessionLine(s, a.who(s.actor)))
	case dialectWeb:
		a.fail(fmt.Errorf("testgen: acceptance: %s is a browser surface: a variant that drives it is a Playwright spec, never a Go test", s.client))
	}
}

// accDialect drives each step through the client its stimulus lands on, or in process when it lands
// on a component below the clients (an event entering the system).
type accDialect struct {
	a  *accGoEmit
	ab accBound
}

func (d accDialect) stepComment(st boundStep, bs boundScenario) string {
	t := d.ab.targets[st.Low.Seq]
	how := "in process on " + t.key
	switch {
	case t.client && t.dialect == dialectMCP:
		how = "tool " + toolName(st.Op) + " of " + t.key
	case t.client:
		how = "route " + toolName(st.Op) + " of " + t.key
	}
	return fmt.Sprintf("step %d: %s → %s (node %s%s)", st.Low.Seq, st.Op.Name, how, st.Stim.Node, guardNote(bs.Scenario))
}

func (d accDialect) stepCall(plan componentPlan, bs boundScenario, st boundStep, out, errVar string) []string {
	g := d.a.goEmit
	seq := st.Low.Seq
	t := d.ab.targets[seq]
	if t.client {
		args := fmt.Sprintf("args%d", seq)
		lines, err := g.toolArgs(t.sc, st.Op, st.Low.Inputs, args, bs.Scenario.ID, seq)
		if err != nil {
			g.fail(err)
			return nil
		}
		session := accSession{client: t.key, actor: st.Low.Principal}.variable()
		return append(lines, fmt.Sprintf("%s, %s = %s.Call(h.Context(t), %q, %s)", out, errVar, session, toolName(st.Op), args))
	}
	tgt, err := g.targetFor(t.key)
	if err != nil {
		g.fail(err)
		return nil
	}
	call := directCall{
		recv: tgt.construct(), alias: tgt.alias, sc: tgt.sc, op: st.Op, inputs: st.Low.Inputs,
		ctx:   g.ctxExpr(hostRecv, tgt.layer, st.Low.Principal, strconv.Itoa(seq)),
		inVar: fmt.Sprintf("in%d", seq), scenario: bs.Scenario.ID, seq: seq,
	}
	return g.directLines(call, func(c string) string { return assignStmt(st.Op, c, out, errVar) })
}

// probeBody is the closure of a probe: a call through the probed client's session as the probe's actor,
// or a direct call on the component as that actor.
func (d accDialect) probeBody(plan componentPlan, bs boundScenario, st boundStep, n int, pr LoweredProbe) []string {
	g := d.a.goEmit
	seq := st.Low.Seq
	key, sc, ok := findContractIn(g.contracts, pr.Component)
	if !ok {
		g.fail(fmt.Errorf("testgen: acceptance %s step %d probe %d: component %q has no service contract to call", bs.Scenario.ID, seq, n, pr.Component))
		return nil
	}
	op, ok := operationNamed(sc, pr.Op)
	if !ok {
		g.fail(fmt.Errorf("testgen: acceptance %s step %d probe %d: operation %q is not on %s", bs.Scenario.ID, seq, n, pr.Op, key))
		return nil
	}
	actor := pr.As
	if isClient(sc) {
		lines, err := g.toolArgs(sc, op, pr.Inputs, "args", bs.Scenario.ID, seq)
		if err != nil {
			g.fail(err)
			return nil
		}
		session := accSession{client: key, actor: actor}.variable()
		lines = append([]string{probeOpen}, lines...)
		return append(lines, fmt.Sprintf("return %s.Call(%s.Context(t), %q, args)", session, probeRecv, toolName(op)))
	}
	tgt, err := g.targetFor(pr.Component)
	if err != nil {
		g.fail(err)
		return nil
	}
	call := directCall{
		recv: tgt.construct(), alias: tgt.alias, sc: tgt.sc, op: op, inputs: pr.Inputs,
		ctx:   g.ctxExpr(probeRecv, tgt.layer, actor, fmt.Sprintf("%d.%d", seq, n)),
		inVar: "in", scenario: bs.Scenario.ID, seq: seq,
	}
	return append([]string{probeOpen}, g.directLines(call, func(c string) string { return returnStmt(op, c) })...)
}

// file assembles the generated file: header, package clause, imports, TestMain, the tests, and, when
// any variant runs, the principals, one route table per REST client and the assertion helpers.
func (a *accGoEmit) file(routes map[string]restRoute) ([]byte, error) {
	g := a.goEmit
	var b bytes.Buffer
	b.WriteString(genHeader + "\n")
	b.WriteString("// Source: project.json .phaseArtifacts.acceptancePlan × scenario.ForAcceptance(every client)\n")
	fmt.Fprintf(&b, "\npackage %s_test\n\n", g.pkg)
	g.writeImports(&b, g.toolsImports())
	fmt.Fprintf(&b, "func TestMain(m *testing.M) { scenariohost.Main(m, %s) }\n\n", strconv.Quote(acceptanceKey))
	b.Write(g.body.Bytes())
	if g.subject {
		if err := a.helpers(&b, routes); err != nil {
			return nil, err
		}
	}
	src, err := format.Source(b.Bytes())
	if err != nil {
		return nil, fmt.Errorf("testgen: acceptance: generated file does not format: %w\n%s", err, b.String())
	}
	return src, nil
}

// helpers writes the principals, the route table of each REST client the file calls, and the
// assertion helpers. The code match is the REST one when any REST client is called: it accepts the
// error text an MCP tool carries as well.
func (a *accGoEmit) helpers(b *bytes.Buffer, routes map[string]restRoute) error {
	g := a.goEmit
	if g.usesAs {
		writePrincipalTable(b, g.principals)
	}
	for _, key := range sortedKeys(a.rest) {
		table, err := acceptanceRouteTable(key, g.contracts[key], routes)
		if err != nil {
			return err
		}
		b.WriteString(table)
	}
	fmt.Fprintf(b, expectHelpers, "`")
	b.WriteString(refHelpers)
	b.WriteString(errorHasCodeHelper(len(a.rest) > 0))
	b.WriteString(matchHelpers)
	return nil
}

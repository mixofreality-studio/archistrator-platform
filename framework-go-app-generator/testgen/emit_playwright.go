package testgen

import (
	_ "embed" // tsRuntimeSource
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// tsRuntimeSource is the runtime every generated spec of a surface imports (installLatency, immediate,
// arrange, probe, assertNever): one source, type-checked on its own, copied unchanged beside the specs.
//
//go:embed tsruntime/runtime.ts
var tsRuntimeSource string

// emitPlaywright emits one web client's Playwright tests under <UITestsDir>/<component>/. Nothing is
// agent-owned and nothing in a spec is chosen by an agent but the typed record:
//
//   - elements.gen.ts: the UI design's inventory and `locate`, the role/name locator of every element;
//   - runtime.gen.ts: the shared runtime (latency, immediacy, arrange, probe);
//   - surface.spec.gen.ts: every element the design names is on its screen, checked before any scenario;
//   - <scenario>.spec.gen.ts: one spec per scenario;
//   - the generated config and results reporter.
func emitPlaywright(out *Output, cfg Config, web webEnv, plan componentPlan) error {
	dir := path.Join(cfg.UITestsDir, plan.Key)
	design := methodcheck.UIDesignRecord{Surface: plan.Key}
	if plan.Design != nil {
		design = *plan.Design
	}
	if err := checkWithin(design); err != nil {
		return fmt.Errorf("testgen: %s: %w", plan.Key, err)
	}
	if err := refuseElementlessScreens(plan.Key, design); err != nil {
		return err
	}
	for _, bs := range plan.Scenarios {
		if err := emitScenarioSpec(out, dir, web, plan, design, bs); err != nil {
			return err
		}
	}
	out.Generated[path.Join(dir, "elements.gen.ts")] = []byte(elementsTS(plan.Key, plan.Surface, design))
	out.Generated[path.Join(dir, "runtime.gen.ts")] = []byte(genHeader + "\n" + tsRuntimeSource)
	out.Generated[path.Join(dir, "surface.spec.gen.ts")] = []byte(surfaceSpecTS(plan.Key, plan.Surface, design))
	out.Generated[path.Join(dir, "playwright.config.gen.ts")] = []byte(playwrightConfig(playwrightResultsDir(plan.Key)))
	out.Generated[path.Join(dir, "reporter.gen.ts")] = []byte(playwrightReporter)
	return nil
}

// emitScenarioSpec emits one scenario's spec under dir.
func emitScenarioSpec(out *Output, dir string, web webEnv, plan componentPlan, design methodcheck.UIDesignRecord, bs boundScenario) error {
	if plan.Design == nil && !bs.skipped() && len(bs.Steps) > 0 {
		return fmt.Errorf("testgen: %s %s: no uiDesign is recorded for the surface, so no element can be located: record its UI design (screens and elements) first", plan.Key, bs.Scenario.ID)
	}
	if err := refuseAdvanceClock(plan.Key, bs); err != nil {
		return err
	}
	spec, warnings, err := playwrightSpec(plan, bs, design, web)
	if err != nil {
		return fmt.Errorf("testgen: %s %s: %w", plan.Key, bs.Scenario.ID, err)
	}
	out.Warnings = append(out.Warnings, warnings...)
	out.Generated[path.Join(dir, bs.Scenario.ID+".spec.gen.ts")] = []byte(spec)
	return nil
}

// refuseAdvanceClock refuses a browser scenario whose environment advances the clock. The clock moves
// only on the scenario host; the booted server's components read real time, so the step would do nothing
// to the app under test and the scenario would assert against a world it did not set up. Never skipped,
// never emitted: earmark E17 is a model-declared clock for the composition root.
func refuseAdvanceClock(key string, bs boundScenario) error {
	for _, e := range bs.Low.Env {
		if _, ok := e.(testplan.AdvanceClock); ok {
			return fmt.Errorf("testgen: %s scenario %q takes advanceClock, which a booted server cannot honour yet (E17); set state up through a setup call instead", key, bs.Scenario.ID)
		}
	}
	return nil
}

// refuseElementlessScreens: the surface check opens each screen's route and asserts its elements
// are there; a screen with none would open a route and assert nothing, a test that cannot fail.
func refuseElementlessScreens(key string, design methodcheck.UIDesignRecord) error {
	for _, s := range design.Screens {
		if len(s.Elements) == 0 {
			return fmt.Errorf("testgen: %s: screen %q has no elements, so its surface test would assert nothing: give it the elements a user sees on %s, or drop the screen", key, s.ID, s.Route)
		}
	}
	return nil
}

// specWriter builds one scenario's spec: the body, and which runtime names the body used so the
// import line names exactly those.
type specWriter struct {
	b      strings.Builder
	plan   componentPlan
	design methodcheck.UIDesignRecord
	byID   map[string]methodcheck.UIElement
	web    webEnv
	uses   map[string]bool // names the body used: runtime names, plus "expect" and "locate"
	// asProp spells the `as` property of a call made as a plan principal (", as: ..."), or "" for none.
	// A spec that declares the principals' subjects (an acceptance spec) supplies its own; the default
	// is the principal's subject as a literal.
	asProp func(principal string) string
	// warnings are conditions the emitter tolerates but names.
	warnings []string
	// armsFault: the arrange armed a failNext, so the spec ends with the untaken-fault check.
	armsFault bool
}

func (w *specWriter) use(name string) { w.uses[name] = true }

func (w *specWriter) line(format string, args ...any) {
	fmt.Fprintf(&w.b, "  "+format+"\n", args...)
}

// playwrightSpec is one scenario's spec: the latency, the setup and environment, the entry screen (the
// form's generated precondition), then per step its actions each followed by what a user sees the instant
// it lands (Layer A, asserted immediately), the replies it observes (an Immediate reply's under the
// immediate timeout), and the probes. The warnings it returns name what it tolerated.
//
// Both arms carry the 'scenario' annotation, because reporter.gen.ts keys
// results.json by it and would otherwise fall back to the display title: the
// live test pushes it first thing in the body (so a failing step keeps it),
// the skipped test declares it statically through test.skip's details
// argument (Playwright ≥1.42 TestDetails), since a skipped body never runs.
func playwrightSpec(plan componentPlan, bs boundScenario, design methodcheck.UIDesignRecord, web webEnv) (string, []string, error) {
	id := bs.Scenario.ID
	title := tsStr(id + " — " + bs.Scenario.Title)
	annotation := fmt.Sprintf("{ type: 'scenario', description: %s }", tsStr(id))
	if bs.skipped() {
		return genHeader + "\n" + fmt.Sprintf("// Source: project.json .phaseArtifacts.testPlan.%s × scenario.ForComponentAs(%s, client)\n", plan.Key, tsStr(plan.Key)) +
			"import { test } from '@playwright/test';\n\n" +
			fmt.Sprintf("// skipped: %s\ntest.skip(%s, { annotation: %s }, async () => {});\n", bs.skip, title, annotation), nil, nil
	}
	w := &specWriter{plan: plan, design: design, web: web, uses: map[string]bool{}, byID: map[string]methodcheck.UIElement{}}
	for _, e := range designElements(design) {
		w.byID[e.ID] = e
	}
	fmt.Fprintf(&w.b, "test(%s, async ({ page }, testInfo) => {\n", title)
	w.line("testInfo.annotations.push(%s);", annotation)
	w.use("installLatency")
	w.line("await installLatency(page, Number(process.env.AIARCH_UI_LATENCY_MS ?? 1500));")
	if err := w.arrange(bs); err != nil {
		return "", nil, err
	}
	w.openEntry(bs.Low.Entry)
	for _, st := range bs.Steps {
		if err := w.step(st); err != nil {
			return "", nil, fmt.Errorf("step %d: %w", st.Low.Seq, err)
		}
	}
	w.settleFaults()
	w.b.WriteString("});\n")
	return w.file(), w.warnings, nil
}

// file is the spec: header, imports (only what the body used), body.
func (w *specWriter) file() string {
	var b strings.Builder
	b.WriteString(genHeader + "\n")
	fmt.Fprintf(&b, "// Source: project.json .phaseArtifacts.testPlan.%s × scenario.ForComponentAs(%s, client)\n", w.plan.Key, tsStr(w.plan.Key))
	if w.uses["settled"] {
		b.WriteString(settledHeader)
	}
	playwright := []string{"test"}
	if w.uses["expect"] {
		playwright = append(playwright, "expect")
	}
	fmt.Fprintf(&b, "import { %s } from '@playwright/test';\n", strings.Join(playwright, ", "))
	if w.uses["locate"] {
		b.WriteString("import { locate } from './elements.gen';\n")
	}
	var names []string
	for n := range w.uses {
		if n != "expect" && n != "locate" {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	if len(names) > 0 {
		fmt.Fprintf(&b, "import { %s } from './runtime.gen';\n", strings.Join(names, ", "))
	}
	b.WriteString("\n" + w.b.String())
	return b.String()
}

// arrange emits the scenario's setup calls, then its environment, ahead of the first action. A setup
// call goes to the component's generated REST route on the real component (tsruntime's arrange, through
// /__scenariohost/contractCall); failNext is the scenario host's, performed through the local profile's
// /__scenariohost endpoint. advanceClock never reaches here: refuseAdvanceClock refused it. A setup call
// whose result a later argument reads keeps it (setupVar), declared only then.
func (w *specWriter) arrange(bs boundScenario) error {
	read := setupResultsRead(bs)
	for i, c := range bs.Low.Setup {
		n := i + 1
		w.line("// setup %d: %s.%s", n, c.Component, c.Op)
		call, err := w.contractCall(c.Component, c.Op, c.Inputs, c.Expect)
		if err != nil {
			return fmt.Errorf("setup %d: %w", n, err)
		}
		w.use("arrange")
		if read[n] {
			w.line("const %s = await arrange(testInfo, { kind: 'contractCall', %s%s }, true);", setupVar(n), call, w.callAs(c.As))
			continue
		}
		w.line("await arrange(testInfo, { kind: 'contractCall', %s%s });", call, w.callAs(c.As))
	}
	for _, e := range bs.Low.Env {
		literal, err := w.envLiteral(e)
		if err != nil {
			return err
		}
		w.use("arrange")
		w.line("// env")
		w.line("await arrange(testInfo, %s);", literal)
	}
	return nil
}

// envLiteral is one environment step as the runtime's ArrangeCall literal. The switch is exhaustive over
// the sealed EnvStep and has no default, so gochecksumtype fails the build of a step nobody emits. A
// failNext names the System component; the server's fault seam takes the fault by its contract key.
func (w *specWriter) envLiteral(e testplan.EnvStep) (string, error) {
	switch v := e.(type) {
	case testplan.AdvanceClock:
		return "", fmt.Errorf("advanceClock (%s) is refused for a browser scenario (E17)", v.Duration)
	case testplan.FailNext:
		key, _, ok := findContractIn(w.web.contracts, v.Component)
		if !ok {
			return "", fmt.Errorf("failNext %s.%s: the component has no service contract, so no fault seam takes it", v.Component, v.Op)
		}
		w.armsFault = true
		every := ""
		if v.Every {
			every = ", every: true"
		}
		return "{ kind: 'failNext', component: " + tsStr(key) + ", operation: " + tsStr(v.Op) + ", errorCode: " + tsStr(v.Code) + every + " }", nil
	}
	return "", fmt.Errorf("unknown environment step %T", e)
}

// settleFaults ends a spec that armed a fault with the untaken-fault check (tsruntime's settleFaults, the
// scenario host's POST /settleFaults): a fault no call took fails the spec, as Host.FailNext fails a Go
// test, so a fault aimed at a call the path never makes is not a scenario that passed on the side.
func (w *specWriter) settleFaults() {
	if !w.armsFault {
		return
	}
	w.use("settleFaults")
	w.line("// every fault arranged was taken")
	w.line("await settleFaults(testInfo);")
}

// openEntry opens the surface's entry screen (the form's generated precondition, from
// HarnessCapabilities.BrowserEntry) before the first step: the page a spec gets is blank.
func (w *specWriter) openEntry(route string) {
	if route == "" {
		return
	}
	if inHost(w.plan.Surface) {
		w.use("openApp")
	}
	w.line("// the entry screen")
	w.line("await %s;", openScreen(w.plan.Surface, route))
}

// contractCall spells a call on a Manager operation's generated route, or on the route a REST client's
// operation requests: `verb, path, args, expect`. Arguments are the inputs the route reads (tsCallArgs).
func (w *specWriter) contractCall(component, operation string, inputs []LoweredArg, want testplan.Fill) (string, error) {
	key, sc, ok := findContractIn(w.web.contracts, component)
	if !ok {
		return "", fmt.Errorf("component %q has no service contract to call", component)
	}
	op, ok := operationNamed(sc, operation)
	if !ok {
		return "", fmt.Errorf("operation %q is not on %s", operation, key)
	}
	route, ok := w.web.routeOf(key, sc, op)
	if !ok {
		return "", fmt.Errorf("%s.%s is no Manager's generated route, so a browser test cannot call it", component, operation)
	}
	args, threaded, err := tsCallArgs(sc, op, inputs)
	if err != nil {
		return "", fmt.Errorf("%s.%s: %w", component, operation, err)
	}
	if threaded {
		w.use("resultAt")
	}
	exp, err := tsExpect(want)
	if err != nil {
		return "", fmt.Errorf("%s.%s: %w", component, operation, err)
	}
	return fmt.Sprintf("verb: %s, path: %s, args: %s, expect: %s%s", tsStr(route.Verb), tsStr(route.Path), args, exp, toolShaped(key, sc, op)), nil
}

// setupResultsRead is the set of setup calls (1-based) whose result some argument of the scenario reads.
func setupResultsRead(bs boundScenario) map[int]bool {
	read := map[int]bool{}
	for _, list := range argLists(bs) {
		for _, a := range list.args {
			if _, n, ok := setupRef(a); ok {
				read[n] = true
			}
		}
	}
	return read
}

// tsCallArgs is a call's arguments as a TypeScript expression: the JSON object of its literal inputs,
// with each input that reads an earlier setup call's result threaded in from the variable that call's
// result was kept in (arrange's answer, read by the runtime's resultAt). A browser spec keeps no other
// result: a reference to a step's or a probe's is an error. threaded reports an input threaded in.
func tsCallArgs(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, inputs []LoweredArg) (args string, threaded bool, err error) {
	args, refs, err := inputsJSON(sc, op, inputs)
	if err != nil || len(refs) == 0 {
		return args, false, err
	}
	parts := []string{"..." + args}
	for _, p := range op.Params {
		arg, ok := argNamed(inputs, p.Name)
		if !ok {
			continue
		}
		ref, n, isSetup := setupRef(arg)
		if !isSetup {
			if r, isRef := arg.(ArgRef); isRef {
				return "", false, fmt.Errorf("argument %q reads the result of %s: a browser spec keeps no result but a setup call's", p.Name, refReads(r.From))
			}
			continue
		}
		parts = append(parts, fmt.Sprintf("%s: resultAt(%s, %s, %s)", tsStr(p.Name), setupVar(n), tsPath(ref.Path), tsStr(fmt.Sprintf("setup %d", n))))
	}
	return "{ " + strings.Join(parts, ", ") + " }", true, nil
}

// tsPath spells a ref's path as the array resultAt walks: a member name as a string, an index as a number.
func tsPath(path []testplan.PathSeg) string {
	parts := make([]string, 0, len(path))
	for _, seg := range path {
		switch s := seg.(type) {
		case testplan.Member:
			parts = append(parts, tsStr(s.Name))
		case testplan.Index:
			parts = append(parts, strconv.Itoa(s.N))
		}
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// callAs is the `as` property of a call made as the plan principal (X-Dev-Principal: its subject, which
// the launch allowlists); "" makes the call as the run's process principal.
func (w *specWriter) callAs(principal string) string {
	switch {
	case principal == "":
		return ""
	case w.asProp != nil:
		return w.asProp(principal)
	}
	return ", as: " + tsStr(w.plan.Principals[principal].Subject)
}

// tsExpect is a call's expectation as the runtime's Expectation literal: the fill flattened to
// {kind, value|code}, which the runtime switches over exhaustively. A returns value is JSON, and so
// already a TypeScript literal. A nil expectation is an error: a call that asserts nothing proves nothing.
func tsExpect(e testplan.Fill) (string, error) {
	switch v := e.(type) {
	case testplan.Returns:
		if len(v.Value) == 0 {
			return "", fmt.Errorf("a returns expectation carries no value")
		}
		return "{ kind: 'returns', value: " + string(v.Value) + " }", nil
	case testplan.Fails:
		return "{ kind: 'fails', code: " + tsStr(v.Code) + " }", nil
	case testplan.Succeeds:
		return "{ kind: 'succeeds' }", nil
	case nil:
	case testplan.Literal, testplan.Ref, testplan.Omit, testplan.Choose, testplan.Principal, testplan.UIActions,
		testplan.UIObservations, testplan.Setup, testplan.Env, testplan.Subjects:
		return "", fmt.Errorf("a %T is no call outcome", e)
	}
	return "", fmt.Errorf("the call has no expectation: a test with no assertion proves nothing")
}

// step emits one browser step: its actions, each followed by what the user sees the instant it lands
// (Layer A), then the replies it observes. A browser step states no outcome of its own (its expect hole
// accepts nothing) and has no probe (a Client has no effect hole).
func (w *specWriter) step(st boundStep) error {
	w.line("// step %d: %s (node %s)", st.Low.Seq, st.Op.Name, st.Stim.Node)
	if err := w.ui(st.Low.UI); err != nil {
		return err
	}
	if len(st.Low.Probes) > 0 {
		return fmt.Errorf("a browser step has no probe: the form gives a Client no effect hole")
	}
	return nil
}

// ui emits a browser step's gesture, each action followed by its Layer A, then its replies' observables.
func (w *specWriter) ui(ui *LoweredUI) error {
	if ui == nil {
		return nil
	}
	for _, a := range ui.Actions {
		if err := w.action(a); err != nil {
			return err
		}
	}
	// The step's own answer to the asker (an Immediate reply's observables) first, right after the
	// gesture; then what follows from the server's work, under the default timeout; then the final page.
	if err := w.observables(ui, true); err != nil {
		return err
	}
	if err := w.observables(ui, false); err != nil {
		return err
	}
	return w.finalPage(ui)
}

// settledHeader is the harness limit a spec that waits for the page to settle states up front.
const settledHeader = `// A step's final page is asserted once the page's API calls have settled (runtime settled): none in
// flight for AIARCH_UI_SETTLE_MS. An event stream (the MCP client's GET /mcp) is not waited for. A page
// that polls faster than that window, or holds a long-lived fetch that is not an event stream, never
// settles, and its step fails on the wait.
`

// finalPage re-asserts the step's final page (its Final observations) once the step's calls have
// completed: settled waits until installLatency's tracked API calls of the page are none in flight for a
// quiet window, then every final observation is asserted, in reply order, under the short atRest timeout.
// The assertions before it retry, so one run passing through every state satisfies them all; this one
// holds only on the page the step ends on, which an implementation ignoring a decision cannot make two
// different pages for one gesture.
func (w *specWriter) finalPage(ui *LoweredUI) error {
	if !slices.Contains(ui.Final, true) {
		return nil
	}
	w.use("settled")
	w.line("// the final page: the step's calls completed, it ends on what its last replies show")
	w.line("await settled(page);")
	for i, o := range ui.Observations {
		if !ui.Final[i] {
			continue
		}
		if err := w.assertion(o, timeoutAtRest); err != nil {
			return err
		}
	}
	return nil
}

// observables emits the step's observables whose Immediate flag is immediate, in order.
func (w *specWriter) observables(ui *LoweredUI, immediate bool) error {
	for i, o := range ui.Observations {
		if ui.Immediate[i] != immediate {
			continue
		}
		if err := w.observable(o, immediate); err != nil {
			return err
		}
	}
	return nil
}

// action emits one page action followed by Layer A: what the user sees the instant the action lands,
// asserted under the immediate timeout, with the server's answers held back by the latency the spec
// installed.
func (w *specWriter) action(a methodcheck.UIAction) error {
	if t, ok := methodcheck.ActionTarget(a); ok {
		if err := w.known(t); err != nil {
			return err
		}
		w.useLocate()
	}
	if _, ok := a.(methodcheck.UINavigate); ok && inHost(w.plan.Surface) {
		w.use("openApp")
	}
	w.line("await %s;", playwrightActionLine(a, w.plan.Surface))
	for _, o := range methodcheck.LayerAObservables(a) {
		w.use("immediate")
		w.useObservable(o)
		w.line("await %s;", observableLine(o, timeoutImmediate, w.plan.Surface))
	}
	return nil
}

// observable emits one assertion: an Immediate reply's under the immediate timeout (the step's own
// answer to the asker, right after the gesture), any other under the default timeout.
func (w *specWriter) observable(o methodcheck.UIObservable, immediate bool) error {
	timeout := timeoutDefault
	if immediate {
		timeout = timeoutImmediate
	}
	return w.assertion(o, timeout)
}

// assertion emits one assertion of o under the named timeout (timeoutDefault, timeoutImmediate,
// timeoutAtRest), refusing a target the design does not have and a url observable in an MCP App.
func (w *specWriter) assertion(o methodcheck.UIObservable, timeout string) error {
	if t, ok := methodcheck.ObservableTarget(o); ok {
		if err := w.known(t); err != nil {
			return err
		}
	}
	if _, isURL := o.(methodcheck.UIURL); isURL && inHost(w.plan.Surface) {
		return fmt.Errorf("surface %s is an MCP App, which has no address bar: a url observable cannot be asserted; observe what the user sees on the screen instead", w.plan.Key)
	}
	w.useObservable(o)
	if timeout != timeoutDefault {
		w.use(timeout)
	}
	w.line("await %s;", observableLine(o, timeout, w.plan.Surface))
	return nil
}

// useObservable records the names an assertion on o spells: expect, and locate when it has a target.
func (w *specWriter) useObservable(o methodcheck.UIObservable) {
	w.use("expect")
	if _, ok := methodcheck.ObservableTarget(o); ok {
		w.useLocate()
	}
}

// useLocate records the names a located element spells: locate, and the frame an MCP App's elements
// are found in.
func (w *specWriter) useLocate() {
	w.use("locate")
	if inHost(w.plan.Surface) {
		w.use("appFrame")
	}
}

// inHost reports a surface whose app runs inside the harness MCP host's iframe (an mcpApp): its
// elements are located in that frame and it opens a screen through the host, not by an address.
func inHost(s methodcheck.Surface) bool { return s == methodcheck.SurfaceMCPApp }

// openScreen spells opening a screen by its route: an MCP App has no address bar, so the harness host
// opens it (openApp); a web surface is navigated to.
func openScreen(s methodcheck.Surface, route string) string {
	if inHost(s) {
		return "openApp(page, " + tsStr(route) + ")"
	}
	return "page.goto(" + tsStr(route) + ")"
}

// hostRoot is what a spec locates elements in: the page, or an MCP App's frame inside the host's page.
func hostRoot(s methodcheck.Surface) string {
	if inHost(s) {
		return "appFrame(page)"
	}
	return "page"
}

// known refuses a target the surface's design does not have: the locator would be built from nothing.
func (w *specWriter) known(t methodcheck.UITarget) error {
	if _, ok := w.byID[t.Element]; !ok {
		return fmt.Errorf("element %q is not in the uiDesign of surface %s", t.Element, w.plan.Key)
	}
	return nil
}

// playwrightActionLine spells one UIAction as a page action on the located element. check/uncheck use
// Playwright's check()/uncheck(), which fail unless the control flips on the click itself. The switch is
// exhaustive over the sealed UIAction (gochecksumtype).
func playwrightActionLine(a methodcheck.UIAction, s methodcheck.Surface) string {
	root := hostRoot(s)
	switch v := a.(type) {
	case methodcheck.UINavigate:
		return openScreen(s, v.Route)
	case methodcheck.UIClick:
		return byElement(root, v.Target) + ".click()"
	case methodcheck.UIDblclick:
		return byElement(root, v.Target) + ".dblclick()"
	case methodcheck.UIFill:
		return byElement(root, v.Target) + ".fill(" + tsStr(v.Value) + ")"
	case methodcheck.UIPress:
		return byElement(root, v.Target) + ".press(" + tsStr(v.Key) + ")"
	case methodcheck.UICheck:
		return byElement(root, v.Target) + ".check()"
	case methodcheck.UIUncheck:
		return byElement(root, v.Target) + ".uncheck()"
	case methodcheck.UIHover:
		return byElement(root, v.Target) + ".hover()"
	case methodcheck.UISelect:
		return byElement(root, v.Target) + ".selectOption(" + tsStr(v.Option) + ")"
	}
	panic("unreachable: sealed UIAction")
}

// playwrightMatcher is the matcher call of an observable that asserts one state of an element and
// carries no operand besides the optional timeout.
type playwrightMatcher struct {
	call string   // ".toBeChecked", ".not.toBeChecked"
	args []string // operands, before the timeout
}

var playwrightStateMatchers = map[methodcheck.UIObservableKind]playwrightMatcher{
	methodcheck.UIObservableVisible:   {call: ".toBeVisible"},
	methodcheck.UIObservableHidden:    {call: ".toBeHidden"},
	methodcheck.UIObservableAbsent:    {call: ".toHaveCount", args: []string{"0"}},
	methodcheck.UIObservableChecked:   {call: ".toBeChecked"},
	methodcheck.UIObservableUnchecked: {call: ".not.toBeChecked"},
	methodcheck.UIObservableEnabled:   {call: ".toBeEnabled"},
	methodcheck.UIObservableDisabled:  {call: ".toBeDisabled"},
	methodcheck.UIObservableFocused:   {call: ".toBeFocused"},
}

// The timeouts an assertion is spelled under: the matcher's default (the server's answers may take
// their time), the runtime's immediate (what the user sees the instant an action lands), and its atRest
// (the final page, asserted once the step's calls have completed: it holds already, or never will).
const (
	timeoutDefault   = ""
	timeoutImmediate = "immediate"
	timeoutAtRest    = "atRest"
)

// matcherCall spells call(args..., timeout?): a named timeout is the last argument.
func matcherCall(call string, timeout string, args ...string) string {
	if timeout != timeoutDefault {
		args = append(args, timeout)
	}
	return call + "(" + strings.Join(args, ", ") + ")"
}

// playwrightObservableLine spells one UIObservable as an assertion under the default timeout.
func playwrightObservableLine(o methodcheck.UIObservable, s methodcheck.Surface) string {
	return observableLine(o, timeoutDefault, s)
}

// observableLine spells one UIObservable as an assertion under the named timeout (timeoutDefault,
// timeoutImmediate, timeoutAtRest). The switch is exhaustive over the sealed UIObservable.
func observableLine(o methodcheck.UIObservable, timeout string, s methodcheck.Surface) string {
	root := hostRoot(s)
	switch v := o.(type) {
	case methodcheck.UIText:
		return "expect(" + byElement(root, v.Target) + ")" + matcherCall(".toHaveText", timeout, tsStr(v.Text))
	case methodcheck.UIValue:
		return "expect(" + byElement(root, v.Target) + ")" + matcherCall(".toHaveValue", timeout, tsStr(v.Value))
	case methodcheck.UICount:
		return "expect(" + byElement(root, v.Target) + ")" + matcherCall(".toHaveCount", timeout, fmt.Sprint(v.N))
	case methodcheck.UIURL:
		return "expect(page)" + matcherCall(".toHaveURL", timeout, urlMatcher(v.Route))
	case methodcheck.UIVisible, methodcheck.UIHidden, methodcheck.UIAbsent, methodcheck.UIChecked,
		methodcheck.UIUnchecked, methodcheck.UIEnabled, methodcheck.UIDisabled, methodcheck.UIFocused:
		t, _ := methodcheck.ObservableTarget(o)
		m := playwrightStateMatchers[o.Kind()]
		return "expect(" + byElement(root, t) + ")" + matcherCall(m.call, timeout, m.args...)
	}
	panic("unreachable: sealed UIObservable")
}

// UIActionKinds is the set of browser action kinds testgen emits: the one dialect the
// contract schema enumerates (playwrightActionLine is exhaustive over it).
func UIActionKinds() []string { return methodcheck.UIActionKinds() }

// UIObservableKinds is the set of browser observable kinds testgen asserts.
func UIObservableKinds() []string { return methodcheck.UIObservableKinds() }

// byElement is the locator of a target: the element found by role and name through the surface's
// generated inventory, one instance of it when the target picks one.
func byElement(root string, t methodcheck.UITarget) string {
	loc := "locate(" + root + ", " + tsStr(t.Element)
	if t.Nth != nil {
		loc += fmt.Sprintf(", %d", *t.Nth)
	}
	return loc + ")"
}

// urlMatcher is the toHaveURL argument for a `url` observable. The observable
// names a ROUTE: a root-relative path ("/project/p/activity/a") is matched
// against the page URL's path exactly, whatever origin served it and whatever
// query or fragment the SPA keeps its selection state in (?task=&rev=) — state
// the use case does not name. An observable that itself carries a query or
// fragment, or names an absolute URL, names exactly that and is matched as the
// whole URL.
func urlMatcher(url string) string {
	if !strings.HasPrefix(url, "/") || strings.ContainsAny(url, "?#") {
		return tsStr(url)
	}
	return "new RegExp(" + tsStr("^[a-z][a-z0-9+.-]*://[^/]+"+regexp.QuoteMeta(url)+"(?:[?#].*)?$") + ")"
}

// componentDirDepth is how many levels a component's Playwright directory
// sits below the uitests module root: <module>/generated/<component>/. The
// results tree lives at the module root (<module>/test-results/<component>,
// the analogue of scenariohost's moduleRoot()/test-results/<component> for
// Go), so the config's up-path is this constant — never a function of how
// Config.UITestsDir was spelled, whose `..` segments are not levels.
const componentDirDepth = 2

// playwrightResultsDir is the results tree for one component, relative to
// that component's Playwright directory: ../../test-results/<component>.
func playwrightResultsDir(component string) string {
	return strings.Repeat("../", componentDirDepth) + "test-results/" + component
}

// playwrightConfig is the generated config: video and trace always on, the
// JSON report and results.json under test-results/<component>, and ONE worker.
// Every scenario of a client runs against the one real stack its venue boots —
// one server, one state repository, one workflow namespace — and each arranges
// that shared state before it runs, so two scenarios running at once would
// arrange over each other: the scenarios of a component run one at a time, in
// file order, exactly as a Go package's TestScenario_* functions do.
//
// Two projects: the surface check runs first, and every scenario depends on
// it, so a built surface that does not match its design fails once, naming the
// element, before any scenario spends its time failing at its first locator.
func playwrightConfig(results string) string {
	return playwrightConfigWith(results, `
    { name: 'surface', testMatch: /surface\.spec\.gen\.ts$/ },
    { name: 'scenarios', testMatch: /\.spec\.gen\.ts$/, testIgnore: /surface\.spec\.gen\.ts$/, dependencies: ['surface'] },`)
}

// playwrightActionTimeoutMS bounds one Playwright action (click, fill, dblclick: the wait for its
// locator), not an expect assertion, which keeps its own timeout.
// It is well below the scenario budget (AIARCH_SCENARIO_TIMEOUT_MS), so a locator that can never
// resolve fails in seconds naming the element, rather than consuming the whole scenario budget.
const playwrightActionTimeoutMS = 15000

// playwrightNavigationTimeoutMS bounds one navigation (page.goto, openApp's load). Like the action
// timeout it is well below the scenario budget so a page that never loads fails fast.
const playwrightNavigationTimeoutMS = 30000

// playwrightConfigWith is the generated config over the given projects (the entries of the
// `projects` array, one per line).
//
// expect's timeout is the reply budget (AIARCH_UI_REPLY_MS, 15 s by default): how long a reply asserted
// under the default timeout may take to show the server's answers. installLatency holds every call
// 1.5 s and a reply may follow several calls in sequence (an MCP App's step is a tool call then a re-read
// through the host, 3.6 s on a quiet machine), so Playwright's own 5 s left a slower runner a flake, not
// a verdict. A longer budget hides no red: an assertion that cannot hold still fails, later; what the user
// sees at once is asserted under immediate, and the final page under atRest once the calls have settled.
func playwrightConfigWith(results, projects string) string {
	return genHeader + `
import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: '.',
  workers: 1,
  fullyParallel: false,
  timeout: Number(process.env.AIARCH_SCENARIO_TIMEOUT_MS ?? 300000),
  expect: { timeout: Number(process.env.AIARCH_UI_REPLY_MS ?? 15000) },
  outputDir: ` + tsStr(results) + `,
  use: { actionTimeout: ` + strconv.Itoa(playwrightActionTimeoutMS) + `, navigationTimeout: ` + strconv.Itoa(playwrightNavigationTimeoutMS) + `, video: 'on', trace: 'on' },
  reporter: [
    ['json', { outputFile: ` + tsStr(results+"/playwright.json") + ` }],
    ['list'],
    ['./reporter.gen.ts'],
  ],
  projects: [` + projects + `
  ],
});
`
}

// playwrightReporter maps Playwright's test results to results.json in the
// TestRun shape (design §4.2): scenario from the annotation, status folded to
// pass|fail|skip|timeout, videoRef/traceRef from the attachments. The surface
// check is not a scenario: its verdict is the run's exit status, not a row.
const playwrightReporter = genHeader + `
import * as fs from 'node:fs';
import * as path from 'node:path';
import type { FullConfig, Reporter, TestCase, TestResult } from '@playwright/test/reporter';

type ScenarioResult = {
  scenario: string;
  status: 'pass' | 'fail' | 'skip' | 'timeout';
  durationMs: number;
  stdout?: string;
  stderr?: string;
  videoRef?: string;
  traceRef?: string;
};

class ScenarioReporter implements Reporter {
  private outputDir = 'test-results';
  private readonly results = new Map<string, ScenarioResult>();

  onBegin(config: FullConfig): void {
    this.outputDir = config.projects[0]?.outputDir ?? this.outputDir;
  }

  onTestEnd(test: TestCase, result: TestResult): void {
    if (test.annotations.some((a) => a.type === 'surface')) return;
    const scenario = test.annotations.find((a) => a.type === 'scenario')?.description ?? test.title;
    const status = result.status === 'passed' ? 'pass' : result.status === 'skipped' ? 'skip' : result.status === 'timedOut' ? 'timeout' : 'fail';
    const r: ScenarioResult = { scenario, status, durationMs: result.duration };
    const stdout = result.stdout.map(String).join('');
    if (stdout) r.stdout = stdout;
    const stderr = result.stderr.map(String).join('');
    if (stderr) r.stderr = stderr;
    const video = result.attachments.find((a) => a.name === 'video')?.path;
    if (video) r.videoRef = path.relative(this.outputDir, video);
    const trace = result.attachments.find((a) => a.name === 'trace')?.path;
    if (trace) r.traceRef = path.relative(this.outputDir, trace);
    this.results.set(scenario, r);
  }

  onEnd(): void {
    fs.mkdirSync(this.outputDir, { recursive: true });
    const file = path.join(this.outputDir, 'results.json');
    // A subset run (run_checks failedOnly) reports only its own scenarios: overlay
    // them on the existing index so every other scenario's verdict survives.
    const prior: ScenarioResult[] = fs.existsSync(file) ? JSON.parse(fs.readFileSync(file, 'utf8')) : [];
    const merged = new Map(prior.map((r) => [r.scenario, r]));
    for (const r of this.results.values()) merged.set(r.scenario, r);
    const out = [...merged.values()].sort((a, b) => (a.scenario < b.scenario ? -1 : a.scenario > b.scenario ? 1 : 0));
    fs.writeFileSync(file, JSON.stringify(out, null, 2) + '\n');
  }
}

export default ScenarioReporter;
`

// tsStr spells s as a single-quoted TypeScript string literal.
func tsStr(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`)
	return "'" + r.Replace(s) + "'"
}

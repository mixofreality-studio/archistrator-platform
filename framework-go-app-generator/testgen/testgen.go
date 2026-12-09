// Package testgen emits a component's deterministic scenario tests from the
// per-component test plan committed in project.json
// (deterministic-component-testing design §4.1). It is a pure function of the
// document: `.phaseArtifacts.testPlan[<component>]` is the engineer's fill of the
// contract's plan form (testplan.Form, over the same scenario derivation every gate
// reads), Lower turns the form and the fill into the plan the emitters walk (lower.go),
// and each lowered scenario becomes one black-box test.
//
// Two targets. A Go component (every contract with a goPackage) gets, per Go
// PACKAGE, two generated files: <goPackage>/<stereotype>_scenarios.gen_test.go
// (`package <pkg>_test`; one TestScenario_* per scenario) and <goPackage>/null.gen_test.go
// (the package's TestMain, which runs through the scenario host, and the
// null-subject switch of testgen -discriminate; emit_null.go). Nothing else is
// emitted there and nothing is agent-owned: the subject is built by the generated scenariocompose package,
// each step runs as the principal the plan records for its actor, ref
// arguments are threaded from earlier results, the plan's setup calls and
// environment run before the first step, and every probe is checked as a
// pre/post differential (a step whose probe expectation already held
// before it ran fails as vacuous). A client contract (layer "client") is
// driven in its dialect (§12 B1, emit_mcp.go): a WEB client — ops taking the
// one `action` param — gets, per component, one Playwright spec per scenario
// under <UITestsDir>/<component>/, the surface's element inventory (the UI
// design's roles and names, from which every locator is derived), the shared
// runtime, a surface check, the generated Playwright config + results
// reporter (emit_playwright.go); an MCP or REST client — one op per generated
// tool or route — gets the Go pair in its goPackage, whose scenarios launch
// the built app and call the tools or routes over the wire as the plan's
// principals. Nothing testgen emits is agent-owned.
//
// Grouping is by goPackage, not by contract: several contracts can share one
// Go package, and one generated file unions every contract's scenarios. A
// package hosting ONE contract uses the plain names (input<ID>S<seq>,
// TestScenario_<id>); a package hosting several infixes the contract's
// interface name because two contracts in one package can bind the SAME
// scenario id. Names are lint-clean by construction (names.go, §12 B3). A
// package with no scenario still gets both files (the scenarios
// file empty, the null file TestMain only) so the arch gate's closed file set
// holds and the gap stays visible.
//
// The generated files' names are the ones the framework-go/arch
// scenario-tests-only rule admits: "<stereotype>_scenarios.gen_test.go" and
// "null.gen_test.go", with
// the ".gen" marker BEFORE the mandatory "_test.go" suffix, since the Go tool
// compiles only *_test.go as tests.
package testgen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Config parameterizes Generate.
type Config struct {
	ModulePath string // Go module of the app, e.g. github.com/x/app/server
	UITestsDir string // relative path for Playwright output, default "uitests/generated"
}

// defaultUITestsDir is where Playwright output lands when Config.UITestsDir is
// empty, relative to the same root the Go paths are relative to.
const defaultUITestsDir = "uitests/generated"

// Output is what one Generate pass produced, keyed by slash-separated path
// relative to the consuming module root.
type Output struct {
	Generated map[string][]byte // path → content; always rewritten
	// Warnings are the conditions testgen tolerates but reports: a contract with
	// no goPackage, a component with no local subject and no scenario to run.
	Warnings []string
	// Discriminate is every (scenario, stimulus operation) pair the null-subject run executes, sorted by
	// package then test then operation; Skipped is every runnable scenario the run cannot execute yet,
	// with why (emit_null.go).
	Discriminate []Discrimination
	Skipped      []DiscriminationSkip
}

// boundStep is one projected stimulus paired with its lowered step and the contract operation it
// drives.
type boundStep struct {
	Stim scenario.Stimulus
	Low  LoweredStep
	Op   methodcheck.ContractOperation
}

// boundScenario is one projected scenario paired with its lowered plan. The projected scenario names
// the test (title, use case, path, guards); the lowering is everything the test does.
type boundScenario struct {
	Scenario scenario.Scenario
	Low      LoweredScenario
	Steps    []boundStep
	// skip is why the scenario does not run ("" when it runs): its derived skip, or the acceptance
	// plan's recorded one.
	skip string
}

// skipped reports a scenario the test skips.
func (bs boundScenario) skipped() bool { return bs.skip != "" }

// derivedSkipReason is the test's skip message of a derived skip.
func derivedSkipReason(sk testplan.DerivedSkip) string {
	switch v := sk.(type) {
	case testplan.WaitsOn:
		return fmt.Sprintf("waits on activity %s, which builds %s and has not integrated", v.Blocking, v.Component)
	case testplan.NoHost:
		return fmt.Sprintf("runs through %s, which the platform cannot host yet (it lacks %s)", v.Surface, v.Capability)
	case testplan.Incomplete:
		return incompleteReason(v.Holes)
	case nil:
	}
	return ""
}

// shownHoles is how many unanswered holes a skip message names; the count covers the rest.
const shownHoles = 5

// incompleteReason is the bounded skip message of an incomplete scenario: the count and the first holes.
func incompleteReason(holes []testplan.HoleID) string {
	shown := make([]string, 0, shownHoles)
	for _, h := range holes[:min(len(holes), shownHoles)] {
		shown = append(shown, string(h))
	}
	more := ""
	if len(holes) > shownHoles {
		more = ", …"
	}
	return fmt.Sprintf("incomplete plan: %d unanswered hole(s): %s%s", len(holes), strings.Join(shown, ", "), more)
}

// incompleteWarnings is the one warning of plan key whose fill leaves scenarios incomplete (none when it
// leaves none): how many scenarios it skips and how many holes they leave unanswered.
func incompleteWarnings(key string, scenarios []LoweredScenario) []string {
	n, holes := 0, 0
	for _, ls := range scenarios {
		if v, ok := ls.Skip.(testplan.Incomplete); ok {
			n++
			holes += len(v.Holes)
		}
	}
	if n == 0 {
		return nil
	}
	return []string{fmt.Sprintf("testgen: %s: %d scenario(s) skipped as incomplete, %d unanswered hole(s); the plan's fill must answer them", key, n, holes)}
}

// componentPlan is one contract's bound scenarios, sorted by scenario id.
type componentPlan struct {
	Key        string // the serviceContracts key, e.g. billingManager
	Contract   methodcheck.ServiceContract
	Principals map[string]methodcheck.TestPrincipal // the plan's actor identities
	Scenarios  []boundScenario
	// Design is the surface's recorded UI design (a web client's plan only); nil when none is recorded.
	Design *methodcheck.UIDesignRecord
	// Surface is the surface the Client component states ("" for a contract that is no Client, or one
	// that states none). An mcpApp's specs run inside the harness MCP host's frame.
	Surface methodcheck.Surface
}

// webEnv is what a browser surface's emitter needs from the rest of the document: every contract (to
// resolve a setup call's or a probe's component) and the REST route of each Manager operation, by the
// Manager's contract and, for a REST client's operation, by the client op name that requests it.
type webEnv struct {
	contracts    map[string]methodcheck.ServiceContract
	routes       map[string]map[string]restRoute // contract key → operation name → route
	clientRoutes map[string]restRoute            // a REST client's op name → the Manager route it requests
	// noSubject is the components the local-profile composition does not build (an optional binding
	// with no local arm): scenariocompose has no constructor for them, so no scenario can be run.
	noSubject map[string]bool
}

// routeOf is the route a browser spec calls operation op of contract key by: a Manager's own route, or
// the route a REST client's op requests.
func (w webEnv) routeOf(key string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation) (restRoute, bool) {
	if r, ok := w.routes[key][op.Name]; ok {
		return r, true
	}
	if !isClient(sc) {
		return restRoute{}, false
	}
	if d, err := clientDialect(key, sc); err != nil || (d != dialectREST && d != dialectMCP) {
		return restRoute{}, false
	}
	r, ok := w.clientRoutes[op.Name]
	return r, ok
}

// toolShaped spells the `wrap` property of a call that reaches an MCP client's tool by the Manager route
// it fronts (a probe or a setup call, SPEC §5.7: never through /mcp, where it would take a fault or be
// nulled): the tool answers the route's result under "result" (mcpgen), the shape the plan's
// expectation is written in, so the runtime puts the route's answer in that shape before matching it.
// "" for anything else, as Go's toolSetupCall does.
func toolShaped(key string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation) string {
	if !isClient(sc) || !hasResult(op) {
		return ""
	}
	if d, err := clientDialect(key, sc); err != nil || d != dialectMCP {
		return ""
	}
	return ", wrap: 'result'"
}

// designOf resolves a plan's surface to its UI design: the plan key, then the contract's component.
func designOf(p methodcheck.Project, key string, sc methodcheck.ServiceContract) (methodcheck.UIDesignRecord, bool) {
	if d, ok := methodcheck.FindUIDesign(p, key); ok {
		return d, true
	}
	return methodcheck.FindUIDesign(p, sc.Component)
}

// Generate emits every component's scenario tests from projectJSON. A test plan
// for a component with no service contract is an error (the plan has no form);
// a fill that does not lower against its form is an error (Lower). A contract
// without a goPackage that is not a client is skipped with a warning.
func Generate(projectJSON []byte, cfg Config) (Output, error) {
	p, _, err := methodcheck.DecodeProject(projectJSON)
	if err != nil {
		return Output{}, err
	}
	return GenerateDecoded(projectJSON, p, cfg)
}

// recorded is the plans of the raw document, each decoded strictly as a fill: the only reader of the
// recorded plans. acceptance is nil when no acceptance plan is recorded.
type recorded struct {
	plans      map[string]testplan.TestPlanRecord
	acceptance *testplan.TestPlanRecord
}

// recordedPlans is .phaseArtifacts.testPlan of the raw document, each plan decoded strictly as a fill
// (testplan.DecodePlan), and .phaseArtifacts.acceptancePlan (testplan.DecodeAcceptancePlan).
func recordedPlans(projectJSON []byte) (recorded, error) {
	var doc struct {
		PhaseArtifacts *struct {
			TestPlan       map[string]json.RawMessage `json:"testPlan"`
			AcceptancePlan json.RawMessage            `json:"acceptancePlan"`
		} `json:"phaseArtifacts"`
	}
	if err := json.Unmarshal(projectJSON, &doc); err != nil {
		return recorded{}, fmt.Errorf("testgen: decode project.json: %w", err)
	}
	out := recorded{plans: map[string]testplan.TestPlanRecord{}}
	if doc.PhaseArtifacts == nil {
		return out, nil
	}
	for _, key := range sortedKeys(doc.PhaseArtifacts.TestPlan) {
		rec, err := testplan.DecodePlan(doc.PhaseArtifacts.TestPlan[key])
		if err != nil {
			return recorded{}, fmt.Errorf("testgen: test plan %s: %w", key, err)
		}
		out.plans[key] = rec
	}
	if raw := doc.PhaseArtifacts.AcceptancePlan; len(raw) > 0 && string(raw) != "null" {
		rec, err := testplan.DecodeAcceptancePlan(raw)
		if err != nil {
			return recorded{}, fmt.Errorf("testgen: %w", err)
		}
		out.acceptance = &rec
	}
	return out, nil
}

// GenerateDecoded is Generate over a project the caller has already decoded from projectJSON
// (methodcheck.DecodeProject): a pass that runs several generators over one document decodes it
// once. p is only read.
func GenerateDecoded(projectJSON []byte, p methodcheck.Project, cfg Config) (Output, error) {
	all, err := methodcheck.DeriveScenarios(p)
	if err != nil {
		return Output{}, err
	}
	out := Output{Generated: map[string][]byte{}}
	plans, err := recordedPlans(projectJSON)
	if err != nil {
		return out, err
	}
	if p.PhaseArtifacts == nil && len(plans.plans) == 0 && plans.acceptance == nil {
		return out, nil
	}
	if cfg.UITestsDir == "" {
		cfg.UITestsDir = defaultUITestsDir
	}
	routes, err := managerRoutes(projectJSON)
	if err != nil {
		return out, err
	}
	web, err := newWebEnv(projectJSON, p.ServiceContracts, routes)
	if err != nil {
		return out, err
	}
	if err := emitPlans(&out, cfg, web, routes, p, all, plans); err != nil {
		return out, err
	}
	sortDiscriminations(&out)
	return out, nil
}

// emitPlans emits every component's plan, then the acceptance plan when one is recorded.
func emitPlans(out *Output, cfg Config, web webEnv, routes map[string]restRoute, p methodcheck.Project, all []scenario.Scenario, plans recorded) error {
	byPackage, err := routePlans(out, cfg, web, p, all, plans.plans)
	if err != nil {
		return err
	}
	for _, goPkg := range sortedKeys(byPackage) {
		if err := emitPackage(out, cfg, goPkg, byPackage[goPkg], routes, p.ServiceContracts); err != nil {
			return err
		}
	}
	if plans.acceptance == nil {
		return nil
	}
	return emitAcceptance(out, cfg, web, routes, p, all, *plans.acceptance, plans.plans)
}

// newWebEnv reads the routes and the no-local-subject components the emitters need.
func newWebEnv(projectJSON []byte, contracts map[string]methodcheck.ServiceContract, clientRoutes map[string]restRoute) (webEnv, error) {
	byComponent, err := componentRoutes(projectJSON)
	if err != nil {
		return webEnv{}, err
	}
	web := webEnv{contracts: contracts, routes: byComponent, clientRoutes: clientRoutes}
	web.noSubject, err = componentsWithoutLocalSubject(projectJSON)
	return web, err
}

// routePlans builds every component's plan and routes it by surface (§12 B1):
// a web client is emitted as Playwright on the spot; an MCP client and every
// layer contract are grouped by goPackage for emitPackage; a Go-hosted
// contract without a goPackage is warned about.
func routePlans(out *Output, cfg Config, web webEnv, p methodcheck.Project, all []scenario.Scenario, plans map[string]testplan.TestPlanRecord) (map[string][]componentPlan, error) {
	byPackage := map[string][]componentPlan{}
	for _, comp := range sortedKeys(plans) {
		plan, err := planOf(p, all, comp, plans[comp])
		if err != nil {
			return nil, err
		}
		lowered := make([]LoweredScenario, 0, len(plan.Scenarios))
		for _, bs := range plan.Scenarios {
			lowered = append(lowered, bs.Low)
		}
		out.Warnings = append(out.Warnings, incompleteWarnings(comp, lowered)...)
		pkg, err := routePlan(out, cfg, web, plan)
		if err != nil {
			return nil, err
		}
		if pkg != "" {
			byPackage[pkg] = append(byPackage[pkg], plan)
		}
	}
	return byPackage, nil
}

// planOf is one component's plan: its form and fill lowered (Lower), each lowered scenario paired with
// the projected scenario it is (the form's scenarios are that projection, in id order), with its
// surface's UI design.
func planOf(p methodcheck.Project, all []scenario.Scenario, comp string, rec testplan.TestPlanRecord) (componentPlan, error) {
	// The plan's key names the generated test, its results directory and the checks
	// that read them, so it must be the contract key itself.
	sc, ok := p.ServiceContracts[comp]
	if !ok {
		return componentPlan{}, fmt.Errorf("testgen: test plan key %q is not a serviceContracts key", comp)
	}
	form, err := testplan.Form(p, comp)
	if err != nil {
		return componentPlan{}, fmt.Errorf("testgen: %s: plan form: %w", comp, err)
	}
	lp, err := Lower(form, rec)
	if err != nil {
		return componentPlan{}, err
	}
	return boundPlan(p, all, comp, sc, lp)
}

// boundPlan is contract comp's lowered plan bound to its projected scenarios, with its surface's UI
// design and its Client surface.
func boundPlan(p methodcheck.Project, all []scenario.Scenario, comp string, sc methodcheck.ServiceContract, lp LoweredPlan) (componentPlan, error) {
	// Only a Client's test observes what an actor sees: its projection keeps the actor outcome.
	plan, err := bindLowered(comp, sc, scenario.ForComponentAs(all, comp, isClient(sc)), lp)
	if err != nil {
		return plan, err
	}
	if d, ok := designOf(p, comp, sc); ok {
		plan.Design = &d
	}
	if _, s, ok := p.ClientSurface(comp); ok {
		plan.Surface = s
	}
	return plan, nil
}

// routePlan routes one plan: a web client is emitted as Playwright here; an
// MCP client or a layer contract returns the goPackage it is grouped under,
// or "" with a warning when it names none.
func routePlan(out *Output, cfg Config, web webEnv, plan componentPlan) (string, error) {
	what := plan.Key + " has"
	if web.noSubject[plan.Key] {
		return "", refuseOrWarnNoSubject(out, plan)
	}
	if isClient(plan.Contract) {
		d, err := clientDialect(plan.Key, plan.Contract)
		if err != nil {
			return "", err
		}
		if d == dialectWeb {
			out.webDiscriminations(cfg, web, plan)
			return "", emitPlaywright(out, cfg, web, plan)
		}
		what = plan.Key + " is an MCP client with"
	}
	if plan.Contract.GoPackage == "" {
		out.Warnings = append(out.Warnings, fmt.Sprintf("testgen: %s no goPackage; no tests generated", what))
	}
	return plan.Contract.GoPackage, nil
}

// refuseOrWarnNoSubject handles a plan whose component the local-profile composition does not
// build. A scenario that would run with no subject is a silent coverage drop, so it is a refusal; the
// only way past it is a local arm in the deployment model (a scenario waiting on another component's
// integration is skipped already).
func refuseOrWarnNoSubject(out *Output, plan componentPlan) error {
	live := 0
	for _, bs := range plan.Scenarios {
		if !bs.skipped() {
			live++
		}
	}
	if live > 0 {
		return fmt.Errorf("testgen: %s has %d runnable scenario(s) but no local-profile arm in the deployment model, so scenariocompose builds no subject and nothing could run them: declare the local arm", plan.Key, live)
	}
	out.Warnings = append(out.Warnings, fmt.Sprintf("testgen: %s has no local-profile arm in the deployment model, so scenariocompose builds no subject; every scenario is skipped; no tests generated", plan.Key))
	return nil
}

// emitPackage emits one Go package's scenario tests: every contract in it is
// of one layer, and a client package is the MCP dialect's in-process tools
// test or the REST dialect's in-process routes test (emit_mcp.go, emit_rest.go), every other
// layer a direct-call test (emit_go.go).
func emitPackage(out *Output, cfg Config, goPkg string, plans []componentPlan, routes map[string]restRoute, contracts map[string]methodcheck.ServiceContract) error {
	stereotype, err := sharedStereotype(goPkg, plans)
	if err != nil {
		return err
	}
	if isClient(plans[0].Contract) {
		return emitMCP(out, cfg, goPkg, stereotype, plans, routes, contracts)
	}
	return emitGo(out, cfg, goPkg, stereotype, plans, contracts)
}

// bindLowered pairs each lowered scenario with the projected scenario of its id, and each lowered step
// with its stimulus and the contract operation it drives. The form is that projection, so a lowered
// scenario or step the projection lacks, and a step whose stimulus resolves to no operation of the
// contract, are errors (no call can be spelled).
func bindLowered(comp string, sc methodcheck.ServiceContract, projected []scenario.Scenario, lp LoweredPlan) (componentPlan, error) {
	plan := componentPlan{Key: comp, Contract: sc, Principals: lp.Principals}
	byID := map[string]scenario.Scenario{}
	for _, s := range projected {
		byID[s.ID] = s
	}
	for _, ls := range lp.Scenarios {
		s, ok := byID[ls.ID]
		if !ok {
			return plan, fmt.Errorf("testgen: %s: the form's scenario %q is not projected onto the component", comp, ls.ID)
		}
		bs, err := bindLoweredScenario(comp, sc, s, ls)
		if err != nil {
			return plan, err
		}
		plan.Scenarios = append(plan.Scenarios, bs)
	}
	sort.SliceStable(plan.Scenarios, func(i, j int) bool { return plan.Scenarios[i].Scenario.ID < plan.Scenarios[j].Scenario.ID })
	return plan, nil
}

// bindLoweredScenario pairs each lowered step of scenario s with its stimulus and operation.
func bindLoweredScenario(comp string, sc methodcheck.ServiceContract, s scenario.Scenario, ls LoweredScenario) (boundScenario, error) {
	bs := boundScenario{Scenario: s, Low: ls, skip: derivedSkipReason(ls.Skip)}
	for _, st := range ls.Steps {
		stim, ok := stimulusAt(s, st.Seq)
		if !ok {
			return bs, fmt.Errorf("testgen: %s scenario %q: the projection has no step %d", comp, s.ID, st.Seq)
		}
		op, ok := operationNamed(sc, st.Op)
		if !ok {
			return bs, fmt.Errorf("testgen: %s scenario %q step %d: the stimulus resolves to no operation of the contract (%q)", comp, s.ID, st.Seq, st.Op)
		}
		bs.Steps = append(bs.Steps, boundStep{Stim: stim, Low: st, Op: op})
	}
	return bs, nil
}

func stimulusAt(s scenario.Scenario, seq int) (scenario.Stimulus, bool) {
	for _, st := range s.Stimuli {
		if st.Seq == seq {
			return st, true
		}
	}
	return scenario.Stimulus{}, false
}

// operationNamed resolves name on the contract, exactly first and then under
// scenario.Normalize (the derivation's own label-to-op fold).
func operationNamed(sc methodcheck.ServiceContract, name string) (methodcheck.ContractOperation, bool) {
	for _, op := range sc.Interface.Operations {
		if op.Name == name {
			return op, true
		}
	}
	for _, op := range sc.Interface.Operations {
		if scenario.Normalize(op.Name) == scenario.Normalize(name) {
			return op, true
		}
	}
	return methodcheck.ContractOperation{}, false
}

// layerKey folds a contract's layer ("Manager", "resourceaccess", …) to the
// lower-case key modelgen's layer table and the arch stereotypes use.
func layerKey(sc methodcheck.ServiceContract) string {
	l := sc.Layer
	if l == "" {
		l = sc.Interface.Layer
	}
	return strings.ToLower(l)
}

func isClient(sc methodcheck.ServiceContract) bool { return layerKey(sc) == "client" }

// stereotypes maps a layer key to the arch.MethodSpec file stereotype the
// generated test files are named with.
var stereotypes = map[string]string{
	"manager":        "manager",
	"engine":         "engine",
	"resourceaccess": "access",
	"client":         "client",
	"utility":        "utility",
}

// stereotypeOf is the file stereotype of a contract's layer; an unknown layer
// falls back to its own key so the file is still named, never dropped.
func stereotypeOf(sc methodcheck.ServiceContract) string {
	if s, ok := stereotypes[layerKey(sc)]; ok {
		return s
	}
	return layerKey(sc)
}

// ident folds a scenario id (or any label) to a Go identifier fragment:
// non-alphanumerics become "_".
func ident(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Drift compares Generated against disk. Messages are sorted by path; an empty
// slice means the tree is current. Only an unreadable file that exists is an
// error. An agent-owned hooks file (a hooks.ts, a Go *_hooks_test.go) is no part
// of the output any more; cmd/testgen reports any that remains as an orphan.
func Drift(root string, out Output) ([]string, error) {
	var msgs []string
	for _, p := range sortedKeys(out.Generated) {
		stale, err := isStale(filepath.Join(root, filepath.FromSlash(p)), out.Generated[p])
		if err != nil {
			return nil, err
		}
		if stale {
			msgs = append(msgs, "stale: "+p)
		}
	}
	return msgs, nil
}

func isStale(full string, want []byte) (bool, error) {
	got, err := os.ReadFile(full) // #nosec G304 -- a generated path under the caller's root
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return string(got) != string(want), nil
}

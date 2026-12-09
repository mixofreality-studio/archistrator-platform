package testgen

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/internal/testfixtures"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// The runtime every generated Playwright spec runs on typechecks under strict compiler options, and
// exposes what an acceptance spec calls: a contract call and an MCP tool call, each as a named
// actor. The usage file is what Task 4.4's generated specs write; this test pins the runtime's side
// of that contract. It needs npm (the generated TypeScript cannot be proven to typecheck without it).
func TestRuntime_TypeChecks(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("npm is required: the runtime cannot be proven to typecheck without it")
	}
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("runtime.ts", tsRuntimeSource)
	write("usage.ts", `import { expect } from '@playwright/test';
import type { TestInfo } from '@playwright/test';
import { arrange, contractCall, mcpCall, probe, resultAt, type ContractCall, type ToolCall } from './runtime';

export async function usage(testInfo: TestInfo): Promise<unknown> {
  const setup1 = await arrange(testInfo, { kind: 'contractCall', verb: 'POST', path: '/api/v1/list/add-todo', args: {}, expect: { kind: 'succeeds' } }, true);
  await arrange(testInfo, { kind: 'contractCall', verb: 'POST', path: '/api/v1/list/mark-todo', args: { ...{"owner":"alice"}, 'todoId': resultAt(setup1, ['todo', 'id'], 'setup 1') }, expect: { kind: 'succeeds' } });
  const as: ContractCall = { verb: 'GET', path: '/api/v1/list/openList', args: {}, expect: { kind: 'succeeds' }, as: 'agent-1' };
  await probe(testInfo, as);
  await contractCall(testInfo, as);
  const tool: ToolCall = { tool: 'listOpenList', args: {}, expect: { kind: 'succeeds' }, as: 'agent-1' };
  expect(tool.as).toBe('agent-1');
  return mcpCall(testInfo, tool);
}
`)
	write("package.json", `{"name":"runtime-typecheck","private":true,"type":"module"}`)
	write("tsconfig.json", `{"compilerOptions":{"target":"ES2022","module":"ESNext","moduleResolution":"bundler","lib":["ES2023","DOM"],"types":["node"],"strict":true,"noUncheckedIndexedAccess":true,"noEmit":true,"skipLibCheck":true},"files":["runtime.ts","usage.ts"]}`)

	// The uitests bootstrap's own ranges (webgen/templates/bootstrap/uitests.package.json.tmpl).
	install := exec.Command("npm", "install", "--no-audit", "--no-fund", "--prefer-offline", "--ignore-scripts",
		"@playwright/test@^1.50.0", "@types/node@^25.0.3", "typescript@~5.9.3")
	install.Dir = dir
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("npm install: %v\n%s", err, out)
	}
	tsc := exec.Command(filepath.Join(dir, "node_modules", ".bin", "tsc"), "-p", "tsconfig.json")
	tsc.Dir = dir
	if out, err := tsc.CombinedOutput(); err != nil {
		t.Fatalf("tsc: %v\n%s", err, out)
	}
}

// settled waits for the page's calls, never for an event stream: the MCP client's standing GET /mcp (a
// GET accepting only text/event-stream, or answered with one) never finishes, and tracking it would hold
// every MCP App step until the wait timed out. A POST answered as a stream (a streamable-HTTP tool call,
// which accepts JSON too) ends with its answer and stays a call. The check runs the runtime's own
// isEventStream under node (type stripping); it needs npm, as TestRuntime_TypeChecks does.
func TestRuntime_IgnoresEventStreams(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("npm is required: the runtime cannot be run without it")
	}
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("runtime.ts", tsRuntimeSource)
	write("package.json", `{"name":"runtime-sse","private":true,"type":"module"}`)
	write("check.mjs", `import { isEventStream } from './runtime.ts';
const cases = [
  ['GET', 'text/event-stream', undefined, true],                       // the MCP client's standing stream
  ['get', 'text/event-stream; charset=utf-8', undefined, true],
  ['GET', 'application/json', 'text/event-stream; charset=utf-8', true], // known by its response
  ['GET', '*/*', undefined, false],
  ['GET', 'application/json, text/event-stream', undefined, false],    // accepts JSON too: a call until its response says otherwise
  ['GET', 'application/json', 'application/json', false],
  ['POST', 'application/json, text/event-stream', undefined, false],   // a tool call accepts JSON too
  ['POST', 'application/json, text/event-stream', 'text/event-stream', false], // answered as a stream, still a call
  ['POST', 'text/event-stream', undefined, false],
  ['GET', undefined, undefined, false],
];
let failed = 0;
for (const [method, accept, contentType, want] of cases) {
  const got = isEventStream(method, accept, contentType);
  if (got !== want) {
    console.error('isEventStream(' + JSON.stringify([method, accept, contentType]) + ') = ' + got + ', want ' + want);
    failed++;
  }
}
process.exit(failed === 0 ? 0 : 1);
`)
	install := exec.Command("npm", "install", "--no-audit", "--no-fund", "--prefer-offline", "--ignore-scripts", "@playwright/test@^1.50.0")
	install.Dir = dir
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("npm install: %v\n%s", err, out)
	}
	run := exec.Command("node", "--experimental-strip-types", "--no-warnings", "check.mjs")
	run.Dir = dir
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("isEventStream: %v\n%s", err, out)
	}
}

// ---- the acceptance emitters (FPC plan 4, Task 4.4; on forms, Task 6.8) ----
//
// The fixture is the todomvc conformance project with every plan the witness fill of its form, the
// acceptance plan the acceptance form's (todomvcFills), and every building activity integrated so no
// variant waits on one (acceptanceDoc). Tests edit the acceptance fill's holes.

const (
	accWebVariant   = "work-the-list-P1@todoWebApp"    // the member works the list in the browser
	accGoVariant    = "resume-the-list-P1@todoApi"     // the agent opens the list over REST
	accLitVariant   = "work-the-list-P1@todoApi"       // the agent adds a todo over REST: todoApi's plan shares the step
	accCrossVariant = "reword-a-todo-P2@todoMcpServer" // the member's browser, then the MCP server
	accWebSpec      = "uitests/generated/acceptance/" + accWebVariant + ".spec.gen.ts"
	accCrossSpec    = "uitests/generated/acceptance/" + accCrossVariant + ".spec.gen.ts"
	accGoFile       = "internal/acceptance/acceptance_scenarios.gen_test.go"
	accModulePath   = "example.com/app/server"
	accBrowserUser  = "team-member"
)

// todomvcFills is the todomvc fixture with every client plan the witness fill of its form and the
// acceptance plan the witness of the acceptance form (the fixture's own plans are the binding model's
// until Task 6.10 converts them).
func todomvcFills(t *testing.T) []byte {
	t.Helper()
	return witnessPlans(t, testfixtures.Fixture(t, "todomvc"))
}

// acceptanceDoc is todomvcFills with every building activity integrated; mutate edits the acceptance
// fill's holes.
func acceptanceDoc(t *testing.T, mutate func(holes map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(todomvcFills(t), &doc); err != nil {
		t.Fatal(err)
	}
	integrateAll(doc)
	if mutate != nil {
		mutate(doc["phaseArtifacts"].(map[string]any)["acceptancePlan"].(map[string]any)["holes"].(map[string]any))
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func acceptanceOutput(t *testing.T, mutate func(holes map[string]any)) Output {
	t.Helper()
	out, err := Generate(acceptanceDoc(t, mutate), Config{ModulePath: accModulePath})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return out
}

// goTestOf is the generated Go test of one variant: from its func line to the next.
func goTestOf(t *testing.T, src, variant string) string {
	t.Helper()
	name := "func TestScenario_" + strings.NewReplacer("-", "_", "@", "_").Replace(variant) + "(t *testing.T) {"
	i := strings.Index(src, name)
	if i < 0 {
		t.Fatalf("no %s in\n%s", name, src)
	}
	rest := src[i+len(name):]
	if j := strings.Index(rest, "\nfunc "); j >= 0 {
		rest = rest[:j]
	}
	return name + rest
}

// A variant with a browser step is a Playwright spec: it opens the surface's entry screen (the form's
// generated precondition), each browser step is the surface spec's own gesture with its replies' final
// page re-asserted once its calls settle, and a probe is a request made as the principal the fill names.
// It is no Go test.
func TestAcceptance_WebBearingVariantIsAPlaywrightSpec(t *testing.T) {
	out := acceptanceOutput(t, nil)
	spec, ok := out.Generated[accWebSpec]
	if !ok {
		t.Fatalf("missing %s; have %v", accWebSpec, keys(out.Generated))
	}
	requireContains(t, "web spec", string(spec),
		"import { locate } from '../todoWebApp/elements.gen';",
		"scenario', description: '"+accWebVariant+"'",
		"// the entry screen\n  await page.goto('#/');",
		"await settled(page);",
		", atRest);",
		"await probe(testInfo, {",
		"as: principals['team-agent']",
	)
	for _, f := range []string{"runtime.gen.ts", "playwright.config.gen.ts", "reporter.gen.ts"} {
		if _, ok := out.Generated["uitests/generated/acceptance/"+f]; !ok {
			t.Errorf("missing uitests/generated/acceptance/%s", f)
		}
	}
	if strings.Contains(string(out.Generated[accGoFile]), "work_the_list_P1_todoWebApp") {
		t.Errorf("a web-bearing variant must not also be a Go test")
	}
}

// A variant whose first act is a browser gesture begins at the surface's entry screen, opened once: the
// page a spec gets is blank. The cross-client variant then calls the MCP server as the member.
func TestAcceptance_FirstBrowserActOpensTheEntryScreen(t *testing.T) {
	spec := string(acceptanceOutput(t, nil).Generated[accCrossSpec])
	open := strings.Index(spec, "await page.goto('#/');")
	act := strings.Index(spec, "await locate(page, ")
	if act < 0 || open < 0 || open > act {
		t.Errorf("the entry screen must be opened before the first browser act:\n%s", spec)
	}
	if strings.Count(spec, "await page.goto('#/');") != 1 {
		t.Errorf("the entry screen is opened once:\n%s", spec)
	}
	requireContains(t, "cross-client spec", spec, "await mcpCall(testInfo, { tool: 'listRewordTodo'", "as: principals['team-member'] });")
}

// A probe of an MCP client's tool never goes through /mcp, where it would take a fault armed for the
// stimulus or be nulled (SPEC §5.7): it requests the Manager route the tool fronts under the arrange
// prefix, and the runtime puts the answer in the tool's shape (wrap: 'result'). todomvc's
// resume-the-list-P1@todoWebApp probes todo-mcp-server.ListOpenList while a sticky OpenList refusal is armed.
func TestAcceptance_MCPToolProbeIsARouteProbe(t *testing.T) {
	raw, err := os.ReadFile(todomvcProject)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Generate(raw, Config{ModulePath: "example.com/conformance/todomvc"})
	if err != nil {
		t.Fatal(err)
	}
	spec := string(out.Generated["uitests/generated/acceptance/resume-the-list-P1@todoWebApp.spec.gen.ts"])
	if spec == "" {
		t.Fatalf("no spec for resume-the-list-P1@todoWebApp; have %v", keys(out.Generated))
	}
	requireContains(t, "P1 spec", spec,
		"every: true",
		"await probe(testInfo, { verb: 'POST', path: '/api/v1/list/open-list',",
		", wrap: 'result'",
	)
	requireAbsent(t, "P1 spec", spec, "mcpCall(")
}

// A variant with no browser step is a Go test over the wire in internal/acceptance: the app launched
// with every principal allowlisted, one session per (client, actor) a step goes through, the step as its
// actor, and the probe as the principal its "as" hole chooses (here the member, not the step's agent).
// A probe of a client is no stimulus: it requests the Manager route the client's operation fronts under
// the arrange mount (setupRoutes, as a setup call does: the real components, outside the null-operation
// middleware and the fault seam), never the client's own session, so a null run cannot null it.
func TestAcceptance_MachineOnlyVariantIsGo(t *testing.T) {
	effect := accGoVariant + "/s1/effect"
	out := acceptanceOutput(t, func(holes map[string]any) {
		holes[effect].(map[string]any)["model"].(map[string]any)["holes"].(map[string]any)[effect+"/as"] = asFill(accBrowserUser)
	})
	src, ok := out.Generated[accGoFile]
	if !ok {
		t.Fatalf("missing %s; have %v", accGoFile, keys(out.Generated))
	}
	requireContains(t, "acceptance Go", strings.Join(strings.Fields(string(src)), " "), // gofmt aligns tables
		"package acceptance_test",
		"func TestMain(m *testing.M) { scenariohost.Main(m, \"acceptance\") }",
		"var clientRoutesTodoApi = map[string]scenariohost.Route{",
		"var setupRoutes = map[string]scenariohost.Route{",
		`"todoApi.listOpenList": {Verb: "POST", Path: "/__scenariohost/contractCall/api/v1/list/open-list"},`,
	)
	variant := goTestOf(t, string(src), accGoVariant)
	requireContains(t, accGoVariant, variant,
		`h.RunScenario(t, "acceptance", "`+accGoVariant+`"`,
		`app := h.LaunchDevstack(t, "", principal("team-agent"), principal("team-member"))`,
		`sessionTodoApiAsTeam_agent := scenariohost.RESTClient(t, app, principal("team-agent"), clientRoutesTodoApi)`,
		`out1, err1 = sessionTodoApiAsTeam_agent.Call(h.Context(t), "listOpenList", args1)`,
		`return scenariohost.RESTClient(t, app, principal("team-member"), setupRoutes).Call(pc.Context(t), "todoApi.listOpenList", args)`,
	)
	requireAbsent(t, accGoVariant+" (probe over the client's session)", variant, "sessionTodoApiAsTeam_member")
}

// A Go acceptance probe of an MCP client's tool requests the Manager route the tool fronts on the
// arrange mount, as the REST one does, and puts the route's answer in the tool's output shape
// ({"result": …}, the shape the plan's expectation of the probe is written in) before it is matched;
// it opens no MCP session.
func TestAcceptance_GoMcpProbeIsARouteProbeInTheToolsShape(t *testing.T) {
	effect := accGoVariant + "/s1/effect"
	out := acceptanceOutput(t, func(holes map[string]any) {
		holes[effect].(map[string]any)["model"].(map[string]any)["option"] = "probe:todo-mcp-server.ListOpenList"
	})
	src := string(out.Generated[accGoFile])
	requireContains(t, "acceptance Go", strings.Join(strings.Fields(src), " "),
		`"todoMcpServer.listOpenList": {Verb: "POST", Path: "/__scenariohost/contractCall/api/v1/list/open-list"},`)
	variant := goTestOf(t, src, accGoVariant)
	requireContains(t, accGoVariant, variant,
		`out, err := scenariohost.RESTClient(t, app, principal("team-agent"), setupRoutes).Call(pc.Context(t), "todoMcpServer.listOpenList", args)`,
		`if err == nil {`,
		`out = map[string]any{"result": out}`,
	)
	requireAbsent(t, accGoVariant, variant, "sessionTodoMcpServer", "scenariohost.MCPClient(")
	if testing.Short() {
		return
	}
	root := writeModule(t, map[string]string{accGoFile: src}, moduleOpts{realHost: true})
	if msg, err := goIn(root, nil, "vet", "./internal/..."); err != nil {
		t.Fatalf("the generated acceptance file does not type-check: %v\n%s", err, msg)
	}
	if _, ok := out.Generated["uitests/generated/acceptance/"+accGoVariant+".spec.gen.ts"]; ok {
		t.Error("a machine-only variant is not a Playwright spec")
	}
	// The probe of a step that writes is differential (read before the step too); of one that reads, not:
	// the state is the same before and after a read.
	requireAbsent(t, accGoVariant+" (a read)", goTestOf(t, string(src), accGoVariant), "held(")
	requireContains(t, accLitVariant+" (a write)", goTestOf(t, string(src), accLitVariant), "pre1_1 := held(")
}

// A variant waits on the components its steps land on, as on those its setup and probes call: until the
// browser client's building activity integrates, the variant through it is skipped naming that activity
// (a derived skip), though its probes read only the integrated REST client.
func TestAcceptance_WaitsOnTheClientsItWalks(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(todomvcFills(t), &doc); err != nil {
		t.Fatal(err)
	}
	integrateAll(doc, "U-SPA-todo-web-app")
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.Generated[accWebSpec]; ok {
		t.Errorf("a variant waiting on its browser client emits no live spec")
	}
	requireContains(t, accWebVariant, goTestOf(t, string(out.Generated[accGoFile]), accWebVariant), `t.Skip("waits on activity U-SPA-todo-web-app`)
	requireAbsent(t, accGoVariant, goTestOf(t, string(out.Generated[accGoFile]), accGoVariant), "t.Skip(")
}

// A PlanLiteral ref is resolved at generation to the literal the client plan's fill answers its hole
// with: nothing generated carries a reference to another plan. One that names no literal of a recorded
// plan is a generation error.
func TestAcceptance_PlanLiteralInlinesTheLiteral(t *testing.T) {
	in := accLitVariant + "/s1/in/wording"
	const client = "work-the-list-P1/s1/in/wording"
	doc := acceptanceDoc(t, func(holes map[string]any) {
		holes[in] = refFill("plan:todoApi:" + client + ".result")
	})
	out, err := Generate(doc, Config{ModulePath: accModulePath})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	todoAPI := witnessOf(t, doc, "todoApi")
	lit, ok := todoAPI.Holes[testplan.HoleID(client)].(testplan.Literal)
	if !ok {
		t.Fatalf("todoApi's fill answers %s with no literal", client)
	}
	requireContains(t, accLitVariant, goTestOf(t, string(out.Generated[accGoFile]), accLitVariant), `"wording":`+string(lit.JSON))
	for path, src := range out.Generated {
		if strings.Contains(path, "acceptance") && strings.Contains(string(src), "plan:todoApi") {
			t.Errorf("%s carries a reference to another plan", path)
		}
	}

	bad := acceptanceDoc(t, func(holes map[string]any) {
		holes[in] = refFill("plan:todoApi:work-the-list-P1/s1/expect.result")
	})
	if _, err := Generate(bad, Config{ModulePath: accModulePath}); err == nil || !strings.Contains(err.Error(), "records no literal") {
		t.Fatalf("a PlanLiteral to a hole the client plan answers with no literal: err %v, want a generation error", err)
	}
}

// A variant's browser runs as the principal the fill chooses at its browser hole: every browser step of
// the variant is a gesture in that principal's page (here another identity of the member). A choice the
// hole does not offer (the agent, whose browser steps the variant has none of) is refused by the lowering.
func TestAcceptance_BrowserRunsAsTheChosenPrincipal(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(acceptanceDoc(t, func(holes map[string]any) {
		holes[string(testplan.BrowserHole(accWebVariant))] = chooseFill("subject:member-2", map[string]any{})
	}), &doc); err != nil {
		t.Fatal(err)
	}
	doc["phaseArtifacts"].(map[string]any)["acceptancePlan"].(map[string]any)["subjects"] = map[string]any{
		"member-2": map[string]any{"actor": "team-member", "subject": "bob", "roles": []any{"member"}},
	}
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	requireContains(t, "web spec", string(out.Generated[accWebSpec]), "// step 1: AddTodo (node n1a) as member-2")
	_, err = Generate(acceptanceDoc(t, func(holes map[string]any) {
		holes[string(testplan.BrowserHole(accWebVariant))] = asFill("team-agent")
	}), Config{ModulePath: accModulePath})
	if err == nil || !strings.Contains(err.Error(), string(testplan.BrowserHole(accWebVariant))) {
		t.Fatalf("a browser run as a principal the hole does not offer: err %v, want a refusal naming %s", err, testplan.BrowserHole(accWebVariant))
	}
}

// A hole of the acceptance form the fill does not answer is never guessed (Check refuses such a fill at
// every write): on the current form its variant is skipped as Incomplete, naming it (Task 6.12b); on a
// stale form it is a generation error naming it.
func TestAcceptance_UnansweredHoleIsSkippedOrAnError(t *testing.T) {
	hole := accGoVariant + "/s1/expect"
	out := acceptanceOutput(t, func(holes map[string]any) { delete(holes, hole) })
	requireContains(t, accGoVariant, goTestOf(t, string(out.Generated[accGoFile]), accGoVariant), "t.Skip(", "incomplete plan: 1 unanswered hole(s): "+hole)
	var doc map[string]any
	if err := json.Unmarshal(acceptanceDoc(t, func(holes map[string]any) { delete(holes, hole) }), &doc); err != nil {
		t.Fatal(err)
	}
	doc["phaseArtifacts"].(map[string]any)["acceptancePlan"].(map[string]any)["formDigest"] = "0000"
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(raw, Config{ModulePath: accModulePath}); err == nil || !strings.Contains(err.Error(), hole) {
		t.Fatalf("a stale fill: err %v, want a refusal naming %s", err, hole)
	}
}

// A variant through an MCP App is skipped by the platform while it has no MCP host to drive one
// (testplan.NoHost, from the form): its test is a skip naming the missing capability, Generate warns of it,
// and no live spec is emitted for it.
func TestAcceptance_McpAppVariantIsSkippedUntilHosted(t *testing.T) {
	out := acceptanceOutput(t, nil)
	const variant = "resume-the-list-P1@todoMcpApp"
	if _, ok := out.Generated["uitests/generated/acceptance/"+variant+".spec.gen.ts"]; ok {
		t.Errorf("a variant through an MCP App must not emit a live Playwright spec")
	}
	requireContains(t, variant, goTestOf(t, string(out.Generated[accGoFile]), variant), "t.Skip(", testplan.CapabilityMCPAppAcceptanceHost)
	if !slices.ContainsFunc(out.Warnings, func(w string) bool {
		return strings.Contains(w, variant) && strings.Contains(w, testplan.CapabilityMCPAppAcceptanceHost)
	}) {
		t.Errorf("warnings %q name no skipped MCP App variant", out.Warnings)
	}
}

// Tier 1 (phase 7) runs the acceptance plan through the same lowering and emitters: the witness, and a
// witness reusing a client plan's literal, generate; a PlanLiteral naming no literal does not, at the
// lowering stage.
func TestAcceptance_Tier1RunsTheAcceptanceEmitters(t *testing.T) {
	check := func(raw []byte) []testplan.Finding {
		t.Helper()
		p := designOfDoc(t, raw)
		form, err := testplan.Form(p, testplan.AcceptanceKey)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		var pa map[string]json.RawMessage
		if err := json.Unmarshal(doc["phaseArtifacts"], &pa); err != nil {
			t.Fatal(err)
		}
		rec, err := testplan.DecodeAcceptancePlan(pa["acceptancePlan"])
		if err != nil {
			t.Fatal(err)
		}
		return Tier1(raw)(form, rec)
	}
	if fs := check(acceptanceDoc(t, nil)); len(fs) != 0 {
		t.Fatalf("Tier1(acceptance witness) = %v, want none", fs)
	}
	in := accLitVariant + "/s1/in/wording"
	if fs := check(acceptanceDoc(t, func(holes map[string]any) {
		holes[in] = refFill("plan:todoApi:work-the-list-P1/s1/in/wording.result")
	})); len(fs) != 0 {
		t.Fatalf("Tier1(a PlanLiteral to the recorded todoApi plan) = %v, want none", fs)
	}
	fs := check(acceptanceDoc(t, func(holes map[string]any) {
		holes[in] = refFill("plan:todoApi:work-the-list-P1/s1/expect.result")
	}))
	if len(fs) == 0 || !strings.Contains(fs[0].Message(), "(lower)") || !strings.Contains(fs[0].Message(), accLitVariant) {
		t.Fatalf("Tier1(a PlanLiteral naming no literal) = %v, want a lowering finding naming %s", fs, accLitVariant)
	}
}

// A project with no acceptance plan emits no acceptance file.
func TestAcceptance_NoPlanEmitsNothing(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(todomvcFills(t), &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc["phaseArtifacts"].(map[string]any), "acceptancePlan") // the fixture records one
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Generate(raw, Config{ModulePath: "example.com/todomvc"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for path := range out.Generated {
		if strings.Contains(path, "acceptance") {
			t.Errorf("no acceptancePlan is recorded, yet %s was emitted", path)
		}
	}
}

// The generated acceptance Go type-checks against the real scenario host (sessions, the launch and
// the probe contexts are the host's).
func TestAcceptance_GeneratedGoCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the real scenario host")
	}
	out := acceptanceOutput(t, nil)
	root := writeModule(t, map[string]string{accGoFile: string(out.Generated[accGoFile])}, moduleOpts{realHost: true})
	if msg, err := goIn(root, nil, "vet", "./internal/..."); err != nil {
		t.Fatalf("the generated acceptance file does not type-check: %v\n%s", err, msg)
	}
}

// A browser step is one actor gesture: its actions are performed in order, the page opened once
// before the first.
func TestAcceptance_MultiActionBrowserStepIsOneOrderedGesture(t *testing.T) {
	act := func(kind, model string) map[string]any {
		return map[string]any{"kind": kind, "model": json.RawMessage(model)}
	}
	spec := string(acceptanceOutput(t, func(holes map[string]any) {
		holes[accCrossVariant+"/s1/act"] = envelope("uiActions", map[string]any{"items": []any{
			act("dblclick", `{"target":{"element":"todo-title"}}`),
			act("fill", `{"target":{"element":"todo-edit-input"},"value":"Buy oat milk"}`),
			act("press", `{"target":{"element":"todo-edit-input"},"key":"Enter"}`),
		}})
	}).Generated[accCrossSpec])
	if strings.Count(spec, "await page.goto('#/');") != 1 {
		t.Errorf("the page is opened once:\n%s", spec)
	}
	at := -1
	for _, line := range []string{
		"await locate(page, 'todo-title').dblclick();",
		"await locate(page, 'todo-edit-input').fill('Buy oat milk');",
		"await locate(page, 'todo-edit-input').press('Enter');",
		"// step 2",
	} {
		i := strings.Index(spec, line)
		if i <= at {
			t.Fatalf("step 1 must perform dblclick, fill, press in order before step 2; %q is out of order:\n%s", line, spec)
		}
		at = i
	}
}

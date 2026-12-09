package testgen

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

const (
	shopDir      = "uitests/generated/shopClient/"
	shopElements = shopDir + "elements.gen.ts"
	shopRuntime  = shopDir + "runtime.gen.ts"
	shopSurface  = shopDir + "surface.spec.gen.ts"
)

// shopDoc is the fixture decoded for editing.
func shopDoc(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/project_tp.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// The shopClient fill's one scenario and its holes the tests edit.
const (
	shopScenario = "browse-orders-P1"
	shopAct      = shopScenario + "/s1/act"
	shopReply    = shopScenario + "/s1/reply/show-orders"
)

// setShopStep answers the shop step's gesture with actions and its reply with observation (a JSON
// array of observables); an empty observation leaves the reply unanswered.
func setShopStep(t *testing.T, doc map[string]any, actions []string, observation string) {
	t.Helper()
	items := make([]any, 0, len(actions))
	for _, a := range actions {
		items = append(items, json.RawMessage(a))
	}
	setHole(t, doc, "shopClient", shopAct, envelope("uiActions", map[string]any{"items": items}))
	if observation == "" {
		delete(holesOf(t, doc, "shopClient"), shopReply)
		return
	}
	setHole(t, doc, "shopClient", shopReply, envelope("uiObservations", map[string]any{"items": json.RawMessage(observation)}))
}

func mustGenerate(t *testing.T, doc map[string]any) Output {
	t.Helper()
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func requireContains(t *testing.T, what, src string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(src, want) {
			t.Errorf("%s lacks %q:\n%s", what, want, src)
		}
	}
}

func requireAbsent(t *testing.T, what, src string, bads ...string) {
	t.Helper()
	for _, bad := range bads {
		if strings.Contains(src, bad) {
			t.Errorf("%s must not carry %q:\n%s", what, bad, src)
		}
	}
}

func TestPlaywright_LocatesByRoleFromDesign(t *testing.T) {
	out, err := generateShopStep(t, []string{act("check", tgt("order-done"))}, `[`+act("checked", tgt("order-done"))+`]`)
	if err != nil {
		t.Fatal(err)
	}
	spec := string(out.Generated[shopSpec])
	requireContains(t, "spec", spec, "locate(page, 'order-done')", "import { locate } from './elements.gen';")
	requireAbsent(t, "spec", spec, "getByTestId")
	els := string(out.Generated[shopElements])
	requireContains(t, "elements.gen.ts", els,
		"'order-done': { role: 'checkbox', name: 'Done', within: 'order-row', repeats: true },",
		"'orders-tab': { role: 'button', name: 'Orders', repeats: false },",
		"export function locate(page: Page, id: ElementId, nth?: number): Locator {",
		".getByRole(",
		"exact: true",
		"locate(page, spec.within)",
	)
	// a role located by structure carries no name option
	requireContains(t, "elements.gen.ts", els, "'orders-list': { role: 'list', name: '', repeats: false },")
}

func TestPlaywright_NthTargetIndexesTheLocator(t *testing.T) {
	nth := `{"target":{"element":"order-row","nth":2}}`
	out, err := generateShopStep(t, []string{act("hover", nth)}, `[`+act("visible", nth)+`]`)
	if err != nil {
		t.Fatal(err)
	}
	requireContains(t, "spec", string(out.Generated[shopSpec]), "locate(page, 'order-row', 2).hover()")
}

func TestPlaywright_LayerA_ImmediateUnderLatency(t *testing.T) {
	out, err := generateShopStep(t, []string{
		act("navigate", `{"route":"/orders"}`),
		act("check", tgt("order-done")),
		act("fill", `{"target":{"element":"order-edit"},"value":"rename"}`),
		act("click", tgt("orders-tab")),
	}, `[`+act("checked", tgt("order-done"))+`,`+act("text", `{"target":{"element":"order-count"},"text":"1 item left"}`)+`]`)
	if err != nil {
		t.Fatal(err)
	}
	spec := string(out.Generated[shopSpec])
	requireContains(t, "spec", spec,
		"await installLatency(page, Number(process.env.AIARCH_UI_LATENCY_MS ?? 1500));",
		"import { atRest, immediate, installLatency, settled } from './runtime.gen';", // exactly what the body uses
		// Layer A: what the action itself changes in place, asserted at once
		"await locate(page, 'order-done').check();\n  await expect(locate(page, 'order-done')).toBeChecked(immediate);",
		"await locate(page, 'order-edit').fill('rename');\n  await expect(locate(page, 'order-edit')).toHaveValue('rename', immediate);",
		// what needs the server keeps the default timeout
		"await expect(locate(page, 'order-count')).toHaveText('1 item left');",
	)
	// the latency is installed before the first navigation
	if lat, nav := strings.Index(spec, "installLatency(page"), strings.Index(spec, "page.goto("); lat < 0 || nav < 0 || lat > nav {
		t.Errorf("installLatency must precede goto (%d, %d):\n%s", lat, nav, spec)
	}
	// a click changes nothing in place: no Layer A line after it
	if strings.Contains(spec, "click();\n  await expect(locate(page, 'orders-tab'))") {
		t.Errorf("a click has no Layer A observable:\n%s", spec)
	}
	rt := string(out.Generated[shopRuntime])
	requireContains(t, "runtime.gen.ts", rt,
		"export const immediate = { timeout: Number(process.env.AIARCH_UI_IMMEDIATE_MS ?? 250) };",
		"export async function installLatency(",
		"page.route('**/*'",
		"export function assertNever(",
		"export async function arrange(",
		"X-Dev-Principal",
		"default:\n      return assertNever(",
	)
	// the arrange kinds the scenario host performs reach its endpoint (the local profile serves
	// /__scenariohost, forwarding to the host a web scenario run serves), and nothing skips a scenario
	// for want of it
	requireContains(t, "runtime.gen.ts", rt, "'/__scenariohost/'", "case 'advanceClock':", "case 'failNext':", "arrangeContractPath")
	requireAbsent(t, "runtime.gen.ts", rt, "seed")
	requireAbsent(t, "runtime.gen.ts", rt, "skipUntilScenarioHost", "test.skip")
}

func TestPlaywright_UncheckAndSelectAreLayerA(t *testing.T) {
	out, err := generateShopStep(t, []string{act("uncheck", tgt("order-flag"))}, `[`+act("unchecked", tgt("order-flag"))+`]`)
	if err != nil {
		t.Fatal(err)
	}
	requireContains(t, "spec", string(out.Generated[shopSpec]), "await expect(locate(page, 'order-flag')).not.toBeChecked(immediate);")
}

func TestPlaywright_SurfaceSpecCoversEveryElement(t *testing.T) {
	out := generate(t)
	surf := string(out.Generated[shopSurface])
	requireContains(t, "surface spec", surf,
		"test('surface — orders'",
		"await page.goto('/orders');",
		"await expect(locate(page, 'orders-tab')).toBeAttached();",
		"await expect(locate(page, 'orders-list')).toBeAttached();",
		"await expect(locate(page, 'order-count')).toBeAttached();",
	)
	// one item per row is not on an empty page, nor is anything inside it
	requireAbsent(t, "surface spec", surf, "'order-row'", "'order-done'", "'order-edit'")
	// the design is checked before any scenario runs
	cfg := string(out.Generated[shopConfig])
	requireContains(t, "config", cfg, "name: 'surface'", "dependencies: ['surface']", "video: 'on'", "trace: 'on'", "workers: 1,")
	// the surface check is not a scenario verdict
	requireContains(t, "reporter", string(out.Generated[shopReporter]), "'surface'")
}

func TestPlaywright_ActionSwitchExhaustive(t *testing.T) {
	// Go-side exhaustiveness is compile-enforced (gochecksumtype over the sealed UIAction); this pins
	// that every kind of the dialect is emitted through the design's locator.
	models := map[string]string{
		"navigate": `{"route":"/orders"}`, "press": `{"target":{"element":"order-edit"},"key":"Enter"}`,
		"select": `{"target":{"element":"order-edit"},"option":"o"}`, "fill": `{"target":{"element":"order-edit"},"value":"v"}`,
	}
	for _, k := range methodcheck.UIActionKinds() {
		model, ok := models[k]
		if !ok {
			model = tgt("order-row")
		}
		a, err := methodcheck.ParseUIAction(act(k, model))
		if err != nil {
			t.Fatalf("action %s: %v", k, err)
		}
		line := playwrightActionLine(a, methodcheck.SurfaceWeb)
		if line == "" {
			t.Errorf("action %s has no emitter", k)
		}
		if k != "navigate" && !strings.Contains(line, "locate(page, ") {
			t.Errorf("action %s does not locate through the design: %s", k, line)
		}
	}
}

func TestPlaywright_NoHooksEmitted(t *testing.T) {
	out := generate(t)
	for p, src := range out.Generated {
		if strings.HasSuffix(p, "hooks.ts") {
			t.Errorf("a hooks file was generated: %s", p)
		}
		if strings.HasSuffix(p, ".ts") && strings.Contains(string(src), "hooks") {
			t.Errorf("%s still mentions hooks:\n%s", p, src)
		}
	}
	if _, has := reflect.TypeFor[Output]().FieldByName("HooksOnce"); has {
		t.Error("Output.HooksOnce must be deleted: no generator emits an agent-owned file")
	}
}

// A reply that states nothing, or no answer at a reply the form asks to observe, is refused: a browser
// step's reply states at least one thing the user sees.
func TestPlaywright_EmptyObservationRefusedAtGeneration(t *testing.T) {
	for name, c := range map[string]struct{ observation, want string }{
		"empty array":    {`[]`, "asserts nothing"},
		"no observation": {``, "no answer"},
	} {
		_, err := generateShopStep(t, []string{act("click", tgt("orders-tab"))}, c.observation)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "shopClient browse-orders-P1") {
			t.Errorf("%s: err %v, want a refusal naming the scenario and saying %q", name, err, c.want)
		}
	}
}

// A screen with no elements would generate a surface test that opens its route and asserts nothing
// (GC-1: no test that asserts nothing is representable), so generation refuses it.
func TestPlaywright_ScreenWithNoElementsRefusedAtGeneration(t *testing.T) {
	doc := shopDoc(t)
	design := doc["phaseArtifacts"].(map[string]any)["uiDesign"].(map[string]any)["shopClient"].(map[string]any)
	design["screens"] = append(design["screens"].([]any), map[string]any{"id": "archive", "route": "/archive", "elements": []any{}})
	_, err := generateDoc(t, doc)
	if err == nil || !strings.Contains(err.Error(), "shopClient") || !strings.Contains(err.Error(), `"archive"`) || !strings.Contains(err.Error(), "no elements") {
		t.Errorf("err %v, want a refusal naming the surface and the screen with no elements", err)
	}
}

func TestPlaywright_UnknownElementRefused(t *testing.T) {
	_, err := generateShopStep(t, []string{act("click", tgt("no-such-button"))}, `[`+act("visible", tgt("orders-list"))+`]`)
	if err == nil || !strings.Contains(err.Error(), `"no-such-button"`) || !strings.Contains(err.Error(), "uiDesign") {
		t.Errorf("err %v, want a refusal naming the element the design lacks", err)
	}
	_, err = generateShopStep(t, []string{act("click", tgt("orders-tab"))}, `[`+act("visible", tgt("ghost"))+`]`)
	if err == nil || !strings.Contains(err.Error(), `"ghost"`) {
		t.Errorf("err %v, want a refusal naming the observed element the design lacks", err)
	}
}

func TestPlaywright_NoDesignRefusedWhenAStepNeedsOne(t *testing.T) {
	doc := shopDoc(t)
	delete(doc["phaseArtifacts"].(map[string]any), "uiDesign")
	_, err := generateDoc(t, doc)
	if err == nil || !strings.Contains(err.Error(), "shopClient") || !strings.Contains(err.Error(), "uiDesign") {
		t.Errorf("err %v, want a refusal naming the surface with no uiDesign", err)
	}
}

// A browser plan sets up through a REST sibling's routes, takes its environment through the scenario
// host's endpoint, opens its entry screen, then steps and probes, in that order.
func TestPlaywright_ArrangeOverRESTAndProbes(t *testing.T) {
	const key = "todoWebApp"
	doc, form := todomvcFillDoc(t, key)
	sf := setupOnFirstScenario(t, doc, form, key, "todo-api", "x")
	setHole(t, doc, key, string(sf.Env.ID), envFill(failNextStep("list-manager", "AddTodo", "Refused")))
	probed := slices.ContainsFunc(sf.Steps, func(st testplan.StepForm) bool { return st.Effect != nil && len(st.Effect.Options) > 0 })
	spec := string(mustGenerate(t, doc).Generated["uitests/generated/"+key+"/"+sf.ID+".spec.gen.ts"])
	requireContains(t, "spec", spec,
		"await arrange(testInfo, { kind: 'contractCall',",
		// the host's kinds are performed through the local profile's /__scenariohost endpoint, by the
		// contract key the server's fault seam takes the fault by
		"await arrange(testInfo, { kind: 'failNext', component: 'listManager', operation: 'AddTodo', errorCode: 'Refused' });",
	)
	requireAbsent(t, "spec", spec, "test.skip(")
	// setup precedes the environment, both precede the entry screen and the steps
	c, f, n := strings.Index(spec, "kind: 'contractCall'"), strings.Index(spec, "kind: 'failNext'"), strings.Index(spec, "// the entry screen")
	if c < 0 || c >= f || f >= n || n >= strings.Index(spec, "// step ") {
		t.Errorf("order wrong (contractCall %d, failNext %d, entry %d):\n%s", c, f, n, spec)
	}
	if probed {
		if p := strings.Index(spec, "await probe(testInfo, { verb: "); p < n {
			t.Errorf("a probe follows its step (probe %d, entry %d):\n%s", p, n, spec)
		}
	}
}

// A sticky failNext reaches the host with every: true, and a spec that armed any fault ends with the
// untaken-fault check, after its last step; a spec that armed none has no such check.
func TestPlaywright_StickyFaultAndTheUntakenCheck(t *testing.T) {
	const key = "todoWebApp"
	doc, form := todomvcFillDoc(t, key)
	sf := setupOnFirstScenario(t, doc, form, key, "todo-api", "x")
	setHole(t, doc, key, string(sf.Env.ID), envFill(failEveryStep("list-manager", "AddTodo", "Refused")))
	out := mustGenerate(t, doc)
	spec := string(out.Generated["uitests/generated/"+key+"/"+sf.ID+".spec.gen.ts"])
	requireContains(t, "spec", spec,
		"await arrange(testInfo, { kind: 'failNext', component: 'listManager', operation: 'AddTodo', errorCode: 'Refused', every: true });",
		"await settleFaults(testInfo);",
		"settleFaults, settled } from './runtime.gen';",
	)
	if s, l := strings.Index(spec, "await settleFaults(testInfo);"), strings.LastIndex(spec, "// step "); s < l {
		t.Errorf("the untaken-fault check precedes the last step:\n%s", spec)
	}
	for name, other := range out.Generated {
		if strings.HasPrefix(name, "uitests/generated/"+key+"/") && strings.HasSuffix(name, ".spec.gen.ts") &&
			!strings.Contains(string(other), "kind: 'failNext'") && strings.Contains(string(other), "settleFaults") {
			t.Errorf("%s arms no fault but settles faults", name)
		}
	}
}

// advanceClock moves only the host's clock; the booted server's components read real time, so a browser
// scenario that takes it cannot do what it says. It is refused at generation, naming the scenario, never
// skipped and never emitted (earmark E17: a model-declared clock for the composition root).
func TestPlaywright_AdvanceClockRefused(t *testing.T) {
	doc := shopDoc(t)
	setHole(t, doc, "shopClient", shopScenario+"/env", envFill(advanceClockStep("36h")))
	_, err := generateDoc(t, doc)
	if err == nil {
		t.Fatal("a browser scenario taking advanceClock generated, want a refusal")
	}
	for _, want := range []string{"advanceClock", shopScenario, "E17"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

// A browser surface's own UI ops have no route, so its form offers no setup through one, and Lower
// refuses a setup call the form does not offer.
func TestPlaywright_ArrangeRefusesWhatHasNoRoute(t *testing.T) {
	doc := shopDoc(t)
	setHole(t, doc, "shopClient", shopScenario+"/setup", setupFill(setupCallFill("setup:shop-client.OpenOrders", "customer",
		map[string]any{"action": litFill(map[string]any{"kind": "click", "model": map[string]any{"target": map[string]any{"element": "orders-tab"}}})}, succeedsFill())))
	if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), "setup:shop-client.OpenOrders is not one of the setup options") {
		t.Errorf("err %v, want a refusal naming the setup call the form does not offer", err)
	}
}

func TestPlaywright_ElementNamedLikeAnImmediateLabelIsNotImmediate(t *testing.T) {
	// order-row is named "Order"; whatever the labels of the derived outputs say, an observable of a reply
	// the scenario does not mark Immediate (the shop's answers after a call to order-manager) is asserted
	// under the default timeout.
	out, err := generateShopStep(t, []string{act("click", tgt("orders-tab"))}, `[`+act("visible", tgt("order-row"))+`]`)
	if err != nil {
		t.Fatal(err)
	}
	spec := string(out.Generated[shopSpec])
	requireContains(t, "spec", spec, "await expect(locate(page, 'order-row')).toBeVisible();")
	requireAbsent(t, "spec", spec, "toBeVisible(immediate)", "immediate }")
}

// A reply the scenario marks Immediate (no component call lies between the gesture and it) is the
// step's own answer to the asker: its observables are asserted right after the gesture, under the
// immediate timeout (LoweredUI.Immediate), never reported as a warning.
func TestPlaywright_ImmediateReplyIsAssertedAtOnce(t *testing.T) {
	doc := shopDoc(t)
	design := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)
	for _, v := range design["dynamicViews"].([]any) {
		if view := v.(map[string]any); view["useCaseId"] == "browse-orders" {
			step := view["steps"].([]any)[0].(map[string]any)
			step["calls"] = step["calls"].([]any)[:1] // the shop answers before any component call
		}
	}
	delete(doc["phaseArtifacts"].(map[string]any)["testPlan"].(map[string]any), "orderManager")
	setShopStep(t, doc, []string{act("click", tgt("orders-tab"))}, `[`+act("visible", tgt("order-row"))+`]`)
	out := mustGenerate(t, doc)
	spec := string(out.Generated[shopSpec])
	requireContains(t, "spec", spec,
		"await locate(page, 'orders-tab').click();\n  await expect(locate(page, 'order-row')).toBeVisible(immediate);",
		"import { atRest, immediate, installLatency, settled } from './runtime.gen';")
	if slices.ContainsFunc(out.Warnings, func(w string) bool { return strings.Contains(w, "Immediate") }) {
		t.Errorf("an Immediate reply joined to its observables is asserted, not warned about: %v", out.Warnings)
	}
}

// The imports name what the body used, not what its text happens to contain.
func TestPlaywright_ImportsFollowUseNotText(t *testing.T) {
	out, err := generateShopStep(t, []string{act("click", tgt("orders-tab"))}, `[`+act("text", `{"target":{"element":"order-count"},"text":"expect( locate( "}`)+`]`)
	if err != nil {
		t.Fatal(err)
	}
	requireContains(t, "spec", string(out.Generated[shopSpec]), "import { test, expect } from '@playwright/test';", "import { locate } from './elements.gen';")

	// a skipped-by-arrange-only spec that asserts through navigate/url uses neither locate nor a locator-free expect import
	out, err = generateShopStep(t, []string{act("navigate", `{"route":"/orders"}`)}, `[`+act("url", `{"route":"/orders"}`)+`]`)
	if err != nil {
		t.Fatal(err)
	}
	spec := string(out.Generated[shopSpec])
	requireContains(t, "spec", spec, "import { test, expect } from '@playwright/test';")
	requireAbsent(t, "spec", spec, "elements.gen")
}

func TestPlaywright_ContainerLoopRefused(t *testing.T) {
	doc := shopDoc(t)
	els := doc["phaseArtifacts"].(map[string]any)["uiDesign"].(map[string]any)["shopClient"].(map[string]any)["screens"].([]any)[0].(map[string]any)["elements"].([]any)
	for _, e := range els {
		m := e.(map[string]any)
		if m["id"] == "orders-list" {
			m["within"] = "order-row" // order-row is within orders-list
		}
	}
	_, err := generateDoc(t, doc)
	if err == nil || !strings.Contains(err.Error(), "loop") || !strings.Contains(err.Error(), "orders-list within order-row within orders-list") {
		t.Errorf("err %v, want a refusal naming the container loop", err)
	}
}

func TestPlaywright_RuntimeIsTheEmbeddedSource(t *testing.T) {
	out := generate(t)
	if got := string(out.Generated[shopRuntime]); got != genHeader+"\n"+tsRuntimeSource {
		t.Errorf("runtime.gen.ts must be the embedded tsruntime/runtime.ts under the generated header:\n%s", got)
	}
}

// ---- a component scenario opens the surface's entry screen first: the form's generated precondition
// (HarnessCapabilities.BrowserEntry), never emitter folklore (ISS-040-1) ----

func TestPlaywright_EntryScreenOpensBeforeTheFirstStep_McpApp(t *testing.T) {
	out := mustGenerate(t, shopSurfaceDoc(t, "mcpApp", []string{act("dblclick", tgt("order-row"))}, `[`+act("visible", tgt("order-row"))+`]`))
	spec := string(out.Generated[shopSpec])
	requireContains(t, "mcpApp spec", spec, "await openApp(page, '/orders');", "openApp")
	requireAbsent(t, "mcpApp spec", spec, "page.goto(")
	open, step := strings.Index(spec, "await openApp(page, '/orders');"), strings.Index(spec, "// step 1")
	if open < 0 || step < 0 || open > step {
		t.Errorf("the entry screen must open before the first step (%d, %d):\n%s", open, step, spec)
	}
	if i := strings.Index(spec, "} from './runtime.gen';"); i < 0 || !strings.Contains(spec[:i], "openApp") {
		t.Errorf("openApp must be imported from the runtime:\n%s", spec)
	}
}

func TestPlaywright_EntryScreenOpensBeforeTheFirstStep_Web(t *testing.T) {
	out := mustGenerate(t, shopSurfaceDoc(t, "web", []string{act("click", tgt("orders-tab"))}, `[`+act("visible", tgt("orders-list"))+`]`))
	spec := string(out.Generated[shopSpec])
	requireContains(t, "web spec", spec, "await page.goto('/orders');")
	requireAbsent(t, "web spec", spec, "openApp")
	open, step := strings.Index(spec, "await page.goto('/orders');"), strings.Index(spec, "// step 1")
	if open < 0 || step < 0 || open > step {
		t.Errorf("the entry screen must open before the first step (%d, %d):\n%s", open, step, spec)
	}
}

// The entry screen opens once per scenario, whatever the gestures are; a navigate in a gesture is that
// gesture's own act, after it.
func TestPlaywright_EntryScreenOpensExactlyOnce(t *testing.T) {
	for _, surface := range []string{"web", "mcpApp"} {
		out := mustGenerate(t, shopSurfaceDoc(t, surface, []string{act("click", tgt("orders-tab")), act("hover", tgt("orders-list"))}, `[`+act("visible", tgt("orders-list"))+`]`))
		spec := string(out.Generated[shopSpec])
		if opens := strings.Count(spec, "page.goto(") + strings.Count(spec, "openApp(page,"); opens != 1 {
			t.Errorf("%s: one open for the scenario, got %d:\n%s", surface, opens, spec)
		}
		out = mustGenerate(t, shopSurfaceDoc(t, surface, []string{act("navigate", `{"route":"/orders"}`), act("click", tgt("orders-tab"))}, `[`+act("visible", tgt("orders-list"))+`]`))
		spec = string(out.Generated[shopSpec])
		entry, step := strings.Index(spec, "// the entry screen"), strings.Index(spec, "// step 1")
		if opens := strings.Count(spec, "page.goto(") + strings.Count(spec, "openApp(page,"); opens != 2 || entry < 0 || entry > step {
			t.Errorf("%s: the entry, then the gesture's own navigate, got %d opens:\n%s", surface, opens, spec)
		}
	}
}

// A browser scenario opens its surface's entry screen first (SPEC §8): a surface whose UI design records
// no route gives it none to open, which is a generation error, never a spec that starts on a blank page.
func TestPlaywright_NoEntryRouteIsRefused(t *testing.T) {
	doc := shopDoc(t)
	design := doc["phaseArtifacts"].(map[string]any)["uiDesign"].(map[string]any)["shopClient"].(map[string]any)
	design["screens"].([]any)[0].(map[string]any)["route"] = ""
	if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), "entry screen") || !strings.Contains(err.Error(), "browse-orders-P1") {
		t.Errorf("err %v, want a refusal naming the scenario with no entry screen", err)
	}
}

// A browser step states no outcome of its own: its expect hole accepts nothing, and Lower refuses an
// answer there (the page never returns the op's result or error).
func TestPlaywright_BrowserExpectTakesNoAnswer(t *testing.T) {
	doc := shopDoc(t)
	setHole(t, doc, "shopClient", shopScenario+"/s1/expect", succeedsFill())
	if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), shopScenario+"/s1/expect") || !strings.Contains(err.Error(), "takes []") {
		t.Errorf("err %v, want a refusal of the answer at the browser step's expect", err)
	}
}

// An Immediate reply's observables (the step's own answer to the asker) are asserted first, right after
// the gesture under the immediate timeout; the rest follow under the default timeout.
func TestPlaywright_ImmediateObservationsFirst(t *testing.T) {
	w := &specWriter{plan: componentPlan{Key: "shopClient"}, uses: map[string]bool{}, byID: map[string]methodcheck.UIElement{}}
	for _, id := range []string{"orders-tab", "orders-list", "order-count"} {
		w.byID[id] = methodcheck.UIElement{ID: id}
	}
	visible := func(el string) methodcheck.UIObservable {
		return methodcheck.UIVisible{Target: methodcheck.UITarget{Element: el}}
	}
	err := w.ui(&LoweredUI{
		Actions:      []methodcheck.UIAction{methodcheck.UIClick{Target: methodcheck.UITarget{Element: "orders-tab"}}},
		Observations: []methodcheck.UIObservable{visible("order-count"), visible("orders-list")},
		Immediate:    []bool{false, true},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "  await locate(page, 'orders-tab').click();\n" +
		"  await expect(locate(page, 'orders-list')).toBeVisible(immediate);\n" +
		"  await expect(locate(page, 'order-count')).toBeVisible();\n"
	if got := w.b.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestPlaywright_ConfigsBoundTheActionAndNavigationTimeouts(t *testing.T) {
	want := []string{"actionTimeout: 15000", "navigationTimeout: 30000", "video: 'on'", "trace: 'on'"}
	requireContains(t, "playwrightConfig", playwrightConfig("r"), want...)
	requireContains(t, "acceptancePlaywrightConfig", acceptancePlaywrightConfig("r"), want...)
}

// A reply asserted under the default timeout waits for the server's answers (installLatency holds every
// call 1.5 s, and a reply may follow several in sequence: an MCP App's toggle-all is a tool call and a
// re-read, 3.6 s before the page shows it on a quiet machine). Playwright's own 5 s default left a slower
// runner under 2 s of margin (final-review F9: toggle-all-todos-P1 TP-BROKEN on unchanged code), so the
// configs bound an expect by the reply budget, AIARCH_UI_REPLY_MS (15 s by default), and the immediate
// and at-rest assertions keep their own short timeouts.
func TestPlaywright_ConfigsBoundAReplyByTheReplyBudget(t *testing.T) {
	want := "expect: { timeout: Number(process.env.AIARCH_UI_REPLY_MS ?? 15000) }"
	requireContains(t, "playwrightConfig", playwrightConfig("r"), want)
	requireContains(t, "acceptancePlaywrightConfig", acceptancePlaywrightConfig("r"), want)
}

// The step's final page (its replies after its last component call) is re-asserted once the step's calls
// have completed: after its last reply, settled waits the calls out, then every final observation holds
// at once under the short atRest timeout, in reply order. A run that passes through the final state and
// leaves it passes the retrying assertions before, never this one.
func TestPlaywright_FinalPageIsReassertedAtRest(t *testing.T) {
	out, err := generateShopStep(t, []string{act("click", tgt("orders-tab"))},
		`[`+act("checked", tgt("order-done"))+`,`+act("text", `{"target":{"element":"order-count"},"text":"1 item left"}`)+`]`)
	if err != nil {
		t.Fatal(err)
	}
	requireContains(t, "spec", string(out.Generated[shopSpec]), settledHeader) // the harness limit, stated up front
	requireContains(t, "spec", string(out.Generated[shopSpec]), `  await expect(locate(page, 'order-done')).toBeChecked();
  await expect(locate(page, 'order-count')).toHaveText('1 item left');
  // the final page: the step's calls completed, it ends on what its last replies show
  await settled(page);
  await expect(locate(page, 'order-done')).toBeChecked(atRest);
  await expect(locate(page, 'order-count')).toHaveText('1 item left', atRest);
});`)
}

// Only a Final observation is on the final page: one a further call follows (a page the step passes
// through) is asserted once, retrying, and never at rest; a step with no Final observation (an
// acceptance step, a probe: Final nil) waits for nothing.
func TestPlaywright_FinalPageHoldsOnlyFinalObservations(t *testing.T) {
	text := func(s string) methodcheck.UIObservable {
		return methodcheck.UIText{Target: methodcheck.UITarget{Element: "status"}, Text: s}
	}
	emit := func(ui *LoweredUI) string {
		t.Helper()
		w := &specWriter{plan: componentPlan{Key: "shopClient"}, uses: map[string]bool{}, byID: map[string]methodcheck.UIElement{"status": {ID: "status"}}}
		if err := w.ui(ui); err != nil {
			t.Fatal(err)
		}
		return w.b.String()
	}
	got := emit(&LoweredUI{
		Observations: []methodcheck.UIObservable{text("Saving"), text("Saved"), text("Synced")},
		Immediate:    []bool{true, false, false},
		Final:        []bool{false, false, true},
	})
	want := `  await expect(locate(page, 'status')).toHaveText('Saving', immediate);
  await expect(locate(page, 'status')).toHaveText('Saved');
  await expect(locate(page, 'status')).toHaveText('Synced');
  // the final page: the step's calls completed, it ends on what its last replies show
  await settled(page);
  await expect(locate(page, 'status')).toHaveText('Synced', atRest);
`
	if got != want {
		t.Errorf("spec body =\n%s\nwant\n%s", got, want)
	}
	if got := emit(&LoweredUI{Observations: []methodcheck.UIObservable{text("Saved")}, Immediate: []bool{false}}); strings.Contains(got, "settled") {
		t.Errorf("a step with no Final observation waits for nothing:\n%s", got)
	}
}

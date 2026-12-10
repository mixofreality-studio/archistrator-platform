package testgen

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/composegen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/internal/testfixtures"
	projectmodel "github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// generateMutated emits the shared fixture after mutate has edited its decoded document.
func generateMutated(t *testing.T, mutate func(doc map[string]any)) Output {
	t.Helper()
	doc := fixtureDoc(t)
	mutate(doc)
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGo_NoHooksFileEmitted(t *testing.T) {
	out := generate(t)
	for p := range out.Generated {
		if strings.HasSuffix(p, "_hooks_test.go") {
			t.Errorf("a Go hooks file was emitted: %s", p)
		}
	}
	src := string(out.Generated[billingGen])
	for _, want := range []string{
		// the subject and the replay registration come from the generated scenariocompose package
		"var subject billing.BillingManager = scenariocompose.NewBillingManager(t, h)",
		"\"example.com/app/server/internal/scenariocompose\"",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
	for _, bad := range []string{"newSubject", "replayWorkflows", "callContext", "probeProcessOrder", "FILL"} {
		if strings.Contains(src, bad) {
			t.Errorf("the generated file must not mention %q:\n%s", bad, src)
		}
	}
}

// The compose package's path is the one composegen emits to.
func TestGo_ComposeImportIsComposegens(t *testing.T) {
	if want := path.Dir(composegen.ScenarioComposeFile); scenarioComposeDir != want {
		t.Fatalf("scenarioComposeDir = %q, want %q", scenarioComposeDir, want)
	}
}

func TestGo_PrincipalFromPlan(t *testing.T) {
	raw, err := os.ReadFile("testdata/project_tp.json")
	if err != nil {
		t.Fatal(err)
	}
	renamed := strings.ReplaceAll(strings.ReplaceAll(string(raw), `"customer"`, `"team-member"`), `"principal:customer"`, `"principal:team-member"`)
	out, err := Generate([]byte(renamed), Config{ModulePath: "example.com/app/server"})
	if err != nil {
		t.Fatal(err)
	}
	src := string(out.Generated[billingGen])
	for _, want := range []string{
		"h.ManagerContextAs(t, principal(\"team-member\"))",
		"var principals = map[string]scenariohost.Principal{",
		"\"team-member\": {Subject: \"user-customer\", Roles: []string{\"team-member\"}},",
		"func principal(name string) scenariohost.Principal {",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
}

// A fill missing the principal of an actor the form runs a call as never runs the call as a made-up
// identity, or as none: on the current form every scenario running as the actor is skipped as Incomplete,
// naming its principal hole (Task 6.12b); a stale fill is refused.
func TestGo_MissingPrincipalSkipsItsScenariosOrRefusesAStaleFill(t *testing.T) {
	doc := fixtureDoc(t)
	planOfDoc(t, doc, "billingManager")["principals"] = map[string]any{}
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatalf("a current fill without a principal skips its scenarios, got %v", err)
	}
	src := string(out.Generated[billingGen])
	skip := "t.Skip(" + strconv.Quote(testplan.Incomplete{Holes: []testplan.HoleID{"principal/customer"}}.Reason()) + ")"
	if strings.Contains(src, `principal("customer")`) || strings.Count(src, skip) == 0 || strings.Count(src, skip) != strings.Count(src, "t.Skip(") {
		t.Errorf("want every scenario run as customer skipped with %s and no call run as customer, got\n%s", skip, src)
	}
	planOfDoc(t, doc, "billingManager")["formDigest"] = "0000"
	if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), `no principal for actor "customer"`) {
		t.Fatalf("a stale fill: want a refusal naming the actor with no principal, got %v", err)
	}
}

// A component that carries no principal (an Engine) is called on the host's anonymous context, never a
// made-up identity.
func TestGo_NoPrincipalRunsAnonymously(t *testing.T) {
	raw := witnessPlans(t, testfixtures.Fixture(t, "todomvc"), "accessGrantingEngine")
	out, err := Generate(raw, Config{ModulePath: "example.com/app/server"})
	if err != nil {
		t.Fatal(err)
	}
	src := string(out.Generated["internal/engine/accessgranting/engine_scenarios.gen_test.go"])
	if !strings.Contains(src, "h.EngineContext(t)") || strings.Contains(src, "principal(") {
		t.Errorf("an Engine's steps run on the anonymous context:\n%s", src)
	}
}

// refStepsFixture gives orderManager's track-order scenario a second stimulus, so a later step can read an
// earlier one's result.
func refStepsFixture(doc map[string]any) {
	design := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)
	for _, v := range design["dynamicViews"].([]any) {
		view := v.(map[string]any)
		if view["useCaseId"] != "track-order" {
			continue
		}
		step := view["steps"].([]any)[0].(map[string]any)
		step["calls"] = append(step["calls"].([]any), map[string]any{"from": "customer", "to": "order-manager", "mode": "sync", "label": "PlaceOrder", "alt": nil})
	}
}

// withRefSteps fills orderManager's track-order scenario with two steps: step 1 reads the order its
// Precondition mints, step 2 takes step 1's whole result as its argument (PlaceOrder mints its whole
// result, the OrderID, so it is expected as succeeds), and step 2's probe reads a path of step 1's result.
func withRefSteps(t *testing.T, doc map[string]any) {
	t.Helper()
	refStepsFixture(doc)
	setHole(t, doc, "orderManager", "track-order-P1/s1/expect", returnsFill(map[string]any{"id": "o-2"}))
	setHole(t, doc, "orderManager", "track-order-P1/s2/in/order", refFill("s1.result"))
	setHole(t, doc, "orderManager", "track-order-P1/s2/expect", succeedsFill())
	setHole(t, doc, "orderManager", "track-order-P1/s2/effect", chooseFill("probe:order-manager.GetOrder", map[string]any{
		"track-order-P1/s2/effect/in/orderId": refFill("s1.result.id"),
		"track-order-P1/s2/effect/expect":     returnsFill(map[string]any{"id": "o-2"}),
		"track-order-P1/s2/effect/as":         asFill("customer"),
	}))
}

func TestGo_RefThreading(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { withRefSteps(t, doc) })
	src := string(out.Generated[orderGen])
	for _, want := range []string{
		// step 1's order id is the one its Precondition's mint (setup 1) hands out
		"var setup1 any",
		"refInto(t, \"track-order-P1\", 1, setup1, []any{}, &in1.OrderId)",
		// step 2's order argument is step 1's whole result, threaded in before the call
		"refInto(t, \"track-order-P1\", 2, out1, []any{}, &in2.Order)",
		// a probe's argument reads a path of step 1's result
		"refInto(t, \"track-order-P1\", 2, out1, []any{\"id\"}, &in.OrderId)",
		// the probe is a direct call on the subject, as the principal it names
		"return subject.GetOrder(pc.ManagerContextAs(t, principal(\"customer\")), in.OrderId)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
}

// withMintedRef is withRefSteps with step 2's probe reading the OrderID step 2 mints: a step expected as
// succeeds on an op that mints its whole result still binds that result, so a later call refs it.
func withMintedRef(t *testing.T, doc map[string]any) {
	t.Helper()
	withRefSteps(t, doc)
	setHole(t, doc, "orderManager", "track-order-P1/s2/effect", chooseFill("probe:order-manager.GetOrder", map[string]any{
		"track-order-P1/s2/effect/in/orderId": refFill("s2.result"),
		"track-order-P1/s2/effect/expect":     returnsFill(map[string]any{"id": "o-2"}),
		"track-order-P1/s2/effect/as":         asFill("customer"),
	}))
}

// TestGo_SucceedsOnAMintingStepBindsItsResult (RUN-047): the step on PlaceOrder, whose result is the
// OrderID it mints, asserts only that the call succeeded, binds its result, and a later call reads it.
func TestGo_SucceedsOnAMintingStepBindsItsResult(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { withMintedRef(t, doc) })
	src := string(out.Generated[orderGen])
	for _, want := range []string{
		// step 2 states succeeds: the emitted check needs no error and ignores the result
		`{"kind":"succeeds","model":{}}`,
		// its result is bound all the same, and the probe reads it
		"out2, err2 = subject.PlaceOrder(",
		"refInto(t, \"track-order-P1\", 2, out2, []any{}, &in.OrderId)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
	if testing.Short() {
		return
	}
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/manager/order/order.go":                        stubOrder,
		"internal/scenariocompose/compose.go":                    stubComposeBoth,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(out.Generated[billingGen]),
		"internal/manager/order/manager_scenarios.gen_test.go":   string(out.Generated[orderGen]),
		billingNull: string(out.Generated[billingNull]),
		"internal/manager/order/null.gen_test.go": string(out.Generated["internal/manager/order/null.gen_test.go"]),
	}, moduleOpts{})
	if msg, err := goIn(root, nil, "vet", "./..."); err != nil {
		t.Fatalf("the generated files do not type-check: %v\n%s", err, msg)
	}
}

// A setup argument cannot read a step's result: setup runs before every step. Lower refuses it, never a
// silently zero argument.
func TestGo_SetupReadingAStepIsRefused(t *testing.T) {
	doc := fixtureDoc(t)
	setHole(t, doc, "billingManager", "process-order-P2/setup", setupFill(setupCallFill("setup:billing-manager.GetInvoice", "customer",
		map[string]any{"invoiceId": refFill("s1.result")}, succeedsFill())))
	if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), "setup call 1") || !strings.Contains(err.Error(), "has not run") {
		t.Fatalf("a setup argument cannot read a step result that has not run: %v", err)
	}
}

// setupAndEnvAllKinds gives billing's process-order scenario a setup call on its own component and both
// environment steps.
func setupAndEnvAllKinds(t *testing.T, doc map[string]any) {
	t.Helper()
	setHole(t, doc, "billingManager", "process-order-P2/setup", setupFill(setupCallFill("setup:billing-manager.GetInvoice", "customer",
		map[string]any{"invoiceId": litFill("inv-o-2")}, returnsFill(map[string]any{"id": "inv-o-2"}))))
	setHole(t, doc, "billingManager", "process-order-P2/env", envFill(advanceClockStep("1h"), failNextStep("order-manager", "PlaceOrder", "Down")))
}

// A sticky failNext arms the host's FailEvery, so every call of the op fails for the rest of the test.
func TestGo_FailEvery(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) {
		setHole(t, doc, "billingManager", "process-order-P2/env", envFill(failEveryStep("order-manager", "PlaceOrder", "Down")))
	})
	if src := string(out.Generated[billingGen]); !strings.Contains(src, "h.FailEvery(t, \"orderManager\", \"PlaceOrder\", \"Down\")") {
		t.Fatalf("no FailEvery in\n%s", src)
	}
}

func TestGo_ArrangeExhaustive(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { setupAndEnvAllKinds(t, doc) })
	src := string(out.Generated[billingGen])
	ordered := []string{
		"realBillingManager.GetInvoice(h.ManagerContextAs(t, principal(\"customer\")), in.InvoiceId)",
		"expect(t, \"process-order-P2 setup 1\", 0, aout, aerr,",
		"h.AdvanceClock(t, time.Duration(3600000000000))",
		"h.FailNext(t, \"orderManager\", \"PlaceOrder\", \"Down\")",
		"// step 1: RecordPayment",
	}
	last := -1
	for _, w := range ordered {
		i := strings.Index(src, w)
		if i < 0 {
			t.Fatalf("missing %q in\n%s", w, src)
		}
		if i < last {
			t.Errorf("the setup, then the environment, run in order before step 1; %q came early", w)
		}
		last = i
	}
	if !strings.Contains(src, "\"time\"") {
		t.Errorf("an advanceClock needs the time import:\n%s", src)
	}
}

// The environment emitter's switch over the sealed EnvStep has one case per variant and no default, so
// gochecksumtype (and a missing case at review) catches a third kind nobody emits.
func TestGo_ArrangeSwitchIsExhaustiveWithoutDefault(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "emit_arrange.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cases []string
	hasDefault := false
	ast.Inspect(f, func(n ast.Node) bool {
		sw, ok := n.(*ast.TypeSwitchStmt)
		if !ok {
			return true
		}
		for _, c := range sw.Body.List {
			cc := c.(*ast.CaseClause)
			if cc.List == nil {
				hasDefault = true
			}
			for _, e := range cc.List {
				if sel, ok := e.(*ast.SelectorExpr); ok {
					cases = append(cases, sel.Sel.Name)
				}
			}
		}
		return true
	})
	if hasDefault {
		t.Error("the environment switch has a default arm")
	}
	for _, kind := range []string{"AdvanceClock", "FailNext"} {
		if !slices.Contains(cases, kind) {
			t.Errorf("the environment switch lacks a case for %s (has %v)", kind, cases)
		}
	}
}

// ---- the generated differential, compiled and run ----

const stubBilling = `package billing

import fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"

type Invoice struct {
	ID    string ` + "`json:\"id\"`" + `
	State string ` + "`json:\"state\"`" + `
}

type BillingManager interface {
	RecordPayment(ctx fwm.Context, invoiceId string, amount int64) error
	GetInvoice(ctx fwm.Context, invoiceId string) (Invoice, error)
}
`

// stubCompose builds the subject: a null one answers "paid" whatever happened, a real one is paid only
// after RecordPayment.
const stubCompose = `package scenariocompose

import (
	"os"
	"testing"

	"example.com/app/server/internal/manager/billing"
	fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
)

type subject struct{ paid, null, blocking, hung bool }

func (s *subject) RecordPayment(fwm.Context, string, int64) error { s.paid = true; return nil }
func (s *subject) GetInvoice(ctx fwm.Context, _ string) (billing.Invoice, error) {
	// a read that long-polls: "blocking" waits until the invoice is paid, "hung" never returns
	if s.hung || (s.blocking && !s.paid) {
		<-ctx.Done()
		return billing.Invoice{}, ctx.Err()
	}
	if s.paid || s.null {
		return billing.Invoice{ID: "inv-o-2", State: "paid"}, nil
	}
	return billing.Invoice{ID: "inv-o-2", State: "requested"}, nil
}

func NewBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager {
	mode := os.Getenv("STUB_SUBJECT")
	return &subject{null: mode == "null", blocking: mode == "blocking", hung: mode == "hung"}
}

func NewRealBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager {
	return NewBillingManager(t, h)
}

func NullBillingManager(inner billing.BillingManager, ops ...string) billing.BillingManager { return inner }

func Workflows() scenariohost.Workflows { return scenariohost.Workflows{} }
`

// runGenerated builds a module around the generated billing scenarios file and runs one scenario with the
// subject the env asks for, returning go test's combined output.
func runGenerated(t *testing.T, gen, nullFile []byte, run, subject string) (string, error) {
	t.Helper()
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/scenariocompose/compose.go":                    stubCompose,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(gen),
		billingNull: string(nullFile),
	}, moduleOpts{})
	return goIn(root, []string{"STUB_SUBJECT=" + subject}, "test", "-count=1", "-run", run, "./internal/manager/billing/")
}

// TestGo_DifferentialFailsVacuous compiles the generated file and runs its process-order scenario against a
// null subject, whose invoice reads "paid" before and after: the probe's expectation held before the step
// ran, so the scenario proves nothing and must fail as vacuous. Against a subject that really pays, the same
// file passes.
func TestGo_DifferentialFailsVacuous(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	generated := generate(t).Generated
	gen, nullFile := generated[billingGen], generated[billingNull]
	out, err := runGenerated(t, gen, nullFile, "^TestScenario_process_order_P2$", "null")
	if err == nil {
		t.Fatalf("a null subject passed the scenario:\n%s", out)
	}
	if !strings.Contains(out, "vacuous") {
		t.Fatalf("the failure must say vacuous:\n%s", out)
	}
	out, err = runGenerated(t, gen, nullFile, "^TestScenario_process_order_P2$", "real")
	if err != nil {
		t.Fatalf("a subject that really pays must pass the scenario: %v\n%s", err, out)
	}
}

func TestMCP_NoPermitAll(t *testing.T) {
	out := generateShopTools(t)
	src := string(out.Generated[toolsGen])
	for _, bad := range []string{"permitAll", "newSubject", "probeTrackOrderP1S1N2", "Permit: true"} {
		if strings.Contains(src, bad) {
			t.Errorf("an MCP client file must not carry %q:\n%s", bad, src)
		}
	}
	for _, want := range []string{
		"app := h.LaunchDevstack(t, \"\", principal(\"customer\"))",
		"scenariohost.MCPSession(t, app, principal(\"customer\"))",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
	if _, ok := out.Generated[toolsHooks]; ok {
		t.Error("an MCP client gets no hooks file")
	}
}

// ---- the generated files, type-checked ----

const stubOrder = `package order

import fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"

type Order struct {
	ID string ` + "`json:\"id\"`" + `
}

type OrderID string

type OrderManager interface {
	PlaceOrder(ctx fwm.Context, order Order) (OrderID, error)
	GetOrder(ctx fwm.Context, orderId OrderID) (Order, error)
}
`

const stubComposeBoth = `package scenariocompose

import (
	"testing"

	"example.com/app/server/internal/manager/billing"
	"example.com/app/server/internal/manager/order"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
)

func NewBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return nil }
func NewOrderManager(t *testing.T, h *scenariohost.Host) order.OrderManager       { return nil }
func NewRealBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return nil }
func NewRealOrderManager(t *testing.T, h *scenariohost.Host) order.OrderManager       { return nil }

func NullBillingManager(inner billing.BillingManager, ops ...string) billing.BillingManager {
	return inner
}
func NullOrderManager(inner order.OrderManager, ops ...string) order.OrderManager { return inner }
func Workflows() scenariohost.Workflows                                           { return scenariohost.Workflows{} }
`

// A plan that threads refs, mints, sets up and steps the environment and probes compiles: the emitter's
// exhaustive switches and helper calls agree with the helpers it writes beside them.
func TestGo_RefArrangeAndProbesCompile(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generateMutated(t, func(doc map[string]any) {
		withRefSteps(t, doc)
		setupAndEnvAllKinds(t, doc)
	})
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/manager/order/order.go":                        stubOrder,
		"internal/scenariocompose/compose.go":                    stubComposeBoth,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(out.Generated[billingGen]),
		"internal/manager/order/manager_scenarios.gen_test.go":   string(out.Generated[orderGen]),
		billingNull: string(out.Generated[billingNull]),
		"internal/manager/order/null.gen_test.go": string(out.Generated["internal/manager/order/null.gen_test.go"]),
	}, moduleOpts{})
	if msg, err := goIn(root, nil, "vet", "./..."); err != nil {
		t.Fatalf("the generated files do not type-check: %v\n%s", err, msg)
	}
}

// shopToolsConventional is the shop-tools fixture laid out the way clientgen lays a machine client out: its
// package is the tool table internal/client/<leaf>/<manager package> of the Manager it fronts, and the System
// draws that relationship. composegen derives the client's constructor from exactly that.
func shopToolsConventional(t *testing.T, doc map[string]any) {
	t.Helper()
	withShopTools(t, doc)
	doc["serviceContracts"].(map[string]any)["shopTools"].(map[string]any)["goPackage"] = conventionalToolsPkg
	design := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)
	design["relationships"] = append(design["relationships"].([]any),
		map[string]any{"from": "shop-tools", "to": "order-manager", "mode": "queued", "label": "OrderGetOrder"})
}

const (
	conventionalToolsPkg = "internal/client/shoptools/order"
	conventionalToolsGen = conventionalToolsPkg + "/client_scenarios.gen_test.go"
)

// stubOrderCtor and stubBillingCtor stand in for the Managers' generated constructors (modelgen and the
// Manager's own code, which this module does not build); the composition around them is composegen's.
const stubOrderCtor = `package order

func NewOrderManager() OrderManager { return nil }
`

const stubBillingCtor = `package billing

func NewBillingManager() BillingManager { return nil }
`

// The generated MCP file type-checks against the REAL composegen output for the same model and the real
// scenario host: the scenariocompose package is composegen.EmitScenarioCompose over the fixture, not a
// stand-in, and LaunchDevstack and MCPSession are the host's own, so a constructor or a session call the
// emitter writes that they do not provide, or one of another shape, fails here.
func TestMCP_GeneratedFileCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	doc := fixtureDoc(t)
	shopToolsConventional(t, doc)
	// a setup call too: it requests the real component's route on a REST session of the real host
	setHole(t, doc, "shopTools", "track-order-P1/setup", setupFill(setupCallFill("setup:shop-tools.OrderGetOrder", "customer",
		map[string]any{"orderId": litFill("o-9")}, succeedsFill())))
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	m, err := projectmodel.Load(raw)
	if err != nil {
		t.Fatal(err)
	}
	effective := *m
	effective.Deployment = m.EffectiveDeployment("server")
	compose, _, err := composegen.EmitScenarioCompose(&effective, composegen.Config{ContainerKey: "server", ModulePath: "example.com/app/server"})
	if err != nil {
		t.Fatalf("composegen.EmitScenarioCompose: %v", err)
	}
	if strings.Contains(string(compose), "NewShopTools") {
		t.Fatalf("composegen emits a constructor for the shopTools client, which now runs over the wire:\n%s", compose)
	}
	root := writeModule(t, map[string]string{
		"internal/manager/order/order.go":     stubOrder,
		"internal/manager/order/ctor.go":      stubOrderCtor,
		"internal/manager/billing/billing.go": stubBilling,
		"internal/manager/billing/ctor.go":    stubBillingCtor,
		"internal/scenariocompose/compose.go": string(compose),
		conventionalToolsGen:                  string(out.Generated[conventionalToolsGen]),
	}, moduleOpts{realHost: true})
	if msg, err := goIn(root, nil, "vet", "./..."); err != nil {
		t.Fatalf("the generated MCP file does not type-check against composegen's scenariocompose and the real host: %v\n%s", err, msg)
	}
}

// The same generated files type-check against the real scenario host, not just the stub the other tests run
// them on: an arrange primitive or context method the host lacks fails here.
func TestGo_TypeChecksAgainstTheRealHost(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the real scenario host")
	}
	out := generateMutated(t, func(doc map[string]any) {
		withRefSteps(t, doc)
		setupAndEnvAllKinds(t, doc)
	})
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/manager/order/order.go":                        stubOrder,
		"internal/scenariocompose/compose.go":                    stubComposeBoth,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(out.Generated[billingGen]),
		"internal/manager/order/manager_scenarios.gen_test.go":   string(out.Generated[orderGen]),
		billingNull: string(out.Generated[billingNull]),
		"internal/manager/order/null.gen_test.go": string(out.Generated["internal/manager/order/null.gen_test.go"]),
	}, moduleOpts{realHost: true})
	if msg, err := goIn(root, nil, "vet", "./..."); err != nil {
		t.Fatalf("the generated files do not type-check against the real host: %v\n%s", err, msg)
	}
}

// A Manager step whose stimulus comes from a client component runs as the actor whose act reached
// the client, not anonymously: the plan's principals are keyed by actors, never by callers.
func TestGo_PrincipalOfTheActorBehindAClient(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) {
		design := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)
		rerouted := 0
		for _, v := range design["dynamicViews"].([]any) {
			for _, s := range v.(map[string]any)["steps"].([]any) {
				step := s.(map[string]any)
				var calls []any
				for _, c := range step["calls"].([]any) {
					call := c.(map[string]any)
					if call["from"] == "customer" && call["to"] == "billing-manager" {
						calls = append(calls, map[string]any{"from": "customer", "to": "web-app", "mode": "sync", "label": "", "alt": nil})
						call["from"] = "web-app"
						rerouted++
					}
					calls = append(calls, call)
				}
				step["calls"] = calls
			}
		}
		if rerouted == 0 {
			t.Fatal("fixture: no customer call into billing-manager")
		}
		design["components"] = append(design["components"].([]any), map[string]any{"id": "web-app", "name": "WebApp", "kind": "client", "layer": "client"})
		contracts := doc["serviceContracts"].(map[string]any)
		contracts["webApp"] = map[string]any{"component": "webApp", "layer": "Client", "interface": map[string]any{"name": "WebApp", "layer": "client", "operations": []any{}}}
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"from":"web-app"`) {
			t.Fatal("fixture: the manager stimulus must come from web-app")
		}
		renamed := strings.ReplaceAll(strings.ReplaceAll(string(raw), `"customer"`, `"team-member"`), `"principal:customer"`, `"principal:team-member"`)
		clear(doc)
		if err := json.Unmarshal([]byte(renamed), &doc); err != nil {
			t.Fatal(err)
		}
	})
	src := string(out.Generated[billingGen])
	if !strings.Contains(src, `h.ManagerContextAs(t, principal("team-member"))`) || strings.Contains(src, "h.ManagerContext(t)") {
		t.Errorf("the manager step must run as the actor behind web-app:\n%s", src)
	}
}

// expectProbeFile is a test file dropped beside the generated scenarios: it calls the generated
// check helper directly, with the envelope spec the emitter writes, so each Expect variant's judgment
// is proven in the code the generated tests actually carry.
const expectProbeFile = `package billing_test

import (
	"errors"
	"strings"
	"testing"
)

func TestExpectSpec_Returns(t *testing.T) {
	spec := ` + "`" + `{"kind":"returns","model":{"value":{"id":"o-1"}}}` + "`" + `
	if msg := check("s", 1, map[string]any{"id": "o-1", "extra": 2}, nil, spec); msg != "" {
		t.Fatalf("a superset result must satisfy a returns: %s", msg)
	}
	if msg := check("s", 1, map[string]any{"id": "o-2"}, nil, spec); msg == "" {
		t.Fatal("a differing field must fail a returns")
	}
	if msg := check("s", 1, nil, errors.New("boom"), spec); msg == "" {
		t.Fatal("an error must fail a returns")
	}
}

func TestExpectSpec_Fails(t *testing.T) {
	spec := ` + "`" + `{"kind":"fails","model":{"code":"notFound"}}` + "`" + `
	if msg := check("s", 1, nil, nil, spec); msg == "" {
		t.Fatal("a nil error must fail a fails")
	}
	if msg := check("s", 1, nil, errors.New("conflict: x"), spec); msg == "" || !strings.Contains(msg, "notFound") {
		t.Fatalf("code conflict must fail fails{notFound}, naming the code: %q", msg)
	}
	if msg := check("s", 1, nil, errors.New("notFound: x"), spec); msg != "" {
		t.Fatalf("the expected code must pass: %s", msg)
	}
	if msg := check("s", 1, nil, errors.New("anything"), ` + "`" + `{"kind":"fails","model":{"code":""}}` + "`" + `); msg != "" {
		t.Fatalf("an empty code accepts any error: %s", msg)
	}
}

func TestExpectSpec_Succeeds(t *testing.T) {
	spec := ` + "`" + `{"kind":"succeeds","model":{}}` + "`" + `
	if msg := check("s", 1, map[string]any{"ignored": true}, nil, spec); msg != "" {
		t.Fatalf("a nil error must satisfy succeeds whatever the result: %s", msg)
	}
	if msg := check("s", 1, nil, errors.New("boom"), spec); msg == "" {
		t.Fatal("an error must fail a succeeds")
	}
	if msg := check("s", 1, nil, nil, ` + "`" + `{"kind":"bogus","model":{}}` + "`" + `); msg == "" {
		t.Fatal("an unknown kind must fail, never pass")
	}
}
`

// runExpectProbe compiles the generated file with expectProbeFile beside it and runs the named test.
func runExpectProbe(t *testing.T, run string) {
	t.Helper()
	if testing.Short() {
		t.Skip("compiles a module")
	}
	generated := generate(t).Generated
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/scenariocompose/compose.go":                    stubCompose,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(generated[billingGen]),
		billingNull: string(generated[billingNull]),
		"internal/manager/billing/expect_probe_test.go": expectProbeFile,
	}, moduleOpts{})
	if out, err := goIn(root, nil, "test", "-count=1", "-run", run, "./internal/manager/billing/"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestEmit_ExpectReturnsIsSubsetMatch(t *testing.T) { runExpectProbe(t, "^TestExpectSpec_Returns$") }
func TestEmit_ExpectFailsChecksCode(t *testing.T)      { runExpectProbe(t, "^TestExpectSpec_Fails$") }
func TestEmit_ExpectSucceedsIgnoresResult(t *testing.T) {
	runExpectProbe(t, "^TestExpectSpec_Succeeds$")
}

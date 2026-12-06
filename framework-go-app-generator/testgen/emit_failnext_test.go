package testgen

import (
	"strings"
	"testing"
)

// stubComposeFaults is a scenariocompose whose New<Iface> carries the fault seam the generated one has
// (it asks Host.TakeFault before each call) and whose NewReal<Iface> is the same component without it.
const stubComposeFaults = `package scenariocompose

import (
	"errors"
	"testing"

	"example.com/app/server/internal/manager/billing"
	fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
)

type real struct{ paid bool }

func (r *real) RecordPayment(fwm.Context, string, int64) error { r.paid = true; return nil }
func (r *real) GetInvoice(fwm.Context, string) (billing.Invoice, error) {
	return billing.Invoice{ID: "inv-o-2", State: "requested"}, nil
}

type faulty struct {
	inner billing.BillingManager
	h     *scenariohost.Host
}

func (f faulty) RecordPayment(ctx fwm.Context, id string, amount int64) error {
	if code, ok := f.h.TakeFault("billingManager", "RecordPayment"); ok {
		return errors.New("scenario fault: " + code)
	}
	return f.inner.RecordPayment(ctx, id, amount)
}
func (f faulty) GetInvoice(ctx fwm.Context, id string) (billing.Invoice, error) {
	return f.inner.GetInvoice(ctx, id)
}

var shared = map[*scenariohost.Host]*real{}

func bare(h *scenariohost.Host) *real {
	if shared[h] == nil {
		shared[h] = &real{}
	}
	return shared[h]
}

func NewBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager {
	return faulty{inner: bare(h), h: h}
}
func NewRealBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return bare(h) }
func NullBillingManager(inner billing.BillingManager, ops ...string) billing.BillingManager { return inner }
func Workflows() scenariohost.Workflows { return scenariohost.Workflows{} }
`

// failNextScenario fills billing's process-order scenario with a setup RecordPayment, then a failNext on
// component.op, a stimulus expected to fail with that code, and a probe of the unchanged invoice.
func failNextScenario(t *testing.T, doc map[string]any, component, op string) {
	t.Helper()
	setHole(t, doc, "billingManager", "process-order-P2/setup", setupFill(setupCallFill("setup:billing-manager.RecordPayment", "customer",
		map[string]any{"invoiceId": litFill("inv-o-2"), "amount": litFill(1)}, succeedsFill())))
	setHole(t, doc, "billingManager", "process-order-P2/env", envFill(failNextStep(component, op, "Down")))
	setHole(t, doc, "billingManager", "process-order-P2/s1/expect", failsFill("Down"))
	effectHoles(t, doc, "billingManager", "process-order-P2/s1/effect")["process-order-P2/s1/effect/expect"] = returnsFill(map[string]any{"id": "inv-o-2", "state": "requested"})
}

// armedFirst moves the generated failNext ahead of the setup calls: the order in which a setup call could
// meet an armed fault, which the controls below need to show the scope and the real constructor matter.
func armedFirst(t *testing.T, src string) string {
	t.Helper()
	i := strings.Index(src, "\t\t// env: failNext\n")
	j := strings.Index(src, "\t\t// setup 1:")
	if i < 0 || j < 0 || j > i {
		t.Fatalf("the generated scenario has no setup then failNext:\n%s", src)
	}
	end := i + strings.Index(src[i:], ")\n") + 2
	end = end + strings.Index(src[end:], ")\n") + 2 // the comment line, then the FailNext call
	arm := src[i:end]
	return src[:j] + arm + src[j:i] + src[end:]
}

// Setup is real in both runtimes, and the environment is taken after it: a failNext is consumed by the
// stimulus only. The scenario sets up RecordPayment, arms failNext RecordPayment, then drives the stimulus
// RecordPayment: the setup call succeeds and the stimulus gets the fault. Even were the fault armed first,
// the setup call (on scenariocompose.NewReal<Iface>, no fault seam, in the non-stimulus scope) would leave
// it for the stimulus.
func TestGo_FailNextIsConsumedByTheStimulusNotBySetup(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generateMutated(t, func(doc map[string]any) { failNextScenario(t, doc, "billing-manager", "RecordPayment") })
	gen := string(out.Generated[billingGen])
	if !strings.Contains(gen, `h.FailNext(t, "billingManager", "RecordPayment", "Down")`) {
		t.Fatalf("the failNext names the contract key the fault seam takes by:\n%s", gen)
	}
	run := func(src string) (string, error) {
		root := writeModule(t, map[string]string{
			"internal/manager/billing/billing.go":                    stubBilling,
			"internal/scenariocompose/compose.go":                    stubComposeFaults,
			"internal/manager/billing/manager_scenarios.gen_test.go": src,
			billingNull: string(out.Generated[billingNull]),
		}, moduleOpts{})
		return goIn(root, nil, "test", "-count=1", "-run", "TestScenario_process_order_P2", "./internal/manager/billing/")
	}
	for name, src := range map[string]string{"as generated": gen, "armed first": armedFirst(t, gen)} {
		if msg, err := run(src); err != nil {
			t.Fatalf("%s: setup must not consume the failNext, the stimulus must receive it: %v\n%s", name, err, msg)
		}
	}
	// the control: were setup on the fault-seamed component and outside the scope, with the fault armed
	// first, it would consume the fault and fail
	control := unscoped(strings.ReplaceAll(armedFirst(t, gen), "scenariocompose.NewRealBillingManager(", "scenariocompose.NewBillingManager("))
	if msg, err := run(control); err == nil {
		t.Fatalf("the control (setup on the fault-seamed component, no scope) must fail, proving the test can tell:\n%s", msg)
	}
}

// unscoped removes the non-stimulus scope the generated tests open around setup and probes.
func unscoped(src string) string {
	return strings.ReplaceAll(src, "defer h.BeginNonStimulus()()", "")
}

// stubComposeDeep is a scenariocompose whose Manager calls a fault-seamed ResourceAccess: the fault is
// asked for inside the Manager, below the top-level seam, which is how an RA fault fires in the real
// compose. NewReal<Iface> keeps the top level off the seam but the dependency stays seamed.
const stubComposeDeep = `package scenariocompose

import (
	"errors"
	"testing"

	"example.com/app/server/internal/manager/billing"
	fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
)

type charger struct{ h *scenariohost.Host }

// Charge is the RA op the failNext arms; it asks the host like the generated fault wrapper does.
func (c charger) Charge() error {
	if code, ok := c.h.TakeFault("orderManager", "PlaceOrder"); ok {
		return errors.New("scenario fault: " + code)
	}
	return nil
}

type manager struct {
	ra   charger
	paid bool
}

func (m *manager) RecordPayment(fwm.Context, string, int64) error {
	if err := m.ra.Charge(); err != nil {
		return err
	}
	m.paid = true
	return nil
}
func (m *manager) GetInvoice(fwm.Context, string) (billing.Invoice, error) {
	return billing.Invoice{ID: "inv-o-2", State: "requested"}, nil
}

var shared = map[*scenariohost.Host]*manager{}

func bare(h *scenariohost.Host) *manager {
	if shared[h] == nil {
		shared[h] = &manager{ra: charger{h}}
	}
	return shared[h]
}

func NewBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return bare(h) }
func NewRealBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return bare(h) }
func NullBillingManager(inner billing.BillingManager, ops ...string) billing.BillingManager { return inner }
func Workflows() scenariohost.Workflows { return scenariohost.Workflows{} }
`

// The scope holds at depth: a setup call into a Manager that reaches the faulted RA op does not consume
// the armed fault, and the stimulus reaching the same op does.
func TestGo_FailNextOnADependencyIsConsumedByTheStimulusOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generateMutated(t, func(doc map[string]any) { failNextScenario(t, doc, "order-manager", "PlaceOrder") })
	run := func(src string) (string, error) {
		root := writeModule(t, map[string]string{
			"internal/manager/billing/billing.go":                    stubBilling,
			"internal/scenariocompose/compose.go":                    stubComposeDeep,
			"internal/manager/billing/manager_scenarios.gen_test.go": src,
			billingNull: string(out.Generated[billingNull]),
		}, moduleOpts{})
		return goIn(root, nil, "test", "-count=1", "-run", "TestScenario_process_order_P2", "./internal/manager/billing/")
	}
	armed := armedFirst(t, string(out.Generated[billingGen]))
	if msg, err := run(armed); err != nil {
		t.Fatalf("a setup call reaching the faulted dependency must leave the fault for the stimulus: %v\n%s", err, msg)
	}
	if msg, err := run(unscoped(armed)); err == nil {
		t.Fatalf("the control (no scope) must fail, proving the test can tell:\n%s", msg)
	}
}

// Every probe closure and every setup call is emitted inside the non-stimulus scope.
func TestGo_ProbesAndSetupRunInTheNonStimulusScope(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { setupAndEnvAllKinds(t, doc) })
	src := string(out.Generated[billingGen])
	probes, setups := strings.Count(src, "// probe "), strings.Count(src, "var aout any") // advanceClock and failNext are not calls
	if probes == 0 || setups == 0 {
		t.Fatalf("fixture has %d probes and %d setup calls, want both", probes, setups)
	}
	if got := strings.Count(src, "defer h.BeginNonStimulus()()"); got != probes+setups {
		t.Errorf("%d probe closures and %d setup calls but %d deferred scopes:\n%s", probes, setups, got, src)
	}
}

// stubComposeBreaks is a scenariocompose whose setup component panics or t.Fatals (STUB_MODE) when called.
const stubComposeBreaks = `package scenariocompose

import (
	"os"
	"testing"

	"example.com/app/server/internal/manager/billing"
	fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
)

type breaks struct{ t *testing.T }

func (b breaks) RecordPayment(fwm.Context, string, int64) error {
	if os.Getenv("STUB_MODE") == "fatal" {
		b.t.Fatal("setup fataled")
	}
	panic("setup panicked")
}
func (b breaks) GetInvoice(fwm.Context, string) (billing.Invoice, error) {
	return billing.Invoice{}, nil
}

func NewBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return breaks{t} }
func NewRealBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return breaks{t} }
func NullBillingManager(inner billing.BillingManager, ops ...string) billing.BillingManager { return inner }
func Workflows() scenariohost.Workflows { return scenariohost.Workflows{} }
`

// zz_scope_test.go runs after the generated scenarios (file order) and checks the host's scope counter.
const scopeClosedTest = `package billing_test

import (
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
)

func TestZ_ScopeIsClosed(t *testing.T) {
	if d := scenariohost.Last.NonStimulusDepth(); d != 0 {
		t.Fatalf("a non-stimulus scope leaked: depth %d", d)
	}
}
`

// A setup call that panics or t.Fatals must leave the non-stimulus scope closed: the host is one per
// package process, so a leaked scope would suppress every later scenario's failNext.
func TestGo_ArrangeScopeIsClosedWhenSetupPanicsOrFatals(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generateMutated(t, func(doc map[string]any) {
		setHole(t, doc, "billingManager", "process-order-P2/setup", setupFill(setupCallFill("setup:billing-manager.RecordPayment", "customer",
			map[string]any{"invoiceId": litFill("inv-o-2"), "amount": litFill(1)}, succeedsFill())))
	})
	run := func(src, mode string) (string, error) {
		root := writeModule(t, map[string]string{
			"internal/manager/billing/billing.go":                    stubBilling,
			"internal/scenariocompose/compose.go":                    stubComposeBreaks,
			"internal/manager/billing/manager_scenarios.gen_test.go": src,
			"internal/manager/billing/zz_scope_test.go":              scopeClosedTest,
			billingNull: string(out.Generated[billingNull]),
		}, moduleOpts{})
		return goIn(root, []string{"STUB_MODE=" + mode}, "test", "-count=1", "-v", "-run", "TestScenario_process_order_P2|TestZ_", "./internal/manager/billing/")
	}
	for _, mode := range []string{"panic", "fatal"} {
		msg, _ := run(string(out.Generated[billingGen]), mode) // the scenario itself fails: setup broke
		if !strings.Contains(msg, "--- PASS: TestZ_ScopeIsClosed") {
			t.Errorf("%s: the scope leaked out of a broken setup call:\n%s", mode, msg)
		}
	}
	// the control: a scope opened and never closed is seen as a leak
	leaky := strings.ReplaceAll(string(out.Generated[billingGen]), "defer h.BeginNonStimulus()()", "_ = h.BeginNonStimulus()")
	if msg, _ := run(leaky, "panic"); !strings.Contains(msg, "--- FAIL: TestZ_ScopeIsClosed") {
		t.Errorf("the control (scope never closed) must show a leak, proving the test can tell:\n%s", msg)
	}
}

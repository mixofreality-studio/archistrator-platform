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

// Setup is real in both runtimes: a failNext is consumed by the stimulus only. The scenario arranges
// failNext X.Op, then a setup contractCall X.Op, then drives the stimulus X.Op. The setup call succeeds
// (it runs on scenariocompose.NewReal<Iface>, no fault seam) and the stimulus gets the fault.
func TestGo_FailNextIsConsumedByTheStimulusNotBySetup(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generateMutated(t, func(doc map[string]any) {
		b := planBindingNoT(doc, "billingManager", "process-order-P2")
		b["arrange"] = []any{
			map[string]any{"kind": "failNext", "model": map[string]any{"component": "billingManager", "operation": "RecordPayment", "errorCode": "Down"}},
			map[string]any{"kind": "contractCall", "model": map[string]any{
				"component": "billingManager", "operation": "RecordPayment", "as": "customer",
				"inputs": []any{
					map[string]any{"name": "invoiceId", "value": lit("inv-o-2")},
					map[string]any{"name": "amount", "value": lit(1)},
				},
				"expect": succeedsExp()}},
		}
		step := b["steps"].([]any)[0].(map[string]any)
		step["expect"] = failsExp("Down")
		step["probes"] = []any{}
	})
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/scenariocompose/compose.go":                    stubComposeFaults,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(out.Generated[billingGen]),
		billingNull: string(out.Generated[billingNull]),
	}, moduleOpts{})
	msg, err := goIn(root, nil, "test", "-count=1", "-run", "TestScenario_process_order_P2", "./internal/manager/billing/")
	if err != nil {
		t.Fatalf("setup must not consume the failNext, the stimulus must receive it: %v\n%s", err, msg)
	}
	// the control: were setup on the fault-seamed component and outside the scope, it would consume
	// the fault and fail
	src := unscoped(strings.ReplaceAll(string(out.Generated[billingGen]), "scenariocompose.NewRealBillingManager(", "scenariocompose.NewBillingManager("))
	root = writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/scenariocompose/compose.go":                    stubComposeFaults,
		"internal/manager/billing/manager_scenarios.gen_test.go": src,
		billingNull: string(out.Generated[billingNull]),
	}, moduleOpts{})
	if msg, err := goIn(root, nil, "test", "-count=1", "-run", "TestScenario_process_order_P2", "./internal/manager/billing/"); err == nil {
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
	out := generateMutated(t, func(doc map[string]any) {
		b := planBindingNoT(doc, "billingManager", "process-order-P2")
		b["arrange"] = []any{
			map[string]any{"kind": "failNext", "model": map[string]any{"component": "orderManager", "operation": "PlaceOrder", "errorCode": "Down"}},
			map[string]any{"kind": "contractCall", "model": map[string]any{
				"component": "billingManager", "operation": "RecordPayment", "as": "customer",
				"inputs": []any{
					map[string]any{"name": "invoiceId", "value": lit("inv-o-2")},
					map[string]any{"name": "amount", "value": lit(1)},
				},
				"expect": succeedsExp()}},
		}
		step := b["steps"].([]any)[0].(map[string]any)
		step["expect"] = failsExp("Down")
		step["probes"] = []any{}
	})
	run := func(src string) (string, error) {
		root := writeModule(t, map[string]string{
			"internal/manager/billing/billing.go":                    stubBilling,
			"internal/scenariocompose/compose.go":                    stubComposeDeep,
			"internal/manager/billing/manager_scenarios.gen_test.go": src,
			billingNull: string(out.Generated[billingNull]),
		}, moduleOpts{})
		return goIn(root, nil, "test", "-count=1", "-run", "TestScenario_process_order_P2", "./internal/manager/billing/")
	}
	if msg, err := run(string(out.Generated[billingGen])); err != nil {
		t.Fatalf("a setup call reaching the faulted dependency must leave the fault for the stimulus: %v\n%s", err, msg)
	}
	if msg, err := run(unscoped(string(out.Generated[billingGen]))); err == nil {
		t.Fatalf("the control (no scope) must fail, proving the test can tell:\n%s", msg)
	}
}

// Every probe closure and every setup call is emitted inside the non-stimulus scope.
func TestGo_ProbesAndSetupRunInTheNonStimulusScope(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { arrangeAllKinds(doc) })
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
		b := planBindingNoT(doc, "billingManager", "process-order-P2")
		b["arrange"] = []any{
			map[string]any{"kind": "contractCall", "model": map[string]any{
				"component": "billingManager", "operation": "RecordPayment", "as": "customer",
				"inputs": []any{
					map[string]any{"name": "invoiceId", "value": lit("inv-o-2")},
					map[string]any{"name": "amount", "value": lit(1)},
				},
				"expect": succeedsExp()}},
		}
		b["steps"].([]any)[0].(map[string]any)["probes"] = []any{}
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

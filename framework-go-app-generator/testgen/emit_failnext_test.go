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
	// the control: were setup on the fault-seamed component, it would consume the fault and fail
	src := strings.ReplaceAll(string(out.Generated[billingGen]), "scenariocompose.NewRealBillingManager(", "scenariocompose.NewBillingManager(")
	root = writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/scenariocompose/compose.go":                    stubComposeFaults,
		"internal/manager/billing/manager_scenarios.gen_test.go": src,
		billingNull: string(out.Generated[billingNull]),
	}, moduleOpts{})
	if msg, err := goIn(root, nil, "test", "-count=1", "-run", "TestScenario_process_order_P2", "./internal/manager/billing/"); err == nil {
		t.Fatalf("the control (setup on the fault-seamed component) must fail, proving the test can tell:\n%s", msg)
	}
}

package testgen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// k3PrimeOrder is a real OrderManager for the k3′ runtime proof: PlaceOrder keeps the order under the id
// it carries and answers that id; GetOrder answers a kept order, else a NotFound error.
const k3PrimeOrder = `package order

import (
	"errors"

	fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
)

type Order struct {
	ID     string ` + "`json:\"id\"`" + `
	Total  int64  ` + "`json:\"total\"`" + `
	Status string ` + "`json:\"status\"`" + `
}

type OrderID string

type OrderManager interface {
	PlaceOrder(ctx fwm.Context, order Order) (OrderID, error)
	GetOrder(ctx fwm.Context, orderId OrderID) (Order, error)
}

type Store struct{ orders map[OrderID]Order }

func (s *Store) PlaceOrder(_ fwm.Context, o Order) (OrderID, error) {
	if o.Total < 0 {
		return "", errors.New("OrderRejected: a negative total")
	}
	if s.orders == nil {
		s.orders = map[OrderID]Order{}
	}
	o.Status = "accepted"
	s.orders[OrderID(o.ID)] = o
	return OrderID(o.ID), nil
}

func (s *Store) GetOrder(_ fwm.Context, id OrderID) (Order, error) {
	o, ok := s.orders[id]
	if !ok {
		return Order{}, errors.New("NotFound: no order " + string(id))
	}
	return o, nil
}
`

// k3PrimeCompose builds the real store, and the null wrapper composegen emits: a nulled operation returns
// its zero result and does not run.
const k3PrimeCompose = `package scenariocompose

import (
	"strings"
	"testing"

	"example.com/app/server/internal/manager/billing"
	"example.com/app/server/internal/manager/order"
	fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
)

func NewBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager     { return nil }
func NewRealBillingManager(t *testing.T, h *scenariohost.Host) billing.BillingManager { return nil }
func NullBillingManager(inner billing.BillingManager, ops ...string) billing.BillingManager {
	return inner
}

var store = map[*testing.T]*order.Store{}

func storeOf(t *testing.T) *order.Store {
	if s, ok := store[t]; ok {
		return s
	}
	s := &order.Store{}
	store[t] = s
	return s
}

func NewOrderManager(t *testing.T, h *scenariohost.Host) order.OrderManager     { return storeOf(t) }
func NewRealOrderManager(t *testing.T, h *scenariohost.Host) order.OrderManager { return storeOf(t) }

type nullOrder struct {
	inner order.OrderManager
	ops   map[string]bool
}

func NullOrderManager(inner order.OrderManager, ops ...string) order.OrderManager {
	m := map[string]bool{}
	for _, o := range ops {
		if op, ok := strings.CutPrefix(o, "OrderManager."); ok {
			m[op] = true
		}
	}
	return nullOrder{inner: inner, ops: m}
}

func (n nullOrder) PlaceOrder(ctx fwm.Context, o order.Order) (order.OrderID, error) {
	if !n.ops["PlaceOrder"] {
		return n.inner.PlaceOrder(ctx, o)
	}
	return "", nil
}

func (n nullOrder) GetOrder(ctx fwm.Context, id order.OrderID) (order.Order, error) {
	if !n.ops["GetOrder"] {
		return n.inner.GetOrder(ctx, id)
	}
	return order.Order{}, nil
}

func Workflows() scenariohost.Workflows { return scenariohost.Workflows{} }
`

// TestDiscriminate_K3PrimeKillsAMintingOpAtRuntime (RUN-047 review C1-b): process-order-P2 places an order
// (PlaceOrder mints the OrderID, expected as succeeds) and probes GetOrder keyed by the step's own result,
// stating a value the step wrote ({"id":"o-2"} of its order input): the static k3′ kill. At runtime the
// scenario passes against the real store, and with PlaceOrder nulled it fails: nothing was kept, so the
// read by the zero id answers NotFound. The static verdict and the runtime one agree.
func TestDiscriminate_K3PrimeKillsAMintingOpAtRuntime(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generate(t)
	src := string(out.Generated[orderGen])
	if !strings.Contains(src, "refInto(t, \"process-order-P2\", 1, out1, []any{}, &in.OrderId)") {
		t.Fatalf("process-order-P2's probe does not read step 1's own result:\n%s", src)
	}
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/manager/order/order.go":                        k3PrimeOrder,
		"internal/scenariocompose/compose.go":                    k3PrimeCompose,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(out.Generated[billingGen]),
		"internal/manager/order/manager_scenarios.gen_test.go":   string(out.Generated[orderGen]),
		billingNull: string(out.Generated[billingNull]),
		"internal/manager/order/null.gen_test.go": string(out.Generated["internal/manager/order/null.gen_test.go"]),
	}, moduleOpts{})
	const run = "TestScenario_process_order_P2"
	entries, err := json.Marshal([]map[string]string{
		{"id": "real", "test": run, "nullOps": ""},
		{"id": "null", "test": run, "nullOps": "OrderManager.PlaceOrder"},
	})
	if err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(t.TempDir(), "runs.json")
	if err := os.WriteFile(list, entries, 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := goIn(root, []string{DiscriminateEnv + "=" + list}, "test", "-count=1", "-v", "-run", "^"+DiscriminateTest+"$", "./internal/manager/order/")
	for _, want := range []string{"--- PASS: " + DiscriminateTest + "/real", "--- FAIL: " + DiscriminateTest + "/null"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "build failed") {
		t.Fatalf("build failure, not a verdict:\n%s", got)
	}

	// The static verdict, over process-order-P2 alone (P1, whose Fails also kills PlaceOrder, left
	// unanswered and so incomplete): killed, by k3′.
	doc := fixtureDoc(t)
	holes := planOfDoc(t, doc, "orderManager")["holes"].(map[string]any)
	for id := range holes {
		if strings.HasPrefix(id, "process-order-P1/") {
			delete(holes, id)
		}
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := methodcheck.DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := testplan.DecodePlan(p.PhaseArtifacts.TestPlan["orderManager"])
	if err != nil {
		t.Fatal(err)
	}
	verdicts, err := testplan.KillVerdicts(p, "orderManager", rec)
	if err != nil || !verdicts["PlaceOrder"] {
		t.Errorf("static KillVerdicts = %v, %v; want PlaceOrder killed by k3′ as the runtime kills it", verdicts, err)
	}
}

// TestLower_ProbeFixedByTheStepPreconditionReadsTheMint: a probe parameter fixed by the step's own
// Precondition (Option.Fixed) lowers to the step's generated argument: the same mint's result, so the probe
// reads the id the step used. first_stimulus_minted's rename-list-P1 renames the list a mint creates, and
// its GetList probe takes that list's id.
func TestLower_ProbeFixedByTheStepPreconditionReadsTheMint(t *testing.T) {
	p, ok, err := methodcheck.DecodeProject(readFile(t, filepath.Join(testplanKits, "first_stimulus_minted.json")))
	if err != nil || !ok {
		t.Fatalf("decode: %v %v", ok, err)
	}
	const key, scn = "listManager", "rename-list-P1"
	f, err := testplan.Form(p, key)
	if err != nil {
		t.Fatal(err)
	}
	r, err := testplan.Witness(p, key)
	if err != nil {
		t.Fatal(err)
	}
	effect := testplan.HoleID(scn + "/s1/effect")
	r, err = testplan.ApplyPlanRemedy(f, r, testplan.PickOption{Hole: effect, Options: []testplan.OptionID{"probe:list-manager.GetList"}})
	if err != nil {
		t.Fatal(err)
	}
	lp, err := Lower(f, r)
	if err != nil {
		t.Fatal(err)
	}
	for _, ls := range lp.Scenarios {
		if ls.ID != scn {
			continue
		}
		pr := ls.Steps[0].Probes[0]
		var stepArg, probeArg ArgRef
		for _, a := range ls.Steps[0].Inputs {
			if ref, ok := a.(ArgRef); ok && ref.Name == "listId" {
				stepArg = ref
			}
		}
		for _, a := range pr.Inputs {
			if ref, ok := a.(ArgRef); ok && ref.Name == "listId" {
				probeArg = ref
			}
		}
		if _, mint := probeArg.From.(testplan.SetupResult); !mint || probeArg.From != stepArg.From {
			t.Fatalf("the GetList probe takes listId %+v, want the step's mint %+v", probeArg, stepArg)
		}
		return
	}
	t.Fatalf("no scenario %s", scn)
}

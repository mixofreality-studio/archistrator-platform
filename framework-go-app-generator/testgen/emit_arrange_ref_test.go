package testgen

import (
	"strings"
	"testing"
)

// emit_arrange_ref_test.go: a reference to a setup call's result (setup<i>.result…, ISS-042-1), threaded
// into a later setup call, a step and a probe.

func getInvoiceCall(invoiceID any, expect map[string]any) map[string]any {
	return setupCallFill("setup:billing-manager.GetInvoice", "customer", map[string]any{"invoiceId": invoiceID}, expect)
}

// withSetupRefs sets up two GetInvoice calls, the second reading the first's id, and points billing's
// step 1 at the first result and its probe at the second.
func withSetupRefs(t *testing.T, doc map[string]any) {
	t.Helper()
	setHole(t, doc, "billingManager", "process-order-P2/setup", setupFill(
		getInvoiceCall(litFill("inv-o-2"), returnsFill(map[string]any{"id": "inv-o-2"})),
		getInvoiceCall(refFill("setup1.result.id"), returnsFill(map[string]any{"id": "inv-o-2"})),
	))
	setHole(t, doc, "billingManager", "process-order-P2/s1/in/invoiceId", refFill("setup1.result.id"))
	effectHoles(t, doc, "billingManager", "process-order-P2/s1/effect")["process-order-P2/s1/effect/in/invoiceId"] = refFill("setup2.result.id")
}

func TestGo_SetupRefThreading(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { withSetupRefs(t, doc) })
	src := string(out.Generated[billingGen])
	for _, want := range []string{
		"var setup1 any",
		"setup1 = aout",
		"var setup2 any",
		// setup 2 reads setup 1
		"refInto(t, \"process-order-P2 setup 2\", 0, setup1, []any{\"id\"}, &in.InvoiceId)",
		// step 1 reads setup 1, the probe reads setup 2
		"refInto(t, \"process-order-P2\", 1, setup1, []any{\"id\"}, &in1.InvoiceId)",
		"refInto(t, \"process-order-P2\", 1, setup2, []any{\"id\"}, &in.InvoiceId)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
}

// A result nothing reads gets no variable: an unused one would not compile.
func TestGo_UnreadSetupResultDeclaresNoVariable(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { setupAndEnvAllKinds(t, doc) })
	if src := string(out.Generated[billingGen]); strings.Contains(src, "setup1") {
		t.Errorf("no input reads a setup result:\n%s", src)
	}
}

func TestGo_SetupRefCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generateMutated(t, func(doc map[string]any) { withSetupRefs(t, doc) })
	root := writeModule(t, map[string]string{
		"internal/manager/billing/billing.go":                    stubBilling,
		"internal/manager/order/order.go":                        stubOrder,
		"internal/scenariocompose/compose.go":                    stubComposeBoth,
		"internal/manager/billing/manager_scenarios.gen_test.go": string(out.Generated[billingGen]),
		billingNull: string(out.Generated[billingNull]),
	}, moduleOpts{})
	if msg, err := goIn(root, nil, "vet", "./..."); err != nil {
		t.Fatalf("the generated files do not type-check: %v\n%s", err, msg)
	}
}

// A reference no generated code could read is a generation error, never a silently zero argument.
func TestGo_UnresolvableSetupRefFailsGeneration(t *testing.T) {
	recordPayment := setupCallFill("setup:billing-manager.RecordPayment", "customer",
		map[string]any{"invoiceId": litFill("inv-o-2"), "amount": litFill(1)}, succeedsFill())
	for name, c := range map[string]struct {
		setup []map[string]any
		read  string
		want  string
	}{
		"past the end": {[]map[string]any{getInvoiceCall(litFill("inv-o-2"), succeedsFill())}, "setup2.result.id", "does not have"},
		"result-less":  {[]map[string]any{recordPayment}, "setup1.result.id", "no result"},
		"reads itself": {[]map[string]any{getInvoiceCall(refFill("setup1.result.id"), succeedsFill())}, "setup1.result.id", "has not run"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := fixtureDoc(t)
			setHole(t, doc, "billingManager", "process-order-P2/setup", setupFill(c.setup...))
			setHole(t, doc, "billingManager", "process-order-P2/s1/in/invoiceId", refFill(c.read))
			_, err := generateDoc(t, doc)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want a generation error saying %q, got %v", c.want, err)
			}
		})
	}
}

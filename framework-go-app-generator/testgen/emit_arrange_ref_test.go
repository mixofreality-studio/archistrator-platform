package testgen

import (
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// emit_arrange_ref_test.go: the "arrangeRef" argument value (ISS-042-1), threaded from an arrange
// contractCall's result into a later arrange call, a step and a probe.

func arrangeRefValue(i int, path string) map[string]any {
	return map[string]any{"kind": "arrangeRef", "model": map[string]any{"arrange": i, "path": path}}
}

func getOrderCall(orderID any) map[string]any {
	return map[string]any{"kind": "contractCall", "model": map[string]any{
		"component": "orderManager", "operation": "GetOrder", "as": "customer",
		"inputs": []any{map[string]any{"name": "orderId", "value": orderID}},
		"expect": map[string]any{"errorExpected": false}}}
}

// withArrangeRefs arranges two GetOrder calls, the second reading the first's id, and points billing's
// step 1 and its probe at the results.
func withArrangeRefs(t *testing.T, doc map[string]any) {
	t.Helper()
	b := planBinding(t, doc, "billingManager", "process-order-P2")
	b["arrange"] = []any{getOrderCall(lit("o-2")), getOrderCall(arrangeRefValue(0, "id"))}
	step := b["steps"].([]any)[0].(map[string]any)
	step["inputs"].([]any)[0].(map[string]any)["value"] = arrangeRefValue(0, "id")
	probe := step["probes"].([]any)[0].(map[string]any)
	probe["inputs"].([]any)[0].(map[string]any)["value"] = arrangeRefValue(1, "id")
}

func TestGo_ArrangeRefThreading(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) { withArrangeRefs(t, doc) })
	src := string(out.Generated[billingGen])
	for _, want := range []string{
		"var arrange1 any",
		"arrange1 = aout",
		"var arrange2 any",
		// arrange 1 reads arrange 0
		"refInto(t, \"process-order-P2 arrange 2\", 0, arrange1, \"id\", &in.OrderId)",
		// step 1 reads arrange 0, the probe reads arrange 1
		"refInto(t, \"process-order-P2\", 1, arrange1, \"id\", &in1.InvoiceId)",
		"refInto(t, \"process-order-P2\", 1, arrange2, \"id\", &in.InvoiceId)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q in\n%s", want, src)
		}
	}
}

// A result nothing reads gets no variable: an unused one would not compile.
func TestGo_UnreadArrangeResultDeclaresNoVariable(t *testing.T) {
	out := generateMutated(t, arrangeAllKinds)
	if src := string(out.Generated[billingGen]); strings.Contains(src, "arrange1") {
		t.Errorf("no input reads an arrange result:\n%s", src)
	}
}

func TestGo_ArrangeRefCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a module")
	}
	out := generateMutated(t, func(doc map[string]any) { withArrangeRefs(t, doc) })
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

// An arrangeRef the gate should have refused is a generation error, never a silently zero argument.
func TestGo_UnresolvableArrangeRefFailsGeneration(t *testing.T) {
	seed := map[string]any{"kind": "seedResource", "model": map[string]any{"resource": "orderDB", "fixture": map[string]any{"kind": "postgres", "model": map[string]any{"sql": "select 1"}}}}
	void := map[string]any{"kind": "contractCall", "model": map[string]any{
		"component": "orderManager", "operation": "Forget", "as": "customer", "inputs": []any{},
		"expect": map[string]any{"errorExpected": false}}}
	for name, c := range map[string]struct {
		arrange []any
		read    int
		want    string
	}{
		"past the end":     {[]any{getOrderCall(lit("o-2"))}, 1, "arrange 1"},
		"not a call":       {[]any{seed}, 0, "seedResource"},
		"result-less":      {[]any{void}, 0, "no result"},
		"arrange reads on": {[]any{getOrderCall(arrangeRefValue(0, "id"))}, 0, "does not run before"},
	} {
		t.Run(name, func(t *testing.T) {
			doc := fixtureDoc(t)
			ops := doc["serviceContracts"].(map[string]any)["orderManager"].(map[string]any)["interface"].(map[string]any)
			ops["operations"] = append(ops["operations"].([]any), map[string]any{"name": "Forget", "params": []any{}, "error": true})
			b := planBinding(t, doc, "billingManager", "process-order-P2")
			b["arrange"] = c.arrange
			b["steps"].([]any)[0].(map[string]any)["inputs"].([]any)[0].(map[string]any)["value"] = arrangeRefValue(c.read, "id")
			_, err := generateDoc(t, doc)
			if err == nil || !strings.Contains(err.Error(), "arrangeRef") || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an arrangeRef generation error saying %q, got %v", c.want, err)
			}
		})
	}
}

// The browser emitters resolve no refs: an arrangeRef is an explicit generation error in every place
// they read an input.
func TestPlaywright_ArrangeRefIsRefused(t *testing.T) {
	in := methodcheck.TestArg{Name: "action", Value: methodcheck.ArrangeRef{Arrange: 0, Path: "id"}}
	_, err := literalInput(in)
	if err == nil || !strings.Contains(err.Error(), "arrangeRef to arrange 0 (id)") || !strings.Contains(err.Error(), "not resolved by this emitter") {
		t.Fatalf("want an explicit refusal, got %v", err)
	}
}

// The same refusal reaches a web plan's generation.
func TestPlaywright_ArrangeRefStepInputFailsGeneration(t *testing.T) {
	doc := shopDoc(t)
	shopStepOf(doc)["inputs"].([]any)[0].(map[string]any)["value"] = arrangeRefValue(0, "id")
	_, err := generateDoc(t, doc)
	if err == nil || !strings.Contains(err.Error(), "arrangeRef") {
		t.Fatalf("want an arrangeRef generation error, got %v", err)
	}
}

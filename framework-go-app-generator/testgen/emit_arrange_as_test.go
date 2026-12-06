package testgen

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/composegen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/internal/testfixtures"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// emit_arrange_as_test.go pins who a setup call runs as: a call into a Manager or a Client carries the
// principal the fill names for it, a call into a layer that reads no principal carries none, and every
// dialect spells that principal the way its steps and probes do.

// arrangeCall is an acceptance binding's contractCall arrange (the acceptance plan keeps the binding
// model until Task 6.8), as `as` when it is not empty.
func arrangeCall(component, operation, as string, inputs []any) map[string]any {
	model := map[string]any{
		"component": component, "operation": operation, "inputs": inputs,
		"expect": succeedsExp(),
	}
	if as != "" {
		model["as"] = as
	}
	return map[string]any{"kind": "contractCall", "model": model}
}

// getInvoiceSetup is billing's own GetInvoice as a free setup call, as `as`.
func getInvoiceSetup(as string) map[string]any {
	return setupFill(setupCallFill("setup:billing-manager.GetInvoice", as, map[string]any{"invoiceId": litFill("inv-o-2")}, succeedsFill()))
}

func TestArrange_ManagerCallRunsAsItsPrincipal(t *testing.T) {
	out := generateMutated(t, func(doc map[string]any) {
		setHole(t, doc, "billingManager", "process-order-P2/setup", getInvoiceSetup("customer"))
	})
	src := string(out.Generated[billingGen])
	requireContains(t, "billing scenarios", src,
		`realBillingManager.GetInvoice(h.ManagerContextAs(t, principal("customer")), in.InvoiceId)`,
		"func principal(", // usesAs: the helper and the table are emitted
	)
}

// A setup call into a component that carries a principal names who it runs as: one of the principals
// its "as" hole offers, or a declared extra subject. Lower refuses none, an undeclared key, and a key on a
// callee that carries no principal.
func TestArrange_SetupAsIsJudgedLikeAChoice(t *testing.T) {
	for as, want := range map[string]string{
		"":         "names who it runs as",
		"stranger": `"stranger" is neither one of its principals nor a declared extra subject`,
	} {
		doc := fixtureDoc(t)
		setHole(t, doc, "billingManager", "process-order-P2/setup", getInvoiceSetup(as))
		if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("as %q: err %v, want one saying %q", as, err, want)
		}
	}
	doc := fixtureDoc(t)
	planOfDoc(t, doc, "billingManager")["subjects"] = map[string]any{"another": map[string]any{"actor": "customer", "subject": "user-2", "roles": []any{"customer"}}}
	setHole(t, doc, "billingManager", "process-order-P2/setup", getInvoiceSetup("another"))
	src := string(mustGenerate(t, doc).Generated[billingGen])
	requireContains(t, "billing scenarios", src, `realBillingManager.GetInvoice(h.ManagerContextAs(t, principal("another")), in.InvoiceId)`, `{Subject: "user-2", Roles: []string{"customer"}}`)
}

// todomvcFillDoc is todomvc with the witness of contract key as its one test plan and every activity
// integrated, decoded for editing, and key's form.
func todomvcFillDoc(t *testing.T, key string) (map[string]any, testplan.PlanForm) {
	t.Helper()
	raw := witnessPlans(t, testfixtures.Fixture(t, "todomvc"), key)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc["phaseArtifacts"].(map[string]any), "acceptancePlan")
	integrateAll(doc)
	form, err := testplan.Form(designOfDoc(t, raw), key)
	if err != nil {
		t.Fatal(err)
	}
	return doc, form
}

// setupOnFirstScenario fills the first scenario of key's form with one setup call of the first catalog
// option on component, every input a literal.
func setupOnFirstScenario(t *testing.T, doc map[string]any, form testplan.PlanForm, key, component string, literal any) testplan.ScenarioForm {
	t.Helper()
	sf := form.Scenarios[0]
	opt, call := setupCallOn(t, form, component)
	inputs := map[string]any{}
	for name := range call.Inputs {
		inputs[name] = litFill(literal)
	}
	setHole(t, doc, key, string(sf.Setup.ID), setupFill(setupCallFill(string(opt), call.As, inputs, succeedsFill())))
	return sf
}

// A ResourceAccess reads no principal: its setup call is made on the anonymous call context.
func TestArrange_ResourceAccessCallCarriesNoPrincipal(t *testing.T) {
	const key = "todoListAccess"
	doc, form := todomvcFillDoc(t, key)
	setupOnFirstScenario(t, doc, form, key, "todo-list-access", "x")
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	src := string(out.Generated["internal/resourceaccess/todolist/access_scenarios.gen_test.go"])
	if !strings.Contains(src, `h.ResourceAccessContext(t, "setup-1")`) || strings.Contains(src, "ResourceAccessContextAs") {
		t.Errorf("a ResourceAccess setup runs on ResourceAccessContext with no principal:\n%s", src)
	}
	// a call naming a principal on a callee that carries none is refused
	sf := form.Scenarios[0]
	call := holesOf(t, doc, key)[string(sf.Setup.ID)].(map[string]any)["model"].(map[string]any)["calls"].([]any)[0].(map[string]any)
	call["as"] = "team-member"
	if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), "carries no principal") {
		t.Errorf("err %v, want a refusal of a principal on a callee that carries none", err)
	}
}

// A browser plan's setup call is made as the principal's subject, the X-Dev-Principal the launch
// allowlists.
func TestArrange_PlaywrightLiteralCarriesAs(t *testing.T) {
	const key = "todoWebApp"
	doc, form := todomvcFillDoc(t, key)
	sf := setupOnFirstScenario(t, doc, form, key, "todo-api", "x")
	_, call := setupCallOn(t, form, "todo-api")
	out := mustGenerate(t, doc)
	spec := string(out.Generated["uitests/generated/"+key+"/"+sf.ID+".spec.gen.ts"])
	subject := planOfDoc(t, doc, key)["principals"].(map[string]any)[call.As].(map[string]any)["subject"].(string)
	requireContains(t, "spec", spec, "await arrange(testInfo, { kind: 'contractCall',", "as: '"+subject+"' }")
}

// A machine client's setup on its own tool runs against the real components (SPEC §5.7), not the
// launched process's operations a null-subject run nulls: it requests the Manager route the tool fronts
// under the arrange prefix, the mount outside the null-operation middleware, as the principal it names.
// The stimulus still goes through the client's own session.
func TestArrange_MachineClientRunsAsThatPrincipal(t *testing.T) {
	doc := fixtureDoc(t)
	withShopTools(t, doc)
	setHole(t, doc, "shopTools", "track-order-P1/setup", setupFill(setupCallFill("setup:shop-tools.OrderGetOrder", "customer",
		map[string]any{"orderId": litFill("o-9")}, succeedsFill())))
	out, err := generateDoc(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	src := string(out.Generated[toolsGen])
	requireContains(t, "tools scenarios", src,
		`app := h.LaunchDevstack(t, "", principal("customer"))`,
		"setupArgs1 := `{\"orderId\":\"o-9\"}`",
		`aout, aerr = scenariohost.RESTClient(t, app, principal("customer"), setupRoutes).Call(h.Context(t), "orderGetOrder", setupArgs1)`,
		"var setupRoutes = map[string]scenariohost.Route{",
		`"orderGetOrder": {Verb: "GET", Path: "`+composegen.ArrangeContractPrefix+`/`,
		`out1, err1 = subjectAsCustomer.Call(h.Context(t), "orderCancelOrder", args1)`,
	)
	requireAbsent(t, "tools scenarios", src, `subjectAsCustomer.Call(h.Context(t), "orderGetOrder"`)
}

// An acceptance spec resolves an arrange call's principal as it resolves a step's or a probe's: the
// subject the spec's principals table holds for the actor.
func TestArrange_AcceptanceSpecResolvesAsFromThePrincipals(t *testing.T) {
	raw := acceptanceDoc(t, func(plan map[string]any) {
		for _, b := range plan["bindings"].([]any) {
			bm := b.(map[string]any)
			if bm["scenario"] == accWebVariant {
				bm["arrange"] = []any{arrangeCall("listManager", "OpenList", accBrowserUser, []any{
					map[string]any{"name": "owner", "value": accLit("alice")},
					map[string]any{"name": "view", "value": accLit("all")},
				})}
			}
		}
	})
	out, err := Generate(raw, Config{ModulePath: accModulePath})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	requireContains(t, "acceptance spec", string(out.Generated[accWebSpec]),
		"await arrange(testInfo, { kind: 'contractCall',",
		"as: principals['"+accBrowserUser+"'] }",
		"const principals: Record<string, string>",
	)
}

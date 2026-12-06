package testgen

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// withDeployment is the project_tp fixture with a deployment slot holding the given bindings.
func withDeployment(t *testing.T, bindings string) []byte {
	t.Helper()
	return withDeploymentEdited(t, bindings, func(map[string]any) {})
}

// withDeploymentEdited is withDeployment with edit applied to the document first.
func withDeploymentEdited(t *testing.T, bindings string, edit func(doc map[string]any)) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/project_tp.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	slots, _ := doc["slots"].(map[string]any)
	var deployment any
	if err := json.Unmarshal([]byte(`{"bindings": `+bindings+`}`), &deployment); err != nil {
		t.Fatal(err)
	}
	slots["6"] = map[string]any{"status": 2, "kind": 6, "model": map[string]any{"deployment": deployment}}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// withIdleLedgerManager adds a Manager contract no use case draws (ledgerManager, in
// internal/manager/ledger) with its plan: the fill of a form that has no scenario.
func withIdleLedgerManager(doc map[string]any) {
	doc["serviceContracts"].(map[string]any)["ledgerManager"] = map[string]any{
		"component": "ledgerManager", "layer": "Manager", "goPackage": "internal/manager/ledger", "$defs": map[string]any{},
		"interface": map[string]any{"name": "LedgerManager", "layer": "manager", "operations": []any{
			map[string]any{"name": "Post", "params": []any{}, "error": true},
		}},
	}
	doc["phaseArtifacts"].(map[string]any)["testPlan"].(map[string]any)["ledgerManager"] = map[string]any{
		"contract": "ledgerManager", "formDigest": "test", "principals": map[string]any{}, "subjects": map[string]any{}, "holes": map[string]any{},
	}
}

// TestGenerate_NoLocalArmRefusesUnskippedBindings: a component whose optional binding names no
// local-profile arm has no constructor in scenariocompose. Scenarios that nothing could run are a
// refusal naming the component, not a silent drop; a component with no runnable scenario is named in
// the warnings and no test file is emitted. A required binding, and a binding with a local arm, are
// untouched.
func TestGenerate_NoLocalArmRefusesUnskippedBindings(t *testing.T) {
	noArm := `[{"component":"billingManager","presence":"optional-dormant","perProfile":{"cloud":{"variant":"Cloud"}}}]`

	_, err := Generate(withDeployment(t, noArm), Config{ModulePath: "example.com/app/server"})
	if err == nil || !strings.Contains(err.Error(), "billingManager") || !strings.Contains(err.Error(), "local arm") {
		t.Fatalf("runnable scenarios with no subject must be refused, naming the component and the local arm: %v", err)
	}

	idleNoArm := `[{"component":"ledgerManager","presence":"optional-dormant","perProfile":{"cloud":{"variant":"Cloud"}}}]`
	out, err := Generate(withDeploymentEdited(t, idleNoArm, withIdleLedgerManager), Config{ModulePath: "example.com/app/server"})
	if err != nil {
		t.Fatalf("no runnable scenario: %v", err)
	}
	if _, ok := out.Generated["internal/manager/ledger/manager_scenarios.gen_test.go"]; ok {
		t.Errorf("ledgerManager has no local arm, but its scenarios file was generated")
	}
	var named bool
	for _, w := range out.Warnings {
		if strings.Contains(w, "ledgerManager has no local-profile arm") {
			named = true
		}
	}
	if !named {
		t.Errorf("the skipped component is not named in the warnings: %v", out.Warnings)
	}

	for _, keep := range []string{
		`[{"component":"billingManager","presence":"optional-dormant","perProfile":{"local":{"variant":"Local"},"cloud":{"variant":"Cloud"}}}]`,
		`[{"component":"billingManager","presence":"required","perProfile":{"cloud":{"variant":"Cloud"}}}]`,
	} {
		out, err := Generate(withDeployment(t, keep), Config{ModulePath: "example.com/app/server"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := out.Generated[billingGen]; !ok {
			t.Errorf("binding %s must still generate %s", keep, billingGen)
		}
	}
}

package conformance

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/appgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// An arrangeRef end to end (ISS-042-1): the todomvc ResourceAccess's discard scenario, whose first
// stimulus removes a todo that must already exist, takes that todo's id from the result of the
// arrange call that recorded it. Here the plan is admitted by methodcheck and threaded by testgen;
// arrangeref_run_test.go (tag conformance) builds the app and runs the generated test.

const (
	arrangeRefFixture  = "todomvc"
	arrangeRefPlan     = "todoListAccess"
	arrangeRefScenario = "discard-a-todo-P1" // RemoveTodo is its step 1
)

// withArrangeRefTarget is raw with the id arrangeRefScenario's step 1 removes taken from the result
// of arrange 0 (RecordTodo) instead of repeating the literal arrange 0 passed.
func withArrangeRefTarget(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	plans, _ := doc["phaseArtifacts"].(map[string]any)["testPlan"].(map[string]any)
	plan, _ := plans[arrangeRefPlan].(map[string]any)
	bindings, _ := plan["bindings"].([]any)
	for _, b := range bindings {
		bm, _ := b.(map[string]any)
		if bm["scenario"] != arrangeRefScenario {
			continue
		}
		step, _ := bm["steps"].([]any)[0].(map[string]any)
		for _, in := range step["inputs"].([]any) {
			im, _ := in.(map[string]any)
			if im["name"] != "todoId" {
				continue
			}
			im["value"] = map[string]any{"kind": "arrangeRef", "model": map[string]any{"arrange": 0, "path": "id"}}
			out, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
	}
	t.Fatalf("the fixture's %s plan has no %s binding with a todoId input on step 1", arrangeRefPlan, arrangeRefScenario)
	return nil
}

func TestArrangeRef_DiscardFirstScenarioIsAdmittedAndThreaded(t *testing.T) {
	raw, err := Fixture(arrangeRefFixture)
	if err != nil {
		t.Fatal(err)
	}
	planned := withArrangeRefTarget(t, raw)
	findings, err := methodcheck.ValidateProjectJSON(planned, methodcheck.ValidateOptions{SupportedSurfaces: appgen.SupportedSurfaces()})
	if err != nil {
		t.Fatalf("ValidateProjectJSON: %v", err)
	}
	for _, f := range findings {
		if f.Severity == methodcheck.SeverityError && strings.HasPrefix(string(f.RuleID), "TP-") {
			t.Errorf("%s: %s", f.RuleID, f.Message)
		}
	}
	out, err := testgen.Generate(planned, testgen.Config{ModulePath: "example.com/conformance/" + arrangeRefFixture})
	if err != nil {
		t.Fatalf("testgen.Generate: %v", err)
	}
	want := `refInto(t, "` + arrangeRefScenario + `", 1, arrange1, "id", &in1.TodoId)`
	for _, src := range out.Generated {
		if strings.Contains(string(src), want) {
			return
		}
	}
	t.Fatalf("testgen emitted no %s", want)
}

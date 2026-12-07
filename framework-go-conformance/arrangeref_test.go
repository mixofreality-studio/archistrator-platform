package conformance

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// A setup result threaded into a step (ISS-042-1): the todomvc ResourceAccess's discard scenario, whose
// first stimulus removes a todo that must already exist, takes that todo's id from the result of the
// setup call that recorded it. Here the fill is admitted by testplan.Check and threaded by testgen;
// arrangeref_run_test.go (tag conformance) builds the app and runs the generated test.

const (
	arrangeRefFixture  = "todomvc"
	arrangeRefPlan     = "todoListAccess"
	arrangeRefScenario = "discard-a-todo-P1" // RemoveTodo is its step 1
	// arrangeRefTarget is the result the step's todo id is read from: setup call 1 (RecordTodo) answers
	// the kept todo, whose id is the one to remove.
	arrangeRefTarget = "setup1.result.id"
)

// withArrangeRefTarget is raw with the id arrangeRefScenario's step 1 removes read from setup call 1's
// result instead of repeating the literal that call recorded.
func withArrangeRefTarget(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	holes := dig(t, doc, "phaseArtifacts", "testPlan", arrangeRefPlan, "holes")
	hole := arrangeRefScenario + "/s1/in/todoId"
	if _, ok := holes[hole]; !ok {
		t.Fatalf("the fixture's %s plan has no hole %s", arrangeRefPlan, hole)
	}
	holes[hole] = fillOf("ref", map[string]any{"target": arrangeRefTarget})
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// dig is the object at path in the fixture document m.
func dig(t *testing.T, m map[string]any, path ...string) map[string]any {
	t.Helper()
	for _, k := range path {
		next, ok := m[k].(map[string]any)
		if !ok {
			t.Fatalf("fixture has no %s", strings.Join(path, "."))
		}
		m = next
	}
	return m
}

// fillOf is a fill's wire envelope, {"kind", "model"}, as a fixture document holds it.
func fillOf(kind string, model map[string]any) map[string]any {
	return map[string]any{"kind": kind, "model": model}
}

// fillLiteral is a Literal fill of v.
func fillLiteral(v any) map[string]any { return fillOf("literal", map[string]any{"json": v}) }

func TestArrangeRef_DiscardFirstScenarioIsAdmittedAndThreaded(t *testing.T) {
	raw, err := Fixture(arrangeRefFixture)
	if err != nil {
		t.Fatal(err)
	}
	planned := withArrangeRefTarget(t, raw)
	p, ok, err := methodcheck.DecodeProject(planned)
	if err != nil || !ok {
		t.Fatalf("DecodeProject: ok=%v err=%v", ok, err)
	}
	for _, f := range testplan.Check(p, arrangeRefPlan, p.PhaseArtifacts.TestPlan[arrangeRefPlan], testplan.CheckOptions{Tier1: testgen.Tier1(planned)}) {
		t.Errorf("%s %s at %v: %s", f.Family, f.Code, f.At(), f.Message())
	}
	out, err := testgen.Generate(planned, testgen.Config{ModulePath: "example.com/conformance/" + arrangeRefFixture})
	if err != nil {
		t.Fatalf("testgen.Generate: %v", err)
	}
	want := `refInto(t, "` + arrangeRefScenario + `", 1, setup1, []any{"id"}, &in1.TodoId)`
	for _, src := range out.Generated {
		if strings.Contains(string(src), want) {
			return
		}
	}
	t.Fatalf("testgen emitted no %s", want)
}

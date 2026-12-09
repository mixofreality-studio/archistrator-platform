package testgen

import (
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// A scenario skipped because it waits on an unintegrated component (testplan.WaitsOn) makes no null run,
// but its assertions still count toward the plan: its (scenario, operation) pairs are listed as Waiting,
// naming what it waits on, so -discriminate reports an operation only such scenarios are expected to
// kill as unjudged rather than as a survivor (final-review F7 a).
func TestGenerate_WaitingScenarioIsListedNotRun(t *testing.T) {
	const key = "todoWebApp"
	const blocked = "C-todo-api"
	p, _, err := methodcheck.DecodeProject(todomvcWith(t, nil, blocked))
	if err != nil {
		t.Fatal(err)
	}
	f, err := testplan.Form(p, key)
	if err != nil {
		t.Fatal(err)
	}
	w, err := testplan.Witness(p, key)
	if err != nil {
		t.Fatal(err)
	}
	sf := f.Scenarios[0]
	_, call := setupCallOn(t, f, "todo-api")
	rec := cloneFill(t, w)
	rec.Holes[sf.Setup.ID] = testplan.Setup{Calls: []testplan.SetupCall{call}}

	out, err := Generate(todomvcWith(t, map[string]testplan.TestPlanRecord{key: rec}, blocked), Config{ModulePath: "example.com/todomvc/server"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range out.Discriminate {
		if d.Component == key && d.Scenario == sf.ID {
			t.Errorf("a waiting scenario was listed to run: %+v", d)
		}
	}
	var waits []DiscriminationWait
	for _, wt := range out.Waiting {
		if wt.Component == key && wt.Scenario == sf.ID {
			waits = append(waits, wt)
		}
	}
	if len(waits) == 0 {
		t.Fatalf("%s waits on %s but is not listed as waiting: %+v", sf.ID, blocked, out.Waiting)
	}
	for _, wt := range waits {
		if wt.WaitsOn != "todo-api" || wt.Activity != blocked || wt.NullOp == "" || wt.Op == "" {
			t.Errorf("waiting run %+v: want it to name the op it would null and that it waits on todo-api (%s)", wt, blocked)
		}
	}
}

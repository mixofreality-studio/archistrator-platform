package testplan

import (
	"slices"
	"strings"
	"testing"
)

// advanceClock moves the clock of the process the subject runs in, which the harness controls only for a
// subject composed in the test's own process. A browser surface, a machine client (both reached through a
// launched app) and the acceptance plan (the whole launched app) run on the app's clock, so their forms do
// not offer it until the launched app takes a controlled clock (E17); listManager's does.
func TestForm_AdvanceClockOnlyOnTheHostClock(t *testing.T) {
	p := todomvc(t)
	for key, want := range map[string]bool{"listManager": true, "todoWebApp": false, "todoApi": false, "todoMcpServer": false, "todoMcpApp": false} {
		if got := slices.Contains(envOptions(t, formOf(t, p, key)), "advanceClock"); got != want {
			t.Errorf("%s: advanceClock offered = %v, want %v", key, got, want)
		}
	}
	f, err := AcceptanceForm(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, sf := range f.Scenarios {
		if slices.Contains(sf.Env.Catalog, advanceClockOption) {
			t.Errorf("acceptance %s: advanceClock offered, want not: the launched app runs on its own clock", sf.ID)
		}
	}
}

// An advanceClock on a form that does not offer it is the plan's to remove: a typed VALUE finding at the
// env hole, owned by the plan, whose remedy is to drop the step; never the platform's.
func TestCheck_AdvanceClockRefusedOffTheHostClock(t *testing.T) {
	p := todomvc(t)
	for _, key := range []string{"todoWebApp", "todoApi"} {
		t.Run(key, func(t *testing.T) {
			r := witnessOf(t, p, key)
			f := formOf(t, p, key)
			scn := f.Scenarios[0].ID
			r.Holes[EnvHole(scn)] = Env{Steps: []EnvStep{AdvanceClock{Duration: "15m"}}}
			got := onlyFinding(t, checkRecord(t, p, key, r, CheckOptions{}), CodeValueNoClock, EnvHole(scn))
			fix, ok := got.Remedies()[0].(FillHole)
			if !ok || !strings.Contains(fix.Constraint, "remove") {
				t.Errorf("remedy = %+v, want a FillHole that removes the advanceClock step", got.Remedies()[0])
			}
		})
	}
}

package testplan

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"
)

// ScenarioForm.UnmarshalJSON is the inverse of its MarshalJSON: every scenario of every form of every
// fixture (the acceptance forms included) decodes from its wire form, ref targets factored per
// scenario, to the very form in memory, every hole's whole catalog and every sum (Access, Discharge,
// PathSeg, DerivedSkip) restored.
func TestScenarioForm_RoundTrips(t *testing.T) {
	checked := 0
	for name, p := range fixtures(t) {
		forms := map[string]PlanForm{}
		for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
			if f, err := Form(p, key); err == nil {
				forms[key] = f
			}
		}
		if f, err := AcceptanceForm(p); err == nil {
			forms[AcceptanceKey] = f
		}
		for key, f := range forms {
			for _, sf := range f.Scenarios {
				raw, err := json.Marshal(sf)
				if err != nil {
					t.Fatalf("%s/%s %s: marshal: %v", name, key, sf.ID, err)
				}
				var back ScenarioForm
				if err := json.Unmarshal(raw, &back); err != nil {
					t.Fatalf("%s/%s %s: unmarshal: %v", name, key, sf.ID, err)
				}
				if !reflect.DeepEqual(back, sf) {
					t.Fatalf("%s/%s %s: the round trip changed the scenario:\n got %+v\nwant %+v", name, key, sf.ID, back, sf)
				}
				checked++
			}
		}
	}
	if checked == 0 {
		t.Fatal("no scenario was round-tripped")
	}
}

// A wire scenario whose sums are not the house envelope's, or whose ref-target prefix overruns its list,
// is refused, never decoded to a partial form.
func TestScenarioForm_UnmarshalRefusesABadWire(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown access":     `{"id":"s-P1","title":"t","guards":[],"path":[],"setup":{"id":"s-P1/setup","kind":"setup","accepts":[]},"env":{"id":"s-P1/env","kind":"env","accepts":[]},"pre":[],"targets":[],"steps":[{"seq":1,"op":"Do","access":{"kind":"maybe","model":{}},"inputs":[],"expect":{"id":"s-P1/s1/expect","kind":"expect","accepts":[]},"replies":[]}]}`,
		"overrunning prefix": `{"id":"s-P1","title":"t","guards":[],"path":[],"setup":{"id":"s-P1/setup","kind":"setup","accepts":[]},"env":{"id":"s-P1/env","kind":"env","accepts":[]},"pre":[],"targets":[],"refTargetLists":{"k":["s1.result"]},"steps":[{"seq":2,"op":"Do","access":{"kind":"writes","model":{}},"inputs":[{"id":"s-P1/s2/in/x","kind":"input","accepts":["ref"],"schema":"k","refTargetCount":2}],"expect":{"id":"s-P1/s2/expect","kind":"expect","accepts":[]},"replies":[]}]}`,
	} {
		var sf ScenarioForm
		if err := json.Unmarshal([]byte(raw), &sf); err == nil {
			t.Errorf("%s: decoded, want refused", name)
		}
	}
}

package conformance

import (
	"maps"
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// TestTodomvc_EveryPlanIsFresh: every plan the todomvc fixture records, the acceptance plan included, fills
// its contract's current form (its formDigest is the form's). A form change the platform makes moves these
// digests; the fixture is re-stamped with it, or every consumer (gate 9, APP's stale-form check) reads it
// stale. Check finds no Error of the plan's own in any of them.
func TestTodomvc_EveryPlanIsFresh(t *testing.T) {
	raw, err := Fixture("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		t.Fatalf("DecodeProject: ok=%v err=%v", ok, err)
	}
	plans := map[string][]byte{}
	for k, v := range p.PhaseArtifacts.TestPlan {
		plans[k] = v
	}
	if len(p.PhaseArtifacts.AcceptancePlan) == 0 {
		t.Fatal("the fixture records no acceptance plan")
	}
	plans[testplan.AcceptanceKey] = p.PhaseArtifacts.AcceptancePlan
	for _, k := range slices.Sorted(maps.Keys(plans)) {
		rec, err := testplan.DecodePlan(plans[k])
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		f, err := testplan.Form(p, k)
		if err != nil {
			t.Fatalf("%s: Form: %v", k, err)
		}
		if rec.FormDigest != f.Digest {
			t.Errorf("%s: the recorded plan fills form %s, the current form is %s: re-stamp it", k, rec.FormDigest, f.Digest)
		}
		recorded := map[string]testplan.TestPlanRecord{}
		for key, raw := range p.PhaseArtifacts.TestPlan {
			if r, err := testplan.DecodePlan(raw); err == nil {
				recorded[key] = r
			}
		}
		for _, fd := range testplan.Check(p, k, plans[k], testplan.CheckOptions{Plans: recorded}) {
			if _, own := fd.Owner().(testplan.ThisPlan); own && fd.ToMethodcheck().Severity == methodcheck.SeverityError {
				t.Errorf("%s: %s: %s", k, fd.Code, fd.Message())
			}
		}
	}
}

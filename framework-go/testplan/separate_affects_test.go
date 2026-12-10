package testplan

import (
	"slices"
	"testing"
)

// TestSeparate_OwedOnlyWhereTheSubjectCanAffectTheDecision (RUN-047 review, run010): work-a-list's d1 is
// ListManager's decision (its lane), and ListManager has no contract yet in the recorded run010 design.
// A decider that is a System component without a contract is still that component, not "no component":
// identityAccess, which neither decides d1 nor feeds it a call ListManager decides on, owes no Separate for
// it (affects), so neither the plan's DISC nor the design's DISC-E holds it to separating d1's branches.
func TestSeparate_OwedOnlyWhereTheSubjectCanAffectTheDecision(t *testing.T) {
	p := loadKit(t, "recorded/run010.json")
	const key = "identityAccess"
	for _, s := range only[Separate](obligationsOf(t, p, key)) {
		if s.Decision == "d1" {
			t.Errorf("Separate %+v on d1: identityAccess cannot affect ListManager's decision", s)
		}
	}
	fs := Unsatisfiable(p, ContractScope{Contract: key})
	if i := slices.IndexFunc(fs, func(f Finding) bool { return f.Code == CodeDiscSeparate }); i >= 0 {
		t.Errorf("Unsatisfiable = %s, want no DISC-E/separate", renderFindings(fs[i:i+1]))
	}
	for _, f := range fs {
		t.Logf("remains: %s", renderFindings([]Finding{f}))
	}
}

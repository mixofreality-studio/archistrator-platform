package methodcheck

import (
	"sort"
	"testing"
)

// TestEmittedRuleIDs_ExportsTheRegistrySorted pins the exported view the doctrine registry
// resolves its methodcheck citations against: exactly the emittedRuleIDs set, sorted, unique.
func TestEmittedRuleIDs_ExportsTheRegistrySorted(t *testing.T) {
	got := EmittedRuleIDs()
	set := emittedRuleIDs()
	if len(got) != len(set) {
		t.Fatalf("EmittedRuleIDs has %d ids, the registry %d", len(got), len(set))
	}
	if !sort.SliceIsSorted(got, func(i, j int) bool { return got[i] < got[j] }) {
		t.Errorf("EmittedRuleIDs is not sorted")
	}
	for i, id := range got {
		if !set[id] {
			t.Errorf("EmittedRuleIDs lists %q, which the registry does not", id)
		}
		if i > 0 && got[i-1] == id {
			t.Errorf("EmittedRuleIDs lists %q twice", id)
		}
	}
	for _, want := range []RuleID{"UID-ROLE", "UID-NAME", "TP-HOOK", "TP-UI-TARGET", "CONTRACT-CLIENT", "SYS-SURFACE-ENTRY", "SYS-SURFACE-REQUIRED"} {
		if !set[want] {
			t.Errorf("registry lacks %q, which the doctrine registry cites", want)
		}
	}
}

// TestContractRuleRenames pins the S5 renames: the design rules over contracts lead with CONTRACT-, and
// none keeps its TP- spelling (the TP- family is the plan's). The old ids are built by concatenation, so
// a grep for them finds no reference here.
func TestContractRuleRenames(t *testing.T) {
	set := emittedRuleIDs()
	for _, want := range []RuleID{"CONTRACT-OP-REACHED", "CONTRACT-CLIENT", "CONTRACT-LABEL-OP", "CONTRACT-CLIENT-OPS"} {
		if !set[want] {
			t.Errorf("registry lacks %q", want)
		}
	}
	for _, old := range []string{"OP-REACHED", "CLIENT-CONTRACTED", "LABEL-OP", "CLIENT-OPS"} {
		if id := RuleID("TP-" + old); set[id] {
			t.Errorf("registry still has %q", id)
		}
	}
}

// TestTwinsDeleted pins the S5 deletions: the design ∃ gates (testplan.Unsatisfiable: OBS-E, DISC-E)
// replace the rules that were their twins. The ids are built by concatenation, so a grep for them finds
// no reference here.
func TestTwinsDeleted(t *testing.T) {
	set := emittedRuleIDs()
	for _, id := range []RuleID{"TP-OP-" + "OBSERVABLE", "TP-OP-" + "DISTINGUISHABLE", "SYS-LEAF-" + "UNOBSERVED", "SYS-RESOURCE-" + "UNREAD"} {
		if set[id] {
			t.Errorf("registry still has the twin %q", id)
		}
	}
}

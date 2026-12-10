package testplan

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// F3 (RUN-050): a plan's claim that a DISC finding it owns has no honest fill is judged by the platform's
// own guard-honest witness: refused with a counter-example when the witness meets it, refused with the
// design findings when the gates name some, admitted (a Platform-owned finding) only when the gates admit
// the contract and no witness meets it.

// run050Separated is run050's witness with P3's Authorize answer made P1's: the permitted Separate
// (settle-todos-P1 vs P3) is then the plan's DISC/separate, which an honest fill (the witness) meets.
func run050Separated(t *testing.T) (methodcheck.Project, json.RawMessage, HoleID) {
	t.Helper()
	p := loadKit(t, run050Kit)
	r := witnessOf(t, p, run050Key)
	r.Holes[ExpectHole("settle-todos-P3", 1)] = r.Holes[ExpectHole("settle-todos-P1", 1)]
	raw, err := r.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	fs := withCode(Check(p, run050Key, raw, CheckOptions{}), CodeDiscSeparateFill)
	if len(fs) == 0 {
		t.Fatalf("no DISC/separate on the altered plan: vacuous (findings %s)", renderFindings(Check(p, run050Key, raw, CheckOptions{})))
	}
	h, ok := fs[0].At().(HoleLocus)
	if !ok {
		t.Fatalf("DISC/separate at %v, want a hole", fs[0].At())
	}
	return p, raw, h.Hole
}

func TestClaimNoHonestFill_RefusedWithACounterExample(t *testing.T) {
	p, raw, hole := run050Separated(t)
	v, err := ClaimNoHonestFill(p, run050Key, raw, CodeDiscSeparateFill, hole)
	if err != nil {
		t.Fatal(err)
	}
	if v.Admitted {
		t.Fatalf("claim admitted (%s), want refused: the witness meets it", v.Reason)
	}
	for _, h := range []HoleID{ExpectHole("settle-todos-P1", 1), ExpectHole("settle-todos-P3", 1)} {
		if _, ok := v.CounterExample[h]; !ok {
			t.Errorf("counter-example lacks %s (has %d holes)", h, len(v.CounterExample))
		}
	}
}

func TestClaimNoHonestFill_AdmittedOnlyWhereNoWitnessMeetsIt(t *testing.T) {
	p, raw, hole := run050Separated(t)
	defer func(w func(methodcheck.Project, string) (TestPlanRecord, error)) { claimWitness = w }(claimWitness)
	claimWitness = func(methodcheck.Project, string) (TestPlanRecord, error) {
		return TestPlanRecord{}, errors.New("stand-in: the gates admitted an obligation no witness meets")
	}
	v, err := ClaimNoHonestFill(p, run050Key, raw, CodeDiscSeparateFill, hole)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Admitted || v.Finding.Code != CodeDiscNoHonestFill {
		t.Fatalf("verdict %+v, want admitted as %s", v, CodeDiscNoHonestFill)
	}
	if _, platform := v.Finding.Owner().(Platform); !platform {
		t.Errorf("owner %T, want Platform (routed as a platform stop, never back to the plan)", v.Finding.Owner())
	}
	if !slices.ContainsFunc(v.Finding.Remedies(), func(r Remedy) bool { _, ok := r.(PlatformGap); return ok }) {
		t.Errorf("remedies %v, want a PlatformGap", v.Finding.Remedies())
	}
}

func TestClaimNoHonestFill_RefusesWhatIsNotAClaim(t *testing.T) {
	p, raw, hole := run050Separated(t)
	if _, err := ClaimNoHonestFill(p, run050Key, raw, CodeValueMinted, hole); err == nil {
		t.Error("a VALUE finding was claimable; only DISC/separate and DISC/kill are")
	}
	if _, err := ClaimNoHonestFill(p, run050Key, raw, CodeDiscSeparateFill, ExpectHole("review-the-list-P1", 1)); err == nil || !strings.Contains(err.Error(), "no DISC/separate") {
		t.Errorf("a finding the plan does not raise was claimable: %v", err)
	}
	// A contract the design gates refuse: the claim is refused with those findings, the report's blockers.
	q := loadKitJSON(t, run050Kit, func(doc map[string]any) {
		sc := doc["serviceContracts"].(map[string]any)[run050Key].(map[string]any)
		props := sc["$defs"].(map[string]any)["AuthorityDecision"].(map[string]any)["properties"].(map[string]any)
		props["decision"].(map[string]any)["enum"] = []any{"permitted"}
		delete(props, "reason") // nothing left that can differ: DISC-E/separate on permitted
		for _, op := range sc["interface"].(map[string]any)["operations"].([]any) {
			if o := op.(map[string]any); o["name"] == "Authorize" {
				o["error"] = false
			}
		}
	})
	v, err := ClaimNoHonestFill(q, run050Key, raw, CodeDiscSeparateFill, hole)
	if err != nil && !strings.Contains(err.Error(), "no DISC/separate") {
		t.Fatal(err)
	}
	if err == nil && (v.Admitted || len(v.DesignFindings) == 0) {
		t.Errorf("verdict %+v, want refused with the design findings", v)
	}
}

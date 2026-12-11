package methodcheck

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryEmittedRuleHasRemediation(t *testing.T) {
	for _, id := range EmittedRuleIDs() {
		if strings.TrimSpace(Remediation(id)) == "" {
			t.Errorf("%s: no remediation - add one to remediations in remediation.go", id)
		}
	}
}

func TestRemediationsHaveNoOrphans(t *testing.T) {
	emitted := EmittedRuleIDs()
	for id := range remediations {
		if !slices.Contains(emitted, id) {
			t.Errorf("remediations has %s, which is not in EmittedRuleIDs", id)
		}
	}
}

// A fix is written to an agent: one imperative sentence that names what to change, not a stub.
func TestRemediationsAreOneSentenceForAnAgent(t *testing.T) {
	for id, fix := range remediations {
		if len(fix) < 40 || !strings.HasSuffix(fix, ".") || strings.Contains(fix, "\n") {
			t.Errorf("%s: remediation %q must be one sentence of at least 40 characters ending in a period", id, fix)
		}
		if strings.HasPrefix(strings.ToLower(fix), "fix the violation") {
			t.Errorf("%s: generic remediation %q", id, fix)
		}
	}
}

func TestFindingCarriesFix(t *testing.T) {
	findings, err := ValidateProject(projectWithUseCases(t, CoreUseCases{}), ValidateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !hasRuleFindings(findings, ruleCucCard) {
		t.Fatalf("fixture must trip CUC-CARD, got:\n%s", dumpFindings(findings))
	}
	for _, f := range findings {
		if f.Fix == "" || f.Fix != Remediation(f.RuleID) {
			t.Errorf("%s: Fix = %q, want Remediation(%s) = %q", f.RuleID, f.Fix, f.RuleID, Remediation(f.RuleID))
		}
	}
	for _, f := range findings {
		if f.RuleID != ruleCucCard {
			continue
		}
		out := formatFinding(f)
		if !strings.Contains(out, "\n         → fix: "+Remediation(ruleCucCard)) {
			t.Errorf("formatFinding output lacks the fix line:\n%s", out)
		}
		return
	}
}

// reportFindings stamps a finding built outside ValidateProject (an existential design gate, a policy).
func TestFormatFindingStampsAtTheReportingBoundary(t *testing.T) {
	var logged []string
	f := Finding{RuleID: ruleCucCard, Severity: SeverityWarning, Message: "m"}
	stamped := stampFixes([]Finding{f})
	logged = append(logged, formatFinding(stamped[0]))
	if !strings.Contains(logged[0], "→ fix: ") {
		t.Errorf("stamped finding renders without a fix line: %s", logged[0])
	}
	if got := formatFinding(Finding{RuleID: "NO-SUCH-RULE", Severity: SeverityInfo, Message: "m"}); strings.Contains(got, "→ fix:") {
		t.Errorf("a finding with no remediation must not render an empty fix line: %s", got)
	}
}

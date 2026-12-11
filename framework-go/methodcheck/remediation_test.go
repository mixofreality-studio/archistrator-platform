package methodcheck

import (
	"os"
	"os/exec"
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
		if f.Severity == SeverityInfo {
			continue
		}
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

const reportFindingsSubprocessEnv = "METHODCHECK_REPORTFINDINGS_SUBPROCESS"

// TestReportFindingsPrintsFixForUnstampedFinding drives reportFindings itself with a finding no
// ValidateProject stamped (an existential design gate builds such findings) and requires the printed
// line to carry the fix: deleting the stampFixes call in reportFindings fails it. reportFindings routes
// an Error to t.Errorf, so the failing direction is observed by re-exec'ing the test binary.
func TestReportFindingsPrintsFixForUnstampedFinding(t *testing.T) {
	if os.Getenv(reportFindingsSubprocessEnv) == "1" {
		reportFindings(t, []Finding{{RuleID: ruleCucCard, Severity: SeverityError, Message: "unstamped"}})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReportFindingsPrintsFixForUnstampedFinding$", "-test.v")
	cmd.Env = append(os.Environ(), reportFindingsSubprocessEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("an Error finding must fail the child:\n%s", out)
	}
	if !strings.Contains(string(out), "→ fix: "+Remediation(ruleCucCard)) {
		t.Errorf("reportFindings printed no fix line:\n%s", out)
	}
}

func TestFormatFindingFixLine(t *testing.T) {
	if got := formatFinding(Finding{RuleID: "NO-SUCH-RULE", Severity: SeverityError, Message: "m"}); strings.Contains(got, "→ fix:") {
		t.Errorf("a finding with no remediation must not render a fix line: %s", got)
	}
	info := stampFixes([]Finding{{RuleID: ruleDVPlannedSkipped, Severity: SeverityInfo, Message: "m"}})[0]
	if info.Fix != "" || strings.Contains(formatFinding(info), "→ fix:") {
		t.Errorf("an Info finding is advisory and prints no fix line: %+v", info)
	}
}

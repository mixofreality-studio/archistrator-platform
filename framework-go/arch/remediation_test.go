package arch

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestEveryArchRuleHasRemediation(t *testing.T) {
	for _, id := range RuleIDs() {
		if strings.TrimSpace(Remediation(id)) == "" {
			t.Errorf("%s: no remediation - add one to remediations in remediation.go", id)
		}
	}
}

func TestArchRemediationsHaveNoOrphans(t *testing.T) {
	ids := RuleIDs()
	for id := range remediations {
		if !slices.Contains(ids, id) {
			t.Errorf("remediations has %q, which RuleIDs does not list", id)
		}
	}
}

func TestArchRemediationsAreOneSentenceForAnAgent(t *testing.T) {
	for id, fix := range remediations {
		if len(fix) < 40 || !strings.HasSuffix(fix, ".") || strings.Contains(fix, "\n") {
			t.Errorf("%s: remediation %q must be one sentence of at least 40 characters ending in a period", id, fix)
		}
	}
}

func TestFormatViolationRendersRuleAndFix(t *testing.T) {
	got := formatViolation(fileLayoutViolation{"example.com/m/internal/engine/x", "f.go", ruleFileNotAllowed, "detail"})
	want := "example.com/m/internal/engine/x: file-not-allowed f.go: detail\n  → fix: " + Remediation(ruleFileNotAllowed)
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := formatViolation(fileLayoutViolation{"p", "", ruleScenarioComposeTestOnly, "d"}); !strings.HasPrefix(got, "p: "+ruleScenarioComposeTestOnly+": d\n  → fix: ") {
		t.Errorf("empty subject renders wrong: %s", got)
	}
}

const layeringSubprocessEnv = "ARCH_LAYERING_RULEID_SUBPROCESS"

// TestLayeringViolationsHaveRuleIDs drives Check over a fixture with a sideways import and requires the
// error line to be `pkg: ARCH-RULE subject: detail` followed by its fix line.
func TestLayeringViolationsHaveRuleIDs(t *testing.T) {
	if os.Getenv(layeringSubprocessEnv) == "1" {
		t.Setenv("GOWORK", "off")
		spec := fakeappSpec()
		spec.Patterns = []string{"./internal/resourceaccess/othercomp/..."}
		Check(t, spec)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLayeringViolationsHaveRuleIDs$", "-test.v")
	cmd.Env = append(os.Environ(), layeringSubprocessEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected Check to fail on the sideways-import fixture:\n%s", out)
	}
	line := regexp.MustCompile(`(?m)^\s*\S+\.go:\d+: \S+: ARCH-[A-Z-]+ \S+: .*\n\s*→ fix: .+$`)
	if !line.Match(out) {
		t.Fatalf("no `pkg: ARCH-RULE subject: detail` + fix line in:\n%s", out)
	}
}

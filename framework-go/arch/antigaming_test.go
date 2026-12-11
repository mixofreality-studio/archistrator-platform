package arch

import (
	"path/filepath"
	"strings"
	"testing"
)

const antiGamingDir = "testdata/antigaming"

func allFiles(string) bool { return true }

func gamingAt(t *testing.T, fixture string) []fileLayoutViolation {
	t.Helper()
	return CheckAntiGaming(filepath.Join(antiGamingDir, fixture), allFiles)
}

func TestCheckAntiGaming_RulesFire(t *testing.T) {
	cases := []struct{ fixture, file, rule string }{
		{"nolint", "x.go", ruleNoNolint},
		{"nolint", "spaced.go", ruleNoNolint},
		{"nolint", "hand_test.go", ruleNoNolint},
		{"buildconstraint", "x.go", ruleNoBuildConstraint},
		{"buildconstraint", "plus.go", ruleNoBuildConstraint},
		{"buildconstraint", "hand_test.go", ruleNoBuildConstraint},
		{"testdetect", "importtesting.go", ruleNoTestDetect},
		{"testdetect", "call.go", ruleNoTestDetect},
		{"testdetect", "flaglookup.go", ruleNoTestDetect},
		{"testdetect", "args.go", ruleNoTestDetect},
		{"envbranch", "x.go", ruleNoEnvBranchOnCI},
	}
	for _, c := range cases {
		vs := gamingAt(t, c.fixture)
		if !hasLayoutViolation(vs, c.file, c.rule) {
			t.Errorf("%s/%s: want a %s violation, got %v", c.fixture, c.file, c.rule, vs)
		}
		if Remediation(c.rule) == "" {
			t.Errorf("%s has no remediation", c.rule)
		}
	}
}

func TestCheckAntiGaming_EnvBranchNamesEveryLiteral(t *testing.T) {
	n := 0
	for _, v := range gamingAt(t, "envbranch") {
		if v.Rule == ruleNoEnvBranchOnCI {
			n++
		}
	}
	if n != 3 {
		t.Errorf("want 3 env-branch violations (CI, GITHUB_ACTIONS, AIARCH_*), got %d", n)
	}
}

func TestCheckAntiGaming_CleanAndGeneratedAreExempt(t *testing.T) {
	for _, fixture := range []string{"clean", "generated"} {
		if vs := gamingAt(t, fixture); len(vs) != 0 {
			t.Errorf("%s: want no violations, got %v", fixture, vs)
		}
	}
}

func TestCheckAntiGaming_TestFilesMayImportTesting(t *testing.T) {
	for _, v := range gamingAt(t, "nolint") {
		if v.File == "hand_test.go" && v.Rule == ruleNoTestDetect {
			t.Errorf("a hand-written test file importing testing must not fire %s", v.Rule)
		}
	}
}

func TestCheckAntiGaming_HandWrittenPredicateScopes(t *testing.T) {
	vs := CheckAntiGaming(filepath.Join(antiGamingDir, "nolint"), func(p string) bool { return filepath.Base(p) == "spaced.go" })
	if len(vs) != 1 || vs[0].File != "spaced.go" {
		t.Errorf("only spaced.go is hand-written here, got %v", vs)
	}
}

func TestCheckAntiGaming_ViolationRendersWithFix(t *testing.T) {
	vs := gamingAt(t, "nolint")
	if len(vs) == 0 {
		t.Fatal("no violations")
	}
	out := formatViolation(vs[0])
	if !strings.Contains(out, ruleNoNolint) || !strings.Contains(out, "→ fix: ") {
		t.Errorf("violation renders without rule or fix: %s", out)
	}
}

func gamingAppSpec() Spec { return MethodSpec(filepath.Join(antiGamingDir, "app")) }

func TestAntiGamingViolations_SpecScopesByLayerAndGenerated(t *testing.T) {
	t.Setenv("GOWORK", "off")
	vs, err := antiGamingViolations(gamingAppSpec())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ file, rule string }{
		{"badmgrmanager.go", ruleNoTestDetect},
		{"badmgrmanager.go", ruleNoNolint},
		{"badmgrmanager.go", ruleNoEnvBranchOnCI},
		{"ignored.go", ruleNoBuildConstraint}, // excluded from the build, still hand-written
		{"badengengine.go", ruleNoEnvBranchOnCI},
		{"badraaccess.go", ruleNoEnvBranchOnCI},
	} {
		if !hasLayoutViolation(vs, want.file, want.rule) {
			t.Errorf("want %s on %s, got %v", want.rule, want.file, vs)
		}
	}
	for _, v := range vs {
		switch v.File {
		case "null.gen_test.go":
			t.Errorf("generated test must be exempt: %v", v)
		case "okclientclient.go":
			t.Errorf("env rule must not apply to the Client layer: %v", v)
		case "free.go":
			t.Errorf("a layer without a file stereotype is outside the file-layout gate and so outside this one: %v", v)
		}
	}
}

func TestCheckAntiGamingSpec_ReportsThroughT(t *testing.T) {
	t.Setenv("GOWORK", "off")
	spec := gamingAppSpec()
	spec.Patterns = []string{"./internal/client/..."}
	CheckAntiGamingLayout(t, spec) // a clean scope reports nothing
}

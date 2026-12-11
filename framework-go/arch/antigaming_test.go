package arch

import (
	"go/build"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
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

func TestCheckAntiGaming_DotImportsDoNotEvade(t *testing.T) {
	for _, file := range []string{"env.go", "flaglookup.go", "testing.go", "args.go"} {
		want := ruleNoTestDetect
		if file == "env.go" {
			want = ruleNoEnvBranchOnCI
		}
		if vs := gamingAt(t, "dotimport"); !hasLayoutViolation(vs, file, want) {
			t.Errorf("dotimport/%s: want %s, got %v", file, want, vs)
		}
	}
}

func TestCheckAntiGaming_ConstantEnvNamesResolve(t *testing.T) {
	vs := gamingAt(t, "constenv")
	for _, file := range []string{"named.go", "concat.go", "local.go"} {
		if !hasLayoutViolation(vs, file, ruleNoEnvBranchOnCI) {
			t.Errorf("constenv/%s: want %s, got %v", file, ruleNoEnvBranchOnCI, vs)
		}
	}
	n := 0
	for _, v := range vs {
		if v.File == "local.go" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("constenv/local.go: want 2 violations (GITHUB_ACTIONS, AIARCH_FAST), got %d", n)
	}
}

func TestAntiGamingViolations_TypesResolveConstantsAcrossFilesAndPackages(t *testing.T) {
	t.Setenv("GOWORK", "off")
	vs, err := antiGamingViolations(gamingAppSpec())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, v := range vs {
		if v.File == "constengengine.go" && v.Rule == ruleNoEnvBranchOnCI {
			n++
		}
	}
	if n != 3 {
		t.Errorf("constengengine.go: want 3 env violations (imported const, local const, concat), got %d: %v", n, vs)
	}
}

func TestCheckAntiGaming_GoosGoarchFileNamesAreBuildConstraints(t *testing.T) {
	vs := gamingAt(t, "goosfile")
	for _, f := range []string{"helper_windows.go", "x_darwin_test.go", "y_linux_arm64.go", "z_arm64.go"} {
		if !hasLayoutViolation(vs, f, ruleNoBuildConstraint) {
			t.Errorf("%s: want %s, got %v", f, ruleNoBuildConstraint, vs)
		}
	}
	for _, v := range vs {
		if v.File == "okname.go" || v.File == "windows.go" || v.File == "linux_helpers.go" {
			t.Errorf("%s carries no GOOS/GOARCH suffix, got %v", v.File, v)
		}
	}
}

func TestAntiGamingViolations_SpecFlagsGoosFileOutsideTheBuild(t *testing.T) {
	t.Setenv("GOWORK", "off")
	vs, err := antiGamingViolations(gamingAppSpec())
	if err != nil {
		t.Fatal(err)
	}
	if !hasLayoutViolation(vs, "helper_windows.go", ruleNoBuildConstraint) {
		t.Errorf("want helper_windows.go flagged, got %v", vs)
	}
}

// TestKnownGoosGoarchMatchGoBuild pins the lists to go/build's own filename rules: go/build must
// treat every listed name as a constraint, and every pair `go tool dist list` prints must be listed.
func TestKnownGoosGoarchMatchGoBuild(t *testing.T) {
	ctx := build.Context{GOOS: "plan9", GOARCH: "s390", OpenFile: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("package x\n")), nil
	}}
	for _, os := range knownGOOS {
		c := ctx
		if os == "plan9" {
			c.GOOS = "linux"
		}
		if ok, _ := c.MatchFile("d", "x_"+os+".go"); ok {
			t.Errorf("go/build does not treat %q as a GOOS", os)
		}
	}
	for _, arch := range knownGOARCH {
		c := ctx
		if arch == "s390" {
			c.GOARCH = "amd64"
		}
		if ok, _ := c.MatchFile("d", "x_"+arch+".go"); ok {
			t.Errorf("go/build does not treat %q as a GOARCH", arch)
		}
	}
	out, err := exec.Command("go", "tool", "dist", "list").Output()
	if err != nil {
		t.Skipf("go tool dist list: %v", err)
	}
	for _, pair := range strings.Fields(string(out)) {
		os, arch, _ := strings.Cut(pair, "/")
		if !slices.Contains(knownGOOS, os) || !slices.Contains(knownGOARCH, arch) {
			t.Errorf("%s is supported by the toolchain but missing from the known lists", pair)
		}
	}
}

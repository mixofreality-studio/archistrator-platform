package methodcheck

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/arch"
)

// check_test.go exercises the Check entry point end-to-end: it materializes a repo
// root carrying .aiarch/state/project.json and runs Check with a real arch.Spec for
// the alignment walk, asserting the clean fixture passes (no t.Errorf) and the
// missing/empty paths behave. The deliberate-FAILURE alignment path is asserted
// against the underlying functions (alignSystemToCode + loadClassifiedPackages) so a
// real *testing.T failure is observed without sabotaging the suite.

// writeRepoState materializes repoRoot/.aiarch/state/project.json from a testdata
// fixture and returns repoRoot.
func writeRepoState(t *testing.T, fixture string) string {
	t.Helper()
	repoRoot := t.TempDir()
	dir := filepath.Join(repoRoot, ".aiarch", "state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), readFixture(t, fixture), 0o644); err != nil {
		t.Fatalf("write state: %v", err)
	}
	return repoRoot
}

func TestCheck_CleanFixtureNoAlignmentPasses(t *testing.T) {
	repoRoot := writeRepoState(t, "project_clean.json")
	// No Arch patterns → alignment skipped; only the design rules run, all clean.
	Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot})
}

// The app's own severity policy (a waived rule's Errors downgraded for a dated period) runs over
// the design findings before Check reports them.
func TestCheck_FindingPolicyRunsOverTheDesignFindings(t *testing.T) {
	repoRoot := writeRepoState(t, "project_clean.json")
	called := 0
	Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot, FindingPolicy: func(f []Finding) []Finding {
		called++
		return f
	}})
	if called != 1 {
		t.Fatalf("the finding policy ran %d times, want once", called)
	}
}

func TestCheck_CleanFixtureWithMatchingCodePasses(t *testing.T) {
	// GOWORK=off: the testdata alignment module is nested under testdata/ and not in
	// the repo go.work; a real consuming module loads its own in-workspace packages.
	t.Setenv("GOWORK", "off")
	repoRoot := writeRepoState(t, "project_clean.json")
	// Alignment against the testdata module whose packages match the design components.
	Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot, Arch: alignAppArchSpec()})
}

// TestCheck_DesignOnlyNoCodeSkipsLayerAndAlignment proves the pure-design-phase
// posture: a committed clean design + an Arch spec whose load patterns match NO Go
// packages must NOT invoke the arch layer rules nor the alignment pass — the empty
// package set IS the design phase, and arch.Check (which t.Fatalf's on zero packages)
// must never be reached. The design rules alone run and the clean fixture passes.
func TestCheck_DesignOnlyNoCodeSkipsLayerAndAlignment(t *testing.T) {
	t.Setenv("GOWORK", "off")
	repoRoot := writeRepoState(t, "project_clean.json")
	// The designphase fixture module has a go.mod + an internal/ tree but NO Go code,
	// so the load yields zero classified packages WITHOUT error → design phase → layer
	// + alignment skipped, no Fatalf. If Check wrongly called arch.Check on the empty
	// set it would Fatalf here (arch.Check t.Fatalf's on zero packages) and fail.
	noCodeSpec := arch.Spec{
		ModuleRoot:   "testdata/designphase",
		ModulePrefix: "example.com/designphase/internal/",
		Patterns:     []string{"./internal/..."},
		Layers: []arch.Layer{
			{Name: "Manager", DirPrefix: "manager"},
		},
	}
	Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot, Arch: noCodeSpec})
}

// TestCheck_WithCodeRunsAllThree proves that when the module HAS Go code, ONE Check
// call drives all three passes — design rules + arch LAYER rules + alignment — and
// the clean fixture passes them all. The arch layer pass is genuinely exercised here
// (arch.Check re-loads and runs the structural suite over the alignapp module): if
// arch.Check were not wired in, a spec that DOES match packages but is otherwise
// clean would still pass, so this is paired with TestCheck_DesignOnlyNoCodeSkips...
// (no-code → arch.Check skipped, no Fatalf) to pin both branches. The arch RULES
// firing on a violating module is covered exhaustively by the arch package's own
// tests; here we assert the wiring (invoked-and-clean with code, skipped without).
func TestCheck_WithCodeRunsAllThree(t *testing.T) {
	t.Setenv("GOWORK", "off")
	repoRoot := writeRepoState(t, "project_clean.json")
	// The full, correct alignapp spec: design rules + arch.Check + alignment all run
	// and all pass. (Same module arch's own TestZZ-style check passes against.)
	Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot, Arch: alignAppArchSpec()})
}

// layoutBadArchSpec targets the layoutbadapp fixture: a Manager package that
// passes the arch layer rules but carries helpers.go, a handwritten file outside
// the closed file-layout set. The Manager layer has a real FileStereotype, so the
// default-on arch.CheckFileLayout wiring inside Check MUST flag it.
func layoutBadArchSpec() arch.Spec {
	return arch.Spec{
		ModuleRoot:   "testdata/layoutbadapp",
		ModulePrefix: "example.com/layoutbadapp/internal/",
		Patterns:     []string{"./internal/..."},
		Layers: []arch.Layer{
			{Name: "Manager", DirPrefix: "manager", FileStereotype: "manager"},
		},
	}
}

// layoutBadSubprocessEnv marks the re-exec'd child of
// TestCheck_FileLayoutViolationSurfacesThroughCheck.
const layoutBadSubprocessEnv = "METHODCHECK_LAYOUTBAD_SUBPROCESS"

// TestCheck_FileLayoutViolationSurfacesThroughCheck proves the default-on
// file-layout wiring FIRES through methodcheck.Check — the sole enforcement
// path for consumer repos that run no separate arch test. The violation is
// routed via t.Errorf inside Check, so the failing direction is observed by
// re-exec'ing this test binary (the standard subprocess pattern): the child
// runs Check against the layout-violating fixture and must FAIL with the
// "file-not-allowed" rule in its output. (The passing direction is covered by
// every test using alignAppArchSpec, whose layers carry real FileStereotypes
// over the layout-clean alignapp fixture.) If a refactor dropped or mis-argued
// the arch.CheckFileLayout call in runLayerAndAlignmentChecks, the child would
// exit clean of that rule and this test would fail.
func TestCheck_FileLayoutViolationSurfacesThroughCheck(t *testing.T) {
	if os.Getenv(layoutBadSubprocessEnv) == "1" {
		// CHILD: actually drive Check; the file-layout violation t.Errorf's and
		// fails this process — which is exactly what the parent asserts. (The
		// clean design state keeps the design rules quiet; the alignment pass
		// also reports its own findings against this fixture, which is fine —
		// the parent greps for the file-layout rule specifically.)
		t.Setenv("GOWORK", "off") // nested testdata module — see loadAlignPkgs.
		repoRoot := writeRepoState(t, "project_clean.json")
		Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot, Arch: layoutBadArchSpec()})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCheck_FileLayoutViolationSurfacesThroughCheck$", "-test.v")
	cmd.Env = append(os.Environ(), layoutBadSubprocessEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected Check to FAIL on the layout-violating fixture; subprocess passed:\n%s", out)
	}
	if !strings.Contains(string(out), "file-not-allowed") {
		t.Fatalf("subprocess failed, but not with the file-layout rule — the CheckFileLayout wiring did not fire:\n%s", out)
	}
	if !strings.Contains(string(out), "helpers.go") {
		t.Fatalf("file-layout failure did not name the violating file helpers.go:\n%s", out)
	}
}

func TestCheck_MissingStateIsCleanPass(t *testing.T) {
	// A repo root with no .aiarch tree must NOT fail.
	repoRoot := t.TempDir()
	Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot})
}

func TestCheck_EmptyStateIsCleanPass(t *testing.T) {
	repoRoot := t.TempDir()
	dir := filepath.Join(repoRoot, ".aiarch", "state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), nil, 0o644); err != nil {
		t.Fatalf("write empty state: %v", err)
	}
	Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: repoRoot})
}

// TestCheck_AlignmentSurfacesMissingPackage proves the alignment pass Check runs WILL
// produce a merge-blocking finding when a design component has no matching package.
// We assert against the same functions Check invokes, with the arch spec Check would
// use, so the wiring (decode System → loadClassifiedPackages → alignSystemToCode) is
// the same one Check drives — but the assertion observes the finding instead of a
// suite-failing t.Errorf.
func TestCheck_AlignmentSurfacesMissingPackage(t *testing.T) {
	t.Setenv("GOWORK", "off") // nested testdata module — see loadAlignPkgs.
	p, _, err := DecodeProject(readFixture(t, "project_clean.json"))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	sys, ok, err := p.System()
	if err != nil || !ok {
		t.Fatalf("system: ok=%v err=%v", ok, err)
	}

	// An arch spec that OMITS the manager dir → designmanager classifies into no
	// layer and is dropped, so the design's DesignManager component has no package.
	badSpec := arch.Spec{
		ModuleRoot:   "testdata/alignapp",
		ModulePrefix: "example.com/alignapp/internal/",
		Patterns:     []string{"./internal/..."},
		Layers: []arch.Layer{
			{Name: "Client", DirPrefix: "client"},
			{Name: "Engine", DirPrefix: "engine"},
			{Name: "ResourceAccess", DirPrefix: "resourceaccess"},
		},
	}
	pkgs, err := loadClassifiedPackages(badSpec)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	findings := alignSystemToCode(sys, pkgs, nil, nil, nil, nil)
	if !hasRuleFindings(findings, ruleAlignMissingPkg) {
		t.Fatalf("expected ALIGN-MISSING-PKG when the manager package is excluded, got %+v", findings)
	}
}

const vacuousSubprocessEnv = "METHODCHECK_VACUOUS_SUBPROCESS"

// TestCheck_CodeThatClassifiesNowhereFailsCheck: finding no layered package is only a legitimate
// skip when there is no code. Code that classifies nowhere means a wrong prefix or a package
// outside the layer model, and the gate must not read as green while checking nothing. An
// empty tree stays green: that is a project before its first component.
func TestCheck_CodeThatClassifiesNowhereFailsCheck(t *testing.T) {
	if root := os.Getenv(vacuousSubprocessEnv); root != "" {
		Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: root, Arch: arch.MethodSpec(root)})
		return
	}
	module := func(extra ...string) string {
		root := t.TempDir()
		files := map[string]string{"go.mod": "module example.com/vacuous\n\ngo 1.26.0\n", ".aiarch/state/project.json": "{}\n", "internal/keep_test.go": "package internal_test\n"}
		for _, rel := range extra {
			files[rel] = "package rogue\n"
		}
		for rel, body := range files {
			path := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return root
	}
	child := func(root string) ([]byte, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCheck_CodeThatClassifiesNowhereFailsCheck$", "-test.v")
		cmd.Env = append(os.Environ(), vacuousSubprocessEnv+"="+root)
		return cmd.CombinedOutput()
	}
	out, err := child(module("internal/domain/rogue/rogue.go"))
	if err == nil {
		t.Fatalf("code outside the layers passed Check:\n%s", out)
	}
	if !strings.Contains(string(out), "pass vacuously") || !strings.Contains(string(out), "domain/rogue") {
		t.Fatalf("Check failed, but not on the vacuity guard naming the package:\n%s", out)
	}
	if out, err := child(module()); err != nil {
		t.Fatalf("a project with no code yet must stay green:\n%s", out)
	}
}

const opReachedSubprocessEnv = "METHODCHECK_OPREACHED_SUBPROCESS"

// TestCheck_UnreachedOpFailsCheck proves the A5 ruling is enforced in every app repo:
// Check (the entry point of the scaffolded internal/aiarch_arch_test.go) FAILS a project carrying a
// contract operation no use case's dynamic view calls. The child drives Check over
// contract_design.json plus one unreached op; the parent asserts the child failed on
// CONTRACT-OP-REACHED as an ERROR naming the op.
func TestCheck_UnreachedOpFailsCheck(t *testing.T) {
	if os.Getenv(opReachedSubprocessEnv) == "1" {
		Check(t, ProjectSpec{SupportedSurfaces: Surfaces(), RepoRoot: writeUnreachedOpState(t)})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCheck_UnreachedOpFailsCheck$", "-test.v")
	cmd.Env = append(os.Environ(), opReachedSubprocessEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected Check to FAIL on an unreached op; subprocess passed:\n%s", out)
	}
	if !strings.Contains(string(out), "ERROR  [CONTRACT-OP-REACHED]  billingManager.Unreached") {
		t.Fatalf("subprocess failed, but not with CONTRACT-OP-REACHED as an ERROR naming billingManager.Unreached:\n%s", out)
	}
}

// writeUnreachedOpState materializes repoRoot/.aiarch/state/project.json from
// contract_design.json with one extra billingManager op no dynamic view calls, and returns
// repoRoot.
func writeUnreachedOpState(t *testing.T) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(readFixture(t, "contract_design.json"), &doc); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	iface := doc["serviceContracts"].(map[string]any)["billingManager"].(map[string]any)["interface"].(map[string]any)
	iface["operations"] = append(iface["operations"].([]any), map[string]any{"name": "Unreached", "params": []any{}})
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	repoRoot := t.TempDir()
	dir := filepath.Join(repoRoot, ".aiarch", "state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project.json"), raw, 0o644); err != nil {
		t.Fatalf("write state: %v", err)
	}
	return repoRoot
}

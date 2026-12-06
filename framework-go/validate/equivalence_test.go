package validate_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/validate"
)

// updateGolden rewrites testdata/equivalence from the current Run. The goldens were recorded before Run
// derived its scenarios once per run (task 5.6c), so the test pins that the memo changed no output.
var updateGolden = flag.Bool("update-equivalence", false, "rewrite validate/testdata/equivalence goldens")

// equivalenceFixtures is every project the whole-document gate is pinned over, by name: every testplan
// kit, every halted run, the conformance todomvc and greenfield projects, and the browser-surface kit
// without its UI design (so a UI-design scope has findings).
func equivalenceFixtures(t testing.TB) map[string][]byte {
	t.Helper()
	paths := map[string]string{
		"todomvc":    filepath.Join("..", "..", "framework-go-conformance", "testdata", "todomvc", "project.json"),
		"greenfield": filepath.Join("..", "..", "framework-go-conformance", "testdata", "greenfield", "project.json"),
	}
	for _, glob := range []string{filepath.Join(kitDir, "*.json"), filepath.Join(kitDir, "halts", "*.json")} {
		ms, err := filepath.Glob(glob)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			if strings.HasSuffix(m, ".golden.json") {
				continue // a recorded form, not a project
			}
			rel, err := filepath.Rel(kitDir, m)
			if err != nil {
				t.Fatal(err)
			}
			paths[strings.ReplaceAll(strings.TrimSuffix(rel, ".json"), string(filepath.Separator), "_")] = m
		}
	}
	out := map[string][]byte{}
	for name, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = raw
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out["browser_surface"], &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "phaseArtifacts")
	noDesign, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	out["browser_surface_no_ui_design"] = noDesign
	return out
}

// renderResult is the full Result of Run: every methodcheck finding with its location, then every
// testplan finding with its locus, owner, remedies and message, in order.
func renderResult(r validate.Result) string {
	var b strings.Builder
	b.WriteString("# method\n")
	for _, f := range r.Method {
		b.WriteString(renderMethod(f) + "\n")
	}
	b.WriteString("# plan\n")
	for _, f := range r.Plan {
		fmt.Fprintf(&b, "%s|%s|%#v|%#v|%#v|%s\n", f.Family, f.Code, f.At(), f.Owner(), f.Remedies(), f.Message())
		b.WriteString("  => " + renderMethod(f.ToMethodcheck()) + "\n")
	}
	if len(r.Plans) == 0 {
		return b.String() // no recorded plan has a finding: the goldens recorded before Plans hold
	}
	b.WriteString("# plans\n")
	for _, c := range slices.Sorted(maps.Keys(r.Plans)) {
		for _, f := range r.Plans[c] {
			fmt.Fprintf(&b, "%s|%s|%s|%#v|%#v|%#v|%s\n", c, f.Family, f.Code, f.At(), f.Owner(), f.Remedies(), f.Message())
		}
	}
	return b.String()
}

// renderMethod is one methodcheck finding, its location by value (never a pointer).
func renderMethod(f methodcheck.Finding) string {
	loc := "<nil>"
	if f.Location != nil {
		loc = fmt.Sprintf("%#v", *f.Location)
	}
	return fmt.Sprintf("%s|%d|%s|%s", f.RuleID, f.Severity, f.Message, loc)
}

// TestRun_OutputIsPinned: validate.Run's full output over every fixture is byte-identical to the golden
// recorded before the per-run derivation memo (task 5.6c): deriving once changed no finding, no order,
// no remedy.
func TestRun_OutputIsPinned(t *testing.T) {
	for name, raw := range equivalenceFixtures(t) {
		t.Run(name, func(t *testing.T) {
			got := renderResult(run(t, raw))
			golden := filepath.Join("testdata", "equivalence", name+".golden.txt")
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("Run(%s) output drifted from %s:\n--- got\n%s\n--- want\n%s", name, golden, got, want)
			}
		})
	}
}

// ownProjectEnv names a project.json to run the whole-document gate over (BenchmarkRun_OwnProject, and
// TestRun_RenderOwnProject, which writes its rendered output to $VALIDATE_RENDER_OUT for a before/after
// diff). Unset, both skip: the own project lives in the app repo, not here.
const ownProjectEnv = "VALIDATE_OWN_PROJECT"

func TestRun_RenderOwnProject(t *testing.T) {
	path := os.Getenv(ownProjectEnv)
	out := os.Getenv("VALIDATE_RENDER_OUT")
	if path == "" || out == "" {
		t.Skip(ownProjectEnv + " and VALIDATE_RENDER_OUT unset")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(renderResult(run(t, raw))), 0o644); err != nil {
		t.Fatal(err)
	}
}

// BenchmarkRun_OwnProject is the whole-document gate over $VALIDATE_OWN_PROJECT (a copy of an app's own
// project.json); without it, over the todomvc conformance project.
func BenchmarkRun_OwnProject(b *testing.B) {
	raw := equivalenceFixtures(b)["todomvc"]
	if path := os.Getenv(ownProjectEnv); path != "" {
		var err error
		if raw, err = os.ReadFile(path); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := validate.Run(raw, validate.Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

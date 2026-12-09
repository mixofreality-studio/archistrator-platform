package testplan

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/teachgen"
)

// skillPath is the testing skill whose hole table gen-teach writes, from this package's directory.
var skillPath = filepath.Join("..", "..", "method-assets", "assets", "claude", "skills", "the-method-testing", "SKILL.md")

// Gate 6, teaching is generated (SPEC §12.6): every Fill, Discharge, EnvStep and DerivedSkip variant has
// exactly one teaching line, the first sentence of its Go doc comment (internal/teachgen, written by
// cmd/gen-teach), in teach.gen.go, which PlanForm.Teach reads, and in the testing skill's hole table.

// generated is one generation over this package's source.
func generated(t *testing.T) teachgen.Result {
	t.Helper()
	gen, err := teachgen.Generate(".")
	if err != nil {
		t.Fatal(err)
	}
	return gen
}

// TestGate6_EveryVariantTaught: teach.gen.go is what gen-teach writes from the source, the hand map it
// replaced is gone, and every variant of every taught sum (derived from the source, not listed) has its
// one non-blank line.
func TestGate6_EveryVariantTaught(t *testing.T) {
	committed, err := os.ReadFile(teachgen.GoFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(generated(t).Go, committed) {
		t.Errorf("%s is stale: run `go run ./cmd/gen-teach` from framework-go", teachgen.GoFile)
	}

	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "teachPlaceholder" {
				t.Errorf("%s: teachPlaceholder still exists; the teaching is teach.gen.go's", fset.Position(id.Pos()))
			}
			return true
		})
	}
	assertEveryVariantTaught(t)
}

// TestGate6_SkillTableMatches: the testing skill's hole table, the text between its teach markers, is the
// generated table, byte for byte.
func TestGate6_SkillTableMatches(t *testing.T) {
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	skill := string(raw)
	if strings.Count(skill, teachgen.Begin) != 1 || strings.Count(skill, teachgen.End) != 1 {
		t.Fatalf("%s: want exactly one %s and one %s", skillPath, teachgen.Begin, teachgen.End)
	}
	_, rest, _ := strings.Cut(skill, teachgen.Begin)
	block, _, found := strings.Cut(rest, teachgen.End)
	if !found {
		t.Fatalf("%s: %s comes before %s", skillPath, teachgen.End, teachgen.Begin)
	}
	want := generated(t).Table
	if block == want {
		return
	}
	got, exp := strings.Split(block, "\n"), strings.Split(want, "\n")
	for i := range max(len(got), len(exp)) {
		g, e := "", ""
		if i < len(got) {
			g = got[i]
		}
		if i < len(exp) {
			e = exp[i]
		}
		if g != e {
			t.Fatalf("%s's hole table is stale (run `go run ./cmd/gen-teach` from framework-go); first difference, line %d of the table:\n got: %q\nwant: %q", skillPath, i+1, g, e)
		}
	}
}

// implementers is, by marker method, the types of this package's non-test source that declare it: the
// variants of each sealed sum, derived from the source rather than listed by hand.
func implementers(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || fd.Type.Params.NumFields() != 0 || fd.Type.Results.NumFields() != 0 {
				continue
			}
			if id, ok := fd.Recv.List[0].Type.(*ast.Ident); ok {
				out[fd.Name.Name] = append(out[fd.Name.Name], id.Name)
			}
		}
	}
	return out
}

// assertEveryVariantTaught: every variant of every taught sum has its line, and none is blank. The variants
// are derived from the source (implementers); a wire kind a decoder knows is held to that decoder.
func assertEveryVariantTaught(t *testing.T) {
	t.Helper()
	variants := implementers(t)
	for _, k := range fillKinds {
		if strings.TrimSpace(teachFill[k]) == "" {
			t.Errorf("fill kind %s has no teaching line", k)
		}
	}
	if n := len(variants["fill"]); len(teachFill) != n || len(fillKinds) != n {
		t.Errorf("teachFill has %d lines and the codec %d fill kinds, want one per Fill variant (%d: %v)", len(teachFill), len(fillKinds), n, variants["fill"])
	}
	known := func(decode func([]byte) error) func(string) bool {
		return func(k string) bool {
			err := decode([]byte(`{"kind":` + strconv.Quote(k) + `,"model":{}}`))
			return err == nil || !strings.Contains(err.Error(), "unknown kind")
		}
	}
	for marker, table := range map[string]struct {
		got   map[string]string
		known func(string) bool
	}{
		"discharge":   {teachDischarge, func(string) bool { return true }},
		"envStep":     {teachEnv, known(func(b []byte) error { _, err := UnmarshalEnvStep(b); return err })},
		"derivedSkip": {teachSkip, known(func(b []byte) error { _, err := UnmarshalDerivedSkip(b); return err })},
	} {
		if n := len(variants[marker]); len(table.got) != n || n == 0 {
			t.Errorf("%s: %d teaching lines, want one per variant (%d: %v)", marker, len(table.got), n, variants[marker])
		}
		for k, line := range table.got {
			if strings.TrimSpace(line) == "" || !table.known(k) {
				t.Errorf("%s: %q has no teaching line or is no wire kind its decoder knows", marker, k)
			}
		}
	}
	// A browser step's items are envelopes themselves (Task 6.13 I-3).
	for _, k := range []FillKind{FillUIActions, FillUIObservations} {
		if !strings.Contains(teachFill[k], `{"kind": …, "model": …}`) {
			t.Errorf("%s's line does not say each item is an envelope: %q", k, teachFill[k])
		}
	}
	// FailNext teaches both of its modes: the sticky one for a decision and the one-shot for a transient.
	if fn := teachEnv["failNext"]; !strings.Contains(fn, "every") || !strings.Contains(fn, "Infrastructure") {
		t.Errorf("failNext's line does not teach every against the one-shot: %q", fn)
	}
}

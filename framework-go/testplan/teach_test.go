package testplan

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/teachgen"
)

// skillPath is the testing skill whose hole table gen-teach writes, from this package's directory.
var skillPath = filepath.Join("..", "..", "method-assets", "assets", "claude", "skills", "the-method-testing", "SKILL.md")

// Teaching is generated (SPEC §12.6, gate 6): every Fill, Discharge, EnvStep and DerivedSkip variant has
// exactly one teaching line, the first sentence of its Go doc comment, in teach.gen.go and in the testing
// skill's hole table. Regenerating over the tree changes neither, and the hand map gen-teach replaced is
// gone.
func TestGenTeach_RegenerationIsNoOp(t *testing.T) {
	gen, err := teachgen.Generate(".")
	if err != nil {
		t.Fatal(err)
	}
	committed, err := os.ReadFile(teachgen.GoFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gen.Go, committed) {
		t.Errorf("%s is stale: run `go run ./cmd/gen-teach` from framework-go", teachgen.GoFile)
	}
	skill, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	spliced, err := teachgen.Splice(skill, gen.Table)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(spliced, skill) {
		t.Errorf("%s's hole table is stale: run `go run ./cmd/gen-teach` from framework-go", skillPath)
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
}

// Every variant of every taught sum has its line, and none is blank.
func TestGenTeach_EveryVariantIsTaught(t *testing.T) {
	for _, k := range fillKinds {
		if strings.TrimSpace(teachFill[k]) == "" {
			t.Errorf("fill kind %s has no teaching line", k)
		}
	}
	if len(teachFill) != len(fillKinds) {
		t.Errorf("teachFill has %d lines, want one per fill kind (%d)", len(teachFill), len(fillKinds))
	}
	for name, table := range map[string]struct {
		got  map[string]string
		want []string
	}{
		"discharge": {teachDischarge, []string{"probeVia", "uiObserve", "responseIsReply", "mintBySetup", "principalFor"}},
		"env":       {teachEnv, []string{"advanceClock", "failNext"}},
		"skip":      {teachSkip, []string{"waitsOn", "noHost", "incomplete"}},
	} {
		if len(table.got) != len(table.want) {
			t.Errorf("teach %s has %d lines, want %d", name, len(table.got), len(table.want))
		}
		for _, k := range table.want {
			if strings.TrimSpace(table.got[k]) == "" {
				t.Errorf("teach %s: %s has no teaching line", name, k)
			}
		}
	}
	// FailNext teaches both of its modes: the sticky one for a decision and the one-shot for a transient.
	if fn := teachEnv["failNext"]; !strings.Contains(fn, "every") || !strings.Contains(fn, "Infrastructure") {
		t.Errorf("failNext's line does not teach every against the one-shot: %q", fn)
	}
}

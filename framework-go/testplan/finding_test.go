package testplan

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// snippetErrors typechecks body as a function inside package testplan, as one more file next to the
// package's non-test files [preflight F-11], and returns the errors the snippet file itself raises.
func snippetErrors(t *testing.T, body string) []string {
	t.Helper()
	fset := token.NewFileSet()
	var files []*ast.File
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		src, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, n, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	const snip = "snippet_under_test.go"
	f, err := parser.ParseFile(fset, snip, "package testplan\n\nfunc snippetUnderTest() {\n\t_ = "+body+"\n}\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, f)
	var errs []string
	conf := types.Config{
		Importer: importer.ForCompiler(fset, "source", nil),
		Error: func(e error) {
			if te, ok := e.(types.Error); ok && fset.Position(te.Pos).Filename == snip {
				errs = append(errs, te.Msg)
			}
		},
	}
	_, _ = conf.Check("testplan", fset, files, nil)
	return errs
}

func TestFinding_PlanRemedyRejectsContractRemedy(t *testing.T) {
	if errs := snippetErrors(t, `planFinding(OBS, "x", "h", FillHole{})`); len(errs) != 0 {
		t.Fatalf("a plan remedy must typecheck: %v", errs)
	}
	errs := snippetErrors(t, `planFinding(OBS, "x", "h", AmendContract{})`)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "does not implement PlanRemedy") {
		t.Fatalf("a contract remedy on a plan finding must not compile: %v", errs)
	}
}

func TestFinding_ConstructorRequiresARemedy(t *testing.T) {
	errs := snippetErrors(t, `planFinding(OBS, "x", "h")`)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "not enough arguments") {
		t.Fatalf("a finding with no remedy must not compile: %v", errs)
	}
}

func TestFinding_ToMethodcheck(t *testing.T) {
	f := planFinding(OBS, "OBS/no-reader", "h1", FillHole{Hole: "h1"}, PickOption{Hole: "h1", Options: []OptionID{"a"}}).
		WithMessage("nothing reads it")
	if len(f.Remedies) != 2 {
		t.Fatalf("remedies = %d, want 2", len(f.Remedies))
	}
	if _, ok := f.Owner.(ThisPlan); !ok {
		t.Fatalf("owner = %T, want ThisPlan", f.Owner)
	}
	m := f.ToMethodcheck()
	if m.RuleID != "OBS" || m.Severity != methodcheck.SeverityError || !strings.HasPrefix(m.Message, "OBS/no-reader:") {
		t.Fatalf("got %+v", m)
	}
	w := planFinding(STALE, CodeStaleExtra, "h2", FillHole{Hole: "h2"}).ToMethodcheck()
	if w.Severity != methodcheck.SeverityWarning {
		t.Fatalf("STALE-EXTRA severity = %v, want Warning", w.Severity)
	}
}

func TestFinding_OwnersFixRemedyKinds(t *testing.T) {
	c := contractFinding(OBSE, "OBS-E/no-read", ContractLocus{Contract: "C", Op: "Op"}, DetailedDesign{Component: "C"}, AmendContract{Contract: "C", Op: "Op", Change: AddReadOp{Over: "S"}})
	v := viewFinding(PREE, "PRE-E/mint", ViewLocus{UseCase: "UC", Node: "n"}, AmendView{UseCase: "UC", Node: "n", Change: DrawMint{Def: "Id"}})
	u := useCaseFinding(RUNASE, "RUNAS-E/actor", UseCaseLocus{UseCase: "UC", Node: "n"}, AmendUseCase{UseCase: "UC", Node: "n", Change: LinkActor{Actor: "A"}})
	p := platformFinding(VALUE, "VALUE/platform", HoleLocus{Hole: "h"}, PlatformGap{Capability: "witness-value"})
	if _, ok := c.Owner.(DetailedDesign); !ok {
		t.Fatalf("contract owner %T", c.Owner)
	}
	if _, ok := v.Owner.(Architecture); !ok {
		t.Fatalf("view owner %T", v.Owner)
	}
	if _, ok := u.Owner.(UseCases); !ok {
		t.Fatalf("use case owner %T", u.Owner)
	}
	if o, ok := p.Owner.(Platform); !ok || o.Capability != "witness-value" {
		t.Fatalf("platform owner %#v", p.Owner)
	}
	for _, f := range []Finding{c, v, u, p} {
		if len(f.Remedies) != 1 || f.ToMethodcheck().Location == nil {
			t.Fatalf("finding %+v", f)
		}
	}
}

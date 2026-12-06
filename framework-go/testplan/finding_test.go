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
	if errs := snippetErrors(t, `planFinding(OBS, "x", "h", "m", FillHole{})`); len(errs) != 0 {
		t.Fatalf("a plan remedy must typecheck: %v", errs)
	}
	errs := snippetErrors(t, `planFinding(OBS, "x", "h", "m", AmendContract{})`)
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
	f := planFinding(OBS, "OBS/no-reader", "h1", "nothing reads it", FillHole{Hole: "h1"}, PickOption{Hole: "h1", Options: []OptionID{"a"}})
	if len(f.Remedies()) != 2 {
		t.Fatalf("remedies = %d, want 2", len(f.Remedies()))
	}
	if _, ok := f.Owner().(ThisPlan); !ok {
		t.Fatalf("owner = %T, want ThisPlan", f.Owner())
	}
	m := f.ToMethodcheck()
	if m.Message != "OBS/no-reader: nothing reads it" || m.Location == nil || m.Location.Section != "hole h1" {
		t.Fatalf("message/location: %+v", m)
	}
	if m.RuleID != "OBS" || m.Severity != methodcheck.SeverityError || !strings.HasPrefix(m.Message, "OBS/no-reader:") {
		t.Fatalf("got %+v", m)
	}
	w := planFinding(STALE, CodeStaleExtra, "h2", "extra", FillHole{Hole: "h2"}).ToMethodcheck()
	if w.Severity != methodcheck.SeverityWarning {
		t.Fatalf("STALE/extra severity = %v, want Warning", w.Severity)
	}
}

func TestFinding_OwnersFixRemedyKinds(t *testing.T) {
	c := contractFinding(OBSE, "OBS-E/no-read", ContractLocus{Contract: "C", Op: "Op"}, DetailedDesign{Component: "C"}, "no read", AmendContract{Contract: "C", Op: "Op", Change: AddReadOp{Over: "S"}})
	v := viewFinding(PREE, "PRE-E/mint", ViewLocus{UseCase: "UC", Node: "n"}, "no mint", AmendView{UseCase: "UC", Node: "n", Change: DrawWriter{Into: "c", Over: "s"}})
	u := useCaseFinding(RUNASE, "RUNAS-E/actor", UseCaseLocus{UseCase: "UC", Node: "n"}, "no actor", AmendUseCase{UseCase: "UC", Node: "n", Change: LinkActor{Actor: "A"}})
	p := platformFinding(VALUE, "VALUE/platform", HoleLocus{Hole: "h"}, "gap", PlatformGap{Capability: "witness-value"})
	if _, ok := c.Owner().(DetailedDesign); !ok {
		t.Fatalf("contract owner %T", c.Owner())
	}
	if _, ok := v.Owner().(Architecture); !ok {
		t.Fatalf("view owner %T", v.Owner())
	}
	if _, ok := u.Owner().(UseCases); !ok {
		t.Fatalf("use case owner %T", u.Owner())
	}
	if o, ok := p.Owner().(Platform); !ok || o.Capability != "witness-value" {
		t.Fatalf("platform owner %#v", p.Owner())
	}
	want := map[string]Finding{
		"contract C op Op": c, "view UC node n": v, "use case UC node n": u, "hole h": p,
	}
	for section, f := range want {
		if len(f.Remedies()) != 1 || f.ToMethodcheck().Location == nil || f.ToMethodcheck().Location.Section != section {
			t.Fatalf("finding %+v, want section %q", f, section)
		}
	}
}

// TestFinding_EmitFindingIsThePlatforms: a phase-7 finding is VALUE/emit at its hole, an Error, owned by
// the platform's testgen-emit capability with exactly that gap as its remedy.
func TestFinding_EmitFindingIsThePlatforms(t *testing.T) {
	f := EmitFinding("s1/s1/expect", "cannot emit")
	if f.Family != VALUE || f.Code != "VALUE/emit" {
		t.Fatalf("family/code %s/%s, want VALUE/VALUE/emit", f.Family, f.Code)
	}
	if f.Owner() != (Platform{Capability: "testgen-emit"}) {
		t.Fatalf("owner %#v", f.Owner())
	}
	if rs := f.Remedies(); len(rs) != 1 || rs[0] != (PlatformGap{Capability: "testgen-emit"}) {
		t.Fatalf("remedies %#v", rs)
	}
	m := f.ToMethodcheck()
	if f.At() != (HoleLocus{Hole: "s1/s1/expect"}) || m.Severity != methodcheck.SeverityError || m.Message != "VALUE/emit: cannot emit" {
		t.Fatalf("finding %+v renders %+v", f, m)
	}
}

func TestFinding_RemediesIsACopy(t *testing.T) {
	f := planFinding(OBS, "x", "h", "m", FillHole{Hole: "h"})
	f.Remedies()[0] = PickOption{}
	if _, ok := f.Remedies()[0].(FillHole); !ok {
		t.Fatal("mutating the returned slice changed the finding")
	}
}

// TestFinding_LiteralCannotSetOwnerOrRemedies typechecks from OUTSIDE the package: the unexported fields
// make the constructors the only way to build a finding with an owner and remedies.
func TestFinding_LiteralCannotSetOwnerOrRemedies(t *testing.T) {
	for _, field := range []string{"owner: testplan.ThisPlan{}", "remedies: nil", "at: nil", "message: \"m\""} {
		errs := externalErrors(t, "testplan.Finding{"+field+"}")
		if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "unexported field") {
			t.Errorf("%s: a struct literal must not compile: %v", field, errs)
		}
	}
}

// externalErrors typechecks body as an expression in a package outside testplan that imports it.
func externalErrors(t *testing.T, body string) []string {
	t.Helper()
	fset := token.NewFileSet()
	const snip = "external_snippet.go"
	f, err := parser.ParseFile(fset, snip, "package outside\n\nimport \"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan\"\n\nvar _ = "+body+"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	var errs []string
	conf := types.Config{
		Importer: importer.ForCompiler(fset, "source", nil),
		Error:    func(e error) { errs = append(errs, e.Error()) },
	}
	_, _ = conf.Check("outside", fset, []*ast.File{f}, nil)
	return errs
}

package testgen

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// tier1.go is phase 7 of testplan.Check (SPEC §5.8, §8; FPC W7 Tier 1): a fill the earlier phases admit
// is lowered (Lower), emitted by every emitter its surface takes (Go, REST, MCP, Playwright) and the Go
// it emits is typechecked in memory with go/types, so a plan the generator cannot emit is refused at
// record and integration never meets one. Check refuses everything that is the plan's fault before
// phase 7, so whatever fails here is the platform's (testplan.EmitFinding: Platform{testgen-emit}).
//
// Playwright's TypeScript is admitted when it emits: nothing here runs node or tsc.

// tier1Module is the module path the emitted Go is spelled under. Every import of it is opaque to the
// typecheck (the app's packages are not built yet), so any path does.
const tier1Module = "tier1.invalid/app"

// The stages of Tier 1, named in its findings.
const (
	stageLower     = "lower"
	stageEmit      = "emit"
	stageTypecheck = "typecheck"
)

// Tier1 is phase 7 over the document projectJSON: the hook testplan.CheckOptions.Tier1 (and
// validate.Options.Tier1) takes, bound to the document whose forms Check derives. The design the
// emitters read beside the form (every contract, the Manager routes, the UI designs, the deployment's
// local arms) is read from projectJSON once, on the first call. A document the emitters cannot read is
// a finding on every plan judged against it.
func Tier1(projectJSON []byte) func(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding {
	env := sync.OnceValues(func() (tier1Env, error) { return newTier1Env(projectJSON) })
	return func(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding {
		e, err := env()
		if err != nil {
			return []testplan.Finding{testplan.EmitFinding(testplan.RecordHole,
				fmt.Sprintf("Tier 1 cannot read the design the emitters of %s's plan need: %v", f.Contract, err))}
		}
		return e.check(f, r)
	}
}

// tier1Env is what the emitters read from the document beside a plan's form.
type tier1Env struct {
	p      methodcheck.Project
	all    []scenario.Scenario
	routes map[string]restRoute
	web    webEnv
	// plans is every recorded contract plan that decodes as a fill, by key: what the acceptance plan's
	// PlanLiterals inline from.
	plans map[string]testplan.TestPlanRecord
}

func newTier1Env(projectJSON []byte) (tier1Env, error) {
	design, err := WithoutTestPlans(projectJSON)
	if err != nil {
		return tier1Env{}, err
	}
	p, _, err := methodcheck.DecodeProject(design)
	if err != nil {
		return tier1Env{}, err
	}
	all, err := methodcheck.DeriveScenarios(p)
	if err != nil {
		return tier1Env{}, err
	}
	routes, err := managerRoutes(projectJSON)
	if err != nil {
		return tier1Env{}, err
	}
	web, err := newWebEnv(projectJSON, p.ServiceContracts, routes)
	if err != nil {
		return tier1Env{}, err
	}
	return tier1Env{p: p, all: all, routes: routes, web: web, plans: fillsOf(projectJSON)}, nil
}

// fillsOf is every recorded contract plan of projectJSON that decodes as a fill, by key. A plan that does
// not is Check's to refuse at its own record, never this plan's: it is left out.
func fillsOf(projectJSON []byte) map[string]testplan.TestPlanRecord {
	var doc struct {
		PhaseArtifacts *struct {
			TestPlan map[string]json.RawMessage `json:"testPlan"`
		} `json:"phaseArtifacts"`
	}
	out := map[string]testplan.TestPlanRecord{}
	if json.Unmarshal(projectJSON, &doc) != nil || doc.PhaseArtifacts == nil {
		return out
	}
	for key, raw := range doc.PhaseArtifacts.TestPlan {
		if rec, err := testplan.DecodePlan(raw); err == nil {
			out[key] = rec
		}
	}
	return out
}

// check runs the plan through every stage. When the whole plan fails, each scenario is run alone so the
// findings name the scenarios that fail; a failure no scenario shows alone is the plan's as a whole.
func (e tier1Env) check(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding {
	stage, err := e.run(f, r)
	if err == nil {
		return nil
	}
	var fs []testplan.Finding
	for _, sf := range f.Scenarios {
		one := f
		one.Scenarios = []testplan.ScenarioForm{sf}
		if st, err := e.run(one, r); err != nil {
			fs = append(fs, testplan.EmitFinding(testplan.RecordHole,
				fmt.Sprintf("Tier 1 (%s) cannot generate scenario %s of %s: %s", st, sf.ID, f.Contract, firstLine(err))))
		}
	}
	if len(fs) == 0 {
		fs = append(fs, testplan.EmitFinding(testplan.RecordHole,
			fmt.Sprintf("Tier 1 (%s) cannot generate the plan of %s, though each scenario generates alone: %s", stage, f.Contract, firstLine(err))))
	}
	return fs
}

// firstLine is an error's message up to its first line break: an emitter that cannot format its own
// output appends the whole source to its error.
func firstLine(err error) string {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	return msg
}

// run lowers, emits and typechecks f's fill r, and returns the stage that failed.
func (e tier1Env) run(f testplan.PlanForm, r testplan.TestPlanRecord) (string, error) {
	lp, err := Lower(f, r)
	if err == nil && f.Contract == acceptanceKey {
		lp, err = ResolvePlanLiterals(lp, e.plans)
	}
	if err != nil {
		return stageLower, err
	}
	out, err := e.emit(f.Contract, lp)
	if err != nil {
		return stageEmit, err
	}
	if err := typecheckGo(out.Generated); err != nil {
		return stageTypecheck, err
	}
	return "", nil
}

// emit runs the emitters of contract key's surface over its lowered plan: Playwright for a web client,
// the MCP or REST dialect for a machine client, the direct-call Go test for every layer contract, and the
// acceptance emitters for the acceptance plan.
func (e tier1Env) emit(key string, lp LoweredPlan) (Output, error) {
	out := Output{Generated: map[string][]byte{}}
	if key == acceptanceKey {
		cfg := Config{ModulePath: tier1Module, UITestsDir: defaultUITestsDir}
		return out, emitAcceptanceLowered(&out, cfg, e.web, e.routes, e.p, e.all, lp)
	}
	sc, ok := e.p.ServiceContracts[key]
	if !ok {
		return out, fmt.Errorf("testgen: test plan key %q is not a serviceContracts key", key)
	}
	plan, err := boundPlan(e.p, e.all, key, sc, lp)
	if err != nil {
		return out, err
	}
	cfg := Config{ModulePath: tier1Module, UITestsDir: defaultUITestsDir}
	pkg, err := routePlan(&out, cfg, e.web, plan)
	if err != nil || pkg == "" {
		return out, err
	}
	return out, emitPackage(&out, cfg, pkg, []componentPlan{plan}, e.routes, e.p.ServiceContracts)
}

// ---- the in-memory typecheck ----

// typecheckGo typechecks the emitted Go files, one package per directory and package clause, with
// go/types. Every import is opaque: the app's packages, scenariocompose and the platform are not built
// here, so an error inside a selector on an imported package, or in a composite literal of such a type
// with elided element types, is not this check's to report. Everything else in the emitted source is:
// a name the emission uses and never declares, a duplicate declaration, a mistyped local, a variable
// declared and not used. A file that does not parse is reported as such. Every finding is on the
// error's one line.
func typecheckGo(generated map[string][]byte) error {
	fset := token.NewFileSet()
	groups := map[string][]*ast.File{} // dir + package clause → files
	var errs []error
	for _, p := range sortedKeys(generated) {
		if !strings.HasSuffix(p, ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, generated[p], parser.SkipObjectResolution)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		nameOpaqueImports(f)
		k := path.Dir(p) + " " + f.Name.Name
		groups[k] = append(groups[k], f)
	}
	for _, k := range sortedKeys(groups) {
		errs = append(errs, typecheckPackage(fset, k, groups[k])...)
	}
	if len(errs) == 0 {
		return nil
	}
	msgs := make([]string, len(errs))
	for i, err := range errs {
		msgs[i] = err.Error()
	}
	return errors.New(strings.Join(msgs, "; "))
}

// typecheckPackage checks files as one package and returns the errors that are the emission's.
func typecheckPackage(fset *token.FileSet, importPath string, files []*ast.File) []error {
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	var terrs []types.Error
	conf := types.Config{
		Importer: opaqueImporter{},
		Error: func(err error) {
			if te, ok := err.(types.Error); ok {
				terrs = append(terrs, te)
			}
		},
	}
	_, _ = conf.Check(importPath, fset, files, info) // every error reaches conf.Error
	byFile := map[*token.File]*ast.File{}
	for _, f := range files {
		byFile[fset.File(f.Pos())] = f
	}
	var errs []error
	for _, te := range terrs {
		if f := byFile[fset.File(te.Pos)]; f != nil && !opaqueExplains(f, info, te) {
			errs = append(errs, te)
		}
	}
	return errs
}

// opaqueImporter gives every import an empty, complete package: nothing outside the emitted files is
// visible to the check.
type opaqueImporter struct{}

func (opaqueImporter) Import(p string) (*types.Package, error) {
	pkg := types.NewPackage(p, path.Base(p))
	pkg.MarkComplete()
	return pkg, nil
}

// nameOpaqueImports names every unaliased import by the word of its path the file selects from: the
// importer never reads a package, so it cannot know the name the package declares (a /v2 path, a
// hyphenated directory), and a wrong guess would leave the package unused and its every use undefined.
func nameOpaqueImports(f *ast.File) {
	used := selectedNames(f)
	for _, spec := range f.Imports {
		if spec.Name == nil {
			if name, ok := usedWordOf(strings.Trim(spec.Path.Value, "`\""), used); ok {
				spec.Name = &ast.Ident{NamePos: spec.Path.Pos(), Name: name}
			}
		}
	}
}

// selectedNames is every identifier some selector expression of f selects from.
func selectedNames(f *ast.File) map[string]bool {
	used := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	return used
}

// usedWordOf is the last word of import path p (split at "/", "-" and ".") that is an identifier the
// file selects from.
func usedWordOf(p string, used map[string]bool) (string, bool) {
	words := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '-' || r == '.' })
	slices.Reverse(words)
	for _, w := range words {
		if used[w] && token.IsIdentifier(w) {
			return w, true
		}
	}
	return "", false
}

// opaqueExplains reports whether te is not the emission's to answer for: an import the file never
// selects from (the importer cannot know a package's declared name), or an error inside a selector whose
// operand is an imported package. Anything typed by an opaque package is invalid, and go/types reports
// no error that follows from an invalid operand, so an elided composite literal of such a type needs no
// case of its own.
func opaqueExplains(f *ast.File, info *types.Info, te types.Error) bool {
	if te.Soft && strings.Contains(te.Msg, "imported and not used") {
		return true
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if found || n == nil || te.Pos < n.Pos() || te.Pos >= n.End() {
			return false
		}
		if sel, ok := n.(*ast.SelectorExpr); ok {
			found = importedSelector(info, sel)
		}
		return !found
	})
	return found
}

// importedSelector reports whether sel selects from an imported package.
func importedSelector(info *types.Info, sel *ast.SelectorExpr) bool {
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	_, ok = info.Uses[id].(*types.PkgName)
	return ok
}

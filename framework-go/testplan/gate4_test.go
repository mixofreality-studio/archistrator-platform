package testplan

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/packages"
)

// ---- the source the gate reads ----

// gate4Packages is the code gate 4 judges, by module directory (relative to this package) and pattern:
// testplan, methodcheck and scenario in this module, and testgen in the app generator's (a sibling
// directory of the repository, resolved by whatever GOWORK the test runs under).
var gate4Packages = []struct{ dir, pattern string }{
	{"..", "./testplan/..."},
	{"..", "./methodcheck"},
	{"..", "./scenario"},
	{"../../framework-go-app-generator", "./testgen"},
}

// srcFunc is one function or method declared in the judged code.
type srcFunc struct {
	key  string // pkg.Func or pkg.Recv.Method
	decl *ast.FuncDecl
	info *types.Info
}

var (
	gate4Once  sync.Once
	gate4Funcs map[string]srcFunc
	gate4Err   error
)

// gate4Source loads and type-checks the judged code once.
func gate4Source(t *testing.T) map[string]srcFunc {
	t.Helper()
	gate4Once.Do(func() {
		gate4Funcs = map[string]srcFunc{}
		for _, g := range gate4Packages {
			cfg := &packages.Config{Dir: g.dir, Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo}
			pkgs, err := packages.Load(cfg, g.pattern)
			if err != nil {
				gate4Err = fmt.Errorf("loading %s in %s: %w", g.pattern, g.dir, err)
				return
			}
			for _, p := range pkgs {
				if len(p.Errors) > 0 {
					gate4Err = fmt.Errorf("loading %s: %v", p.PkgPath, p.Errors)
					return
				}
				for _, f := range p.Syntax {
					if strings.HasSuffix(p.Fset.Position(f.Pos()).Filename, "_test.go") {
						continue
					}
					for _, d := range f.Decls {
						fd, ok := d.(*ast.FuncDecl)
						if !ok || fd.Body == nil {
							continue
						}
						obj, _ := p.TypesInfo.Defs[fd.Name].(*types.Func)
						if obj == nil {
							continue
						}
						gate4Funcs[funcKey(obj)] = srcFunc{key: funcKey(obj), decl: fd, info: p.TypesInfo}
					}
				}
			}
		}
	})
	if gate4Err != nil {
		t.Fatal(gate4Err)
	}
	return gate4Funcs
}

// funcKey is pkg.Func, or pkg.Recv.Method for a method (its receiver's named type, pointer or not).
func funcKey(f *types.Func) string {
	pkg := ""
	if f.Pkg() != nil {
		pkg = f.Pkg().Name()
	}
	sig, _ := f.Type().(*types.Signature)
	if sig != nil && sig.Recv() != nil {
		if n := namedOf(sig.Recv().Type()); n != nil {
			return pkg + "." + n.Obj().Name() + "." + f.Name()
		}
	}
	return pkg + "." + f.Name()
}

func namedOf(t types.Type) *types.Named {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, _ := types.Unalias(t).(*types.Named)
	return n
}

// uses is every function a function's body refers to (a call, or a function value passed on), by key.
func (f srcFunc) uses() map[string]bool {
	out := map[string]bool{}
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		if fn, ok := f.info.Uses[id].(*types.Func); ok {
			out[funcKey(fn.Origin())] = true
		}
		return true
	})
	return out
}

// reaches is every function reachable from the entries through the judged code's references.
func reaches(src map[string]srcFunc, entries ...string) map[string]bool {
	seen := map[string]bool{}
	stack := slices.Clone(entries)
	for len(stack) > 0 {
		k := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[k] {
			continue
		}
		seen[k] = true
		if f, ok := src[k]; ok {
			for u := range f.uses() {
				if !seen[u] {
					stack = append(stack, u)
				}
			}
		}
	}
	return seen
}

// fieldReads is the fields of named type pkgPath.typeName a function's body reads (an assignment to one
// is a write, not a read).
func (f srcFunc) fieldReads(pkgSuffix, typeName string, fields ...string) []string {
	written := map[*ast.SelectorExpr]bool{}
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		if as, ok := n.(*ast.AssignStmt); ok {
			for _, l := range as.Lhs {
				if sel, ok := l.(*ast.SelectorExpr); ok {
					written[sel] = true
				}
			}
		}
		return true
	})
	var out []string
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || written[sel] {
			return true
		}
		s := f.info.Selections[sel]
		if s == nil || s.Kind() != types.FieldVal || !slices.Contains(fields, sel.Sel.Name) {
			return true
		}
		if n := namedOf(s.Recv()); n != nil && n.Obj().Name() == typeName && n.Obj().Pkg() != nil && strings.HasSuffix(n.Obj().Pkg().Path(), pkgSuffix) {
			out = append(out, typeName+"."+sel.Sel.Name)
		}
		return true
	})
	return out
}

// callsWithField: the body calls fn with an argument that reads field of named type typeName.
func (f srcFunc) callsWithField(fn, pkgSuffix, typeName, field string) bool {
	found := false
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || found {
			return !found
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok {
			return true
		}
		if o, ok := f.info.Uses[id].(*types.Func); !ok || funcKey(o) != fn {
			return true
		}
		for _, arg := range call.Args {
			sel, ok := arg.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != field {
				continue
			}
			if s := f.info.Selections[sel]; s != nil {
				if n := namedOf(s.Recv()); n != nil && n.Obj().Name() == typeName && n.Obj().Pkg() != nil && strings.HasSuffix(n.Obj().Pkg().Path(), pkgSuffix) {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// jsonComparator: the function answers a bool of two or more values of type any and type-switches one of
// them over a decoded JSON object (map[string]any): a structural comparison of two JSON values.
func (f srcFunc) jsonComparator() bool {
	res := f.decl.Type.Results
	if res == nil || len(res.List) != 1 || !types.Identical(f.info.TypeOf(res.List[0].Type), types.Typ[types.Bool]) {
		return false
	}
	anys := 0
	for _, fld := range f.decl.Type.Params.List {
		if t := f.info.TypeOf(fld.Type); t != nil && types.Identical(t, types.Universe.Lookup("any").Type()) {
			anys += max(len(fld.Names), 1)
		}
	}
	if anys < 2 {
		return false
	}
	found := false
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		cc, ok := n.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, e := range cc.List {
			if m, ok := f.info.TypeOf(e).(*types.Map); ok && types.Identical(m.Key(), types.Typ[types.String]) {
				found = true
			}
		}
		return true
	})
	return found
}

// ---- gate 4, part 1: twins share their predicate ----

// predicateImpl is each shared predicate's implementation: the function the families reach (an exported
// predicate over a methodcheck.Project delegates to its internal one over the design, which the test
// asserts, so the map cannot drift).
var predicateImpl = map[string]string{
	PredicateDischarges:   "testplan.discharges",
	PredicateMints:        "testplan.mintedBy",
	PredicatePrincipalKey: "testplan.PrincipalKey",
	PredicateReturnsKill:  "testplan.returnsKill",
}

// familyEntries is where each family with a twin is decided: the plan family's form constructor or Check
// phase, the design twin's Unsatisfiable judgement.
var familyEntries = map[Family][]string{
	OBS:    {"testplan.formBuilder.effectHole"},    // the probe options the effect hole offers (option constructor)
	OBSE:   {"testplan.unsat.obligationFindings"},  // an ObserveEffect with no usable probe
	PRE:    {"testplan.formBuilder.preHole"},       // the mint options a Precondition hole offers
	PREE:   {"testplan.unsat.preFinding"},          // a Precondition with no satisfiable mint option
	RUNAS:  {"testplan.formBuilder.stepPrincipal"}, // the principal a step runs as
	RUNASE: {"testplan.runAsFindings"},             // an actor-originated stimulus with no actor
	DISC:   {"testplan.checker.disc"},              // Kill and Separate over the fill
	DISCE:  {"testplan.unsat.killFindings"},        // an op admitting no kill
}

func TestGate4_TwinsSharePredicate(t *testing.T) {
	src := gate4Source(t)
	if !reaches(src, "testplan.Discharges")[predicateImpl[PredicateDischarges]] ||
		!reaches(src, "testplan.Mints")[predicateImpl[PredicateMints]] {
		t.Fatal("an exported shared predicate no longer delegates to its implementation (predicateImpl)")
	}
	for _, s := range Registry {
		if s.Tier != DesignExists {
			continue
		}
		p, ok := Spec(s.Partner)
		switch {
		case s.Partner == "" || !ok:
			t.Errorf("%s: names no plan partner in the Registry (Partner %q)", s.ID, s.Partner)
			continue
		case p.Tier != PlanForAll:
			t.Errorf("%s: its partner %s is not a PlanForAll family", s.ID, p.ID)
		case p.Partner != s.ID:
			t.Errorf("%s: its partner %s names %q as its twin", s.ID, p.ID, p.Partner)
		case s.SharedPredicate == "" || s.SharedPredicate != p.SharedPredicate:
			t.Errorf("%s and %s: shared predicates %q and %q, want one, the same", s.ID, p.ID, s.SharedPredicate, p.SharedPredicate)
		}
		impl, known := predicateImpl[s.SharedPredicate]
		if !known {
			t.Errorf("%s: shared predicate %q has no implementation in predicateImpl", s.ID, s.SharedPredicate)
			continue
		}
		for _, fam := range []Family{s.ID, p.ID} {
			entries := familyEntries[fam]
			if len(entries) == 0 {
				t.Errorf("%s: no entry function (familyEntries)", fam)
			}
			for _, e := range entries {
				if _, ok := src[e]; !ok {
					t.Errorf("%s: entry %s is no function of the judged code", fam, e)
				} else if !reaches(src, e)[impl] {
					t.Errorf("%s: entry %s never calls %s (%s), the predicate it shares with its twin", fam, e, s.SharedPredicate, impl)
				}
			}
		}
	}
	for _, s := range Registry {
		if s.Tier == PlanForAll && s.Partner != "" {
			if p, ok := Spec(s.Partner); !ok || p.Tier != DesignExists || p.Partner != s.ID {
				t.Errorf("%s: partner %q is not its DesignExists twin", s.ID, s.Partner)
			}
		}
	}
}

// ---- gate 4, part 2: one predicate per concept ----

// concept is one thing exactly one function decides. A function decides it when its body does what
// only the decider may (body), or its name says it does (name) and it neither is a decider nor consults
// one (products: the deciders and the types they answer with).
type concept struct {
	name     string
	deciders []string
	body     func(f srcFunc) string // non-empty: why the body decides
	nameRe   *regexp.Regexp
	products []string // what a name-matched consumer refers to (deciders are implied)
	scope    []string // the packages judged ("" or empty: every judged package)
}

func callsAny(f srcFunc, keys ...string) string {
	u := f.uses()
	for _, k := range keys {
		if u[k] {
			return "calls " + k
		}
	}
	return ""
}

func callsAll(f srcFunc, groups ...[]string) string {
	var why []string
	for _, g := range groups {
		w := callsAny(f, g...)
		if w == "" {
			return ""
		}
		why = append(why, w)
	}
	return strings.Join(why, " and ")
}

// concepts is what gate 4 holds to one function each (SPEC §5.2, §5.11; the predicates S6 shares).
var concepts = []concept{
	{
		name:     "access (a contracted op's readOnly / blocking flags)",
		deciders: []string{"testplan.declaredAccess"},
		body: func(f srcFunc) string {
			if r := f.fieldReads("/methodcheck", "ContractOperation", "ReadOnly", "Blocking"); len(r) > 0 {
				return "reads " + strings.Join(r, ", ")
			}
			if r := f.fieldReads("/framework-go-projectmodel", "Operation", "ReadOnly", "Blocking"); len(r) > 0 {
				return "reads projectmodel." + strings.Join(r, ", ")
			}
			return ""
		},
	},
	{
		name:     "access (a drawn op's classification by name and layer)",
		deciders: []string{"testplan.accessOf", "testplan.operationReadOnly", "testplan.pollingOperation"},
		body:     func(f srcFunc) string { return callsAny(f, "testplan.operationReadOnly", "testplan.pollingOperation") },
		nameRe:   regexp.MustCompile(`(?i)readonly|polling`),
	},
	{
		name:     "minting (the Defs an op hands out)",
		deciders: []string{"testplan.mintedBy"},
		body: func(f srcFunc) string {
			if f.callsWithField("testplan.defsReached", "/methodcheck", "ContractOperation", "Result") &&
				f.callsWithField("testplan.defsReached", "/methodcheck", "ContractParam", "Schema") {
				return "weighs the Defs an op's result reaches against its parameters'"
			}
			return ""
		},
	},
	{
		name:     "zero (what an op's null answers)",
		deciders: []string{"testplan.ZeroResult", "testplan.zeroResult", "testplan.zeroObject", "testplan.zeroSatisfies", "testplan.zeroSatisfiesObject", "testplan.zeroSatisfiesArray"},
		nameRe:   regexp.MustCompile(`(?i)zero`),
	},
	{
		name:     "decidable non-zero (k2: a value the null does not satisfy)",
		deciders: []string{"testplan.returnsKill"},
		body: func(f srcFunc) string {
			return callsAll(f, []string{"testplan.ZeroResult", "testplan.zeroResult"}, []string{"testplan.Satisfies", "testplan.zeroSatisfies"})
		},
	},
	{
		name:     "subset (an outcome satisfies an expectation)",
		deciders: []string{"testplan.Satisfies", "testplan.zeroSatisfies", "testplan.zeroSatisfiesObject", "testplan.zeroSatisfiesArray"},
		nameRe:   regexp.MustCompile(`(?i)subset|satisfies`),
	},
	{
		name:     "JSON comparison (subset, or conflict)",
		deciders: []string{"testplan.zeroSatisfies", "testplan.jsonConflict"},
		body: func(f srcFunc) string {
			if f.jsonComparator() {
				return "compares two decoded JSON values structurally"
			}
			return ""
		},
	},
	{
		name: "conflict (no one outcome satisfies both assertions)",
		deciders: []string{"testplan.fillsConflict", "testplan.valuesConflict", "testplan.jsonConflict", "testplan.objectsConflict",
			"testplan.arraysConflict", "testplan.codesConflict", "testplan.observationsConflict", "testplan.absentConflict",
			"testplan.repliesConflict", "testplan.assertionsConflict"},
		nameRe: regexp.MustCompile(`(?i)conflict`),
	},
	{
		name:     "incomplete (a scenario with unanswered holes never runs)",
		deciders: []string{"testplan.IncompleteScenarios", "testplan.incompleteHoles"},
		nameRe:   regexp.MustCompile(`(?i)incomplete`),
		products: []string{"testplan.Incomplete"},
	},
	{
		name:     "principal (the actors behind a stimulus)",
		deciders: []string{"testplan.PrincipalKey", "testplan.originators"},
		body: func(f srcFunc) string {
			if r := f.fieldReads("/scenario", "InputEv", "Actor", "ViaActors"); len(r) > 0 {
				return "reads " + strings.Join(r, ", ")
			}
			return ""
		},
		scope: []string{"testplan", "testgen", "migrate"},
	},
	{
		name:     "later outcome (a reply told at another surface)",
		deciders: []string{"scenario.IsLaterOutcome"},
		nameRe:   regexp.MustCompile(`(?i)lateroutcome`),
	},
	{
		name:     "path writes (an effect is owed per path)",
		deciders: []string{"testplan.subject.pathWrites", "testplan.managerChains.segmentWrites", "testplan.managerChains.actorSegmentWrites", "testplan.acceptance.stepWrites"},
		body: func(f srcFunc) string {
			return callsAny(f, "testplan.managerChains.segmentWrites", "testplan.managerChains.actorSegmentWrites")
		},
		nameRe: regexp.MustCompile(`(?i)(path|segment)writes`),
	},
	{
		name:     "Separate binding (a step affects a decision)",
		deciders: []string{"testplan.subject.affects"},
		nameRe:   regexp.MustCompile(`(?i)affects`),
	},
	{
		name:     "k4 own state (an observation of the gesture's own control)",
		deciders: []string{"testplan.ownState"},
		body: func(f srcFunc) string {
			return callsAll(f, []string{"methodcheck.ObservableTarget"}, []string{"methodcheck.ActionTarget"})
		},
		scope: []string{"testplan", "testgen", "migrate"},
	},
	{
		name:     "k4 kill gesture (the gesture and observation that kill a browser step)",
		deciders: []string{"testplan.killGesture"},
		nameRe:   regexp.MustCompile(`(?i)killgesture`),
	},
	{
		name:     "error codes (one error-model resolver: projectmodel.ErrorModel.Codes)",
		deciders: []string{"methodcheck.ErrorCodes"},
		nameRe:   regexp.MustCompile(`(?i)errorcodes|codesof`),
		products: []string{"projectmodel.ErrorModel.Codes"},
	},
	{
		name:     "discharges (what can discharge an obligation)",
		deciders: []string{"testplan.Discharges", "testplan.discharges", "testplan.observeEffectDischarges", "testplan.observeReplyDischarges", "testplan.preconditionDischarges"},
		nameRe:   regexp.MustCompile(`(?i)discharges$`),
	},
}

// pkgOf is the package name of a function key.
func pkgOf(key string) string { return strings.SplitN(key, ".", 2)[0] }

// funcName is the function's own name (the last segment of its key).
func funcName(key string) string { return key[strings.LastIndex(key, ".")+1:] }

// referencesAny: the body refers to one of keys, a function or a type (pkg.Name).
func referencesAny(f srcFunc, keys []string) bool {
	found := false
	ast.Inspect(f.decl.Body, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || found {
			return !found
		}
		switch o := f.info.Uses[id].(type) {
		case *types.Func:
			found = slices.Contains(keys, funcKey(o.Origin()))
		case *types.TypeName:
			if o.Pkg() != nil {
				found = slices.Contains(keys, o.Pkg().Name()+"."+o.Name())
			}
		}
		return !found
	})
	return found
}

// deciderViolations is every function that decides concept c but is none of its deciders.
func deciderViolations(src map[string]srcFunc, c concept) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(src)) {
		f := src[k]
		if slices.Contains(c.deciders, k) || (len(c.scope) > 0 && !slices.Contains(c.scope, pkgOf(k))) {
			continue
		}
		if c.body != nil {
			if why := c.body(f); why != "" {
				out = append(out, fmt.Sprintf("%s %s", k, why))
				continue
			}
		}
		if c.nameRe != nil && c.nameRe.MatchString(funcName(k)) && !referencesAny(f, append(slices.Clone(c.deciders), c.products...)) {
			out = append(out, fmt.Sprintf("%s is named for it and consults none of %s", k, strings.Join(c.deciders, ", ")))
		}
	}
	return out
}

func TestGate4_OnePredicatePerConcept(t *testing.T) {
	src := gate4Source(t)
	for _, c := range concepts {
		for _, d := range c.deciders {
			if _, ok := src[d]; !ok {
				t.Errorf("%s: decider %s is no function of the judged code (a stale entry)", c.name, d)
			}
		}
		for _, v := range deciderViolations(src, c) {
			t.Errorf("%s: a second decider: %s; delete it and call %s", c.name, v, strings.Join(c.deciders, " / "))
		}
	}
}

// TestGate4_DetectsASecondDecider: the heuristics fire on the shapes a second decider takes, so a clean
// run of TestGate4_OnePredicatePerConcept means something.
func TestGate4_DetectsASecondDecider(t *testing.T) {
	src := gate4Source(t)
	for name, c := range map[string]struct {
		concept string
		fn      string
	}{
		"a ReadOnly read":      {"access (a contracted op's readOnly / blocking flags)", "testplan.declaredAccess"},
		"a structural compare": {"JSON comparison (subset, or conflict)", "testplan.jsonConflict"},
		"a zero by name":       {"zero (what an op's null answers)", "testplan.zeroResult"},
		"an actor read":        {"principal (the actors behind a stimulus)", "testplan.PrincipalKey"},
		"a mint walk":          {"minting (the Defs an op hands out)", "testplan.mintedBy"},
		"a segment walk":       {"path writes (an effect is owed per path)", "testplan.subject.pathWrites"},
		"an own-state compare": {"k4 own state (an observation of the gesture's own control)", "testplan.ownState"},
	} {
		i := slices.IndexFunc(concepts, func(x concept) bool { return x.name == c.concept })
		if i < 0 {
			t.Fatalf("%s: no concept %q", name, c.concept)
		}
		demoted := concepts[i]
		demoted.deciders, demoted.products = nil, nil
		if !slices.ContainsFunc(deciderViolations(src, demoted), func(v string) bool { return strings.HasPrefix(v, c.fn+" ") }) {
			t.Errorf("%s: %s, with no decider declared, is not reported", name, c.fn)
		}
	}
}

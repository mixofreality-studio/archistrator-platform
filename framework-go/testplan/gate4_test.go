package testplan

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"path/filepath"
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

// srcFunc is one function or method declared in the judged code, or a package-level var initializer
// judged as a pseudo-function (var zeroFn = ZeroResult refers to a decider as surely as a call does).
type srcFunc struct {
	key  string        // pkg.Func, pkg.Recv.Method, or pkg.Var for a var initializer
	body ast.Node      // the function body, or the var's initializer expressions
	typ  *ast.FuncType // nil for a var initializer
	info *types.Info
}

// declsOf is every function and package-level var initializer of a file, by key.
func declsOf(f *ast.File, info *types.Info) map[string]srcFunc {
	out := map[string]srcFunc{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if obj, ok := info.Defs[d.Name].(*types.Func); ok && d.Body != nil {
				out[funcKey(obj)] = srcFunc{key: funcKey(obj), body: d.Body, typ: d.Type, info: info}
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				vs, ok := s.(*ast.ValueSpec)
				if !ok || d.Tok.String() != "var" || len(vs.Values) == 0 {
					continue
				}
				for _, name := range vs.Names {
					if obj, ok := info.Defs[name].(*types.Var); ok && obj.Pkg() != nil {
						k := obj.Pkg().Name() + "." + name.Name
						out[k] = srcFunc{key: k, body: &ast.CompositeLit{Elts: vs.Values}, info: info}
					}
				}
			}
		}
	}
	return out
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
					maps.Copy(gate4Funcs, declsOf(f, p.TypesInfo))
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
	ast.Inspect(f.body, func(n ast.Node) bool {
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
	ast.Inspect(f.body, func(n ast.Node) bool {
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
	ast.Inspect(f.body, func(n ast.Node) bool {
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

// jsonValueParam: t is a JSON value as Go carries one, decoded (any) or encoded (json.RawMessage, []byte).
func jsonValueParam(t types.Type) bool {
	if t == nil {
		return false
	}
	if types.Identical(t, types.Universe.Lookup("any").Type()) {
		return true
	}
	if n := namedOf(t); n != nil && n.Obj().Name() == "RawMessage" && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "encoding/json" {
		return true
	}
	s, ok := t.(*types.Slice)
	return ok && types.Identical(s.Elem(), types.Typ[types.Byte])
}

// decodedJSONShape: t is a decoded JSON object or array (map[string]any, []any).
func decodedJSONShape(t types.Type) bool {
	anyT := types.Universe.Lookup("any").Type()
	switch x := t.(type) {
	case *types.Map:
		return types.Identical(x.Key(), types.Typ[types.String]) && types.Identical(x.Elem(), anyT)
	case *types.Slice:
		return types.Identical(x.Elem(), anyT)
	}
	return false
}

// jsonComparator: the function answers a bool of two or more JSON values (decoded or encoded) and compares
// them: it type-switches or type-asserts a value to a decoded object or array, or calls reflect.DeepEqual or
// bytes.Equal. Why is the signal found, "" when none.
func (f srcFunc) jsonComparator() string {
	if f.typ == nil {
		return "" // a var initializer: a function literal in it is judged by its references, not its signature
	}
	res := f.typ.Results
	if res == nil || len(res.List) != 1 || !types.Identical(f.info.TypeOf(res.List[0].Type), types.Typ[types.Bool]) {
		return ""
	}
	values := 0
	for _, fld := range f.typ.Params.List {
		if jsonValueParam(f.info.TypeOf(fld.Type)) {
			values += max(len(fld.Names), 1)
		}
	}
	if values < 2 {
		return ""
	}
	why := ""
	ast.Inspect(f.body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CaseClause:
			for _, e := range x.List {
				if decodedJSONShape(f.info.TypeOf(e)) {
					why = "type-switches two JSON values over their decoded shape"
				}
			}
		case *ast.TypeAssertExpr:
			if x.Type != nil && decodedJSONShape(f.info.TypeOf(x.Type)) {
				why = "type-asserts two JSON values to their decoded shape"
			}
		case *ast.CallExpr:
			if fn := calleeOf(f, x); fn == "reflect.DeepEqual" || fn == "bytes.Equal" {
				why = "compares two JSON values with " + fn
			}
		}
		return why == ""
	})
	return why
}

// calleeOf is the key of the function a call calls directly ("" for anything else).
func calleeOf(f srcFunc, call *ast.CallExpr) string {
	var id *ast.Ident
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		id = fn
	case *ast.SelectorExpr:
		id = fn.Sel
	}
	if id == nil {
		return ""
	}
	if o, ok := f.info.Uses[id].(*types.Func); ok {
		return funcKey(o.Origin())
	}
	return ""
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

// familyAnchors is where each twinned family's decision is made, each of which must reach the shared
// predicate: a plan family judges a fill against the form, so its decision is the form constructor's (or
// Check's DISC phase), whose emission sites are constructors (notDeciding says so per site). Each anchor
// must also be a function that reaches one of its family's emission sites or builds the form they judge.
var familyAnchors = map[Family]string{
	OBS:    "testplan.formBuilder.effectHole",    // the probe options the effect hole offers (option constructor)
	OBSE:   "testplan.unsat.obligationFindings",  // an ObserveEffect with no usable probe
	PRE:    "testplan.formBuilder.preHole",       // the mint options a Precondition hole offers
	PREE:   "testplan.unsat.preFinding",          // a Precondition with no satisfiable mint option
	RUNAS:  "testplan.formBuilder.stepPrincipal", // the principal a step runs as
	RUNASE: "testplan.runAsFindings",             // an actor-originated stimulus with no actor
	DISC:   "testplan.checker.disc",              // Kill and Separate over the fill
	DISCE:  "testplan.unsat.killFindings",        // an op admitting no kill
}

// familySites is every function of testplan whose body names family f's constant: where a finding of the
// family is emitted (or, for an Obligation's Family method, tagged). Derived, so a new emission site is
// judged the day it lands.
func familySites(src map[string]srcFunc, f Family) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(src)) {
		if pkgOf(k) != "testplan" || src[k].typ == nil { // a var initializer emits no finding
			continue
		}
		fn := src[k]
		named := false
		ast.Inspect(fn.body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if c, ok := fn.info.Uses[id].(*types.Const); ok && c.Pkg() != nil && c.Pkg().Name() == "testplan" &&
					namedOf(c.Type()) != nil && namedOf(c.Type()).Obj().Name() == "Family" && c.Val().ExactString() == fmt.Sprintf("%q", string(f)) {
					named = true
				}
			}
			return !named
		})
		if named {
			out = append(out, k)
		}
	}
	return out
}

// notDeciding is the closed set of emission sites that do not reach their family's shared predicate, each
// with why that is sound: the decision is made where the site's input is built, or the site judges
// something the predicate does not decide. An entry that is no longer such a site (it no longer names the
// family, or it now reaches the predicate) fails, and so does a new site absent from both.
var notDeciding = map[Family]map[string]string{
	OBS: {
		"testplan.ObserveEffect.Family":   "tags the obligation; Discharges is applied to it",
		"testplan.ObserveReply.Family":    "tags the obligation; Discharges is applied to it",
		"testplan.checker.hostless":       "OBS/no-host: the platform's NoHost skip, a harness gap no discharge decides",
		"testplan.checker.vacuityFinding": "OBS/unchanged: the static differential compares the plan's own probe statements; the probes on offer are the effect hole's, built through Discharges",
	},
	OBSE: {
		"testplan.checker.unobservable":   "an effect hole with no option: effectHole built its options through Discharges",
		"testplan.checker.vacuityFinding": "the static differential's design gap: the effect hole's only option (built through Discharges) states no change; no other read is on offer",
		"testplan.drawnNoReader":          "architecture scope: drawn ops, classified by accessOf; no contract to discharge yet",
		"testplan.unsat.noReaderFinding":  "picks the finding's remedies (MarkReadOnly, AddReadOp, MarkNonBlocking); whether a reader exists was decided by its callers (obligationFindings, readAsWriteFindings) through usableProbes → discharges",
		"testplan.unsat.replyFindings":    "a machine reply's discharge (ResponseIsReply) is unconditional; this judges outcomeStatable",
	},
	PRE: {
		"testplan.Precondition.Family": "tags the obligation; Mints is applied to it",
	},
	PREE: {
		"testplan.drawnNoWriter":          "architecture scope: a drawn writer, by accessOf; ids are not drawn",
		"testplan.unsat.noWriterFindings": "PRE-E/no-writer: a writer on the surface (declaredAccess), not a mint",
	},
	RUNAS: {
		"testplan.RunAs.Family":            "tags the obligation, derived from originators → PrincipalKey",
		"testplan.checker.browserIdentity": "one browser identity per launch: judges the fill's choices among the form's principal holes, which the form keyed by PrincipalKey",
		"testplan.checker.principal":       "the delegation shape of a Principal fill, keyed by the form's RunAs actors",
		"testplan.checker.runAsMissing":    "the constructor; its callers judge a call's as against the form's principal holes, keyed by PrincipalKey",
	},
	RUNASE: {
		"testplan.checker.browserActors":    "reads the form's StepForm.Principal, which stepPrincipal set through PrincipalKey",
		"testplan.drawActorFinding":         "the constructor; runAsFindings decides through actorless → originators → PrincipalKey",
		"testplan.eventSenderFinding":       "the constructor; runAsFindings decides through actorless → originators → PrincipalKey",
		"testplan.runAsFinding":             "the constructor; runAsFindings decides through actorless → originators → PrincipalKey",
		"testplan.unsat.obligationFindings": "RUNAS-E/platform: judges a RunAs obligation's discharge; the obligation is derived through originators → PrincipalKey",
	},
	DISC: {
		"testplan.Kill.Family":             "tags the obligation; killed is applied to it",
		"testplan.Separate.Family":         "tags the obligation; separated is applied to it",
		"testplan.checker.killFinding":     "the constructor; checker.disc decides through killed → returnsKill",
		"testplan.checker.separateFinding": "the constructor; checker.disc decides through separated → the conflict rules",
	},
	DISCE: {
		"testplan.proseFindings":           "DISC-E/prose-label: a drawn label names no op; nothing to kill yet",
		"testplan.underivable":             "DISC-E/underivable: the obligations cannot be derived",
		"testplan.unsat.unresolvedFinding": "DISC-E/unresolved-op: a drawn label names no declared op; nothing to kill yet",
	},
}

// conflictEntries is where Separate is decided on each tier: the plan's separated and DISC-E's
// separateFindings must both judge through the plan's conflict rules (the ruling on DISC-E Separate-∃).
var conflictEntries = map[Family]string{DISC: "testplan.separated", DISCE: "testplan.unsat.separateFindings"}

// conflictRules is the plan's conflict rules both Separate deciders must reach.
var conflictRules = []string{"testplan.valuesConflict", "testplan.codesConflict", "testplan.observationsConflict"}

func TestGate4_TwinsSharePredicate(t *testing.T) {
	src := gate4Source(t)
	if !reaches(src, "testplan.Discharges")[predicateImpl[PredicateDischarges]] ||
		!reaches(src, "testplan.Mints")[predicateImpl[PredicateMints]] {
		t.Fatal("an exported shared predicate no longer delegates to its implementation (predicateImpl)")
	}
	for fam, entry := range conflictEntries {
		r := reaches(src, entry)
		for _, rule := range conflictRules {
			if !r[rule] {
				t.Errorf("%s: its Separate decider %s never reaches %s, the conflict rule it shares with its twin", fam, entry, rule)
			}
		}
	}
	if !slices.Contains(familySites(src, DISCE), conflictEntries[DISCE]) || !reaches(src, "testplan.checker.disc")[conflictEntries[DISC]] {
		t.Error("conflictEntries no longer names the Separate deciders (DISC-E's emits DISC-E; DISC's is reached from checker.disc)")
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
			sites := familySites(src, fam)
			for _, site := range sites {
				reached := reaches(src, site)[impl]
				why, exempt := notDeciding[fam][site]
				switch {
				case reached && exempt:
					t.Errorf("%s: %s reaches %s now; drop its notDeciding entry (%s)", fam, site, impl, why)
				case !reached && !exempt:
					t.Errorf("%s: %s emits the family and never calls %s (%s), the predicate it shares with its twin; route it through it, or add it to notDeciding with why", fam, site, s.SharedPredicate, impl)
				}
			}
			anchor := familyAnchors[fam]
			ar := reaches(src, anchor)
			switch {
			case anchor == "" || src[anchor].body == nil:
				t.Errorf("%s: anchor %q is no function of the judged code", fam, anchor)
			case !ar[impl]:
				t.Errorf("%s: anchor %s never calls %s (%s), the predicate it shares with its twin", fam, anchor, s.SharedPredicate, impl)
			case !slices.Contains(sites, anchor) && !slices.ContainsFunc(sites, func(x string) bool { return ar[x] }) && !reaches(src, "testplan.formWith")[anchor]:
				t.Errorf("%s: anchor %s neither emits the family, reaches a site that does, nor builds the form", fam, anchor)
			}
			for site := range notDeciding[fam] {
				if !slices.Contains(sites, site) {
					t.Errorf("%s: notDeciding names %s, which no longer emits the family", fam, site)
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
	provePrincipalAndEntryShared(t)
}

// provePrincipalAndEntryShared is RUN-040/041's closing reason (SPEC §13): the principal a stimulus runs
// as (by InputEv.Actor) and the entry screen a browser scenario opens are each decided by one function
// that RUNAS, RUNAS-E and testgen.Lower share. RUNAS and RUNAS-E name the one predicate PrincipalKey and
// both their anchors reach it; the form (testplan.Form) reaches PrincipalKey and browserEntries, the
// one producer of the entry screen, as RUNAS-E's analysis does; and Lower reaches neither and reads no
// InputEv actor itself: it lowers the principal and entry the form decided (StepForm.Principal,
// ScenarioForm.Entry), so the generated test runs as, and opens, what the gates judged.
func provePrincipalAndEntryShared(t *testing.T) {
	t.Helper()
	src := gate4Source(t)
	const principal, entry = "testplan.PrincipalKey", "testplan.browserEntries"
	for _, fam := range []Family{RUNAS, RUNASE} {
		s, ok := Spec(fam)
		if !ok || s.SharedPredicate != PredicatePrincipalKey || predicateImpl[s.SharedPredicate] != principal {
			t.Errorf("%s: shared predicate %q, want %s implemented by %s", fam, s.SharedPredicate, PredicatePrincipalKey, principal)
		}
		if !reaches(src, familyAnchors[fam])[principal] {
			t.Errorf("%s: anchor %s does not reach %s", fam, familyAnchors[fam], principal)
		}
	}
	for _, decider := range []string{"testplan.Form", "testplan.analyze"} {
		r := reaches(src, decider)
		if !r[principal] || !r[entry] {
			t.Errorf("%s reaches %s=%v %s=%v, want both", decider, principal, r[principal], entry, r[entry])
		}
	}
	lower := reaches(src, "testgen.Lower")
	if len(lower) < 2 {
		t.Fatal("testgen.Lower is not in the judged code")
	}
	for f := range lower {
		if f == principal || f == entry || f == "testplan.originators" {
			t.Errorf("testgen.Lower reaches %s: it decides the principal or entry itself instead of lowering the form's", f)
		}
		if fn, ok := src[f]; ok && fn.body != nil {
			if r := fn.fieldReads("/scenario", "InputEv", "Actor", "ViaActors"); len(r) > 0 {
				t.Errorf("testgen.Lower reaches %s, which reads %s: the principal is the form's", f, strings.Join(r, ", "))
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
	// allowed is the closed set of non-deciders whose body matches, each with why it decides nothing (a
	// message, a path, a schema literal). A stale entry (no longer a function, or no longer matching) fails.
	allowed map[string]string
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
//
// Known limits of the heuristics (a second decider written these ways is not caught; review must):
//   - a renamed value-zero: a function that hard-codes the zero of a type ("" / 0 / false) without calling
//     ZeroResult and without "zero" in its name;
//   - a comparator that returns no bool (a string verdict, an int ordering) or compares values of named
//     types other than any / json.RawMessage / []byte;
//   - a read through a JSON round trip: marshalling a ContractOperation or an InputEv and reading
//     "readOnly" or "actor" out of the decoded map evades the typed field-read rules.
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
		allowed: map[string]string{
			"methodcheck.contractBlockingFindings": "CONTRACT-BLOCKING-DECLARED: whether a read-only op named for a long poll declared blocking at all (its document's key); decides no op's access",
		},
	},
	{
		// The polling name list lives in methodcheck (PollingOperation), which a contract rule reads too;
		// testplan.pollingOperation delegates to it.
		name:     "access (a drawn op's classification by name and layer)",
		deciders: []string{"testplan.accessOf", "testplan.operationReadOnly", "testplan.pollingOperation", "methodcheck.PollingOperation"},
		body: func(f srcFunc) string {
			return callsAny(f, "testplan.operationReadOnly", "testplan.pollingOperation", "methodcheck.PollingOperation")
		},
		nameRe: regexp.MustCompile(`(?i)readonly|polling`),
		allowed: map[string]string{
			"methodcheck.contractBlockingFindings": "CONTRACT-BLOCKING-DECLARED: a contracted op named for a long poll must declare blocking; classifies no drawn op",
		},
	},
	{
		// Any walk of the Defs a schema reaches is a mint decision in waiting, so every call of
		// defsReached outside mintedBy is a named, reviewed exception.
		name:     "minting (the Defs an op hands out)",
		deciders: []string{"testplan.mintedBy", "testplan.defsReached"},
		body:     func(f srcFunc) string { return callsAny(f, "testplan.defsReached") },
		allowed: map[string]string{
			"testplan.stateDef":            "names the state Def a remedy amends (AddReadOp.Over); decides no minting",
			"testplan.pathWalk.defReaches": "where in a result a minted Def sits (mintPaths): a path, not which ops mint",
		},
	},
	{
		// The null's zero: only zero.go computes it, and only the k2 predicate compares a value to it.
		name: "zero (what an op's null answers, and a value the null does not satisfy)",
		deciders: []string{"testplan.ZeroResult", "testplan.zeroResult", "testplan.zeroObject", "testplan.zeroSatisfies",
			"testplan.zeroSatisfiesObject", "testplan.zeroSatisfiesArray", "testplan.returnsKill"},
		body:   func(f srcFunc) string { return callsAny(f, "testplan.ZeroResult", "testplan.zeroResult") },
		nameRe: regexp.MustCompile(`(?i)zero`),
		allowed: map[string]string{
			"testplan.checker.killFinding": "renders the null's result in DISC/kill's message; the kill was decided by killed → returnsKill",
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
		body:     func(f srcFunc) string { return f.jsonComparator() },
		allowed: map[string]string{
			"testplan.jsonEqual":  "enumFits: two schema literals (enum members) are one literal; no outcome or expectation is compared",
			"testplan.schemaFits": "a ref target's schema fits a parameter's: two schemas, no outcome or expectation is compared",
			"testplan.writtenIn":  "k3′: finds a step's literal input inside a probe's expectation (two fills of one plan); no outcome is compared, and the kill it grants is DISC's own (k3Prime)",
		},
	},
	{
		name: "conflict (no one outcome satisfies both assertions)",
		deciders: []string{"testplan.fillsConflict", "testplan.valuesConflict", "testplan.jsonConflict", "testplan.objectsConflict",
			"testplan.arraysConflict", "testplan.codesConflict", "testplan.observationsConflict", "testplan.absentConflict",
			"testplan.repliesConflict", "testplan.assertionsConflict",
			// the ∃ side: the witness's values for two variants, judged by valuesConflict / codesConflict
			"testplan.variantsConflict", "testplan.resultConflicts", "testplan.outcomeConflicts"},
		nameRe: regexp.MustCompile(`(?i)conflict`),
	},
	{
		// Separate-∃: whether two variants' values can conflict. admitsTwo is variantsConflict's own
		// precondition (and its whole judgement for an unspellable value); calling it directly decides
		// separation past the plan's conflict rule.
		name:     "Separate value (two variants' values can conflict)",
		deciders: []string{"testplan.variantsConflict", "testplan.admitsTwo", "testplan.objectAdmitsTwo", "testplan.arrayAdmitsTwo"},
		body:     func(f srcFunc) string { return callsAny(f, "testplan.admitsTwo") },
		allowed: map[string]string{
			"testplan.witnessArray": "generates an array value: when its items cannot vary, the variant varies its length; decides no separation",
		},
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
		// scenario is left out: it produces InputEv.Actor/ViaActors (derive) and addresses replies by them
		// (InputEv.MadeBy), below the principal concept. methodcheck is judged and reads neither.
		scope: []string{"testplan", "migrate", "testgen", "methodcheck"},
	},
	{
		name:     "later outcome (a reply told at another surface)",
		deciders: []string{"scenario.IsLaterOutcome"},
		nameRe:   regexp.MustCompile(`(?i)lateroutcome`),
	},
	{
		name: "path writes (an effect is owed per path)",
		// segmentWritesTo: which leaves the one segment writes (probeCanChange, RUN-053), off the same walk.
		deciders: []string{"testplan.subject.pathWrites", "testplan.managerChains.segmentWrites", "testplan.managerChains.segmentWritesTo", "testplan.managerChains.actorSegmentWrites", "testplan.acceptance.stepWrites"},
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
	ast.Inspect(f.body, func(n ast.Node) bool {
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
				if _, ok := c.allowed[k]; !ok {
					out = append(out, fmt.Sprintf("%s %s", k, why))
				}
				continue
			}
		}
		if c.nameRe != nil && f.typ != nil && c.nameRe.MatchString(funcName(k)) && !referencesAny(f, append(slices.Clone(c.deciders), c.products...)) {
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
		for k, why := range c.allowed {
			if f, ok := src[k]; !ok || c.body == nil || c.body(f) == "" {
				t.Errorf("%s: allowed %s (%s) is no longer a function whose body matches: drop it", c.name, k, why)
			}
		}
	}
}

// conceptNamed is the concept whose name begins with prefix.
func conceptNamed(t *testing.T, prefix string) concept {
	t.Helper()
	i := slices.IndexFunc(concepts, func(x concept) bool { return strings.HasPrefix(x.name, prefix) })
	if i < 0 {
		t.Fatalf("no concept %q", prefix)
	}
	return concepts[i]
}

// TestGate4_DetectsASecondDecider: the heuristics fire on the shapes a second decider takes, so a clean
// run of TestGate4_OnePredicatePerConcept means something. First, each real decider is reported once its
// concept declares no decider; then each evasion shape a review proved (gate4Evasions, overlaid on testplan
// as a file of its own) is reported under the concept it decides.
func TestGate4_DetectsASecondDecider(t *testing.T) {
	src := gate4Source(t)
	for name, c := range map[string]struct {
		concept string
		fn      string
	}{
		"a ReadOnly read":      {"access (a contracted", "testplan.declaredAccess"},
		"a structural compare": {"JSON comparison", "testplan.jsonConflict"},
		"a zero by name":       {"zero", "testplan.zeroResult"},
		"an actor read":        {"principal", "testplan.PrincipalKey"},
		"a mint walk":          {"minting", "testplan.mintedBy"},
		"a segment walk":       {"path writes", "testplan.subject.pathWrites"},
		"an own-state compare": {"k4 own state", "testplan.ownState"},
	} {
		demoted := conceptNamed(t, c.concept)
		demoted.deciders, demoted.products = nil, nil
		if !slices.ContainsFunc(deciderViolations(src, demoted), func(v string) bool { return strings.HasPrefix(v, c.fn+" ") }) {
			t.Errorf("%s: %s, with no decider declared, is not reported", name, c.fn)
		}
	}
	evaded := gate4EvasionSource(t)
	for fn, prefix := range gate4Evasions {
		if _, ok := evaded[fn]; !ok {
			t.Errorf("evasion %s did not load", fn)
			continue
		}
		c := conceptNamed(t, prefix)
		if !slices.ContainsFunc(deciderViolations(evaded, c), func(v string) bool { return strings.HasPrefix(v, fn+" ") }) {
			t.Errorf("evasion %s is not reported as a second decider of %q", fn, c.name)
		}
	}
}

// gate4Evasions is each evasion shape of gate4EvasionFile, by function, and the concept it decides.
var gate4Evasions = map[string]string{
	"testplan.gate4EvadeZero":        "zero",                 // compares to ZeroResult without returnsKill
	"testplan.gate4EvadeZeroBytes":   "zero",                 // zeroResult, compared byte-wise
	"testplan.gate4EvadeMint":        "minting",              // defsReached through a local, not a field selector
	"testplan.gate4EvadeRawDeep":     "JSON comparison",      // two json.RawMessage, reflect.DeepEqual of the decoded
	"testplan.gate4EvadeRawBytes":    "JSON comparison",      // two json.RawMessage, bytes.Equal
	"testplan.gate4EvadeAssert":      "JSON comparison",      // two any, type-asserted to map[string]any
	"testplan.gate4EvadeAccessLocal": "access (a contracted", // ReadOnly read off a local copy
	"testplan.gate4EvadeActorLocal":  "principal",            // InputEv.Actor read off a local copy
	"testplan.gate4EvadeDrawn":       "access (a drawn",      // the drawn classifier, called outside accessOf
	"testplan.gate4EvadeWrites":      "path writes",          // segmentWrites, called outside the per-path deciders
	"testplan.gate4EvadeSeparate":    "Separate value",       // admitsTwo, called past variantsConflict
	"testplan.gate4EvadeZeroVar":     "zero",                 // a package-level var bound to ZeroResult
	"testplan.gate4EvadeAccessVar":   "access (a contracted", // a package-level func literal reading ReadOnly
}

// gate4EvasionFile is second deciders written the ways a review proved the first heuristics missed.
const gate4EvasionFile = `package testplan

import (
	"bytes"
	"encoding/json"
	"reflect"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

func gate4EvadeZero(schema, val json.RawMessage) bool {
	z := ZeroResult(schema)
	return z != nil && !Satisfies(z, val)
}

func gate4EvadeZeroBytes(schema json.RawMessage, val []byte) bool {
	z, ok := zeroResult(schema, nil, 0)
	raw, _ := json.Marshal(z)
	return ok && !bytes.Equal(raw, val)
}

func gate4EvadeMint(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) []string {
	r := op.Result
	return defsReached(r, sc.Defs)
}

func gate4EvadeRawDeep(a, b json.RawMessage) bool {
	var x, y any
	_ = json.Unmarshal(a, &x)
	_ = json.Unmarshal(b, &y)
	return reflect.DeepEqual(x, y)
}

func gate4EvadeRawBytes(a, b json.RawMessage) bool { return bytes.Equal(a, b) }

func gate4EvadeAssert(a, b any) bool {
	m, okA := a.(map[string]any)
	n, okB := b.(map[string]any)
	return okA && okB && len(m) == len(n)
}

func gate4EvadeAccessLocal(o methodcheck.ContractOperation) bool {
	op := o
	return op.ReadOnly
}

func gate4EvadeActorLocal(st scenario.Stimulus) string {
	in := st.Input
	return in.Actor
}

func gate4EvadeDrawn(layer, op string) bool { return operationReadOnly(layer, op) }

func gate4EvadeWrites(m *managerChains, c methodcheck.Component, scn string, st scenario.Stimulus) bool {
	w, _ := m.segmentWrites(c, scn, st)
	return w
}

func gate4EvadeSeparate(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) bool {
	v, err := inlineDecoded(sc.Defs, op.Result)
	return err == nil && admitsTwo(v)
}

var gate4EvadeZeroVar = ZeroResult

var gate4EvadeAccessVar = func(o methodcheck.ContractOperation) bool { return o.ReadOnly }
`

// gate4EvasionSource is testplan with gate4EvasionFile overlaid, type-checked.
func gate4EvasionSource(t *testing.T) map[string]srcFunc {
	t.Helper()
	return overlaySource(t, "zz_gate4_evasion.go", gate4EvasionFile)
}

// overlaySource is the functions of file name, holding content, overlaid on testplan and type-checked
// with it: evasions a gate must report, written as code the package would hold.
func overlaySource(t *testing.T, name, content string) map[string]srcFunc {
	t.Helper()
	dir, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &packages.Config{
		Dir:     dir,
		Mode:    packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Overlay: map[string][]byte{filepath.Join(dir, name): []byte(content)},
	}
	pkgs, err := packages.Load(cfg, ".")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]srcFunc{}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			t.Fatalf("loading the evasions: %v", p.Errors)
		}
		for _, f := range p.Syntax {
			if !strings.HasSuffix(p.Fset.Position(f.Pos()).Filename, name) {
				continue
			}
			maps.Copy(out, declsOf(f, p.TypesInfo))
		}
	}
	return out
}

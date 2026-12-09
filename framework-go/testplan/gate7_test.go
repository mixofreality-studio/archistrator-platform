package testplan

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
)

// Gate 7, no prose read (SPEC §12.7, A7, GC-3): labels, guards and replies are drawn for humans. Code in
// testplan and testgen renders them and never judges them; a decision reads only typed fields. The one
// structural read of a label, the op names a drawn call's label leads with, is methodcheck.TraceCall.OpNames
// over scenario.LabelOpNames, outside the judged packages.
//
// A lane's name (a node's RoleName) is no prose but an identity: matched, normalized, against a typed id or
// role, it says who acts. Its reads are a second closed allowlist (identityReads), so any new reader of a
// lane is reviewed.
//
// The gate is syntactic, and its limits are documented here rather than checked: a value a renderer
// returns may be kept and compared later (s := labelled(c); …; if s == …), which only the renderer's call
// sitting in the condition itself reveals (TestGate7_NoRendererCallDecides); and a struct formatted whole
// (%v or %+v of a value carrying prose, such as a scenario.Node) renders its prose with no field selection,
// so a decision on that formatted string is not seen at all; a renderer that returns a bool (or any value
// other than text) derived from prose hands its caller a decision the call-in-condition check sees only
// when the call itself sits in the condition; and a prose-keyed map lookup (m[n.Label]) inside a renderer
// selects by prose with no condition or comparison, so it is a read (allowed there) but not seen as a
// decision.

// gate7Packages are the judged packages, by package name: testplan (with its migrate subpackage) and the
// app generator's testgen.
var gate7Packages = []string{"testplan", "migrate", "testgen"}

// proseField is one guarded field: a drawn label, a guard, a copy of one a form renders, or a lane.
type proseField struct{ pkg, typ, field string }

func (p proseField) String() string { return p.pkg + "." + p.typ + "." + p.field }

// proseFields are the prose fields gate 7 guards. A reply's label is its sendSignal node's Label.
var proseFields = []proseField{
	{"methodcheck", "ActivityNode", "Label"},
	{"methodcheck", "ActivityEdge", "Guard"},
	{"methodcheck", "TraceCall", "Label"},
	{"scenario", "Node", "Label"},
	{"scenario", "Edge", "Guard"},
	{"scenario", "Call", "Label"},
	{"scenario", "Guard", "Guard"},
	{"scenario", "InputEv", "Guard"},
	{"testplan", "PathNodeView", "Label"},
	{"testplan", "PathNodeView", "Guard"},
}

// identityFields are the guarded fields that name who acts: read only by identityReads (an identity
// match) or by a renderer (shown to the reader).
var identityFields = []proseField{
	{"scenario", "Node", "RoleName"},
}

// proseRenderers is the closed allowlist of functions that may read prose, each with what it renders. A
// function's name earns it nothing: an entry is a reviewed edit to this file, and TestGate7_AllowlistIsExact
// fails an entry that names no judged function or one that reads no prose. A renderer renders: it decides
// nothing on what it reads (TestGate7_RenderersDecideNothing), and nothing decides on what it returns
// (TestGate7_NoRendererCallDecides).
var proseRenderers = map[string]string{
	"testplan.actLabel":             "a redrawn act's label: the ops actOps decided, then the carried call's label copied for the reader",
	"testplan.formBuilder.pathView": "the scenario's path as the form shows it: each node's label, lane and the guard taken at it",
	"testplan.labelled":             "a drawn call's label quoted in a DISC-E finding's message",
	"testgen.guardNote":             "the guards taken on the path, in a generated step's comment",
}

// identityReads is the closed allowlist of functions that read a lane as an identity: by normalized
// equality against a typed id or role, never as text to interpret. An entry is a reviewed edit to this
// file; TestGate7_AllowlistIsExact fails an entry that names no judged function, reads no lane, or reads
// prose.
var identityReads = map[string]string{
	"testplan.subject.decider": "the component deciding a node: its lane, else its decidedBy, matched normalized against a contract key",
	"testplan.laneOf":          "a node's lane, which the RUNAS-E remedies match normalized against an actor's id or role",
}

// fieldReads is, by judged function, the fields of fields its body reads (an assignment to a field is a
// write and is not counted; a read through an embedded field counts as a read of the field's own type).
func fieldReads(src map[string]srcFunc, fields []proseField) map[string][]string {
	guarded := map[proseField]bool{}
	for _, p := range fields {
		guarded[p] = true
	}
	out := map[string][]string{}
	for _, k := range slices.Sorted(maps.Keys(src)) {
		if !slices.Contains(gate7Packages, pkgOf(k)) {
			continue
		}
		f := src[k]
		written := map[*ast.SelectorExpr]bool{}
		ast.Inspect(f.body, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok && as.Tok.String() == "=" {
				for _, l := range as.Lhs {
					if sel, ok := l.(*ast.SelectorExpr); ok {
						written[sel] = true
					}
				}
			}
			return true
		})
		ast.Inspect(f.body, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok || written[sel] {
				return true
			}
			if p, ok := fieldOwner(f.info.Selections[sel]); ok && guarded[p] {
				out[k] = append(out[k], p.String())
			}
			return true
		})
	}
	return out
}

// proseReads is fieldReads of the prose fields.
func proseReads(src map[string]srcFunc) map[string][]string { return fieldReads(src, proseFields) }

// fieldOwner is the field a field selection selects, named by the struct type that declares it (through
// any embedding), with that type's package name.
func fieldOwner(s *types.Selection) (proseField, bool) {
	if s == nil || s.Kind() != types.FieldVal {
		return proseField{}, false
	}
	t := s.Recv()
	idx := s.Index()
	for i, j := range idx {
		n := namedOf(t)
		if n == nil {
			return proseField{}, false
		}
		st, ok := n.Underlying().(*types.Struct)
		if !ok || j >= st.NumFields() {
			return proseField{}, false
		}
		fld := st.Field(j)
		if i == len(idx)-1 {
			pkg := ""
			if n.Obj().Pkg() != nil {
				pkg = n.Obj().Pkg().Name()
			}
			return proseField{pkg, n.Obj().Name(), fld.Name()}, true
		}
		t = fld.Type()
	}
	return proseField{}, false
}

// decidingExprs is every expression of body that decides: an if or for condition, a switch's tag and its
// case expressions, and both sides of every comparison (==, !=, <, <=, >, >=) anywhere in body.
func decidingExprs(body ast.Node) []ast.Expr {
	var out []ast.Expr
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.IfStmt:
			out = append(out, n.Cond)
		case *ast.ForStmt:
			if n.Cond != nil {
				out = append(out, n.Cond)
			}
		case *ast.SwitchStmt:
			if n.Tag != nil {
				out = append(out, n.Tag)
			}
		case *ast.CaseClause:
			out = append(out, n.List...)
		case *ast.BinaryExpr:
			switch n.Op {
			case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
				out = append(out, n.X, n.Y)
			}
		}
		return true
	})
	return out
}

// guardedIn is every guarded field f reads within e.
func guardedIn(f srcFunc, e ast.Expr, guarded map[proseField]bool) []string {
	var out []string
	ast.Inspect(e, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if p, ok := fieldOwner(f.info.Selections[sel]); ok && guarded[p] {
				out = append(out, p.String())
			}
		}
		return true
	})
	return out
}

// rendererCallsIn is every function of renderers f calls within e.
func rendererCallsIn(f srcFunc, e ast.Expr, renderers map[string]string) []string {
	var out []string
	ast.Inspect(e, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var id *ast.Ident
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			id = fn
		case *ast.SelectorExpr:
			id = fn.Sel
		}
		if obj, ok := f.info.Uses[id].(*types.Func); ok && id != nil {
			if k := funcKey(obj.Origin()); renderers[k] != "" {
				out = append(out, k)
			}
		}
		return true
	})
	return out
}

// renderDecisions is, for each renderer of src, every guarded field (prose or lane) it reads in an
// expression that decides (decidingExprs), as "<renderer> decides on <field>".
func renderDecisions(src map[string]srcFunc, renderers []string) []string {
	guarded := map[proseField]bool{}
	for _, p := range append(slices.Clone(proseFields), identityFields...) {
		guarded[p] = true
	}
	var out []string
	for _, k := range renderers {
		f, ok := src[k]
		if !ok {
			continue
		}
		for _, e := range decidingExprs(f.body) {
			for _, p := range guardedIn(f, e, guarded) {
				out = append(out, k+" decides on "+p)
			}
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(out)))
}

// rendererCallDecisions is every judged function of src that calls a renderer of renderers in an
// expression that decides, as "<function> decides on <renderer>".
func rendererCallDecisions(src map[string]srcFunc, renderers map[string]string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(src)) {
		if !slices.Contains(gate7Packages, pkgOf(k)) {
			continue
		}
		f := src[k]
		for _, e := range decidingExprs(f.body) {
			for _, r := range rendererCallsIn(f, e, renderers) {
				out = append(out, k+" decides on "+r)
			}
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(out)))
}

func TestGate7_NoProseRead(t *testing.T) {
	src := gate4Source(t)
	// Every guarded field still exists in the judged code's view, so a rename cannot empty the gate.
	declared := map[proseField]bool{}
	for _, f := range src {
		for _, s := range f.info.Selections {
			if p, ok := fieldOwner(s); ok {
				declared[p] = true
			}
		}
		for _, obj := range f.info.Defs {
			if tn, ok := obj.(*types.TypeName); ok && tn.Pkg() != nil {
				if st, ok := tn.Type().Underlying().(*types.Struct); ok {
					for i := range st.NumFields() {
						declared[proseField{tn.Pkg().Name(), tn.Name(), st.Field(i).Name()}] = true
					}
				}
			}
		}
	}
	for _, p := range append(slices.Clone(proseFields), identityFields...) {
		if !declared[p] {
			t.Errorf("%s: no such field in the judged code; the gate would guard nothing", p)
		}
	}
	reads := proseReads(src)
	if len(reads) == 0 {
		t.Fatal("no function reads prose at all; the allowlisted renderers must (the gate would be vacuous)")
	}
	for _, k := range slices.Sorted(maps.Keys(reads)) {
		if _, ok := proseRenderers[k]; ok {
			continue
		}
		t.Errorf("%s reads prose (%s): a decision reads typed fields only; derive the value from structure, or move the read into a renderer in proseRenderers",
			k, strings.Join(slices.Compact(slices.Sorted(slices.Values(reads[k]))), ", "))
	}
	lanes := fieldReads(src, identityFields)
	if len(lanes) == 0 {
		t.Fatal("no function reads a lane at all; the allowlisted identity reads must (the gate would be vacuous)")
	}
	for _, k := range slices.Sorted(maps.Keys(lanes)) {
		_, identity := identityReads[k]
		_, renders := proseRenderers[k]
		if !identity && !renders {
			t.Errorf("%s reads a lane (%s): a lane is matched as an identity only by a reviewed reader; add it to identityReads with what it matches, or render it in a proseRenderers entry",
				k, strings.Join(slices.Compact(slices.Sorted(slices.Values(lanes[k]))), ", "))
		}
	}
}

func TestGate7_AllowlistIsExact(t *testing.T) {
	src := gate4Source(t)
	reads := proseReads(src)
	lanes := fieldReads(src, identityFields)
	exists := func(k string) bool {
		t.Helper()
		if !slices.Contains(gate7Packages, pkgOf(k)) {
			t.Errorf("%s: not in a judged package (%v)", k, gate7Packages)
			return false
		}
		f, ok := src[k]
		switch {
		case !ok:
			t.Errorf("%s: no such function in the judged code; remove the stale entry", k)
			return false
		case f.typ == nil:
			t.Errorf("%s: a var initializer, not a function", k)
			return false
		}
		return true
	}
	for _, k := range slices.Sorted(maps.Keys(proseRenderers)) {
		if exists(k) && len(reads[k]) == 0 {
			t.Errorf("%s reads no prose; remove the unused entry", k)
		}
		if strings.TrimSpace(proseRenderers[k]) == "" {
			t.Errorf("%s: say what it renders", k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(identityReads)) {
		if _, renders := proseRenderers[k]; renders {
			t.Errorf("%s is both a renderer and an identity read; it is one or the other", k)
		}
		if !exists(k) {
			continue
		}
		if len(lanes[k]) == 0 {
			t.Errorf("%s reads no lane; remove the unused entry", k)
		}
		if len(reads[k]) > 0 {
			t.Errorf("%s reads prose (%s): an identity read matches a lane and nothing else", k, strings.Join(reads[k], ", "))
		}
		if strings.TrimSpace(identityReads[k]) == "" {
			t.Errorf("%s: say what it matches the lane against", k)
		}
	}
}

// TestGate7_RenderersDecideNothing: inside an allowlisted renderer no guarded field (prose or lane) sits
// in an if, for or switch condition or in a comparison: a renderer copies what it reads to the reader and
// branches on nothing it reads. The evasions prove the check sees each shape.
func TestGate7_RenderersDecideNothing(t *testing.T) {
	if got := renderDecisions(gate4Source(t), slices.Sorted(maps.Keys(proseRenderers))); len(got) > 0 {
		t.Errorf("a renderer decides on what it reads; move the decision onto typed fields:\n  %s", strings.Join(got, "\n  "))
	}
	evaded := overlaySource(t, "zz_gate7_evasion.go", gate7EvasionFile)
	got := renderDecisions(evaded, slices.Sorted(maps.Keys(gate7RenderEvasions)))
	for fn, field := range gate7RenderEvasions {
		if want := fn + " decides on " + field; !slices.Contains(got, want) {
			t.Errorf("evasion %s is not reported (%q); reported %q", fn, want, got)
		}
	}
}

// TestGate7_NoRendererCallDecides: nowhere in the judged packages does a call of a renderer sit in a
// condition or a comparison: what a renderer returns is for the reader, never a value a decision reads.
func TestGate7_NoRendererCallDecides(t *testing.T) {
	if got := rendererCallDecisions(gate4Source(t), proseRenderers); len(got) > 0 {
		t.Errorf("a decision reads what a renderer returns; decide on the typed fields it renders from:\n  %s", strings.Join(got, "\n  "))
	}
	evaded := overlaySource(t, "zz_gate7_evasion.go", gate7EvasionFile)
	if got, want := rendererCallDecisions(evaded, proseRenderers), "testplan.gate7DecideByRenderer decides on testplan.labelled"; !slices.Contains(got, want) {
		t.Errorf("evasion gate7DecideByRenderer is not reported (%q); reported %q", want, got)
	}
}

// gate7RenderEvasions is each renderer-shaped evasion of gate7EvasionFile, by function (judged as if it
// were allowlisted), and the guarded field it decides on.
var gate7RenderEvasions = map[string]string{
	"testplan.gate7RenderIf":      "scenario.Node.Label",    // an if condition
	"testplan.gate7RenderSwitch":  "scenario.Node.RoleName", // a switch tag on a lane
	"testplan.gate7RenderCompare": "scenario.Node.Label",    // a comparison kept in a variable
	"testplan.gate7RenderFor":     "scenario.Guard.Guard",   // a for condition
	"testplan.gate7RenderCase":    "scenario.Call.Label",    // a case expression of a tagless switch
}

// gate7EvasionFile is renderers that decide on what they read, and a decision on what a renderer returns.
const gate7EvasionFile = `package testplan

import (
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

func gate7RenderIf(n scenario.Node) string {
	if strings.HasPrefix(n.Label, "x") {
		return "-"
	}
	return n.Label
}

func gate7RenderSwitch(n scenario.Node) string {
	switch n.RoleName {
	case "":
		return "-"
	}
	return n.RoleName
}

func gate7RenderCompare(n scenario.Node) string {
	empty := n.Label != ""
	_ = empty
	return n.Label
}

func gate7RenderFor(gs []scenario.Guard) string {
	i := 0
	for i < len(gs) && gs[i].Guard != "" {
		i++
	}
	return gs[0].Guard
}

func gate7RenderCase(c scenario.Call) string {
	switch {
	case strings.Contains(c.Label, "x"):
		return "-"
	}
	return c.Label
}

func gate7DecideByRenderer(c methodcheck.TraceCall) bool {
	if labelled(c) == "labelled \"x\"" {
		return true
	}
	return false
}
`

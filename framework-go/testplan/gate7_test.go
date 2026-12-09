package testplan

import (
	"go/ast"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
)

// Gate 7, no prose read (SPEC §12.7, A7, GC-3): labels, guards and replies are drawn for humans. Code in
// testplan and testgen renders them and never judges them; a decision reads only typed fields. The one
// structural read of a label, the op names a drawn call's label leads with, is scenario's
// (scenario.Call.OpNames, methodcheck.TraceCall.OpNames over scenario.LabelOpNames), outside the judged
// packages.

// gate7Packages are the judged packages, by package name: testplan (with its migrate subpackage) and the
// app generator's testgen.
var gate7Packages = []string{"testplan", "migrate", "testgen"}

// proseField is one field that carries prose: a drawn label, a guard, or a copy of one a form renders.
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

// proseRenderers is the closed allowlist of functions that may read prose, each with what it renders. A
// function's name earns it nothing: an entry is a reviewed edit to this file, and TestGate7_AllowlistIsExact
// fails an entry that names no judged function or one that reads no prose.
var proseRenderers = map[string]string{
	"testplan.actLabel":             "a redrawn act's label: the ops actOps decided, then the carried call's label copied for the reader",
	"testplan.formBuilder.pathView": "the scenario's path as the form shows it: each node's label and the guard taken at it",
	"testplan.labelled":             "a drawn call's label quoted in a DISC-E finding's message",
	"testgen.guardNote":             "the guards taken on the path, in a generated step's comment",
}

// proseReads is, by judged function, the prose fields its body reads (an assignment to a field is a write
// and is not counted; a read through an embedded field counts as a read of the field's own type).
func proseReads(src map[string]srcFunc) map[string][]string {
	guarded := map[proseField]bool{}
	for _, p := range proseFields {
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
	for _, p := range proseFields {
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
}

func TestGate7_AllowlistIsExact(t *testing.T) {
	src := gate4Source(t)
	reads := proseReads(src)
	for _, k := range slices.Sorted(maps.Keys(proseRenderers)) {
		if !slices.Contains(gate7Packages, pkgOf(k)) {
			t.Errorf("%s: not in a judged package (%v)", k, gate7Packages)
			continue
		}
		f, ok := src[k]
		switch {
		case !ok:
			t.Errorf("%s: no such function in the judged code; remove the stale entry", k)
		case f.typ == nil:
			t.Errorf("%s: a var initializer, not a renderer function", k)
		case len(reads[k]) == 0:
			t.Errorf("%s reads no prose; remove the unused entry", k)
		}
		if strings.TrimSpace(proseRenderers[k]) == "" {
			t.Errorf("%s: say what it renders", k)
		}
	}
}

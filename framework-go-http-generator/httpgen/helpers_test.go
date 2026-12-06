package httpgen

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"strconv"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
)

// The generated codeForKind answers each Manager error kind with the wire code of the one table
// (errorcode), and any other kind with the internal code.
func TestCodeForKind_RendersTheOneTable(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "helpers.go", "package p\n"+codeForKindSrc(), 0)
	if err != nil {
		t.Fatalf("codeForKind does not parse: %v\n%s", err, codeForKindSrc())
	}
	got, def := map[string]string{}, ""
	ast.Inspect(f, func(n ast.Node) bool {
		cc, ok := n.(*ast.CaseClause)
		if !ok {
			return true
		}
		code, _ := strconv.Unquote(cc.Body[0].(*ast.ReturnStmt).Results[0].(*ast.BasicLit).Value)
		if cc.List == nil {
			def = code
		}
		for _, e := range cc.List {
			got[e.(*ast.SelectorExpr).Sel.Name] = code
		}
		return false
	})
	want := map[string]string{}
	for _, k := range errorcode.Kinds() {
		want[k.Name] = k.Wire
	}
	if !maps.Equal(got, want) || def != errorcode.Internal {
		t.Fatalf("codeForKind = %v default %q, want the errorcode table %v default %q", got, def, want, errorcode.Internal)
	}
}

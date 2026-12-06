package composegen

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"strconv"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
)

// The generated faultKinds maps each Manager error kind, by its own name and by its wire code, to that
// kind: exactly the one table (errorcode) the handlers and the REST dialect read.
func TestFaultKinds_RenderTheOneTable(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "faults.go", "package p\n"+faultKindsSource(), 0)
	if err != nil {
		t.Fatalf("faultKinds does not parse: %v\n%s", err, faultKindsSource())
	}
	got := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		code, _ := strconv.Unquote(kv.Key.(*ast.BasicLit).Value)
		got[code] = kv.Value.(*ast.SelectorExpr).Sel.Name
		return false
	})
	want := map[string]string{}
	for _, k := range errorcode.Kinds() {
		want[k.Name], want[k.Wire] = k.Name, k.Name
	}
	if !maps.Equal(got, want) {
		t.Fatalf("faultKinds = %v, want the errorcode table %v", got, want)
	}
}

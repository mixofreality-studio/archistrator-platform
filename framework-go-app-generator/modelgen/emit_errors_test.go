package modelgen_test

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/internal/testfixtures"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/modelgen"
)

// A contract that names its error model gets one constructor per declared code: the layer's error of the
// kind its errorKinds maps the code to (or the kind the code names), its detail leading with the code, so
// the code reaches every caller (the generated errorHasCode, the REST message, the MCP text). And one
// dispatcher from a code to its constructor, for an implementation holding the code as a string.
func TestGenerateErrorConstructors(t *testing.T) {
	got, err := modelgen.Generate(testfixtures.Fixture(t, "todomvc"), modelgen.Config{ModulePath: "example.com/conformance/todomvc"})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	for _, c := range []struct {
		pkg  string
		want []string
	}{
		{"internal/manager/list", []string{
			"func ListManagerRefusedError(detail string) *fwm.Error {\n\treturn fwm.New(fwm.Unauthorized, \"Refused: \"+detail)\n}",
			"func ListManagerTodoNotFoundError(detail string) *fwm.Error {\n\treturn fwm.New(fwm.NotFound, \"TodoNotFound: \"+detail)\n}",
			"func ListManagerInvalidRequestError(detail string) *fwm.Error {\n\treturn fwm.New(fwm.ContractMisuse, \"InvalidRequest: \"+detail)\n}",
			"func ListManagerUnavailableError(detail string) *fwm.Error {\n\treturn fwm.New(fwm.Infrastructure, \"Unavailable: \"+detail)\n}",
			"func ListManagerError(code, detail string) *fwm.Error {",
			"case \"Refused\":\n\t\treturn ListManagerRefusedError(detail)",
		}},
		{"internal/resourceaccess/todolist", []string{
			"func TodoListAccessStoreUnavailableError(detail string) *fwra.Error {\n\treturn fwra.New(fwra.Infrastructure, \"StoreUnavailable: \"+detail)\n}",
			"func TodoListAccessTodoNotFoundError(detail string) *fwra.Error {\n\treturn fwra.New(fwra.NotFound, \"TodoNotFound: \"+detail)\n}",
		}},
	} {
		src, ok := got[c.pkg]
		if !ok {
			t.Fatalf("no package %s (keys %v)", c.pkg, keysOf(got))
		}
		if _, err := parser.ParseFile(token.NewFileSet(), c.pkg, src, parser.AllErrors); err != nil {
			t.Fatalf("%s does not parse: %v", c.pkg, err)
		}
		for _, w := range c.want {
			if !strings.Contains(string(src), w) {
				t.Errorf("%s lacks\n%s\n---- got:\n%s", c.pkg, w, src)
			}
		}
	}
	// A contract with no error model (an Engine of todomvc) gets none.
	if src := string(got["internal/engine/listruling"]); strings.Contains(src, "Error(detail string)") {
		t.Errorf("listRulingEngine declares no error model, but got a constructor:\n%s", src)
	}
}

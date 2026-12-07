package composegen

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
)

// The generated contractErrorKinds is each contract's errorKinds, by contract key: what faultError and
// raFaultError read so a failNext named by a contract's own code (a Manager's Refused) answers as the
// platform kind that code reaches the wire as (Unauthorized).
func TestErrorKinds_RenderTheContracts(t *testing.T) {
	m := &projectmodel.Model{Contracts: map[string]*projectmodel.Contract{
		"listManager":    {Key: "listManager", ErrorKinds: map[string]string{"Refused": "Unauthorized", "Unavailable": "Infrastructure"}},
		"todoListAccess": {Key: "todoListAccess", ErrorKinds: map[string]string{"StoreUnavailable": "Infrastructure"}},
		"listRuling":     {Key: "listRuling"},
	}}
	src := errorKindsSource(m)
	if _, err := parser.ParseFile(token.NewFileSet(), "kinds.go", "package p\n"+src, 0); err != nil {
		t.Fatalf("contractErrorKinds does not parse: %v\n%s", err, src)
	}
	for _, want := range []string{
		`"listManager": {"Refused": "Unauthorized", "Unavailable": "Infrastructure"},`,
		`"todoListAccess": {"StoreUnavailable": "Infrastructure"},`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %s in\n%s", want, src)
		}
	}
	if strings.Contains(src, "listRuling") {
		t.Errorf("a contract with no errorKinds has an entry:\n%s", src)
	}
}

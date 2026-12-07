package composegen

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
)

func errorContract(t *testing.T, key, layer, def, enum string, kinds map[string]string) *projectmodel.Contract {
	t.Helper()
	doc, err := projectmodel.Parse(json.RawMessage(`{"$defs":{"` + def + `":{"type":"object","properties":{"kind":{"$ref":"#/$defs/Kind"}}},"Kind":{"type":"string","enum":` + enum + `}},
		"interface":{"name":"X","layer":"` + layer + `","operations":[{"name":"Open","params":[],"error":true}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	return &projectmodel.Contract{Key: key, Layer: layer, ErrorKinds: kinds, ErrorModel: &projectmodel.ErrorModel{Def: def, Discriminator: "kind"}, Doc: doc}
}

// The generated contractErrorKinds is, per contract that declares an errorModel, every code of that
// model by the kind it reaches the wire as: what faultError and raFaultError read so a failNext named
// by a contract's own code (a Manager's Refused) answers as that kind (Unauthorized), and a code that
// is its layer's kind already (NotFound) as itself.
func TestErrorKinds_RenderTheContracts(t *testing.T) {
	m := &projectmodel.Model{Contracts: map[string]*projectmodel.Contract{
		"listManager":    errorContract(t, "listManager", "Manager", "ListError", `["Refused","NotFound"]`, map[string]string{"Refused": "Unauthorized"}),
		"todoListAccess": errorContract(t, "todoListAccess", "ResourceAccess", "AccessError", `["Taken"]`, map[string]string{"Taken": "Conflict"}),
		"listRuling":     {Key: "listRuling", ErrorKinds: map[string]string{"Stale": "Infrastructure"}},
	}}
	src, err := errorKindsSource(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "kinds.go", "package p\n"+src, 0); err != nil {
		t.Fatalf("contractErrorKinds does not parse: %v\n%s", err, src)
	}
	for _, want := range []string{
		`"listManager": {"NotFound": "NotFound", "Refused": "Unauthorized"},`,
		`"todoListAccess": {"Taken": "Conflict"},`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %s in\n%s", want, src)
		}
	}
	if strings.Contains(src, "listRuling") {
		t.Errorf("a contract with no errorModel has an entry:\n%s", src)
	}
}

// An errorModel that does not resolve is a generation error, not a table the seams answer as outages.
func TestErrorKinds_UnresolvedModelIsAnError(t *testing.T) {
	c := errorContract(t, "listManager", "Manager", "ListError", `["Refused"]`, nil)
	c.ErrorModel.Discriminator = "code"
	if _, err := errorKindsSource(&projectmodel.Model{Contracts: map[string]*projectmodel.Contract{"listManager": c}}); err == nil || !strings.Contains(err.Error(), `no property "code"`) {
		t.Fatalf("err = %v, want the unresolved discriminator", err)
	}
}

package methodcheck

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	projectmodel "github.com/mixofreality-studio/archistrator-platform/framework-go-projectmodel"
)

var failingOp = ContractInterface{Operations: []ContractOperation{{Name: "Open", Error: true}}}

// CONTRACT-ERROR-KIND on a Manager: with errorModel declared and an operation that can fail, every code
// of the model that is not an errorcode kind maps to one in errorKinds; a mapping onto no Manager kind,
// or of a code the model does not declare, is refused too.
func TestContractErrorKind(t *testing.T) {
	listError := json.RawMessage(`{"type":"object","properties":{"kind":{"$ref":"#/$defs/ListErrorKind"},"message":{"type":"string"}}}`)
	listErrorKind := json.RawMessage(`{"type":"string","enum":["Refused","NotFound","Unavailable"]}`)
	for _, c := range []struct {
		name  string
		kinds map[string]string
		want  []string // substrings, one per finding
	}{
		{"unmapped", nil, []string{"code Refused is no Manager error kind", "code Unavailable is no Manager error kind"}},
		{"mapped", map[string]string{"Refused": "Unauthorized", "Unavailable": "Infrastructure"}, nil},
		{"onto no kind", map[string]string{"Refused": "Denied", "Unavailable": "Infrastructure"}, []string{`maps Refused to "Denied", which is no Manager error kind`}},
		{"onto an RA kind", map[string]string{"Refused": "Conflict", "Unavailable": "Infrastructure"}, []string{`maps Refused to "Conflict", which is no Manager error kind`}},
		{"undeclared code", map[string]string{"Refused": "Unauthorized", "Unavailable": "Infrastructure", "Gone": "NotFound"}, []string{"maps Gone, which is no code of its error model ListError.kind"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := Project{ServiceContracts: map[string]ServiceContract{"listManager": {
				Layer: "Manager", Interface: failingOp, ErrorModel: &projectmodel.ErrorModel{Def: "ListError", Discriminator: "kind"},
				Defs:       map[string]json.RawMessage{"ListError": listError, "ListErrorKind": listErrorKind, "View": json.RawMessage(`{"type":"string","enum":["all"]}`)},
				ErrorKinds: c.kinds,
			}}}
			assertErrorKindFindings(t, errorKindFindings(p), SeverityError, c.want)
		})
	}
}

// The kind table is the contract's layer's: a ResourceAccess maps onto resourceaccess.Kinds(), so
// Conflict is a kind it may reach a caller as and Unauthorized (a Manager kind) is not.
func TestContractErrorKind_ByLayer(t *testing.T) {
	accessError := json.RawMessage(`{"type":"object","properties":{"kind":{"type":"string","enum":["Taken","Gone","NotFound"]}}}`)
	ra := func(kinds map[string]string) Project {
		return Project{ServiceContracts: map[string]ServiceContract{"todoListAccess": {
			Layer: "ResourceAccess", Interface: failingOp, ErrorModel: &projectmodel.ErrorModel{Def: "AccessError", Discriminator: "kind"},
			Defs: map[string]json.RawMessage{"AccessError": accessError}, ErrorKinds: kinds,
		}}}
	}
	assertErrorKindFindings(t, errorKindFindings(ra(map[string]string{"Taken": "Conflict", "Gone": "NotFound"})), SeverityError, nil)
	assertErrorKindFindings(t, errorKindFindings(ra(map[string]string{"Taken": "Unauthorized", "Gone": "NotFound"})), SeverityError,
		[]string{`maps Taken to "Unauthorized", which is no ResourceAccess error kind`})

	if kinds, seam := LayerErrorKinds("ResourceAccess"); !seam || !slices.Contains(kinds, "Conflict") || slices.Contains(kinds, "Unknown") {
		t.Errorf("ResourceAccess kinds = %v, %v", kinds, seam)
	}
	if kinds, seam := LayerErrorKinds("Manager"); !seam || !slices.Contains(kinds, "Unauthorized") || slices.Contains(kinds, "Conflict") {
		t.Errorf("Manager kinds = %v, %v", kinds, seam)
	}
	if _, seam := LayerErrorKinds("Engine"); seam {
		t.Error("an Engine has no fault seam")
	}
	if kinds, seam := LayerErrorKinds("Client"); seam || !slices.Contains(kinds, "Unauthorized") {
		t.Errorf("Client kinds = %v, %v: a Client answers with its Managers' kinds and has no fault seam", kinds, seam)
	}
}

// A contract with no operation that can fail owes no mapping; its errorModel must still resolve.
func TestContractErrorKind_ModelResolves(t *testing.T) {
	sc := ServiceContract{Layer: "Manager", Interface: ContractInterface{Operations: []ContractOperation{{Name: "Read"}}},
		ErrorModel: &projectmodel.ErrorModel{Def: "ListError", Discriminator: "kind"},
		Defs:       map[string]json.RawMessage{"ListError": json.RawMessage(`{"type":"object","properties":{"kind":{"type":"string","enum":["Refused"]}}}`)}}
	assertErrorKindFindings(t, contractErrorKindFindings("listManager", sc), SeverityError, nil)
	sc.ErrorModel = &projectmodel.ErrorModel{Def: "ListError", Discriminator: "code"}
	assertErrorKindFindings(t, contractErrorKindFindings("listManager", sc), SeverityError, []string{`has no property "code"`})
}

// With no errorModel declared: errorKinds maps codes of no model (Error), and a $def that looks like an
// error model is only a Warning; ErrorCodes reads the pointer and nothing else.
func TestContractErrorKind_Undeclared(t *testing.T) {
	sc := ServiceContract{Layer: "Manager", Interface: failingOp,
		Defs: map[string]json.RawMessage{"ListError": json.RawMessage(`{"type":"object","properties":{"kind":{"type":"string","enum":["Refused"]}}}`)}}
	assertErrorKindFindings(t, contractErrorKindFindings("listManager", sc), SeverityWarning, []string{"$def ListError looks like an error model but errorModel is not declared"})
	if got := ErrorCodes(sc); got != nil {
		t.Errorf("ErrorCodes without errorModel = %v, want none", got)
	}
	sc.ErrorKinds = map[string]string{"Refused": "Unauthorized"}
	if got := contractErrorKindFindings("listManager", sc); len(got) != 2 || got[0].Severity != SeverityError || !strings.Contains(got[0].Message, "declares no errorModel") {
		t.Errorf("errorKinds without errorModel: %v", got)
	}
}

func assertErrorKindFindings(t *testing.T, got []Finding, sev Severity, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("findings %v, want %d", got, len(want))
	}
	for i, f := range got {
		if f.RuleID != ruleContractErrorKind || f.Severity != sev || !strings.Contains(f.Message, want[i]) {
			t.Errorf("finding %d = %s %v %q, want %v with %q", i, f.RuleID, f.Severity, f.Message, sev, want[i])
		}
	}
}

// An error model whose code-carrying errors the generator cannot emit (modelgen's <Iface><Code>Error and
// <Iface>Error) is refused at detailed design: a code that is no Go identifier, two codes one case-fold
// apart, and a $def named like a generated constructor. ErrorConstructorProblems is the one predicate the
// rule and the generator share, so a contract the rule admits always generates.
func TestContractErrorKind_GeneratableErrorModel(t *testing.T) {
	model := func(codes []string, extraDef string) ServiceContract {
		enum, _ := json.Marshal(codes)
		defs := map[string]json.RawMessage{"AccessError": json.RawMessage(`{"type":"object","properties":{"kind":{"type":"string","enum":` + string(enum) + `}}}`)}
		if extraDef != "" {
			defs[extraDef] = json.RawMessage(`{"type":"string"}`)
		}
		kinds := map[string]string{}
		for _, c := range codes {
			kinds[c] = "NotFound"
		}
		return ServiceContract{Layer: "ResourceAccess", Interface: ContractInterface{Name: "TodoListAccess", Operations: failingOp.Operations},
			ErrorModel: &projectmodel.ErrorModel{Def: "AccessError", Discriminator: "kind"}, Defs: defs, ErrorKinds: kinds}
	}
	for _, c := range []struct {
		name string
		sc   ServiceContract
		want []string
	}{
		{"generatable", model([]string{"TodoNotFound", "Gone"}, ""), nil},
		{"no identifier", model([]string{"TodoNotFound", "not-found"}, ""), []string{`code "not-found" is no Go identifier`}},
		{"case-fold duplicate", model([]string{"TodoNotFound", "todoNotFound"}, ""), []string{`codes TodoNotFound and todoNotFound differ only in case`}},
		{"def named like the dispatcher", model([]string{"TodoNotFound", "Gone"}, "TodoListAccessError"), []string{`$def TodoListAccessError is named like a generated constructor`}},
		{"def named like a code's constructor", model([]string{"TodoNotFound", "Gone"}, "TodoListAccessGoneError"), []string{`$def TodoListAccessGoneError is named like a generated constructor`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			assertErrorKindFindings(t, contractErrorKindFindings("todoListAccess", c.sc), SeverityError, c.want)
			if got := ErrorConstructorProblems(c.sc); len(got) != len(c.want) {
				t.Errorf("ErrorConstructorProblems = %v, want %d", got, len(c.want))
			}
		})
	}
}

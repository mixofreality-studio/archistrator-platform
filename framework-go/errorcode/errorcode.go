// Package errorcode is the one table of the wire code a generated REST handler answers each Manager
// error kind with. httpgen renders the handler's codeForKind from it, testgen renders the REST
// dialect's restWireCodes from it, and testplan's DISC matches a Fails code through it; none of them
// holds a copy.
package errorcode

// Kind is one Manager error kind (framework-go/manager.Kind, by its String name) and its wire code.
type Kind struct {
	Name string
	Wire string
}

// kinds is every Manager error kind a handler answers with its own code, in manager.Kinds() order.
// Unknown is not here: it is the zero kind, which a real error never carries, and is answered Internal.
var kinds = []Kind{
	{Name: "ContractMisuse", Wire: "contract_misuse"},
	{Name: "NotFound", Wire: "not_found"},
	{Name: "Unauthorized", Wire: "forbidden"},
	{Name: "FailedPrecondition", Wire: "failed_precondition"},
	{Name: "Infrastructure", Wire: "infrastructure"},
}

// Internal is the wire code of any error that is no Manager error, or of a kind the table lacks.
const Internal = "internal"

// Kinds is the table, in manager.Kinds() order. The slice is the caller's.
func Kinds() []Kind {
	out := make([]Kind, len(kinds))
	copy(out, kinds)
	return out
}

// Wire is the wire code of the error kind named name, and whether the table has it.
func Wire(name string) (string, bool) {
	for _, k := range kinds {
		if k.Name == name {
			return k.Wire, true
		}
	}
	return "", false
}

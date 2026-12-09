// Package testplan derives what a component's test plan owes from the System's sequencing and the
// service contracts alone (SPEC §5). Nothing here reads a label, a note or a recorded plan.
package testplan

import (
	"slices"
	"strings"
	"unicode"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/sumwire"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// Access is how a contract operation touches state. Exactly one function computes it (AccessOf), and
// the design gates, the plan gates, the form builder and testgen all call that function.
//
//sumtype:decl
type Access interface{ access() }

// Reads changes nothing. Blocking means it waits for something to happen (a long poll).
type Reads struct {
	Blocking bool `json:"blocking"`
}

// Writes may change state.
type Writes struct{}

func (Reads) access()  {}
func (Writes) access() {}

// MarshalJSON writes the {"kind","model"} envelope.
func (v Reads) MarshalJSON() ([]byte, error) {
	type w Reads
	return sumwire.MarshalEnvelope("reads", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v Writes) MarshalJSON() ([]byte, error) {
	type w Writes
	return sumwire.MarshalEnvelope("writes", w(v))
}

// Source says where an Access came from.
type Source int

const (
	// SourceContract: the operation is declared in a service contract (ReadOnly, Blocking).
	SourceContract Source = iota + 1
	// SourceDrawn: the operation is drawn in a view but not contracted; classified by name and layer (a
	// Manager's by its drawn call chain).
	SourceDrawn
	// SourceUndetermined: a drawn Manager operation its drawn call chain does not decide. The Access is
	// Writes (fail closed); no existential gate fires on it.
	SourceUndetermined
)

// Def is a $defs name of a service contract.
type Def string

// OpRef names one operation of one component.
type OpRef struct{ Component, Op string }

// AccessOf answers for a declared operation from its contract (ReadOnly plus Blocking, never its name)
// and for a drawn, uncontracted operation from its name and the component's layer
// (operationReadOnly and pollingOperation), except a Manager's, which its drawn
// call chain classifies (managerChains; SourceUndetermined when the chain does not decide). Source says
// which. A drawn operation of a component the System does not carry is a Writes: nothing licenses
// calling it a read. A System that fails to decode degrades every drawn operation the same way, to
// Writes/SourceDrawn.
func AccessOf(p methodcheck.Project, component, op string) (Access, Source) {
	return accessOf(newDesign(p), component, op, nil)
}

// accessOf is AccessOf with a Manager chain classifier (nil: the design's shared one).
func accessOf(p design, component, op string, mc *managerChains) (Access, Source) {
	if o, ok := declaredOp(p, component, op); ok {
		return declaredAccess(o), SourceContract
	}
	if c, ok := systemComponent(p, component); ok && strings.EqualFold(c.Kind, "manager") {
		if mc == nil {
			mc = p.managerChains()
		}
		return mc.access(c, op)
	}
	layer, ok := layerOf(p, component)
	if ok && operationReadOnly(layer, op) {
		return Reads{Blocking: pollingOperation(op)}, SourceDrawn
	}
	return Writes{}, SourceDrawn
}

// declaredAccess is a contracted operation's Access from its contract alone: ReadOnly plus Blocking, never
// its name. It is the one function that reads the two flags; everything else asks it, or AccessOf.
func declaredAccess(o methodcheck.ContractOperation) Access {
	if o.ReadOnly {
		return Reads{Blocking: o.Blocking}
	}
	return Writes{}
}

// isWrites: the Access may change state.
func isWrites(a Access) bool {
	_, w := a.(Writes)
	return w
}

// declaredOp finds the operation in the component's contracts.
func declaredOp(p design, component, op string) (methodcheck.ContractOperation, bool) {
	_, o, ok := declaredContractOp(p, component, op)
	return o, ok
}

// declaredContractOp finds the operation and the contract (of the component's, by key) that declares it.
func declaredContractOp(p design, component, op string) (methodcheck.ServiceContract, methodcheck.ContractOperation, bool) {
	for _, sc := range contractsOf(p, component) {
		for _, o := range sc.Interface.Operations {
			if o.Name == op {
				return sc, o, true
			}
		}
	}
	return methodcheck.ServiceContract{}, methodcheck.ContractOperation{}, false
}

// Mints answers, for each $def of the component's contract, which operations hand it out: a Writes
// operation whose result carries the Def and that takes no parameter of it. A read only echoes what is
// stored, so it mints nothing.
func Mints(p methodcheck.Project, component string) map[Def][]OpRef {
	out := map[Def][]OpRef{}
	for _, sc := range contractsOf(newDesign(p), component) {
		for _, op := range sc.Interface.Operations {
			for _, d := range mintedBy(sc, op) {
				out[d] = append(out[d], OpRef{Component: component, Op: op.Name})
			}
		}
	}
	return out
}

// mintedBy is the Defs one operation hands out, in name order.
func mintedBy(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) []Def {
	if !isWrites(declaredAccess(op)) {
		return nil
	}
	taken := map[string]bool{}
	for _, prm := range op.Params {
		for _, d := range defsReached(prm.Schema, sc.Defs) {
			taken[d] = true
		}
	}
	var out []Def
	for _, d := range defsReached(op.Result, sc.Defs) {
		if !taken[d] {
			out = append(out, Def(d))
		}
	}
	return out
}

// contractsOf is every contract that answers for the component: the one stored under its key, and every
// facet whose `component` names it. Keys, ids and names compare under scenario.Normalize.
func contractsOf(p design, component string) []methodcheck.ServiceContract {
	want := scenario.Normalize(component)
	keys := make([]string, 0, len(p.ServiceContracts))
	for k := range p.ServiceContracts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []methodcheck.ServiceContract
	for _, k := range keys {
		sc := p.ServiceContracts[k]
		target := sc.Component
		if target == "" {
			target = k
		}
		if scenario.Normalize(k) == want || scenario.Normalize(target) == want {
			out = append(out, sc)
		}
	}
	return out
}

// systemComponent is the System component the name, id or contract key denotes.
func systemComponent(p design, component string) (methodcheck.Component, bool) {
	sys, ok, err := p.System()
	if err != nil || !ok {
		return methodcheck.Component{}, false
	}
	return findComponent(sys, component)
}

// layerOf is the layer of the System component the name, id or contract key denotes.
func layerOf(p design, component string) (string, bool) {
	sys, ok, err := p.System()
	if err != nil || !ok {
		return "", false
	}
	c, found := findComponent(sys, component)
	return c.Kind, found
}

// findComponent resolves a name, id or contract key to a component of the System.
func findComponent(sys methodcheck.System, component string) (methodcheck.Component, bool) {
	want := scenario.Normalize(component)
	for _, c := range sys.Components {
		if scenario.Normalize(c.ID) == want || scenario.Normalize(c.Name) == want ||
			(c.ContractKey != "" && scenario.Normalize(c.ContractKey) == want) {
			return c, true
		}
	}
	return methodcheck.Component{}, false
}

// ---- the drawn classifier: an uncontracted operation's access by its name and layer (accessOf only) ----

// readVerbs are the Method operation-name prefixes that mark a side-effect-free read in any layer
// (Describe returns a description of something, a schedule's say, and changes nothing).
var readVerbs = []string{"Get", "Read", "List", "Query", "Observe", "Retrieve", "Fetch", "Describe"}

// layerReadVerbs are the prefixes that mark a read in ONE layer only: a ResourceAccess recalls, a
// Utility's subscription only listens and publishes nothing, a Manager's Open shows a list or a
// view of it. The same prefix elsewhere is not a read (a ResourceAccess's OpenActivity and
// OpenBranch write), so none of these is a verb for every layer.
var layerReadVerbs = map[string][]string{
	"resourceaccess": {"Recall"},
	"utility":        {"Subscribe"},
	"manager":        {"Open"},
	// A surface's Open shows a list or a view of it: what an acceptance probe reads to see what the
	// member's browser shows (FPC plan 4).
	"client": {"Open"},
}

// operationReadOnly classifies a drawn operation by its name and layer: every Engine operation (Engines
// are pure computation), and any other operation whose name begins with a read verb. It classifies the
// leaves (Engine, ResourceAccess, Utility operations); a Manager's drawn operation is classified by its
// call chain (managerChains), never by its name, and a contracted operation by its contract.
func operationReadOnly(layer, operation string) bool {
	if strings.EqualFold(layer, "engine") {
		return true
	}
	verbs := append(slices.Clone(readVerbs), layerReadVerbs[strings.ToLower(layer)]...)
	return slices.ContainsFunc(verbs, func(v string) bool { return strings.HasPrefix(operation, v) })
}

// pollingVerbs are the Utility long-poll verbs: an operation named with one of them as its leading
// word waits for something to happen.
var pollingVerbs = []string{"Subscribe", "Await", "Wait"}

// pollingOperation reports a drawn operation name whose leading word is a long-poll verb: the verb
// itself, or the verb followed by a capitalised word (SubscribeInvoice, WaitForInvoice). A contracted
// operation is blocking only if its contract says so.
func pollingOperation(name string) bool {
	for _, v := range pollingVerbs {
		rest, ok := strings.CutPrefix(name, v)
		if !ok {
			continue
		}
		if rest == "" || unicode.IsUpper([]rune(rest)[0]) {
			return true
		}
	}
	return false
}

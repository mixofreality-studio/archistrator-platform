// Package testplan derives what a component's test plan owes from the System's sequencing and the
// service contracts alone (SPEC §5). Nothing here reads a label, a note or a recorded plan.
package testplan

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// Access is how a contract operation touches state. Exactly one function computes it (AccessOf), and
// the design gates, the plan gates, the form builder and testgen all call that function.
//
//sumtype:decl
type Access interface{ access() }

// Reads changes nothing. Blocking means it waits for something to happen (a long poll).
type Reads struct{ Blocking bool }

// Writes may change state.
type Writes struct{}

func (Reads) access()  {}
func (Writes) access() {}

// Source says where an Access came from.
type Source int

const (
	// SourceContract: the operation is declared in a service contract (ReadOnly, Blocking).
	SourceContract Source = iota + 1
	// SourceDrawn: the operation is drawn in a view but not contracted; classified by name and layer.
	SourceDrawn
)

// Def is a $defs name of a service contract.
type Def string

// OpRef names one operation of one component.
type OpRef struct{ Component, Op string }

// AccessOf answers for a declared operation from its contract (ReadOnly plus Blocking, never its name)
// and for a drawn, uncontracted operation from its name and the component's layer
// (methodcheck.OperationReadOnly and methodcheck.PollingOperation). Source says which. A drawn
// operation of a component the System does not carry is a Writes: nothing licenses calling it a read.
func AccessOf(p methodcheck.Project, component, op string) (Access, Source) {
	if o, ok := declaredOp(p, component, op); ok {
		if o.ReadOnly {
			return Reads{Blocking: o.Blocking}, SourceContract
		}
		return Writes{}, SourceContract
	}
	layer, ok := layerOf(p, component)
	if ok && methodcheck.OperationReadOnly(layer, op) {
		return Reads{Blocking: methodcheck.PollingOperation(op)}, SourceDrawn
	}
	return Writes{}, SourceDrawn
}

// declaredOp finds the operation in the component's contracts.
func declaredOp(p methodcheck.Project, component, op string) (methodcheck.ContractOperation, bool) {
	for _, sc := range contractsOf(p, component) {
		for _, o := range sc.Interface.Operations {
			if o.Name == op {
				return o, true
			}
		}
	}
	return methodcheck.ContractOperation{}, false
}

// Mints answers, for each $def of the component's contract, which operations hand it out: a Writes
// operation whose result carries the Def and that takes no parameter of it. A read only echoes what is
// stored, so it mints nothing.
func Mints(p methodcheck.Project, component string) map[Def][]OpRef {
	out := map[Def][]OpRef{}
	for _, sc := range contractsOf(p, component) {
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
	if op.ReadOnly {
		return nil
	}
	taken := map[string]bool{}
	for _, prm := range op.Params {
		collectDefs(prm.Schema, sc.Defs, 0, taken)
	}
	returned := map[string]bool{}
	collectDefs(op.Result, sc.Defs, 0, returned)
	var out []Def
	for d := range returned {
		if !taken[d] {
			out = append(out, Def(d))
		}
	}
	slices.Sort(out)
	return out
}

// contractsOf is every contract that answers for the component: the one stored under its key, and every
// facet whose `component` names it. Keys, ids and names compare under scenario.Normalize.
func contractsOf(p methodcheck.Project, component string) []methodcheck.ServiceContract {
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

// layerOf is the layer of the System component the name, id or contract key denotes.
func layerOf(p methodcheck.Project, component string) (string, bool) {
	sys, ok, err := p.System()
	if err != nil || !ok {
		return "", false
	}
	want := scenario.Normalize(component)
	for _, c := range sys.Components {
		if scenario.Normalize(c.ID) == want || scenario.Normalize(c.Name) == want ||
			(c.ContractKey != "" && scenario.Normalize(c.ContractKey) == want) {
			return c.Kind, true
		}
	}
	return "", false
}

// collectDefs adds to into every $def a schema reaches through $ref, properties and items.
func collectDefs(node json.RawMessage, defs map[string]json.RawMessage, depth int, into map[string]bool) {
	if depth > 8 || len(node) == 0 {
		return
	}
	var n struct {
		Ref        string                     `json:"$ref"`
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
	}
	if json.Unmarshal(node, &n) != nil {
		return
	}
	if n.Ref != "" {
		tail := n.Ref[strings.LastIndexByte(n.Ref, '/')+1:] // the $def name, as methodcheck's refTail reads it
		if into[tail] {
			return
		}
		into[tail] = true
		collectDefs(defs[tail], defs, depth+1, into)
		return
	}
	for _, sub := range n.Properties {
		collectDefs(sub, defs, depth+1, into)
	}
	collectDefs(n.Items, defs, depth+1, into)
}

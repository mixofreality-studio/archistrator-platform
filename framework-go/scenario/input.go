// Package scenario derives deterministic test scenarios from a project's use-case
// activity diagrams, dynamic views and service contracts. It is a pure function
// from an adapter-neutral Input to a canonical []Scenario: no clock, no
// randomness, no map-iteration-order dependence and no file I/O.
package scenario

// Input is the adapter-neutral view of a project that derivation reads.
// Adapters (methodcheck.ScenarioInput, archistrator's projectstate adapter)
// build it; this package never decodes project.json itself.
type Input struct {
	Diagrams  []Diagram           // one per use case, sorted by UseCaseID by the adapter
	Views     []View              // dynamic views
	Actors    map[string]bool     // actor ids (LinkedActorID / DecidedBy / TraceCall endpoints)
	Contracts map[string]Contract // by component id (kebab or camel — see Normalize)

	// index is Contracts under Normalize, built by an entry point (indexed) for the length of one call:
	// an adapter never sets it, and nil is an index built on demand (contracts).
	index *contractIndex
}

// Diagram is one use case's activity diagram.
type Diagram struct {
	UseCaseID string
	Title     string
	Nodes     []Node
	Edges     []Edge
}

// Node is one activity-diagram node.
type Node struct {
	ID            string
	Kind          string // wire names: start action decision merge fork join end swimLane note loop switch goto interruptEdge timeEvent acceptEvent sendSignal
	Label         string
	RoleName      string
	LinkedActorID string
	DecidedBy     string
}

// Edge is a control-flow edge; Guard is "" for an unguarded flow.
type Edge struct{ From, To, Guard string }

// View is a dynamic view: the call steps for one use case.
type View struct {
	UseCaseID string
	Steps     []Step
}

// Step is the set of calls a dynamic view attaches to one activity node.
type Step struct {
	NodeID string
	Calls  []Call
}

// Call is one trace call within a step.
type Call struct{ From, To, Mode, Label, Alt string }

// Contract is a component's service contract as derivation sees it.
//
// FacetOf names the component this contract is a facet of: several contracts may
// publish one component's operations (the facet doctrine — facets are contracts,
// not components), and the dynamic views address that component, not the facet.
// A call into the component resolves its label against the whole family — the
// contract keyed by the component first, then every facet in key order — and each
// resolved op's stimulus lands on the contract that declares it. "" for a
// component's own contract.
type Contract struct {
	Component string
	FacetOf   string
	// Interface is the contract's interface name. A Manager's, without its stereotype, prefixes
	// the operations of the machine clients over it (ClientOpName).
	Interface string
	// Client marks a Client's contract, whose calls can resolve through the Manager behind them.
	Client bool
	Ops    []Op
}

// Op is one contract operation.
type Op struct {
	Name   string
	Params []string // param names
}

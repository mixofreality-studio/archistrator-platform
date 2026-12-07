package testplan

import (
	"encoding/json"
	"slices"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/sumwire"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// Discharge is one legal way to discharge an obligation (SPEC §5.5). Each obligation's set is closed and
// ordered, computed by exactly one constructor per obligation kind; the engineer picks one and never
// invents one. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type Discharge interface{ discharge() }

// ProbeVia discharges an ObserveEffect: a non-blocking Reads operation of the Surface, read after the
// step, whose answer the engineer states. The step's own op with the step's own inputs is refused on the
// fill (the old TP-PROBE-SELF). Offered own contract first.
type ProbeVia struct {
	Component string `json:"component"`
	Op        string `json:"op"`
}

// UIObserve discharges an ObserveReply on a Browser surface: UI observables over UI-design elements on
// the asking screen.
type UIObserve struct{}

// ResponseIsReply discharges an ObserveReply on a Machine surface: the reply IS the response, so the
// step's Expect must be Returns or Fails (never Succeeds). No extra hole.
type ResponseIsReply struct{}

// MintBySetup discharges a Precondition: a Writes operation of the Surface whose result carries the Def at
// Path. The setup call runs before the first step and the parameter takes the minted id.
type MintBySetup struct {
	Component string    `json:"component"`
	Op        string    `json:"op"`
	Path      []PathSeg `json:"path"`
}

// PrincipalFor discharges a RunAs: a principal record for the actor.
type PrincipalFor struct{}

func (ProbeVia) discharge()        {}
func (UIObserve) discharge()       {}
func (ResponseIsReply) discharge() {}
func (MintBySetup) discharge()     {}
func (PrincipalFor) discharge()    {}

// The wire form of every sum of the form is the house envelope {"kind": <variant>, "model": {...}}.

// MarshalJSON writes the {"kind","model"} envelope.
func (v ProbeVia) MarshalJSON() ([]byte, error) {
	type w ProbeVia
	return sumwire.MarshalEnvelope("probeVia", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v UIObserve) MarshalJSON() ([]byte, error) {
	type w UIObserve
	return sumwire.MarshalEnvelope("uiObserve", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v ResponseIsReply) MarshalJSON() ([]byte, error) {
	type w ResponseIsReply
	return sumwire.MarshalEnvelope("responseIsReply", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v MintBySetup) MarshalJSON() ([]byte, error) {
	type w MintBySetup
	return sumwire.MarshalEnvelope("mintBySetup", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v PrincipalFor) MarshalJSON() ([]byte, error) {
	type w PrincipalFor
	return sumwire.MarshalEnvelope("principalFor", w(v))
}

// PathSeg is one step into a JSON value: a named member of an object or an explicit index of an array
// (the "[] means first" convention ends). Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type PathSeg interface{ pathSeg() }

// Member is the named member of an object.
type Member struct {
	Name string `json:"name"`
}

// Index is the N-th element of an array.
type Index struct {
	N int `json:"n"`
}

func (Member) pathSeg() {}
func (Index) pathSeg()  {}

// MarshalJSON writes the {"kind","model"} envelope.
func (v Member) MarshalJSON() ([]byte, error) {
	type w Member
	return sumwire.MarshalEnvelope("member", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v Index) MarshalJSON() ([]byte, error) {
	type w Index
	return sumwire.MarshalEnvelope("index", w(v))
}

// Discharges is the closed, ordered set of legal discharges of obligation o of contract contractKey's
// plan, among those harness h can execute. Exactly one constructor answers per obligation kind. Kill and
// Separate have no discharge choice (the plan's own assertions are evaluated, SPEC §5.11), so their set
// is empty; so is a Precondition's with no mint option (PRE-E reports it; no option is invented).
func Discharges(p methodcheck.Project, contractKey string, o Obligation, h HarnessCapabilities) []Discharge {
	return discharges(newDesign(p), contractKey, o, h)
}

// discharges is Discharges over a design.
func discharges(p design, contractKey string, o Obligation, h HarnessCapabilities) []Discharge {
	var candidates []Discharge
	switch o := o.(type) {
	case ObserveEffect:
		candidates = observeEffectDischarges(p, contractKey)
	case ObserveReply:
		candidates = observeReplyDischarges(o)
	case Precondition:
		candidates = preconditionDischarges(p, contractKey, o)
	case RunAs:
		candidates = []Discharge{PrincipalFor{}}
	case Kill:
	case Separate:
	}
	return slices.DeleteFunc(candidates, func(d Discharge) bool { return !h.executes(contractKey, d) })
}

// observeEffectDischarges is one ProbeVia per declared, non-blocking Reads operation of the Surface, in
// Surface order (own contract first, then its facets, peers and machine siblings). A blocking read waits
// for something to happen, so it never observes an effect that already happened. A drawn, uncontracted
// operation has no parameter or result schema for the probe's holes and the generator cannot call it, so
// the harness cannot execute it and it is never offered. Nor is an operation of a browser surface: the
// harness reaches one only through its page, by a gesture, never by a call.
func observeEffectDischarges(p design, contractKey string) []Discharge {
	var out []Discharge
	for _, so := range p.surface(contractKey) {
		if !so.Declared || p.browserComponent(so.Component) {
			continue
		}
		switch a := so.Access.(type) {
		case Reads:
			if !a.Blocking {
				out = append(out, ProbeVia{Component: so.Component, Op: so.Op})
			}
		case Writes:
		}
	}
	return out
}

// observeReplyDischarges: a browser shows the reply in its UI; a machine client answers with it.
func observeReplyDischarges(o ObserveReply) []Discharge {
	// SurfaceKind is a closed enum (Browser | Machine), both answered here; the trailing nil is unreachable
	// for any SurfaceKind the package constructs.
	switch o.Surface {
	case Browser:
		return []Discharge{UIObserve{}}
	case Machine:
		return []Discharge{ResponseIsReply{}}
	}
	return nil
}

// preconditionDischarges is one MintBySetup per mint option of the Def (MintOptions, Surface order) and,
// within an option, one per path at which its result carries the Def (mintPaths order).
func preconditionDischarges(p design, contractKey string, o Precondition) []Discharge {
	var out []Discharge
	for _, via := range mintOptionsOf(p, contractKey, Def(o.Def)) {
		sc, op, ok := declaredContractOp(p, via.Component, via.Op)
		if !ok {
			continue
		}
		for _, path := range mintPaths(sc, op.Result, Def(o.Def)) {
			out = append(out, MintBySetup{Component: via.Component, Op: via.Op, Path: path})
		}
	}
	return out
}

// mintPaths is every path at which a result schema of contract sc carries Def d, by the structural walk
// methodcheck.DefsReached makes ($ref, properties, items): a $ref to d ends a path; a $ref to another Def
// is followed into it, once per path (a Def already on the path closes a cycle and is not re-entered);
// properties step by Member in name order; items step by Index{0}. The order is depth first, so it is
// deterministic. Only branches that reach d are walked.
func mintPaths(sc methodcheck.ServiceContract, result json.RawMessage, d Def) [][]PathSeg {
	w := pathWalk{defs: sc.Defs, want: string(d), reaches: map[string]bool{}, onPath: map[string]bool{}}
	w.walk(result, []PathSeg{})
	return w.out
}

type pathWalk struct {
	defs    map[string]json.RawMessage
	want    string
	reaches map[string]bool // memo: does this Def's own schema reach want?
	onPath  map[string]bool
	out     [][]PathSeg
}

func (w *pathWalk) walk(node json.RawMessage, path []PathSeg) {
	if len(node) == 0 {
		return
	}
	if tail, ok := methodcheck.SchemaRefTail(node); ok {
		if tail == w.want {
			w.out = append(w.out, slices.Clone(path))
			return
		}
		if w.onPath[tail] || !w.defReaches(tail) {
			return
		}
		w.onPath[tail] = true
		w.walk(w.defs[tail], path)
		delete(w.onPath, tail)
		return
	}
	var n struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
	}
	if json.Unmarshal(node, &n) != nil {
		return
	}
	names := make([]string, 0, len(n.Properties))
	for name := range n.Properties {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		w.walk(n.Properties[name], append(slices.Clone(path), Member{Name: name}))
	}
	w.walk(n.Items, append(slices.Clone(path), Index{N: 0}))
}

// defReaches: the Def's own schema reaches want (methodcheck.DefsReached), memoised.
func (w *pathWalk) defReaches(name string) bool {
	if r, ok := w.reaches[name]; ok {
		return r
	}
	r := slices.Contains(methodcheck.DefsReached(w.defs[name], w.defs), w.want)
	w.reaches[name] = r
	return r
}

// subjectComponentID is the System component id the contract answers for, else its `component` (or key).
func subjectComponentID(p design, contractKey string) string {
	sc := p.ServiceContracts[contractKey]
	target := sc.Component
	if target == "" {
		target = contractKey
	}
	if sys, committed, err := p.System(); err == nil && committed {
		if c, found := findComponent(sys, target); found {
			return c.ID
		}
	}
	return target
}

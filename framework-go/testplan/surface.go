package testplan

import (
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// SurfaceOp is one operation a test may call. Component is the System component id.
type SurfaceOp struct {
	Component string
	Op        string
	Access    Access
	// Declared is false for a drawn, uncontracted peer operation (design time only).
	Declared bool
	// Authorizes is true when the callee is a Manager or a Client, so a call carries a principal.
	Authorizes bool
	// Undetermined is true for a drawn Manager operation its drawn call chain does not decide
	// (SourceUndetermined): Access is Writes, fail closed, and no existential gate fires on it.
	Undetermined bool
}

// Surface is every operation a test of contract contractKey may call, for setup (Writes, and Reads to
// fetch an id) and for observation (non-blocking Reads):
//   - the operations of the contract itself, in declaration order, then its component's other facets
//     (by key) and its drawn uncontracted operations;
//   - the operations of every other component IN its layer whose drawn call chains reach a Resource that
//     its own drawn call chains reach (the peers that share its state), by component id: declared
//     operations first, then operations drawn in a view but not contracted;
//   - for a browser surface (web, mcpApp), the machine clients (rest, mcpTools) that call a Manager it
//     calls, by id, when not already peers.
//
// Never a component of another layer, never a Resource, never a substrate. A contract key the System
// does not resolve yields the contract's own operations alone.
func Surface(p methodcheck.Project, contractKey string) []SurfaceOp {
	return surfaceOf(newDesign(p), contractKey)
}

// surfaceOf is Surface over a design.
func surfaceOf(p design, contractKey string) []SurfaceOp {
	sc, ok := p.ServiceContracts[contractKey]
	if !ok {
		return nil
	}
	target := sc.Component
	if target == "" {
		target = contractKey
	}
	sys, committed, err := p.System()
	if err != nil || !committed {
		return declaredSurfaceOps(sc, target, sc.Layer)
	}
	self, found := findComponent(sys, target)
	if !found {
		return declaredSurfaceOps(sc, target, sc.Layer)
	}
	out := declaredSurfaceOps(sc, self.ID, self.Kind)

	g := p.chains()
	mc := p.managerChains()
	// The component's other facets and drawn uncontracted ops follow its own contract.
	own := map[string]bool{}
	for _, o := range out {
		own[scenario.Normalize(o.Op)] = true
	}
	out = append(out, peerSurfaceOps(p, g, mc, self, own)...)
	seen := map[string]bool{scenario.Normalize(self.ID): true}
	others := byID(g.sharingPeers(self))
	if isBrowserSurface(self) {
		others = append(others, byID(g.machineSiblings(self, others))...)
	}
	for _, c := range others {
		if !seen[scenario.Normalize(c.ID)] {
			seen[scenario.Normalize(c.ID)] = true
			out = append(out, peerSurfaceOps(p, g, mc, c, map[string]bool{})...)
		}
	}
	return out
}

// sharingPeers is every other component of self's layer whose chains reach a Resource self's reach.
func (g chains) sharingPeers(self methodcheck.Component) []methodcheck.Component {
	mine := g.resourcesFrom(self.ID)
	var out []methodcheck.Component
	for _, c := range g.sys.Components {
		if c.Kind == self.Kind && !sameComponent(c, self) && shares(mine, g.resourcesFrom(c.ID)) {
			out = append(out, c)
		}
	}
	return out
}

// machineSiblings is the machine clients that call a Manager the browser surface calls, and are not
// peers already.
func (g chains) machineSiblings(self methodcheck.Component, peers []methodcheck.Component) []methodcheck.Component {
	managers := g.managersCalledBy(self.ID)
	var out []methodcheck.Component
	for _, c := range g.sys.Components {
		if isMachineSurface(c) && !slices.ContainsFunc(peers, func(x methodcheck.Component) bool { return sameComponent(x, c) }) &&
			slices.ContainsFunc(managers, func(m string) bool { return g.calls(c.ID, m) }) {
			out = append(out, c)
		}
	}
	return out
}

func sameComponent(a, b methodcheck.Component) bool {
	return scenario.Normalize(a.ID) == scenario.Normalize(b.ID)
}

func byID(cs []methodcheck.Component) []methodcheck.Component {
	slices.SortFunc(cs, func(a, b methodcheck.Component) int { return strings.Compare(a.ID, b.ID) })
	return cs
}

// authorizes: a Manager or a Client call carries a principal.
func authorizes(kind string) bool {
	return strings.EqualFold(kind, "manager") || strings.EqualFold(kind, "client")
}

func isBrowserSurface(c methodcheck.Component) bool {
	return c.Kind == "client" && (c.Surface == methodcheck.SurfaceWeb || c.Surface == methodcheck.SurfaceMCPApp)
}

func isMachineSurface(c methodcheck.Component) bool {
	return c.Kind == "client" && (c.Surface == methodcheck.SurfaceREST || c.Surface == methodcheck.SurfaceMCPTools)
}

// declaredSurfaceOps is one contract's operations, in declaration order.
func declaredSurfaceOps(sc methodcheck.ServiceContract, component, kind string) []SurfaceOp {
	out := make([]SurfaceOp, 0, len(sc.Interface.Operations))
	for _, o := range sc.Interface.Operations {
		var a Access = Writes{}
		if o.ReadOnly {
			a = Reads{Blocking: o.Blocking}
		}
		out = append(out, SurfaceOp{Component: component, Op: o.Name, Access: a, Declared: true, Authorizes: authorizes(kind)})
	}
	return out
}

// peerSurfaceOps is a component's declared operations not already in have (every contract that answers for it, by key), then the
// operations the views draw into it that no contract declares.
func peerSurfaceOps(p design, g chains, mc *managerChains, c methodcheck.Component, have map[string]bool) []SurfaceOp {
	var out []SurfaceOp
	for _, sc := range contractsOf(p, c.ID) {
		for _, op := range declaredSurfaceOps(sc, c.ID, c.Kind) {
			if !have[scenario.Normalize(op.Op)] {
				have[scenario.Normalize(op.Op)] = true
				out = append(out, op)
			}
		}
	}
	for _, name := range g.drawnOpsInto(c.ID) {
		if have[scenario.Normalize(name)] || mc.resolvesDeclared(c.ID, name) {
			continue // a name a declared op answers (under Normalize, or a fronted Manager's) is that op
		}
		have[scenario.Normalize(name)] = true
		a, src := accessOf(p, c.ID, name, mc)
		out = append(out, SurfaceOp{Component: c.ID, Op: name, Access: a, Authorizes: authorizes(c.Kind), Undetermined: src == SourceUndetermined})
	}
	return out
}

func shares(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// chains is the System's drawn call chains: every dynamic-view call and every static relationship, as
// directed edges between normalized component ids. Private to Surface; no methodcheck rule walker is
// reused, so a change to a rule's notion of reachability cannot move what a test may call.
type chains struct {
	sys   methodcheck.System
	edges map[string][]string
	// labels are the call labels drawn into a component, in view order.
	labels map[string][]string
}

func newChains(sys methodcheck.System) chains {
	g := chains{sys: sys, edges: map[string][]string{}, labels: map[string][]string{}}
	for _, r := range sys.Relationships {
		g.add(r.From, r.To, "")
	}
	for _, v := range sys.DynamicViews {
		for _, st := range v.Steps {
			for _, c := range st.Calls {
				g.add(c.From, c.To, c.Label)
			}
		}
	}
	return g
}

// add draws one edge between two components of the System; an end that is no component (an actor) draws
// none. A call label into a component is drawn whoever calls (an actor's call draws an op too).
func (g chains) add(from, to, label string) {
	t, okT := findComponent(g.sys, to)
	if !okT {
		return
	}
	tk := scenario.Normalize(t.ID)
	if label != "" {
		g.labels[tk] = append(g.labels[tk], label)
	}
	f, okF := findComponent(g.sys, from)
	if !okF {
		return
	}
	if fk := scenario.Normalize(f.ID); !slices.Contains(g.edges[fk], tk) {
		g.edges[fk] = append(g.edges[fk], tk)
	}
}

func (g chains) calls(from, to string) bool {
	return slices.Contains(g.edges[scenario.Normalize(from)], scenario.Normalize(to))
}

// resourcesFrom is the Resources (by normalized id) the chains reach from the component.
func (g chains) resourcesFrom(id string) map[string]bool {
	out := map[string]bool{}
	start := scenario.Normalize(id)
	visited := map[string]bool{start: true}
	stack := []string{start}
	for len(stack) > 0 {
		k := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, next := range g.edges[k] {
			if visited[next] {
				continue
			}
			visited[next] = true
			if c, ok := findComponent(g.sys, next); ok && c.Kind == "resource" {
				out[next] = true
			}
			stack = append(stack, next)
		}
	}
	return out
}

// managersCalledBy is the Managers the component calls directly.
func (g chains) managersCalledBy(id string) []string {
	var out []string
	for _, next := range g.edges[scenario.Normalize(id)] {
		if c, ok := findComponent(g.sys, next); ok && c.Kind == "manager" {
			out = append(out, c.ID)
		}
	}
	return out
}

// drawnOpsInto is the operation names the call labels into the component lead with, in first-seen order.
func (g chains) drawnOpsInto(id string) []string {
	var out []string
	for _, label := range g.labels[scenario.Normalize(id)] {
		for _, o := range scenario.LabelOpNames(label) {
			if !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
	}
	return out
}

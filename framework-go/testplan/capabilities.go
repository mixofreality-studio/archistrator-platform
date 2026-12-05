package testplan

import (
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// HarnessCapabilities is the typed platform table of what the generated test harness can execute. The
// discharge constructors consult it (Discharges), so a discharge the harness cannot execute is never
// offered; the environment steps consult it where Env is offered (a FailNext only on a component with a
// fault seam, an AdvanceClock only with clock control). With seeding gone, it has no seed kinds.
type HarnessCapabilities struct {
	// FaultSeam is, per System component id, whether a FailNext seam exists.
	FaultSeam map[string]bool
	// Clock is whether the harness controls the clock.
	Clock bool
	// BrowserEntry is, per browser surface, the route a browser test enters at. A surface is the contract
	// that owns a UI design, by key: one component's facets (webClient, webClientBilling, …) each own a
	// design and enter at its own first route.
	BrowserEntry map[string]string
}

// DefaultCapabilities is the platform harness over a project: a fault seam on every non-Engine component
// whose contract declares an operation with Error (an Engine holds no seam: it is pure); clock control;
// and, per browser surface (a contract of a web or mcpApp component, by key), the first route of the UI
// design it owns.
func DefaultCapabilities(p methodcheck.Project) HarnessCapabilities {
	return HarnessCapabilities{FaultSeam: faultSeams(p), Clock: true, BrowserEntry: browserEntries(p)}
}

// faultSeams is every non-Engine component (System id, else the contract's component) whose contract
// declares an operation with Error.
func faultSeams(p methodcheck.Project) map[string]bool {
	out := map[string]bool{}
	sys, committed, err := p.System()
	hasSystem := err == nil && committed
	for k, sc := range p.ServiceContracts {
		if !slices.ContainsFunc(sc.Interface.Operations, func(o methodcheck.ContractOperation) bool { return o.Error }) {
			continue
		}
		id, kind := subjectComponentID(p, k), sc.Layer
		if c, found := findComponent(sys, id); hasSystem && found {
			kind = c.Kind
		}
		if !strings.EqualFold(kind, "engine") {
			out[id] = true
		}
	}
	return out
}

// browserEntries is, per contract of a browser component (web, mcpApp) of the System, by contract key,
// the first route of the UI design that contract owns (firstRoute).
func browserEntries(p methodcheck.Project) map[string]string {
	out := map[string]string{}
	sys, committed, err := p.System()
	if err != nil || !committed {
		return out
	}
	for key, sc := range p.ServiceContracts {
		target := sc.Component
		if target == "" {
			target = key
		}
		c, found := findComponent(sys, target)
		if !found || !isBrowserSurface(c) {
			continue
		}
		if route := firstRoute(p, key, target, c); route != "" {
			out[key] = route
		}
	}
	return out
}

// firstRoute is the first screen route of the UI design contract key owns (methodcheck.FindUIDesign).
// The design is found by the contract key; a component's own contract (not a facet) may also own it
// under the component's id or name. A facet never borrows its component's design, so it never enters at
// another surface's route. Candidates are tried in that order; one whose design records no route yields
// to the next.
func firstRoute(p methodcheck.Project, key, target string, c methodcheck.Component) string {
	candidates := []string{key}
	if scenario.Normalize(target) == scenario.Normalize(key) {
		candidates = append(candidates, c.ID, c.Name)
	}
	for _, name := range candidates {
		d, ok := methodcheck.FindUIDesign(p, name)
		if !ok {
			continue
		}
		for _, s := range d.Screens {
			if s.Route != "" {
				return s.Route
			}
		}
	}
	return ""
}

// capability is what a discharge needs of the harness beyond calling a contract operation.
type capability int

const (
	capNone capability = iota
	capBrowserEntry
)

// needs is the capability a discharge needs. One exhaustive switch: a new Discharge variant must say.
func needs(d Discharge) capability {
	switch d.(type) {
	case ProbeVia, ResponseIsReply, MintBySetup, PrincipalFor:
		return capNone
	case UIObserve:
		return capBrowserEntry
	}
	return capNone
}

// executes: the harness can execute discharge d in a test of contract contractKey. A browser discharge
// needs that surface's own entry route, never another facet's.
func (h HarnessCapabilities) executes(contractKey string, d Discharge) bool {
	switch needs(d) {
	case capNone:
		return true
	case capBrowserEntry:
		return h.BrowserEntry[contractKey] != ""
	}
	return false
}

package testplan

import (
	"reflect"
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
	// MCPAppAcceptanceHost is whether the harness has an MCP host an acceptance run can drive an MCP App
	// in. Without one, an acceptance variant through an MCP App is skipped by the platform (NoHost).
	MCPAppAcceptanceHost bool
}

// DefaultCapabilities is the platform harness over a project: a fault seam on every non-Engine component
// whose contract declares an operation with Error (an Engine holds no seam: it is pure); clock control;
// and, per browser surface (a contract of a web or mcpApp component, by key), the first route of the UI
// design it owns.
func DefaultCapabilities(p methodcheck.Project) HarnessCapabilities {
	return newDesign(p).capabilities()
}

// faultSeams is every non-Engine component (System id, else the contract's component) whose contract
// declares an operation with Error.
func faultSeams(p design) map[string]bool {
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
// the first route of the UI design that contract owns (surfaceDesigns, first one recording a route).
func browserEntries(p design) map[string]string {
	out := map[string]string{}
	for key := range p.ServiceContracts {
		if route := firstRoute(surfaceDesigns(p, key)); route != "" {
			out[key] = route
		}
	}
	return out
}

// firstRoute is the first screen route of the first design that records one.
func firstRoute(designs []methodcheck.UIDesignRecord) string {
	for _, d := range designs {
		for _, s := range d.Screens {
			if s.Route != "" {
				return s.Route
			}
		}
	}
	return ""
}

// surfaceDesigns is the UI designs (methodcheck.FindUIDesign) contract key may own, in candidate order,
// when it is a contract of a browser component (web, mcpApp) of the System; else none. The design is
// found by the contract key; a component's own contract (not a facet) may also own it under the
// component's id or name. A facet never borrows its component's design, so it never enters at another
// surface's route.
func surfaceDesigns(p design, key string) []methodcheck.UIDesignRecord {
	sys, committed, err := p.System()
	if err != nil || !committed {
		return nil
	}
	sc := p.ServiceContracts[key]
	target := sc.Component
	if target == "" {
		target = key
	}
	c, found := findComponent(sys, target)
	if !found || !isBrowserSurface(c) {
		return nil
	}
	candidates := []string{key}
	if scenario.Normalize(target) == scenario.Normalize(key) {
		candidates = append(candidates, c.ID, c.Name)
	}
	var out []methodcheck.UIDesignRecord
	for _, name := range candidates {
		d, ok := methodcheck.FindUIDesign(p.Project, name)
		// The candidates may name one design (FindUIDesign matches loosely): each design is listed once.
		if ok && !slices.ContainsFunc(out, func(x methodcheck.UIDesignRecord) bool { return reflect.DeepEqual(x, d) }) {
			out = append(out, d)
		}
	}
	return out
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

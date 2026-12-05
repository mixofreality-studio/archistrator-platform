package testplan

import (
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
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
	// BrowserEntry is, per browser surface (System component id), the route a browser test enters at.
	BrowserEntry map[string]string
}

// DefaultCapabilities is the platform harness over a project: a fault seam on every non-Engine component
// whose contract declares an operation with Error (an Engine holds no seam: it is pure); clock control;
// and, per browser surface (web, mcpApp), the first route of its UI design.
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

// browserEntries is, per browser surface (web, mcpApp) of the System, the first route of its UI design.
func browserEntries(p methodcheck.Project) map[string]string {
	out := map[string]string{}
	sys, committed, err := p.System()
	if err != nil || !committed {
		return out
	}
	for _, c := range sys.Components {
		if !isBrowserSurface(c) {
			continue
		}
		if route := firstRoute(p, c); route != "" {
			out[c.ID] = route
		}
	}
	return out
}

// firstRoute is the first screen route of the browser surface's UI design, found by its id, then its
// name, then its contract key (methodcheck.FindUIDesign), or "" when none is recorded.
func firstRoute(p methodcheck.Project, c methodcheck.Component) string {
	for _, name := range []string{c.ID, c.Name, c.ContractKey} {
		if name == "" {
			continue
		}
		d, ok := methodcheck.FindUIDesign(p, name)
		if !ok {
			continue
		}
		for _, s := range d.Screens {
			if s.Route != "" {
				return s.Route
			}
		}
		return ""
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

// executes: the harness can execute discharge d in a test of System component self.
func (h HarnessCapabilities) executes(self string, d Discharge) bool {
	switch needs(d) {
	case capNone:
		return true
	case capBrowserEntry:
		return h.BrowserEntry[self] != ""
	}
	return false
}

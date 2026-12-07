package testplan

import (
	"fmt"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// Analysis is one project under the existential design gates: every scope it judges shares one
// derivation of the project (the decoded System, the scenario input and its derived scenarios, the
// harness capabilities, each contract's surface and the Manager chain verdicts). A whole-document gate
// (validate.Run) judges every scope of one project through one Analysis; Unsatisfiable(p, scope) is a
// fresh Analysis per call. An Analysis is not safe for concurrent use.
type Analysis struct{ d design }

// NewAnalysis is an Analysis of p. Nothing is derived until a scope needs it.
func NewAnalysis(p methodcheck.Project) *Analysis { return &Analysis{d: newDesign(p)} }

// Unsatisfiable is Unsatisfiable(p, scope) over the analysis's shared derivation.
func (a *Analysis) Unsatisfiable(scope Scope) []Finding { return unsatisfiable(a.d, scope) }

// Form is Form(p, key) over the analysis's shared derivation, the acceptance plan's key included: a
// reader forming every plan of one project (its stale plans) derives the project once.
func (a *Analysis) Form(key string) (PlanForm, error) {
	return planFormWith(a.d, key, a.d.capabilities())
}

// Acceptance is the acceptance plan's design findings, whether or not a plan is recorded: a variant whose
// browser steps two actors make (RUNAS-E/browser-actors, the use cases'), an outcome told elsewhere that no
// read observes (OBS-E/no-reader, the contract's detailed design), and the variants the platform skips
// (OBS/no-host Warnings, the platform's). Nil when the design has no residual acceptance variant.
func (a *Analysis) Acceptance() []Finding { return acceptanceDesign(a.d) }

// BrowserSurface: contract contractKey answers for a browser surface (a web or mcpApp component of the
// committed System), the only contracts a UIDesignScope can judge: any other contract's replies are
// machine replies, so its UIDesignScope has no findings of its own.
func (a *Analysis) BrowserSurface(contractKey string) bool { return a.d.browserSurface(contractKey) }

// design is a project under one Analysis: the project and the memo of what is derived from it. Copies
// share the memo, so every function handed a design derives each fact once. It shadows
// methodcheck.Project.System with the memoized decode.
type design struct {
	methodcheck.Project
	m *memo
}

// memo is the derivations of one project, each computed on first use. A memoized value is shared: no
// reader may mutate it.
type memo struct {
	sys struct {
		done, committed bool
		v               methodcheck.System
		err             error
	}
	input struct {
		done bool
		v    scenario.Input
		err  error
	}
	report struct {
		done bool
		v    scenario.Report
		err  error
	}
	drawn struct {
		done bool
		v    scenario.Input
		err  error
	}
	caps     *HarnessCapabilities
	surfaces map[string][]SurfaceOp
	minted   map[string]map[Def]bool
	managers *managerChains
	graph    *chains
}

func newDesign(p methodcheck.Project) design {
	return design{Project: p, m: &memo{surfaces: map[string][]SurfaceOp{}, minted: map[string]map[Def]bool{}}}
}

// System is the project's System, decoded once.
func (d design) System() (methodcheck.System, bool, error) {
	s := &d.m.sys
	if !s.done {
		s.done = true
		s.v, s.committed, s.err = d.Project.System()
	}
	return s.v, s.committed, s.err
}

// scenarioInput is methodcheck.ScenarioInput of the project, built once.
func (d design) scenarioInput() (scenario.Input, error) {
	s := &d.m.input
	if !s.done {
		s.done = true
		s.v, s.err = methodcheck.ScenarioInput(d.Project)
	}
	return s.v, s.err
}

// derived is the project's scenarios (scenario.DeriveReport over scenarioInput), derived once. The error
// is newSubject's: the input or the derivation failed.
func (d design) derived() (scenario.Input, scenario.Report, error) {
	in, err := d.scenarioInput()
	if err != nil {
		return in, scenario.Report{}, fmt.Errorf("testplan: scenario input: %w", err)
	}
	s := &d.m.report
	if !s.done {
		s.done = true
		s.v, s.err = scenario.DeriveReport(in)
	}
	if s.err != nil {
		return in, scenario.Report{}, fmt.Errorf("testplan: derive scenarios: %w", s.err)
	}
	return in, s.v, nil
}

// drawnInput is drawnInputOf the project and its System, built once. Callers read it only from a
// committed System.
func (d design) drawnInput() (scenario.Input, error) {
	s := &d.m.drawn
	if !s.done {
		s.done = true
		sys, _, _ := d.System()
		s.v, s.err = drawnInputOf(d, sys)
	}
	return s.v, s.err
}

// capabilities is DefaultCapabilities of the project, built once.
func (d design) capabilities() HarnessCapabilities {
	if d.m.caps == nil {
		h := HarnessCapabilities{FaultSeam: faultSeams(d), Clock: true, BrowserEntry: browserEntries(d)}
		d.m.caps = &h
	}
	return *d.m.caps
}

// surface is Surface of contract contractKey, built once per key.
func (d design) surface(contractKey string) []SurfaceOp {
	if s, ok := d.m.surfaces[contractKey]; ok {
		return s
	}
	s := surfaceOf(d, contractKey)
	d.m.surfaces[contractKey] = s
	return s
}

// layerMinted is layerMintedOf kind, built once per kind.
func (d design) layerMinted(kind string) map[Def]bool {
	if ids, ok := d.m.minted[kind]; ok {
		return ids
	}
	ids := layerMintedOf(d, kind)
	d.m.minted[kind] = ids
	return ids
}

// managerChains is the project's Manager chain classifier, shared: its verdict of a Manager depends on
// the project alone.
func (d design) managerChains() *managerChains {
	if d.m.managers == nil {
		d.m.managers = newManagerChains(d)
	}
	return d.m.managers
}

// chains is newChains of the project's System, built once. A System that is not committed or does not
// decode has no chains: callers read one only from a committed System.
func (d design) chains() chains {
	if d.m.graph == nil {
		sys, _, _ := d.System()
		g := newChains(sys)
		d.m.graph = &g
	}
	return *d.m.graph
}

// browserComponent: component (a System component id, as a SurfaceOp names it) is a browser surface (a
// web or mcpApp component) of the committed System.
func (d design) browserComponent(component string) bool {
	sys, committed, err := d.System()
	if err != nil || !committed {
		return false
	}
	c, found := findComponent(sys, component)
	return found && isBrowserSurface(c)
}

// browserSurface: contract contractKey's component (its `component`, else its key) is a browser surface
// of the committed System, exactly as newSubject reads it (subject.browser).
func (d design) browserSurface(contractKey string) bool {
	sc, ok := d.ServiceContracts[contractKey]
	if !ok {
		return false
	}
	target := sc.Component
	if target == "" {
		target = contractKey
	}
	sys, committed, err := d.System()
	if err != nil || !committed {
		return false
	}
	c, found := findComponent(sys, target)
	return found && isBrowserSurface(c)
}

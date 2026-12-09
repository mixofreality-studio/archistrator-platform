package testgen

import (
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// TestProbeTarget_SiblingFacet: a probe (or setup) of an op a sibling facet of the plan's own component
// declares is made on that facet's own contract, through its scenariocompose constructor; an op of the
// plan's own contract is the subject; another component's op its contract (facetKey).
func TestProbeTarget_SiblingFacet(t *testing.T) {
	contract := func(component, iface, layer, pkg string, ops ...string) methodcheck.ServiceContract {
		sc := methodcheck.ServiceContract{Component: component, Layer: layer, GoPackage: pkg}
		sc.Interface.Name, sc.Interface.Layer = iface, layer
		for _, op := range ops {
			sc.Interface.Operations = append(sc.Interface.Operations, methodcheck.ContractOperation{Name: op, Error: true})
		}
		return sc
	}
	contracts := map[string]methodcheck.ServiceContract{
		"ledgerManager":      contract("ledgerManager", "LedgerManager", "Manager", "internal/manager/ledger", "PostEntry"),
		"ledgerManagerAudit": contract("ledgerManager", "LedgerManagerAudit", "Manager", "internal/manager/ledgeraudit", "ListEntries"),
		"reportManager":      contract("reportManager", "ReportManager", "Manager", "internal/manager/report", "BuildReport"),
	}
	g := &goEmit{cfg: Config{ModulePath: "example.com/app"}, goPkg: "internal/manager/ledger", pkg: "ledger",
		contracts: contracts, aliases: map[string]string{}, imports: map[string]bool{}}
	plan := componentPlan{Key: "ledgerManager", Contract: contracts["ledgerManager"]}
	for _, c := range []struct{ component, op, key, recv string }{
		{"ledger-manager", "PostEntry", "ledgerManager", "subject"},
		{"ledger-manager", "ListEntries", "ledgerManagerAudit", "scenariocompose.NewLedgerManagerAudit(t, h)"},
		{"report-manager", "BuildReport", "reportManager", "scenariocompose.NewReportManager(t, h)"},
	} {
		if key := facetKey(contracts, c.component, c.op); key != c.key {
			t.Errorf("facetKey(%s, %s) = %q, want %q", c.component, c.op, key, c.key)
		}
		tgt, recv, err := g.probeTarget(plan, c.component, c.op)
		if err != nil || tgt.key != c.key || recv != c.recv {
			t.Errorf("probeTarget(%s, %s) = %s via %q (%v), want %s via %q", c.component, c.op, tgt.key, recv, err, c.key, c.recv)
		}
	}
	if key := facetKey(contracts, "ledger-manager", "NoSuchOp"); key != "" {
		t.Errorf("facetKey of an op no facet declares = %q, want none", key)
	}
}

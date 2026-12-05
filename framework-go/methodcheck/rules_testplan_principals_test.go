package methodcheck

import (
	"strings"
	"testing"
)

// rules_testplan_principals_test.go: principals are keyed by the originating actor, also when the
// stimulus reaches a Manager from a Client (TP-PRINCIPAL, TP-PRINCIPAL-RESOLVES).

// throughClientProject is tp2_clean with the customer's calls into the Managers made by the
// shop client the customer calls first, as a real design draws them.
func throughClientProject(t *testing.T) Project {
	t.Helper()
	p := loadProject(t, "tp2_clean.json")
	sys, _, err := p.System()
	if err != nil {
		t.Fatal(err)
	}
	rerouted := 0
	for _, v := range sys.DynamicViews {
		for _, st := range v.Steps {
			viaClient := false
			for i := range st.Calls {
				switch c := &st.Calls[i]; {
				case c.From == "customer" && c.To == "shop-client":
					viaClient = true
				case viaClient && c.From == "customer":
					c.From = "shop-client"
					rerouted++
				}
			}
		}
	}
	if rerouted == 0 {
		t.Fatal("fixture: no manager call follows a client call")
	}
	return withSystem(t, p, sys)
}

func setPrincipals(p Project, comp string, principals map[string]TestPrincipal) {
	rec := p.PhaseArtifacts.TestPlan[comp]
	rec.Principals = principals
	p.PhaseArtifacts.TestPlan[comp] = rec
}

func ruleMessagesWith(fs []Finding, id RuleID, substr string) int {
	n := 0
	for _, f := range fs {
		if f.RuleID == id && f.Severity == SeverityError && strings.Contains(f.Message, substr) {
			n++
		}
	}
	return n
}

func TestTP_PrincipalResolves_CorrectPlanIsSilent(t *testing.T) {
	fs := runTP(t, throughClientProject(t))
	wantRules(t, fs, ruleTPPrincipal, 0)
	wantRules(t, fs, ruleTPPrincipalResolves, 0)
}

// A Manager plan is held to principals, so TP-PRINCIPAL owns the missing actor: its steps are not
// reported a second time.
func TestTP_PrincipalResolves_ManagerPlanMissingAnActor(t *testing.T) {
	p := throughClientProject(t)
	setPrincipals(p, "billingManager", map[string]TestPrincipal{})
	fs := runTP(t, p)
	wantRules(t, fs, ruleTPPrincipal, 1)
	wantRules(t, fs, ruleTPPrincipalResolves, 0)
	if ruleMessagesWith(fs, ruleTPPrincipal, `billingManager: actor "customer"`) != 1 {
		t.Errorf("TP-PRINCIPAL names the plan and the actor:\n%s", dumpFindings(fs))
	}
}

// An Engine plan needs no principal of its own, but a probe without `as` into a Manager runs as the
// stimulus's actor: TP-PRINCIPAL does not hold the plan to it, so TP-PRINCIPAL-RESOLVES does.
func TestTP_PrincipalResolves_EnginePlanProbesAManager(t *testing.T) {
	p := asEngine(t, throughClientProject(t), "billing-manager")
	setPrincipals(p, "billingManager", nil)
	st := &binding(t, p, "billingManager", "process-order-P2").Steps[0]
	st.Probes = append(st.Probes, Probe{Component: "orderManager", Operation: "GetOrder"})
	fs := runTP(t, p)
	wantRules(t, fs, ruleTPPrincipal, 0)
	wantRules(t, fs, ruleTPPrincipalResolves, 1)
	for _, want := range []string{"billingManager process-order-P2 step 1", "customer", "anonymously"} {
		if ruleMessagesWith(fs, ruleTPPrincipalResolves, want) != 1 {
			t.Errorf("TP-PRINCIPAL-RESOLVES must name %q:\n%s", want, dumpFindings(fs))
		}
	}
}

func TestTP_PrincipalResolves_PlanKeyedByClientIds(t *testing.T) {
	p := throughClientProject(t)
	setPrincipals(p, "billingManager", map[string]TestPrincipal{"shop-client": {Subject: "s"}})
	fs := runTP(t, p)
	wantRules(t, fs, ruleTPPrincipal, 1)
	wantRules(t, fs, ruleTPPrincipalResolves, 1) // the key only: TP-PRINCIPAL owns the missing actor
	if n := ruleMessagesWith(fs, ruleTPPrincipalResolves, `"shop-client"`); n != 1 {
		t.Errorf("want one finding for the key shop-client, got %d:\n%s", n, dumpFindings(fs))
	}
	if ruleMessagesWith(fs, ruleTPPrincipalResolves, "keyed by the originating actor, not a calling component") != 1 {
		t.Errorf("the key finding says what a key is:\n%s", dumpFindings(fs))
	}
}

// An arrange contractCall's `as` makes its principal a used key.
func TestTP_PrincipalResolves_ArrangeAsUsesAKey(t *testing.T) {
	p := throughClientProject(t)
	rec := p.PhaseArtifacts.TestPlan["billingManager"]
	rec.Principals["auditor"] = TestPrincipal{Subject: "a"}
	p.PhaseArtifacts.TestPlan["billingManager"] = rec
	wantRules(t, runTP(t, p), ruleTPPrincipalResolves, 1)
	binding(t, p, "billingManager", "process-order-P2").Arrange = []ArrangeCall{ContractCall{
		Component: "billingManager", Operation: "GetInvoice", As: "auditor",
		Inputs: []TestArg{{Name: "invoiceId", Value: lit("inv-o-2")}},
	}}
	wantRules(t, runTP(t, p), ruleTPPrincipalResolves, 0)
}

// asEngine returns p with the System component id redrawn as an Engine.
func asEngine(t *testing.T, p Project, id string) Project {
	t.Helper()
	sys, _, err := p.System()
	if err != nil {
		t.Fatal(err)
	}
	for i := range sys.Components {
		if sys.Components[i].ID == id {
			sys.Components[i].Layer, sys.Components[i].Kind = "engine", "engine"
		}
	}
	return withSystem(t, p, sys)
}

// An Engine reads no principal: its plan needs none.
func TestTP_Principal_EnginePlanNeedsNone(t *testing.T) {
	p := asEngine(t, throughClientProject(t), "billing-manager")
	setPrincipals(p, "billingManager", nil)
	// shopClient's and orderManager's probes into billingManager are probes into an Engine now
	fs := runTP(t, p)
	wantRules(t, fs, ruleTPPrincipal, 0)
	wantRules(t, fs, ruleTPPrincipalResolves, 0)
}

func TestTP_PrincipalResolves_IsRegistered(t *testing.T) {
	if !emittedRuleIDs()[ruleTPPrincipalResolves] {
		t.Errorf("%s is emitted but not in emittedRuleIDs", ruleTPPrincipalResolves)
	}
}

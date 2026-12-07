package methodcheck

import (
	"encoding/json"
	"strings"
	"testing"
)

// rules_contract_test.go exercises the design rules over the contracts over testdata/contract_design.json:
// a two-use-case project (process-order with an accepted / rejected branch and a payment; track-order
// with two reads) whose two managers carry contracts every dynamic view reaches. Every test mutates that
// baseline in place and counts the findings it expects.

// wantRules asserts exactly n findings carry rule id.
func wantRules(t *testing.T, fs []Finding, id RuleID, n int) {
	t.Helper()
	if got := countRule(fs, id); got != n {
		t.Fatalf("%s: got %d findings, want %d\n%s", id, got, n, dumpFindings(fs))
	}
}

func countRule(fs []Finding, id RuleID) int {
	n := 0
	for _, f := range fs {
		if f.RuleID == id {
			n++
		}
	}
	return n
}

func dumpFindings(fs []Finding) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(string(f.RuleID))
		b.WriteString(" ")
		b.WriteString(severityLabel(f.Severity))
		b.WriteString(": ")
		b.WriteString(f.Message)
		b.WriteString("\n")
	}
	return b.String()
}

// runContract is the contract rules over p's derived scenarios.
func runContract(t *testing.T, p Project) []Finding {
	t.Helper()
	all, err := DeriveScenarios(p)
	if err != nil {
		t.Fatalf("DeriveScenarios: %v", err)
	}
	return contractFindings(p, all)
}

// validated is ValidateProject over p, which must not fail.
func validated(t *testing.T, p Project) []Finding {
	t.Helper()
	fs, err := ValidateProject(p, ValidateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func withOp(p Project, contract, op string) {
	sc := p.ServiceContracts[contract]
	sc.Interface.Operations = append(sc.Interface.Operations, ContractOperation{Name: op, Params: []ContractParam{}})
	p.ServiceContracts[contract] = sc
}

// uncommit drops the committed slot of kind from p.
func uncommit(t *testing.T, p Project, kind int) {
	t.Helper()
	for k, s := range p.Slots {
		if s.Kind == kind {
			s.Status = reviewCommitted - 1 // awaiting review
			p.Slots[k] = s
			return
		}
	}
	t.Fatalf("fixture has no slot of kind %d", kind)
}

// setSlotModel rewrites the committed model of kind through a generic JSON edit.
func setSlotModel(t *testing.T, p Project, kind int, edit func(map[string]any)) {
	t.Helper()
	for k, s := range p.Slots {
		if s.Kind != kind {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(s.Model, &m); err != nil {
			t.Fatalf("decode slot %d: %v", kind, err)
		}
		edit(m)
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("encode slot %d: %v", kind, err)
		}
		s.Model = raw
		p.Slots[k] = s
		return
	}
	t.Fatalf("fixture has no slot of kind %d", kind)
}

// The clean design has no contract finding: every op is reached and no Client is uncontracted.
func TestContract_CleanDesignIsClean(t *testing.T) {
	if fs := runContract(t, loadProject(t, "contract_design.json")); len(fs) != 0 {
		t.Fatalf("clean design produced findings:\n%s", dumpFindings(fs))
	}
}

// CONTRACT-OP-REACHED is the A5 ruling (every API has a use case) and is an Error: an op no
// dynamic view calls blocks the project. The message names the contract, the op and
// the fix.
func TestContract_OpReached_DeadOpIsError(t *testing.T) {
	p := loadProject(t, "contract_design.json")
	withOp(p, "billingManager", "Unreached")
	fs := runContract(t, p)
	wantRules(t, fs, ruleContractOpReached, 1)
	f := fs[0]
	if f.Severity != SeverityError {
		t.Fatalf("CONTRACT-OP-REACHED must be an Error (every API has a use case), got %s", severityLabel(f.Severity))
	}
	for _, want := range []string{"billingManager", "Unreached", "add the op's call to a use case's dynamic view, or delete the op"} {
		if !strings.Contains(f.Message, want) {
			t.Fatalf("CONTRACT-OP-REACHED message must contain %q: %s", want, f.Message)
		}
	}
	if f.Location == nil || f.Location.Section != "serviceContracts.billingManager" {
		t.Fatalf("CONTRACT-OP-REACHED must locate the contract: %+v", f.Location)
	}
}

// The same op, once a use case's dynamic view calls it, is reached: no finding.
func TestContract_OpReached_CalledFromDynamicViewIsClean(t *testing.T) {
	p := loadProject(t, "contract_design.json")
	withOp(p, "orderManager", "CancelOrder")
	wantRules(t, runContract(t, p), ruleContractOpReached, 1)

	setSlotModel(t, p, kindSystem, func(m map[string]any) {
		views := m["dynamicViews"].([]any)
		uc2 := views[1].(map[string]any)
		steps := uc2["steps"].([]any)
		ask := steps[0].(map[string]any)
		ask["calls"] = append(ask["calls"].([]any), map[string]any{
			"from": "customer", "to": "order-manager", "mode": "sync", "label": "CancelOrder", "alt": nil,
		})
	})
	if fs := runContract(t, p); countRule(fs, ruleContractOpReached) > 0 {
		t.Fatalf("an op a dynamic view calls must be reached:\n%s", dumpFindings(fs))
	}
}

// Ordering edge: before slot 4 (core use cases) AND slot 5 (system) are both
// committed there are no scenarios at all, so every contract would read as unreached.
// A contract written before the architecture exists is not a defect: the rule is
// silent until both slots are committed.
func TestContract_OpReached_SilentBeforeArchitecture(t *testing.T) {
	for _, kind := range []int{kindCoreUseCases, kindSystem} {
		p := loadProject(t, "contract_design.json")
		withOp(p, "orderManager", "CancelOrder")
		uncommit(t, p, kind)
		if fs := runContract(t, p); countRule(fs, ruleContractOpReached) > 0 {
			t.Fatalf("slot %d uncommitted: CONTRACT-OP-REACHED must not fire before the architecture exists:\n%s", kind, dumpFindings(fs))
		}
	}
}

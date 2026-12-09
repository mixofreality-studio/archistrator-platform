package methodcheck

import (
	"encoding/json"
	"strings"
	"testing"
)

// A read-only operation named for a long poll (Subscribe, Await, Wait leading its name) must say whether
// it blocks: the gates trust the declared flag of a contracted operation and never its name, so a long
// poll left undeclared is offered as a probe that hangs the test. Declaring blocking either way clears it.
func TestContractBlockingDeclared(t *testing.T) {
	for _, c := range []struct {
		name string
		op   string
		want bool
	}{
		{"read-only long poll, blocking undeclared", `{"name":"Subscribe","params":[],"error":true,"readOnly":true}`, true},
		{"a verb followed by a word", `{"name":"AwaitInvoice","params":[],"error":true,"readOnly":true}`, true},
		{"declared blocking", `{"name":"Subscribe","params":[],"error":true,"readOnly":true,"blocking":true}`, false},
		{"declared non-blocking", `{"name":"WaitList","params":[],"error":true,"readOnly":true,"blocking":false}`, false},
		{"a write", `{"name":"Subscribe","params":[],"error":true}`, false},
		{"no polling verb", `{"name":"Subscriber","params":[],"error":true,"readOnly":true}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var op ContractOperation
			if err := json.Unmarshal([]byte(c.op), &op); err != nil {
				t.Fatal(err)
			}
			p := Project{ServiceContracts: map[string]ServiceContract{"bus": {Layer: "Utility", Interface: ContractInterface{Name: "Bus", Layer: "utility", Operations: []ContractOperation{op}}}}}
			fs := contractBlockingFindings(p)
			if got := len(fs) == 1; got != c.want || len(fs) > 1 {
				t.Fatalf("findings = %v, want a finding: %v", fs, c.want)
			}
			if c.want && (fs[0].RuleID != ruleContractBlockingDeclared || fs[0].Severity != SeverityError || !strings.Contains(fs[0].Message, `"blocking"`)) {
				t.Errorf("finding = %+v, want an Error of %s whose remedy is to declare blocking", fs[0], ruleContractBlockingDeclared)
			}
		})
	}
	// A contract built in Go declares what it sets: an operation set blocking is declared.
	p := Project{ServiceContracts: map[string]ServiceContract{"bus": {Interface: ContractInterface{Operations: []ContractOperation{{Name: "Subscribe", ReadOnly: true, Blocking: true}}}}}}
	if fs := contractBlockingFindings(p); len(fs) != 0 {
		t.Errorf("an operation set blocking in Go: %v, want none", fs)
	}
}

// PollingOperation is the one name list: the verb itself, or the verb then a capitalised word.
func TestPollingOperation(t *testing.T) {
	for name, want := range map[string]bool{"Subscribe": true, "WaitForInvoice": true, "Await": true, "Waiter": false, "GetSequence": false} {
		if got := PollingOperation(name); got != want {
			t.Errorf("PollingOperation(%q) = %v, want %v", name, got, want)
		}
	}
}

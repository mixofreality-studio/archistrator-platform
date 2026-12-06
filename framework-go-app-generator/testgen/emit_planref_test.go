package testgen

import (
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// A plan literal (a ref into another component's plan) is the acceptance plan's alone, resolved to a
// literal before emission. A client plan's fill cannot reach an emitter with one: Lower refuses it at
// every call, and a generated call never reads one at run time.
func TestPlanLiteralRef_IsAGenerationErrorInClientPlanEmitters(t *testing.T) {
	ref := testplan.Ref{Target: "plan:todoApi:work-the-list-P1/s1/in/title.result"}
	if _, err := appendArg(nil, "title", ref, beforeStep(2)); err == nil || !strings.Contains(err.Error(), "has not run") {
		t.Errorf("Lower must refuse a plan literal in a client plan, got %v", err)
	}
	op := methodcheck.ContractOperation{Name: "AddTodo", Params: []methodcheck.ContractParam{{Name: "title", Schema: []byte(`{"type":"string"}`)}}}
	arg := ArgRef{Name: "title", From: testplan.PlanLiteral{Component: "todoApi", Scenario: "work-the-list-P1", Hole: "work-the-list-P1/s1/in/title"}}
	if _, _, err := inputsJSON(methodcheck.ServiceContract{}, op, []LoweredArg{arg}); err == nil || !strings.Contains(err.Error(), "resolved before emission") {
		t.Errorf("inputsJSON must refuse a plan literal, got %v", err)
	}
}

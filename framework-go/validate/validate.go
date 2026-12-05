// Package validate is the one whole-document gate over a project.json: the methodcheck rules and the
// existential design gates (testplan.Unsatisfiable) at every scope, and the narrower gate a test plan's
// write is held to.
package validate

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Options are the platform facts the gates need and the document cannot carry.
type Options struct {
	Method methodcheck.ValidateOptions
	// Tier1 is the generator-backed check of a filled plan (testgen's). Nil until S6 (Task 6.5), when Run
	// and PlanWriteGate check every recorded plan with it.
	Tier1 func(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding
}

// Result is a gate's findings, typed: callers that route by owner read Plan. ProjectJSON is its flattening.
type Result struct {
	// Method is the methodcheck rules' findings.
	Method []methodcheck.Finding
	// Plan is every testplan finding, with its Owner and Remedies: the ∃ design families now, the ∀ plan
	// families from S6.
	Plan []testplan.Finding
}

// Run is the whole-document gate: methodcheck's rules, then the union of testplan.Unsatisfiable at the
// architecture, at every contract's record and at every UI design's record (each contract key, in key
// order). One cause raised at several scopes is one finding, first occurrence kept, its remedies unioned
// (testplan.Merge). Empty bytes are no project: nothing to validate.
func Run(raw []byte, o Options) (Result, error) {
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		return Result{}, err
	}
	method, err := methodcheck.ValidateProject(p, o.Method)
	if err != nil {
		return Result{}, err
	}
	return Result{Method: method, Plan: designFindings(p)}, nil
}

// designFindings is testplan.Unsatisfiable over every scope of p, merged.
func designFindings(p methodcheck.Project) []testplan.Finding {
	fs := testplan.Unsatisfiable(p, testplan.ArchitectureScope{})
	for _, k := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		fs = append(fs, testplan.Unsatisfiable(p, testplan.ContractScope{Contract: k})...)
		fs = append(fs, testplan.Unsatisfiable(p, testplan.UIDesignScope{Surface: k})...)
	}
	return testplan.Merge(fs)
}

// ProjectJSON is Run flattened: the methodcheck findings, then every testplan finding rendered through
// ToMethodcheck.
func ProjectJSON(raw []byte, o Options) ([]methodcheck.Finding, error) {
	r, err := Run(raw, o)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(r.Method)
	for _, f := range r.Plan {
		out = append(out, f.ToMethodcheck())
	}
	return out, nil
}

// PlanWriteGate is the gate a write of contract's test plan is held to: the document must load and hold a
// plan under phaseArtifacts.testPlan[contract], and the findings returned are only those located in that
// plan. A design finding (the ∃ families, or a methodcheck rule over the design) is the design's to clear,
// so it never blocks a plan write: the whole-document gate reports it.
//
// In S5 "located in the plan" is a methodcheck TP-* or ATP-* finding whose location is the plan
// (phaseArtifacts.testPlan.<contract>), and Plan is empty; from S6 the plan families are located by their
// HoleLocus within the plan.
func PlanWriteGate(raw []byte, contract string, o Options) (Result, error) {
	if len(raw) == 0 {
		return Result{}, fmt.Errorf("validate: no project state to hold the %s test plan", contract)
	}
	if _, err := recordedPlan(raw, contract); err != nil {
		return Result{}, err
	}
	r, err := Run(raw, o)
	if err != nil {
		return Result{}, fmt.Errorf("validate: the document holding the %s test plan does not load: %w", contract, err)
	}
	at := "phaseArtifacts.testPlan." + contract
	var located []methodcheck.Finding
	for _, f := range r.Method {
		id := string(f.RuleID)
		if (strings.HasPrefix(id, "TP-") || strings.HasPrefix(id, "ATP-")) && f.Location != nil && f.Location.Section == at {
			located = append(located, f)
		}
	}
	return Result{Method: located}, nil
}

// recordedPlan is phaseArtifacts.testPlan[contract] of the raw document, read without decoding any plan.
func recordedPlan(raw []byte, contract string) (json.RawMessage, error) {
	var doc struct {
		PhaseArtifacts *struct {
			TestPlan map[string]json.RawMessage `json:"testPlan"`
		} `json:"phaseArtifacts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("validate: the document holding the %s test plan does not load: %w", contract, err)
	}
	if doc.PhaseArtifacts == nil {
		return nil, fmt.Errorf("validate: the document holds no test plan for %s", contract)
	}
	plan, ok := doc.PhaseArtifacts.TestPlan[contract]
	if !ok || len(plan) == 0 || string(plan) == "null" {
		return nil, fmt.Errorf("validate: the document holds no test plan for %s", contract)
	}
	return plan, nil
}

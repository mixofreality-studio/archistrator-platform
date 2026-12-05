// Package validate is the one whole-document gate over a project.json: the methodcheck rules and the
// existential design gates (testplan.Unsatisfiable) at every scope, and the narrower gate a test plan's
// write is held to. Check is that gate as the go test every built app runs.
package validate

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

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
	return run(p, o)
}

// run is Run over the decoded document.
func run(p methodcheck.Project, o Options) (Result, error) {
	method, err := methodcheck.ValidateProject(p, o.Method)
	if err != nil {
		return Result{}, err
	}
	return Result{Method: method, Plan: designFindings(p)}, nil
}

// designFindings is testplan.Unsatisfiable over every scope of p, merged. One testplan.Analysis judges
// every scope, so the project is derived once per run. A UI-design scope is judged only on a browser
// surface: any other contract's replies are machine replies, so its UI-design scope has no findings.
func designFindings(p methodcheck.Project) []testplan.Finding {
	a := testplan.NewAnalysis(p)
	fs := a.Unsatisfiable(testplan.ArchitectureScope{})
	for _, k := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		fs = append(fs, a.Unsatisfiable(testplan.ContractScope{Contract: k})...)
		if a.BrowserSurface(k) {
			fs = append(fs, a.Unsatisfiable(testplan.UIDesignScope{Surface: k})...)
		}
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
	return flatten(r), nil
}

func flatten(r Result) []methodcheck.Finding {
	out := slices.Clone(r.Method)
	for _, f := range r.Plan {
		out = append(out, f.ToMethodcheck())
	}
	return out
}

// GateFindings is the design verdict of Check: the whole-document gate (ProjectJSON) with the spec's
// supported surfaces, then the spec's FindingPolicy when set. A caller that must predict a built app's
// gate runs this and nothing else.
func GateFindings(raw []byte, spec methodcheck.ProjectSpec) ([]methodcheck.Finding, error) {
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		return nil, err
	}
	return gateFindings(p, spec)
}

func gateFindings(p methodcheck.Project, spec methodcheck.ProjectSpec) ([]methodcheck.Finding, error) {
	r, err := run(p, Options{Method: methodcheck.ValidateOptions{SupportedSurfaces: spec.SupportedSurfaces}})
	if err != nil {
		return nil, err
	}
	findings := flatten(r)
	if spec.FindingPolicy != nil {
		findings = spec.FindingPolicy(findings)
	}
	return findings, nil
}

// Check is the Method gate every built app runs (the scaffold's TestMethod): methodcheck.Check with the
// whole-document gate as its design verdict, so the existential design gates (OBS-E, PRE-E, RUNAS-E,
// DISC-E, VALUE) fail the app's CI beside the methodcheck rules, then the arch layer rules and the
// design-to-code alignment. It takes *testing.T, as methodcheck.Check does, because the arch checks it
// runs do.
func Check(t *testing.T, spec methodcheck.ProjectSpec) {
	t.Helper()
	methodcheck.CheckWith(t, spec, func(_ []byte, p methodcheck.Project) ([]methodcheck.Finding, error) {
		return gateFindings(p, spec)
	})
}

// ErrUnloadable is PlanWriteGate's refusal of a document that cannot hold the plan: it does not decode,
// or it holds no plan for the contract. It is no validation failure: there is nothing to validate.
var ErrUnloadable = errors.New("validate: the test plan does not load")

// PlanWriteGate is the gate a write of contract's test plan is held to: the document must load and hold a
// plan under phaseArtifacts.testPlan[contract], and the findings returned are only those located in that
// plan. Only the methodcheck rules run: a design finding (the ∃ families, or a methodcheck rule over the
// design) is the design's to clear, so it never blocks a plan write, and the whole-document gate reports
// it.
//
// A document that does not load is an error wrapping ErrUnloadable; a coherence fault of the methodcheck
// rules (a dependent artifact committed without its prerequisite) is an error that does not.
//
// In S5 "located in the plan" is a methodcheck TP-* or ATP-* finding whose location is the plan
// (phaseArtifacts.testPlan.<contract>), and Plan is empty; from S6 the plan families are located by their
// HoleLocus within the plan.
func PlanWriteGate(raw []byte, contract string, o Options) (Result, error) {
	if len(raw) == 0 {
		return Result{}, fmt.Errorf("%w: no project state to hold the %s test plan", ErrUnloadable, contract)
	}
	if _, err := recordedPlan(raw, contract); err != nil {
		return Result{}, err
	}
	p, _, err := methodcheck.DecodeProject(raw)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %s: %w", ErrUnloadable, contract, err)
	}
	method, err := methodcheck.ValidateProject(p, o.Method)
	if err != nil {
		return Result{}, fmt.Errorf("validate: the methodcheck rules refuse the document holding the %s test plan: %w", contract, err)
	}
	at := "phaseArtifacts.testPlan." + contract
	var located []methodcheck.Finding
	for _, f := range method {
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
		return nil, fmt.Errorf("%w: %s: %w", ErrUnloadable, contract, err)
	}
	if doc.PhaseArtifacts == nil {
		return nil, fmt.Errorf("%w: the document holds no test plan for %s", ErrUnloadable, contract)
	}
	plan, ok := doc.PhaseArtifacts.TestPlan[contract]
	if !ok || len(plan) == 0 || string(plan) == "null" {
		return nil, fmt.Errorf("%w: the document holds no test plan for %s", ErrUnloadable, contract)
	}
	return plan, nil
}

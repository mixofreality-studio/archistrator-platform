// Package validate is the one whole-document gate over a project.json: the methodcheck rules and the
// existential design gates (testplan.Unsatisfiable) at every scope, and the narrower gate a test plan's
// write is held to. Check is that gate as the go test every built app runs.
package validate

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Options are the platform facts the gates need and the document cannot carry.
type Options struct {
	Method methodcheck.ValidateOptions
	// Tier1 binds phase 7 of testplan.Check (the generator's: lower, emit, typecheck) to the document
	// under judgment; testgen.Tier1 is it. framework-go cannot import the generator, so the caller that
	// imports both injects it. Nil, plans are checked through phase 6.
	Tier1 func(raw []byte) func(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding
}

// tier1 is phase 7 bound to raw, nil without the hook.
func (o Options) tier1(raw []byte) func(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding {
	if o.Tier1 == nil {
		return nil
	}
	return o.Tier1(raw)
}

// Result is a gate's findings, typed: callers that route by owner read Plan and Plans. ProjectJSON is its
// flattening.
type Result struct {
	// Method is the methodcheck rules' findings.
	Method []methodcheck.Finding
	// Plan is every design finding (the ∃ families), with its Owner and Remedies.
	Plan []testplan.Finding
	// Plans is, by contract key, every finding of testplan.Check over that contract's recorded plan (the
	// ∀ families, phase 7 included when Options.Tier1 is set), each located by its HoleLocus within the
	// plan. A plan with no finding has no entry.
	Plans map[string][]testplan.Finding
}

// Run is the whole-document gate: methodcheck's rules, then the union of testplan.Unsatisfiable at the
// architecture, at every contract's record and at every UI design's record (each contract key, in key
// order), then testplan.Check over every recorded plan, the acceptance plan under testplan.AcceptanceKey
// among them (Plans; Options.Tier1 bound to raw; the recorded fills resolve its PlanLiterals). One design
// cause raised at several scopes is one finding, first occurrence kept, its remedies unioned
// (testplan.Merge). Empty bytes are no project: nothing to validate.
func Run(raw []byte, o Options) (Result, error) {
	p, ok, err := decodeDesign(raw)
	if err != nil || !ok {
		return Result{}, err
	}
	return run(raw, p, o)
}

// run is Run over the decoded document.
func run(raw []byte, p methodcheck.Project, o Options) (Result, error) {
	method, err := methodcheck.ValidateProject(p, o.Method)
	if err != nil {
		return Result{}, err
	}
	rec, err := readPlans(raw)
	if err != nil {
		return Result{}, err
	}
	co := testplan.CheckOptions{Tier1: o.tier1(raw), Plans: testplan.RecordedFills(raw)}
	plans := rec.judged()
	design := designFindings(p)
	checked := map[string][]testplan.Finding{}
	for _, c := range slices.Sorted(maps.Keys(plans)) {
		if fs := planOwned(testplan.Check(p, c, plans[c], co), design); len(fs) > 0 {
			checked[c] = fs
		}
	}
	return Result{Method: method, Plan: design, Plans: checked}, nil
}

// planOwned is a plan's check findings without those that are the design's: a design-owned finding (the
// use cases', a detailed design's, the architecture's), which the design gate reports and which never
// blocks a plan write, and any finding the design gate already reports (design: the platform's skips of
// acceptance variants).
func planOwned(fs, design []testplan.Finding) []testplan.Finding {
	return slices.DeleteFunc(fs, func(f testplan.Finding) bool {
		return designOwned(f) || slices.ContainsFunc(design, func(d testplan.Finding) bool { return reflect.DeepEqual(d, f) })
	})
}

// designOwned: the finding's owner is a design artifact, not the plan or the platform.
func designOwned(f testplan.Finding) bool {
	switch f.Owner().(type) {
	case testplan.UseCases, testplan.DetailedDesign, testplan.Architecture:
		return true
	case testplan.ThisPlan, testplan.Platform:
	}
	return false
}

// designFindings is testplan.Unsatisfiable over every scope of p, merged. One testplan.Analysis judges
// every scope, so the project is derived once per run. A UI-design scope is judged only on a browser
// surface: any other contract's replies are machine replies, so its UI-design scope has no findings.
func designFindings(p methodcheck.Project) []testplan.Finding {
	a := testplan.NewAnalysis(p)
	fs := append(a.Unsatisfiable(testplan.ArchitectureScope{}), a.Acceptance()...)
	for _, k := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		fs = append(fs, a.Unsatisfiable(testplan.ContractScope{Contract: k})...)
		if a.BrowserSurface(k) {
			fs = append(fs, a.Unsatisfiable(testplan.UIDesignScope{Surface: k})...)
		}
	}
	return testplan.Merge(fs)
}

// ProjectJSON is Run flattened: the methodcheck findings, then every design finding rendered through
// ToMethodcheck, then each plan's findings (in contract key order) located in that plan.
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
	for _, c := range slices.Sorted(maps.Keys(r.Plans)) {
		for _, f := range r.Plans[c] {
			out = append(out, inPlan(c, f))
		}
	}
	return out
}

// inPlan renders a finding of contract c's plan, its location prefixed by the plan's: a hole id is unique
// only within its plan.
func inPlan(c string, f testplan.Finding) methodcheck.Finding {
	m := f.ToMethodcheck()
	loc := *m.Location
	loc.Section = planSection(c) + " " + loc.Section
	m.Location = &loc
	return m
}

// planSection is the methodcheck section of plan c: a contract's, or the acceptance plan's.
func planSection(c string) string {
	if c == testplan.AcceptanceKey {
		return "phaseArtifacts.acceptancePlan"
	}
	return "phaseArtifacts.testPlan." + c
}

// GateFindings is the design verdict of Check: the whole-document gate (ProjectJSON) with the spec's
// supported surfaces, then the spec's FindingPolicy when set. A caller that must predict a built app's
// gate runs this and nothing else.
func GateFindings(raw []byte, spec methodcheck.ProjectSpec) ([]methodcheck.Finding, error) {
	p, ok, err := decodeDesign(raw)
	if err != nil || !ok {
		return nil, err
	}
	return gateFindings(raw, p, spec)
}

func gateFindings(raw []byte, p methodcheck.Project, spec methodcheck.ProjectSpec) ([]methodcheck.Finding, error) {
	r, err := run(raw, p, Options{Method: methodcheck.ValidateOptions{SupportedSurfaces: spec.SupportedSurfaces}})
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
	methodcheck.CheckWith(t, spec, func(raw []byte, p methodcheck.Project) ([]methodcheck.Finding, error) {
		return gateFindings(raw, p, spec)
	})
}

// ErrUnloadable is PlanWriteGate's refusal of a document that cannot hold the plan: it does not decode,
// or it holds no plan for the contract. It is no validation failure: there is nothing to validate.
var ErrUnloadable = errors.New("validate: the test plan does not load")

// PlanWriteGate is the gate a write of contract's test plan is held to: the document must load and hold a
// plan under phaseArtifacts.testPlan[contract] (under phaseArtifacts.acceptancePlan for
// testplan.AcceptanceKey, the acceptance plan), and the findings returned are only those located in that
// plan: testplan.Check over it (Plans[contract], each at its HoleLocus; phase 7 with Options.Tier1 bound
// to raw; the recorded fills resolve the acceptance plan's PlanLiterals), and the methodcheck TP-* and
// ATP-* findings whose location is the plan (planSection). A design finding (the ∃ families, or a methodcheck rule over the
// design) is the design's to clear, so it never blocks a plan write, and the whole-document gate reports
// it: Plan is empty.
//
// A document that does not load is an error wrapping ErrUnloadable; a coherence fault of the methodcheck
// rules (a dependent artifact committed without its prerequisite) is an error that does not. A plan the
// document holds that is no fill loads: Check's decode phase refuses it at its hole.
func PlanWriteGate(raw []byte, contract string, o Options) (Result, error) {
	if len(raw) == 0 {
		return Result{}, fmt.Errorf("%w: no project state to hold the %s test plan", ErrUnloadable, contract)
	}
	rec, err := readPlans(raw)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %s: %w", ErrUnloadable, contract, err)
	}
	plan, ok := rec.judged()[contract]
	if !ok {
		return Result{}, fmt.Errorf("%w: the document holds no test plan for %s", ErrUnloadable, contract)
	}
	p, _, err := decodeDesign(raw)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %s: %w", ErrUnloadable, contract, err)
	}
	method, err := methodcheck.ValidateProject(p, o.Method)
	if err != nil {
		return Result{}, fmt.Errorf("validate: the methodcheck rules refuse the document holding the %s test plan: %w", contract, err)
	}
	r := Result{Method: locatedIn(method, contract)}
	if fs := planOwned(testplan.Check(p, contract, plan, testplan.CheckOptions{Tier1: o.tier1(raw), Plans: testplan.RecordedFills(raw)}), nil); len(fs) > 0 {
		r.Plans = map[string][]testplan.Finding{contract: fs}
	}
	return r, nil
}

// locatedIn is the methodcheck TP-* and ATP-* findings whose location is contract's plan.
func locatedIn(method []methodcheck.Finding, contract string) []methodcheck.Finding {
	at := planSection(contract)
	var located []methodcheck.Finding
	for _, f := range method {
		id := string(f.RuleID)
		if (strings.HasPrefix(id, "TP-") || strings.HasPrefix(id, "ATP-")) && f.Location != nil && f.Location.Section == at {
			located = append(located, f)
		}
	}
	return located
}

// recorded is the plans of a raw document, read without decoding any plan: phaseArtifacts.testPlan by
// contract key, and phaseArtifacts.acceptancePlan. A null or empty entry is no plan.
type recorded struct {
	plans      map[string]json.RawMessage
	acceptance json.RawMessage
}

func readPlans(raw []byte) (recorded, error) {
	var doc struct {
		PhaseArtifacts *struct {
			TestPlan       map[string]json.RawMessage `json:"testPlan"`
			AcceptancePlan json.RawMessage            `json:"acceptancePlan"`
		} `json:"phaseArtifacts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return recorded{}, err
	}
	out := recorded{plans: map[string]json.RawMessage{}}
	if doc.PhaseArtifacts == nil {
		return out, nil
	}
	for c, plan := range doc.PhaseArtifacts.TestPlan {
		if present(plan) {
			out.plans[c] = plan
		}
	}
	if present(doc.PhaseArtifacts.AcceptancePlan) {
		out.acceptance = doc.PhaseArtifacts.AcceptancePlan
	}
	return out, nil
}

func present(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

// judged is every recorded plan by plan key: each contract's, and the acceptance plan's under
// testplan.AcceptanceKey.
func (r recorded) judged() map[string]json.RawMessage {
	out := maps.Clone(r.plans)
	if r.acceptance != nil {
		out[testplan.AcceptanceKey] = r.acceptance
	}
	return out
}

// decodeDesign is methodcheck.DecodeProject over raw without the recorded plans methodcheck's binding
// model does not decode: a fill (or any plan that is no binding record), the acceptance plan's included, is
// testplan.Check's to judge (Plans), and methodcheck's strict record decode would otherwise refuse the
// whole document. Binding records stay, for the TP-* and ATP-* rules.
// TRANSITIONAL: back to methodcheck.DecodeProject in Task 6.7, when methodcheck stops decoding plans.
func decodeDesign(raw []byte) (methodcheck.Project, bool, error) {
	rec, err := readPlans(raw)
	if err != nil || (len(rec.plans) == 0 && rec.acceptance == nil) {
		return methodcheck.DecodeProject(raw) // nothing to drop; DecodeProject reports what does not decode
	}
	kept := map[string]json.RawMessage{}
	for c, plan := range rec.plans {
		var binding methodcheck.TestPlanRecord
		if json.Unmarshal(plan, &binding) == nil {
			kept[c] = plan
		}
	}
	var acc methodcheck.AcceptancePlanRecord
	keepAcceptance := rec.acceptance == nil || json.Unmarshal(rec.acceptance, &acc) == nil
	if len(kept) == len(rec.plans) && keepAcceptance {
		return methodcheck.DecodeProject(raw)
	}
	design, err := withPlans(raw, kept, keepAcceptance)
	if err != nil {
		return methodcheck.Project{}, false, err
	}
	return methodcheck.DecodeProject(design)
}

// withPlans is raw with phaseArtifacts.testPlan replaced by plans and, unless keepAcceptance,
// phaseArtifacts.acceptancePlan dropped (raw holds a phaseArtifacts object).
func withPlans(raw []byte, plans map[string]json.RawMessage, keepAcceptance bool) ([]byte, error) {
	var doc, pa map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(doc["phaseArtifacts"], &pa); err != nil {
		return nil, err
	}
	var err error
	if pa["testPlan"], err = json.Marshal(plans); err != nil {
		return nil, err
	}
	if !keepAcceptance {
		delete(pa, "acceptancePlan")
	}
	if doc["phaseArtifacts"], err = json.Marshal(pa); err != nil {
		return nil, err
	}
	return json.Marshal(doc)
}

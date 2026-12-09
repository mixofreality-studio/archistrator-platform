package appgen

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/internal/testfixtures"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// mutateContracts edits the serviceContracts of a fixture's project.json through fn and returns the bytes.
func mutateContracts(t *testing.T, raw []byte, fn func(contracts map[string]map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	contracts := map[string]map[string]any{}
	for k, v := range doc["serviceContracts"].(map[string]any) {
		contracts[k] = v.(map[string]any)
	}
	fn(contracts)
	kept := map[string]any{}
	for k, v := range contracts {
		kept[k] = v
	}
	doc["serviceContracts"] = kept
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// collideWithInterface adds a $def named like the contract's own interface: modelgen then declares
// the name twice in contract.gen.go, and every sibling that names the interface cannot type.
func collideWithInterface(contracts map[string]map[string]any, key, iface string) {
	defs := contracts[key]["$defs"].(map[string]any)
	defs[iface] = map[string]any{"type": "object", "properties": map[string]any{"A": map[string]any{"type": "string"}}, "required": []any{"A"}}
}

func problemsOf(ps []Problem, consumer string) []Problem {
	var out []Problem
	for _, p := range ps {
		if p.Consumer == consumer {
			out = append(out, p)
		}
	}
	return out
}

func hasLocal(ps []Problem) bool {
	return slices.ContainsFunc(ps, func(p Problem) bool { _, ok := p.Severity.(Local); return ok })
}

// A def named like the contract's interface is a contract the recorder accepts and the generators
// cannot type against one another: the write is refused before it can reach a paid run.
func TestAdmitTier1_RefusesContractGeneratorsCannotType(t *testing.T) {
	raw := testfixtures.Fixture(t, "greenfield")
	in := Input{Project: mutateContracts(t, raw, func(c map[string]map[string]any) { collideWithInterface(c, "orderManager", "OrderManager") }),
		ModulePath: "example.com/app", ModuleDir: "server", Config: DefaultConfig()}
	ps := AdmitTier1(in, KindServiceContract)
	if !hasLocal(ps) {
		t.Fatalf("a def named like the interface must be a Local problem, got %v", ps)
	}
	var sawContract bool
	for _, p := range problemsOf(ps, "modelgen") {
		if p.Path == "server/internal/manager/order/contract.gen.go" && strings.Contains(p.Message, "redeclared") {
			sawContract = true
		}
	}
	if !sawContract {
		t.Errorf("modelgen's contract file must carry the redeclaration, got %v", ps)
	}
	// The siblings that name the interface fail too: the invoker side (appgen temporal) is one.
	var sawTemporal bool
	for _, p := range problemsOf(ps, "appgen temporal") {
		if p.Path == "server/internal/manager/order/worker.gen.go" {
			sawTemporal = true
		}
	}
	if !sawTemporal {
		t.Errorf("appgen temporal's worker for the same contract must fail against it, got %v", ps)
	}
	for _, p := range ps {
		if p.Path != "" && !strings.HasPrefix(p.Path, "server/") {
			t.Errorf("problem path %q is not repo-relative under the module dir", p.Path)
		}
	}
}

// A Manager whose dependency names a component the System has not recorded yet is the design in
// progress, not a defect: the write is accepted with a warning and Tier 2 enforces it.
func TestAdmitTier1_IncompleteIsWarning(t *testing.T) {
	raw := testfixtures.Fixture(t, "greenfield")
	in := Input{Project: []byte(strings.ReplaceAll(string(raw), `"component": "pricingEngine"`, `"component": "ghostEngine"`)),
		ModulePath: "example.com/app", ModuleDir: "server", Config: DefaultConfig()}
	ps := AdmitTier1(in, KindServiceContract)
	if len(ps) == 0 {
		t.Fatal("a dependency on an unrecorded component must be reported")
	}
	if hasLocal(ps) {
		t.Fatalf("an absent component is Incomplete, never Local: %v", ps)
	}
	for _, p := range ps {
		if !strings.Contains(p.Message, "ghostEngine") {
			t.Errorf("the problem must name the absent id: %q", p.Message)
		}
		if strings.Contains(p.Message, "\n") {
			t.Errorf("an emit failure is one line: %q", p.Message)
		}
	}
}

// The design is recorded one contract at a time: an mcpApp client whose Manager is not recorded yet
// is the design in progress: composegen leaves the mcpApp unbuilt with it, so composing fails with
// nothing. Each contract of the todomvc fixture, recorded in layer order with no plan yet, admits
// with no Local problem, and the design reads as incomplete until the last Manager is recorded.
func TestAdmitTier1_ContractsRecordedOneAtATimeAreNeverLocal(t *testing.T) {
	raw := testfixtures.Fixture(t, "todomvc")
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "phaseArtifacts")
	all := doc["serviceContracts"].(map[string]any)
	rank := map[string]int{"utility": 0, "resourceaccess": 1, "engine": 2, "manager": 3}
	var keys []string
	for k, v := range all {
		if _, ok := rank[strings.ToLower(v.(map[string]any)["layer"].(string))]; ok {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		la, lb := strings.ToLower(all[a].(map[string]any)["layer"].(string)), strings.ToLower(all[b].(map[string]any)["layer"].(string))
		if rank[la] != rank[lb] {
			return rank[la] - rank[lb]
		}
		return strings.Compare(a, b)
	})
	recorded := map[string]any{}
	var incomplete bool
	for _, k := range keys {
		recorded[k] = all[k]
		doc["serviceContracts"] = recorded
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		in := Input{Project: b, ModulePath: "example.com/app", ModuleDir: "server", Config: DefaultConfig()}
		for _, kind := range []ArtifactKind{KindServiceContract, KindSystem} {
			ps := AdmitTier1(in, kind)
			if hasLocal(ps) {
				t.Fatalf("after recording %s, %s admits a Local problem: %v", k, kind, ps)
			}
		}
		incomplete = incomplete || designIncomplete(b)
	}
	if !incomplete {
		t.Error("an mcpApp client whose Manager is unrecorded must read as an incomplete design at least once: the proof is vacuous")
	}
}

// The design is incomplete while a built, contract-bearing component has no recorded contract: the
// composition is whole only once the last is recorded, and its failures wait until then.
func TestDesignIncomplete(t *testing.T) {
	for _, fx := range fixtures {
		raw := testfixtures.Fixture(t, fx)
		if designIncomplete(raw) {
			t.Errorf("the whole %s fixture is not incomplete", fx)
		}
		// Only the first contract recorded (a ResourceAccess or Utility, which depends on nothing).
		first := mutateContracts(t, raw, func(c map[string]map[string]any) {
			keep := ""
			for _, k := range slices.Sorted(maps.Keys(c)) {
				layer := strings.ToLower(c[k]["layer"].(string))
				if keep == "" && (layer == "resourceaccess" || layer == "utility") {
					keep = k
				}
			}
			for k := range c {
				if k != keep {
					delete(c, k)
				}
			}
		})
		if !designIncomplete(first) {
			t.Errorf("the %s fixture with one contract recorded is incomplete", fx)
		}
	}
	if designIncomplete([]byte(`{"id": "x"}`)) {
		t.Error("a project that does not load is not incomplete: its failure is its own")
	}
}

// A composition failure over a design still being recorded is Incomplete; over a whole design it is Local.
func TestAdmitTier1_CompositionFailureSeverityFollowsTheDesign(t *testing.T) {
	s := &admitSources{}
	for _, tc := range []struct {
		incomplete bool
		consumer   string
		msg        string
		want       string
	}{
		{true, "appgen compose", "composegen: something is off", "incomplete"},
		{false, "appgen compose", "composegen: something is off", "local"},
		{true, "modelgen", "modelgen: gofmt generated source", "local"},
		{true, "testgen", "1:1: undefined: scenariocompose.NewX", "incomplete"},
		{false, "testgen", "1:1: undefined: scenariocompose.NewX", "local"},
		{false, "appgen compose", `rungen: the deployment declares no "listenAddr" setting, so the server has no HTTP address to run on`, "incomplete"},
	} {
		s.designIncomplete = tc.incomplete
		if got := SeverityName(s.severityOf(tc.consumer, tc.msg)); got != tc.want {
			t.Errorf("incomplete=%v %s %q = %s, want %s", tc.incomplete, tc.consumer, tc.msg, got, tc.want)
		}
	}
}

// An unknown layer is a defect in the contract itself, not a part of the design that is yet to come.
func TestAdmitTier1_UnknownLayerIsLocal(t *testing.T) {
	raw := testfixtures.Fixture(t, "greenfield")
	in := Input{Project: []byte(strings.Replace(string(raw), `"layer": "Manager"`, `"layer": "Wizard"`, 1)), ModulePath: "example.com/app", ModuleDir: "server", Config: DefaultConfig()}
	if ps := AdmitTier1(in, KindServiceContract); !hasLocal(ps) {
		t.Fatalf("an unknown layer must be Local, got %v", ps)
	}
}

// Two defects in two contracts are two sets of problems from one call: no early return.
func TestAdmit_AllFindingsAtOnce(t *testing.T) {
	raw := testfixtures.Fixture(t, "greenfield")
	in := Input{Project: mutateContracts(t, raw, func(c map[string]map[string]any) {
		collideWithInterface(c, "orderManager", "OrderManager")
		collideWithInterface(c, "fulfillmentManager", "FulfillmentManager")
	}), ModulePath: "example.com/app", ModuleDir: "server", Config: DefaultConfig()}
	ps := AdmitTier1(in, KindServiceContract)
	paths := map[string]bool{}
	for _, p := range ps {
		paths[p.Path] = true
	}
	for _, want := range []string{"server/internal/manager/order/contract.gen.go", "server/internal/manager/fulfillment/contract.gen.go"} {
		if !paths[want] {
			t.Errorf("no problem for %s: %v", want, ps)
		}
	}
	sorted := slices.IsSortedFunc(ps, func(a, b Problem) int {
		if c := strings.Compare(a.Consumer, b.Consumer); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	if !sorted {
		t.Errorf("problems must be sorted by consumer then path: %v", ps)
	}
}

// The clean fixtures admit with zero problems for every artifact kind although no standard
// library, framework-go or Temporal package is resolvable by the importer: an opaque package's
// errors are Tier 2's.
func TestAdmitTier1_OpaqueImportsAreNotFindings(t *testing.T) {
	for _, fx := range fixtures {
		for _, k := range ArtifactKinds() {
			t.Run(fx+"/"+string(k), func(t *testing.T) {
				in := fixtureInput(t, fx, "server", false)
				if ps := AdmitTier1(in, k); len(ps) != 0 {
					t.Fatalf("the clean %s fixture admits with no problems for %s, got %d: %v", fx, k, len(ps), ps)
				}
			})
		}
	}
}

// Code a person or an agent writes beside the generated files in a contract's package is the one
// thing the check cannot see: a name the generated files take from it is not a finding.
func TestAdmitTier1_HandWrittenNamesAreNotFindings(t *testing.T) {
	raw := testfixtures.Fixture(t, "greenfield")
	in := Input{Project: mutateContracts(t, raw, func(c map[string]map[string]any) {
		deps := c["orderManager"]["deps"].([]any)
		c["orderManager"]["deps"] = append(deps, map[string]any{"name": "extra", "goType": "pricing.NotEmitted", "goImport": "example.com/app/internal/engine/pricing"})
	}), ModulePath: "example.com/app", ModuleDir: "server", Config: DefaultConfig()}
	if ps := AdmitTier1(in, KindServiceContract); len(ps) != 0 {
		t.Fatalf("a dependency on a name of the pricing package's hand-written code is not a Tier 1 finding: %v", ps)
	}
}

// ownOpLessSteps is archistrator's known own-design defect (testdata/archistrator.own.README.md): the
// complete scenarios of its own plans with a step whose stimulus resolves to no operation (its views
// draw a prose label, op ""), as "<contract> <scenario> s<seq>". They are owed to archistrator's
// own-design re-authoring task (the prose-label op "" calls: projectStateAccess read-commits/read-ledger,
// reviewEngine requires-human and its siblings; waivers expire 2026-12-31). When it lands and the
// fixture is refreshed, this set is empty and TestAdmitTier1_OwnProjectHasOnlyItsKnownProblems asserts
// no Local problem at all.
var ownOpLessSteps = []string{
	"projectStateAccess view-the-project-state-log-P2 s1",
	"projectStateAccess view-the-project-state-log-P2 s2",
	"reviewEngine execute-a-project-activity-P3 s2",
	"reviewEngine execute-a-project-activity-P4 s2",
	"reviewEngine execute-a-project-activity-P7 s2",
}

// opLessSteps is every step of a complete (not Incomplete) scenario of the recorded plans of p whose
// stimulus resolves to no operation, as ownOpLessSteps names them, sorted.
func opLessSteps(t *testing.T, project []byte) []string {
	t.Helper()
	p, _, err := methodcheck.DecodeProject(project)
	if err != nil {
		t.Fatal(err)
	}
	a := testplan.NewAnalysis(p)
	var out []string
	for _, k := range slices.Sorted(maps.Keys(p.PhaseArtifacts.TestPlan)) {
		f, err := a.Form(k)
		if err != nil {
			t.Fatalf("%s: form: %v", k, err)
		}
		rec, err := testplan.DecodePlan(p.PhaseArtifacts.TestPlan[k])
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		incomplete := testplan.IncompleteScenarios(f, rec)
		for _, sf := range f.Scenarios {
			if _, never := incomplete[sf.ID]; never {
				continue
			}
			for _, st := range sf.Steps {
				if st.Op == "" {
					out = append(out, fmt.Sprintf("%s %s s%d", k, sf.ID, st.Seq))
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// Archistrator's own project, as it is today (archistrator.own.project.json, a snapshot of its
// .aiarch/state/project.json), under the appgen.json it is built with (archistrator.own.appgen.json):
// its only Local problems are its KNOWN own-design defect, ownOpLessSteps, and nothing else. The test
// pins that set instead of skipping the project: the set is exactly the complete op-less steps the
// plans hold, and every Local problem of every kind is testgen's refusal of one of them (testgen stops
// at the first, so a kind reports one). A new problem of any other shape, or a new op-less step, is red.
//
// Under the library defaults the project is refused for its messageBus and agenticJobAccess variant
// constructors (configured in its appgen.json, not in the document), as archistrator's own
// TestAdmitTier1_OwnProjectAdmitsUnderItsOwnModuleDocuments proves, so the check is made under the
// config the project is built with.
func TestAdmitTier1_OwnProjectHasOnlyItsKnownProblems(t *testing.T) {
	own, err := os.ReadFile("../testdata/archistrator.own.project.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../testdata/archistrator.own.appgen.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := opLessSteps(t, own); !slices.Equal(got, ownOpLessSteps) {
		t.Fatalf("the own project's complete op-less steps are %v, the known own-design set is %v", got, ownOpLessSteps)
	}
	known := map[string]bool{}
	for _, s := range ownOpLessSteps {
		var contract, scenario string
		var seq int
		if _, err := fmt.Sscanf(s, "%s %s s%d", &contract, &scenario, &seq); err != nil {
			t.Fatal(err)
		}
		known[fmt.Sprintf("testgen: %s scenario %q step %d: the stimulus resolves to no operation of the contract (\"\")", contract, scenario, seq)] = true
	}
	in := Input{Project: own, ModulePath: "github.com/mixofreality-studio/archistrator/server", ModuleDir: "server", Config: cfg}
	for _, k := range ArtifactKinds() {
		for _, p := range AdmitTier1(in, k) {
			if _, local := p.Severity.(Local); local && !known[p.Message] {
				t.Errorf("%s: a Local problem outside the known own-design set: %+v", k, p)
			}
		}
	}
}

func TestAdmitTier1_UnknownKindAdmitsNothing(t *testing.T) {
	if ps := AdmitTier1(fixtureInput(t, "greenfield", "server", false), "nope"); ps != nil {
		t.Fatalf("an unknown kind has no consumers: %v", ps)
	}
}

func TestSeverityName(t *testing.T) {
	if SeverityName(Local{}) != "local" || SeverityName(Incomplete{}) != "incomplete" {
		t.Fatal("severity names")
	}
}

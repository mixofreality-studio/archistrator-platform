package validate_test

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/validate"
)

// kitDir is the testplan package's fixtures: the design kits and the halted runs.
var kitDir = filepath.Join("..", "testplan", "testdata")

func readKit(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(kitDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// editRaw replaces each old with its new once; each must occur.
func editRaw(t *testing.T, raw []byte, oldNew ...string) []byte {
	t.Helper()
	s := string(raw)
	for i := 0; i+1 < len(oldNew); i += 2 {
		if !strings.Contains(s, oldNew[i]) {
			t.Fatalf("%q does not occur", oldNew[i])
		}
		s = strings.Replace(s, oldNew[i], oldNew[i+1], 1)
	}
	return []byte(s)
}

// withTestPlan is raw with plan recorded as phaseArtifacts.testPlan[contract].
func withTestPlan(t *testing.T, raw []byte, contract, plan string) []byte {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	pa := map[string]json.RawMessage{}
	if len(doc["phaseArtifacts"]) > 0 && string(doc["phaseArtifacts"]) != "null" {
		if err := json.Unmarshal(doc["phaseArtifacts"], &pa); err != nil {
			t.Fatal(err)
		}
	}
	plans := map[string]json.RawMessage{}
	if len(pa["testPlan"]) > 0 && string(pa["testPlan"]) != "null" {
		if err := json.Unmarshal(pa["testPlan"], &plans); err != nil {
			t.Fatal(err)
		}
	}
	plans[contract] = json.RawMessage(plan)
	var err error
	if pa["testPlan"], err = json.Marshal(plans); err != nil {
		t.Fatal(err)
	}
	if doc["phaseArtifacts"], err = json.Marshal(pa); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func run(t *testing.T, raw []byte) validate.Result {
	t.Helper()
	r, err := validate.Run(raw, validate.Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return r
}

func withCode(fs []testplan.Finding, code string) []testplan.Finding {
	return slices.DeleteFunc(slices.Clone(fs), func(f testplan.Finding) bool { return f.Code != code })
}

func render(fs []testplan.Finding) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString("\n  " + f.Code + ": " + f.Message())
	}
	return b.String()
}

// TestProjectJSON_UnionsDesignGates: the whole-document gate carries the design ∃ findings beside the
// methodcheck rules. RUN-044's drawn publish has only a long poll to observe it.
func TestProjectJSON_UnionsDesignGates(t *testing.T) {
	raw := readKit(t, filepath.Join("halts", "run044.json"))
	fs, err := validate.ProjectJSON(raw, validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var obs []methodcheck.Finding
	for _, f := range fs {
		if f.RuleID == "OBS-E" {
			obs = append(obs, f)
		}
	}
	if len(obs) == 0 {
		t.Fatalf("ProjectJSON(run044) has no OBS-E: %v", fs)
	}
	for _, f := range obs {
		if f.Severity != methodcheck.SeverityError || !strings.HasPrefix(f.Message, testplan.CodeObsNoReader+": ") {
			t.Errorf("OBS-E rendered as %+v, want an Error led by its code", f)
		}
	}
	// The methodcheck half is still there: ProjectJSON is Run flattened, Method first.
	r := run(t, raw)
	if len(fs) != len(r.Method)+len(r.Plan) {
		t.Fatalf("ProjectJSON has %d findings, Run %d + %d", len(fs), len(r.Method), len(r.Plan))
	}
	if !reflect.DeepEqual(fs[:len(r.Method)], r.Method) {
		t.Errorf("ProjectJSON does not lead with Run's methodcheck findings")
	}
	if fs, err := validate.ProjectJSON(nil, validate.Options{}); err != nil || len(fs) != 0 {
		t.Errorf("ProjectJSON(empty) = %v, %v; want nothing to validate", fs, err)
	}
}

// TestRun_PlanFindingsCarryOwner: Result.Plan keeps each design finding's owner and remedies. RUN-044 has
// no messageBus contract (its system design only draws it), so its OBS-E is the architecture's, and the
// remedy draws a read into the bus. On a design that declares the bus, the bus's detailed design owns it.
func TestRun_PlanFindingsCarryOwner(t *testing.T) {
	got := withCode(run(t, readKit(t, filepath.Join("halts", "run044.json"))).Plan, testplan.CodeObsNoReader)
	if len(got) != 1 {
		t.Fatalf("run044 OBS-E = %s, want exactly the one on message-bus Publish", render(got))
	}
	f := got[0]
	at, ok := f.At().(testplan.ViewLocus)
	if !ok || f.Family != testplan.OBSE || f.Owner() != (testplan.Architecture{}) {
		t.Fatalf("run044 OBS-E at %#v owned by %#v, want a ViewLocus owned by the Architecture", f.At(), f.Owner())
	}
	want := testplan.AmendView{UseCase: at.UseCase, Node: at.Node, Change: testplan.DrawRead{Into: "message-bus", Over: "message-bus"}}
	if rs := f.Remedies(); !reflect.DeepEqual(rs, []testplan.Remedy{want}) {
		t.Errorf("run044 OBS-E remedies = %#v, want %#v", rs, want)
	}

	got = withCode(run(t, readKit(t, "bus_longpoll_declared.json")).Plan, testplan.CodeObsNoReader)
	if !slices.ContainsFunc(got, func(f testplan.Finding) bool {
		return f.At() == (testplan.ContractLocus{Contract: "messageBus", Op: "Publish"}) &&
			f.Owner() == (testplan.DetailedDesign{Component: "messageBus"})
	}) {
		t.Fatalf("bus_longpoll_declared OBS-E = %s, want one on messageBus.Publish owned by its detailed design", render(got))
	}
}

// TestRun_DedupesAcrossScopes: one cause raised at several scopes is one finding. An actor's act with no
// actor is RUNAS-E at the architecture and at the record of the contract it stimulates, at the same use
// case node; Run keeps it once, first occurrence first, with the remedies of every occurrence.
func TestRun_DedupesAcrossScopes(t *testing.T) {
	raw := editRaw(t, readKit(t, "ra_empty_list.json"),
		`{"id": "a", "kind": "action", "label": "Add a todo", "roleName": "List owner", "linkedActorId": "owner"}`,
		`{"id": "a", "kind": "action", "label": "Add a todo", "roleName": "List owner", "linkedActorId": null}`,
		`{"from": "owner", "to": "list-manager", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`,
		`{"from": "someone", "to": "list-manager", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`)
	p, _, err := methodcheck.DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	// The union before dedupe, scope by scope.
	union := testplan.Unsatisfiable(p, testplan.ArchitectureScope{})
	for _, k := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		union = append(union, testplan.Unsatisfiable(p, testplan.ContractScope{Contract: k})...)
		union = append(union, testplan.Unsatisfiable(p, testplan.UIDesignScope{Surface: k})...)
	}
	locus := testplan.UseCaseLocus{UseCase: "add-todo", Node: "a"}
	isRunAs := func(f testplan.Finding) bool {
		return f.Family == testplan.RUNASE && f.Code == testplan.CodeRunAsNoActor && f.At() == locus
	}
	if n := len(slices.DeleteFunc(slices.Clone(union), func(f testplan.Finding) bool { return !isRunAs(f) })); n < 2 {
		t.Fatalf("the scopes raise RUNAS-E at %v %d time(s), want it at two scopes at least: vacuous", locus, n)
	}

	plan := run(t, raw).Plan
	type key struct {
		fam  testplan.Family
		code string
		at   testplan.Locus
	}
	keyOf := func(f testplan.Finding) key { return key{f.Family, f.Code, f.At()} }
	index := map[key]int{}
	for i, f := range plan {
		if _, dup := index[keyOf(f)]; dup {
			t.Errorf("Run reports %s at %#v twice", f.Code, f.At())
		}
		index[keyOf(f)] = i
	}
	var order []key
	for _, f := range union {
		i, ok := index[keyOf(f)]
		if !ok {
			t.Errorf("Run drops %s at %#v", f.Code, f.At())
			continue
		}
		if !slices.Contains(order, keyOf(f)) {
			order = append(order, keyOf(f))
		}
		for _, r := range f.Remedies() {
			if !slices.ContainsFunc(plan[i].Remedies(), func(x testplan.Remedy) bool { return reflect.DeepEqual(x, r) }) {
				t.Errorf("Run's %s at %#v lacks the remedy %#v of another occurrence", f.Code, f.At(), r)
			}
		}
	}
	got := make([]key, 0, len(plan))
	for _, f := range plan {
		got = append(got, keyOf(f))
	}
	if !reflect.DeepEqual(got, order) {
		t.Errorf("Run's order = %v, want first occurrences in scope order %v", got, order)
	}
	if n := len(slices.DeleteFunc(slices.Clone(plan), func(f testplan.Finding) bool { return !isRunAs(f) })); n != 1 {
		t.Errorf("Run has RUNAS-E at %v %d time(s), want once", locus, n)
	}
}

// emptyPlan is a fill of todoListAccess's plan that answers no hole.
const emptyPlan = `{"contract": "todoListAccess", "formDigest": "", "principals": {}, "subjects": {}, "holes": {}}`

// TestPlanWriteGate_IgnoresOtherContracts: the plan write gate holds a plan to the findings located in it.
// RUN-044's OBS-E on the message bus is the design's (the whole-document gate reports it), and a plan
// for todoListAccess cannot clear it, so it does not refuse that plan; the plan's own unanswered holes
// do. No methodcheck rule judges a plan, so Method is empty.
func TestPlanWriteGate_IgnoresOtherContracts(t *testing.T) {
	raw := withTestPlan(t, readKit(t, filepath.Join("halts", "run044.json")), "todoListAccess", emptyPlan)
	if whole := run(t, raw); len(withCode(whole.Plan, testplan.CodeObsNoReader)) == 0 {
		t.Fatalf("the whole document has no OBS-E: vacuous")
	}
	r, err := validate.PlanWriteGate(raw, "todoListAccess", validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Plan) != 0 {
		t.Errorf("PlanWriteGate(todoListAccess).Plan = %s, want none: design findings never block a plan write", render(r.Plan))
	}
	if len(r.Method) != 0 {
		t.Errorf("PlanWriteGate(todoListAccess).Method = %+v, want none: no methodcheck rule judges a plan", r.Method)
	}
	own := r.Plans["todoListAccess"]
	if len(own) == 0 || len(r.Plans) != 1 {
		t.Fatalf("PlanWriteGate(todoListAccess).Plans = %v, want the plan's own findings only: an empty fill answers none of its holes", r.Plans)
	}
	for _, f := range own {
		if strings.Contains(f.Message(), "message-bus") || strings.Contains(f.Message(), "messageBus") {
			t.Errorf("PlanWriteGate(todoListAccess) reports the message bus: %s: %s", f.Code, f.Message())
		}
	}
}

// TestPlanWriteGate_RefusesUnloadable: a document that does not load, or that holds no plan for the
// contract, is refused with an error, not judged. A plan that does not decode is judged
// (TestPlanWriteGate_JudgesAPlanThatDoesNotDecode).
func TestPlanWriteGate_RefusesUnloadable(t *testing.T) {
	base := readKit(t, filepath.Join("halts", "run044.json"))
	cases := map[string][]byte{
		"empty document":           nil,
		"malformed document":       []byte(`{"slots": `),
		"no plan for the contract": base,
		"a null plan":              withTestPlan(t, base, "todoListAccess", `null`),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			r, err := validate.PlanWriteGate(raw, "todoListAccess", validate.Options{})
			if !errors.Is(err, validate.ErrUnloadable) {
				t.Fatalf("PlanWriteGate = %+v, %v; want a refusal that says the plan does not load", r, err)
			}
		})
	}
	if _, err := validate.PlanWriteGate(withTestPlan(t, base, "todoListAccess", emptyPlan), "todoListAccess", validate.Options{}); err != nil {
		t.Fatalf("a loadable plan is refused: %v", err)
	}
	// A coherence fault of the rules is a validation failure, not an unloadable plan: the System slot's
	// model does not decode as a System.
	bad := withTestPlan(t, editRaw(t, base, `"components": [`, `"components": 1, "x": [`), "todoListAccess", emptyPlan)
	if _, err := validate.PlanWriteGate(bad, "todoListAccess", validate.Options{}); err == nil || errors.Is(err, validate.ErrUnloadable) {
		t.Fatalf("PlanWriteGate on an incoherent design = %v, want a validation failure that is not ErrUnloadable", err)
	}
}

// TestGateFindings_IsTheWholeDocumentGate: the verdict a built app's gate reports is ProjectJSON with the
// spec's supported surfaces, then its FindingPolicy.
func TestGateFindings_IsTheWholeDocumentGate(t *testing.T) {
	raw := readKit(t, filepath.Join("halts", "run044.json"))
	got, err := validate.GateFindings(raw, methodcheck.ProjectSpec{})
	if err != nil {
		t.Fatal(err)
	}
	want, err := validate.ProjectJSON(raw, validate.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GateFindings differs from ProjectJSON")
	}
	policed, err := validate.GateFindings(raw, methodcheck.ProjectSpec{FindingPolicy: func(fs []methodcheck.Finding) []methodcheck.Finding {
		out := slices.Clone(fs)
		for i := range out {
			out[i].Severity = methodcheck.SeverityWarning
		}
		return out
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(policed) != len(want) || slices.ContainsFunc(policed, func(f methodcheck.Finding) bool { return f.Severity != methodcheck.SeverityWarning }) {
		t.Fatalf("GateFindings does not apply the spec's FindingPolicy")
	}
}

const checkSubprocessEnv = "VALIDATE_CHECK_SUBPROCESS"

// TestCheck_FailsOnADesignGate: Check, the entry point of every built app's scaffolded TestMethod, fails
// a project the existential design gate refuses. The child runs Check over a repo whose state is RUN-044
// (a drawn publish only a long poll observes); the parent asserts it failed on OBS-E as an ERROR.
func TestCheck_FailsOnADesignGate(t *testing.T) {
	if os.Getenv(checkSubprocessEnv) == "1" {
		root := t.TempDir()
		dir := filepath.Join(root, ".aiarch", "state")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "project.json"), readKit(t, filepath.Join("halts", "run044.json")), 0o600); err != nil {
			t.Fatal(err)
		}
		validate.Check(t, methodcheck.ProjectSpec{RepoRoot: root, SupportedSurfaces: methodcheck.Surfaces()})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCheck_FailsOnADesignGate$", "-test.v")
	cmd.Env = append(os.Environ(), checkSubprocessEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected Check to FAIL on OBS-E; subprocess passed:\n%s", out)
	}
	if !strings.Contains(string(out), "ERROR  [OBS-E]  "+testplan.CodeObsNoReader+": ") {
		t.Fatalf("subprocess failed, but not with OBS-E as an ERROR:\n%s", out)
	}
}

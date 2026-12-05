package methodcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// decode_test.go exercises DecodeProject over a REAL committed project.json fixture
// (testdata/project.json — captured verbatim from the aiarch projectstate
// EncodeProjectJSON codec) so the structural decode is proven against the exact
// on-disk shape the server writes, not a hand-guess.

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return raw
}

func TestDecodeProject_RealFixtureRoundTrip(t *testing.T) {
	p, ok, err := DecodeProject(readFixture(t, "project.json"))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true for a non-empty document")
	}
	if p.ID != "demo" {
		t.Fatalf("id: got %q want demo", p.ID)
	}
	if n := p.committedSlotCount(); n != 8 {
		t.Fatalf("committed Phase-1 slots: got %d want 8", n)
	}

	// Mission decodes with its objectives.
	m, mok, err := p.mission()
	if err != nil || !mok {
		t.Fatalf("mission: ok=%v err=%v", mok, err)
	}
	if m.Vision != "v" || len(m.Objectives) != 2 || m.Objectives[0].Number != 1 {
		t.Fatalf("mission decoded wrong: %+v", m)
	}

	// Volatilities decode their string-enum axis.
	v, _, err := p.volatilities()
	if err != nil {
		t.Fatalf("volatilities: %v", err)
	}
	if len(v.Items) != 2 || v.Items[0].Axis != axisSameCustomerOverTime || v.Items[1].Axis != axisAllCustomersAtOneTime {
		t.Fatalf("volatilities axis decoded wrong: %+v", v.Items)
	}

	// System decodes components with string-enum kind + layer and the activity diagram.
	s, _, err := p.system()
	if err != nil {
		t.Fatalf("system: %v", err)
	}
	if len(s.Components) != 5 {
		t.Fatalf("components: got %d want 5", len(s.Components))
	}
	if s.Components[1].Kind != kindManager || s.Components[1].Layer != layerManager {
		t.Fatalf("manager component decoded wrong: %+v", s.Components[1])
	}
	if len(s.DynamicViews) != 2 || s.DynamicViews[0].Key != "uc1" {
		t.Fatalf("dynamic views decoded wrong: %+v", s.DynamicViews)
	}

	// Core use cases decode the nested activity diagram with guarded edges.
	c, _, err := p.coreUseCases()
	if err != nil {
		t.Fatalf("coreUseCases: %v", err)
	}
	act := c.Decisions[0].UseCase.Activity
	if act == nil || len(act.Nodes) != 4 || act.Edges[0].Kind != edgeGuardedFlow {
		t.Fatalf("activity diagram decoded wrong: %+v", act)
	}

	// Operational concepts decode the deployment topology string enums.
	o, _, err := p.operationalConcepts()
	if err != nil {
		t.Fatalf("operationalConcepts: %v", err)
	}
	if o.Deployment.DeliveryStyle != styleBoth || o.Deployment.Environments[0].Profile != profileCloud {
		t.Fatalf("deployment enums decoded wrong: %+v", o.Deployment)
	}

	// Standard check decodes the waived status.
	sc, _, err := p.standardCheck()
	if err != nil {
		t.Fatalf("standardCheck: %v", err)
	}
	if len(sc.Items) != 2 || sc.Items[1].Status != checkWaived {
		t.Fatalf("standard check decoded wrong: %+v", sc.Items)
	}
}

// TestDecode_StepKeyedDynamicView proves the step-keyed DynamicView model decodes the
// wire shape the app side writes (2026-07-30 callchain-realization Task 3): a
// dynamicViews entry keyed by `steps`, each step naming its realized activity node
// (`activityNodeId`) and the ordered `calls` it makes.
func TestDecode_StepKeyedDynamicView(t *testing.T) {
	raw := []byte(`{"slots":{"5":{"kind":5,"status":2,"model":{"components":[],"relationships":[],
	  "dynamicViews":[{"useCaseId":"uc","key":"k","title":"T",
	    "steps":[{"activityNodeId":"n1","calls":[{"from":"a","to":"b","mode":"sync","label":"x"}]}]}]}}}}`)
	p, ok, err := DecodeProject(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !ok {
		t.Fatal("expected ok=true for a non-empty document")
	}
	sys, sysOK, err := p.system()
	if err != nil || !sysOK {
		t.Fatalf("system: ok=%v err=%v", sysOK, err)
	}
	if len(sys.DynamicViews) != 1 {
		t.Fatalf("expected 1 dynamic view, got %+v", sys.DynamicViews)
	}
	dv := sys.DynamicViews[0]
	if len(dv.Steps) != 1 || dv.Steps[0].ActivityNodeID != "n1" || len(dv.Steps[0].Calls) != 1 {
		t.Fatalf("step-keyed shape not decoded: %+v", dv)
	}
	if call := dv.Steps[0].Calls[0]; call.From != "a" || call.To != "b" || call.Mode != modeSync || call.Label != "x" {
		t.Fatalf("call not decoded: %+v", call)
	}
}

func TestDecodeProject_EmptyIsNotAnError(t *testing.T) {
	_, ok, err := DecodeProject(nil)
	if err != nil {
		t.Fatalf("empty input must not error: %v", err)
	}
	if ok {
		t.Fatal("empty input must yield ok=false")
	}
}

func TestDecodeProject_UncommittedSlotIsNotReadable(t *testing.T) {
	// status 1 (AwaitingReview) must NOT count as committed.
	raw := []byte(`{"id":"x","slots":{"0":{"status":1,"kind":0,"model":{"vision":"v"}}}}`)
	p, ok, err := DecodeProject(raw)
	if err != nil || !ok {
		t.Fatalf("decode: ok=%v err=%v", ok, err)
	}
	if _, mok, _ := p.mission(); mok {
		t.Fatal("an AwaitingReview slot must not be readable as committed")
	}
	if p.committedSlotCount() != 0 {
		t.Fatal("an uncommitted slot must not count")
	}
}

// TestValidateProjectJSON_CleanFixturePasses proves the orchestration produces zero
// Error findings over a fully-legal committed project (testdata/project_clean.json).
func TestValidateProjectJSON_CleanFixturePasses(t *testing.T) {
	findings, err := ValidateProjectJSON(readFixture(t, "project_clean.json"), ValidateOptions{SupportedSurfaces: Surfaces()})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	for _, f := range findings {
		if f.Severity == SeverityError {
			t.Fatalf("clean fixture produced an Error finding: %s %s", f.RuleID, f.Message)
		}
	}
}

// TestValidateProjectJSON_RealFixtureFlagsDeploymentGaps proves the real fixture
// (whose committed deployment topology only declares the cloud env under StyleBoth)
// trips the deployment Error rules — a concrete cross-artifact-rule exercise over the
// decoded real shape.
func TestValidateProjectJSON_RealFixtureFlagsDeploymentGaps(t *testing.T) {
	findings, err := ValidateProjectJSON(readFixture(t, "project.json"), ValidateOptions{SupportedSurfaces: Surfaces()})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !hasRuleFindings(findings, ruleDepProfileSet) {
		t.Fatalf("expected DEP-PROFILE-SET over the real fixture's single-env deployment, got %+v", findings)
	}
}

// decodeNode decodes one activity node through the CoreUseCases model path.
func decodeNode(t *testing.T, node string) error {
	t.Helper()
	doc := `{"decisions":[{"useCase":{"id":"UC-1","name":"n","actors":[],"trigger":"clientAction","classification":"core","variationOf":null,` +
		`"activity":{"nodes":[` + node + `],"edges":[]}},"rejectionReason":""}]}`
	var cu CoreUseCases
	return decodeModel([]byte(doc), &cu, "coreUseCases")
}

func TestDecode_ObjectNodeKindRefused(t *testing.T) {
	err := decodeNode(t, `{"id":"n1","kind":"objectNode","label":"x","roleName":"","linkedActorId":"","decidedBy":""}`)
	if err == nil || !strings.Contains(err.Error(), `unknown node kind "objectNode"`) {
		t.Fatalf("want unknown node kind objectNode, got %v", err)
	}
}

func TestDecode_InStateFieldRefused(t *testing.T) {
	err := decodeNode(t, `{"id":"n1","kind":"action","label":"x","inState":"[a]"}`)
	if err == nil || !strings.Contains(err.Error(), `unknown field "inState"`) {
		t.Fatalf("want unknown field inState, got %v", err)
	}
}

func TestDecode_AnchorFieldRefused(t *testing.T) {
	err := decodeNode(t, `{"id":"n1","kind":"note","label":"x","anchor":"n0"}`)
	if err == nil || !strings.Contains(err.Error(), `unknown field "anchor"`) {
		t.Fatalf("want unknown field anchor, got %v", err)
	}
}

package appgen

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/internal/testfixtures"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// AdmitTier1 admits a committed plan with an incomplete scenario (Task 6.12b): the scenario is a derived
// skip, not a problem, so the verdict is the complete plan's; and the skip is visible in what testgen
// emits, with the platform's bounded reason. (Check, not Tier 1, refuses the unanswered hole at a write.)
func TestAdmitTier1_IncompleteScenarioIsAdmittedAndSkipsVisibly(t *testing.T) {
	const key = "listManager"
	raw := testfixtures.Fixture(t, "todomvc")
	in := Input{Project: raw, ModulePath: "example.com/app", ModuleDir: "server", Config: DefaultConfig()}
	whole := AdmitTier1(in, KindTestPlan)

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	holes := doc["phaseArtifacts"].(map[string]any)["testPlan"].(map[string]any)[key].(map[string]any)["holes"].(map[string]any)
	ids := make([]string, 0, len(holes))
	for id := range holes {
		if strings.HasSuffix(id, "/s1/expect") {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		t.Fatalf("%s's fill answers no step-1 expect", key)
	}
	sort.Strings(ids)
	gone := ids[0]
	delete(holes, gone)
	in.Project, _ = json.Marshal(doc)

	if got := AdmitTier1(in, KindTestPlan); !reflect.DeepEqual(got, whole) {
		t.Fatalf("an incomplete scenario changes the Tier 1 verdict:\n got %v\nwant %v (the complete plan's)", got, whole)
	}
	out, err := testgen.Generate(in.Project, testgen.Config{ModulePath: in.ModulePath + "/" + in.ModuleDir})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	skip := "t.Skip(" + strconv.Quote(testplan.Incomplete{Holes: []testplan.HoleID{testplan.HoleID(gone)}}.Reason()) + ")"
	for _, b := range out.Generated {
		if strings.Contains(string(b), skip) {
			return
		}
	}
	t.Fatalf("no generated test skips %s with %s", gone, skip)
}

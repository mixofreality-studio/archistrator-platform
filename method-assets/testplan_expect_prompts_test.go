package methodassets

import (
	"slices"
	"strings"
	"testing"
)

var testPlanCommands = []string{
	".claude/commands/service-test-plan.md",
	".claude/commands/frontend-test-plan.md",
	".claude/commands/acceptance-test-plan.md",
}

// An expect is the Expect sum, `{"kind":"returns|fails|succeeds","model":{...}}`: the JSON-in-a-string
// `result` and the `errorExpected` flag are gone, and a prompt that still teaches them sends the agent
// into a refused round.
func TestPrompts_TeachExpectSum(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range testPlanCommands {
		body := string(files[p])
		if !strings.Contains(body, `"kind":"returns"`) {
			t.Errorf("%s: does not teach the returns envelope", p)
		}
		for _, bad := range []string{`"result":`, "errorExpected"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s: still teaches %s", p, bad)
			}
		}
	}
	for _, p := range testPlanCommands[:2] {
		for _, want := range []string{`"kind":"fails"`, `"kind":"succeeds"`} {
			if !strings.Contains(string(files[p]), want) {
				t.Errorf("%s: missing %s", p, want)
			}
		}
	}
}

// The plan is dry-run with checkTestPlan until it reports nothing, then recorded once.
func TestPrompts_TestPlanDryRunsBeforeRecording(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range testPlanCommands {
		body := string(files[p])
		c := strings.Index(body, "checkTestPlan")
		r := strings.LastIndex(body, "recordPhaseArtifact")
		if c < 0 || r < 0 || c > r {
			t.Errorf("%s: checkTestPlan must be named before the final recordPhaseArtifact (check=%d record=%d)", p, c, r)
		}
		if !strings.Contains(body, "until it reports nothing") {
			t.Errorf("%s: does not say to call checkTestPlan until it reports nothing", p)
		}
	}
}

// The test-plan steps dry-run a plan with checkTestPlan before recording it.
func TestManifest_TestPlanStepsGrantCheckTestPlan(t *testing.T) {
	ms := Manifests()
	for _, slug := range []string{"service-test-plan", "frontend-test-plan", "acceptance-test-plan"} {
		m, ok := ms[slug]
		if !ok {
			t.Fatalf("no manifest for %s", slug)
		}
		if !slices.Contains(m.MCPTools(), "checkTestPlan") {
			t.Errorf("%s: checkTestPlan not granted", slug)
		}
	}
}

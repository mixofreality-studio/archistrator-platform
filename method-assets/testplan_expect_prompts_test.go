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
// into a refused round. The test-plan commands are pointers (Task 6.13), so the skill that carries the
// procedure carries the envelope.
func TestPrompts_TeachExpectSum(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	body := string(files[testingSkillPath])
	for _, want := range []string{`"kind":"returns"`, `"kind":"fails"`, `"kind":"succeeds"`} {
		if !strings.Contains(body, want) {
			t.Errorf("%s: does not teach the %s envelope", testingSkillPath, want)
		}
	}
	for _, p := range stpPrompts() {
		for _, bad := range []string{`"result":`, "errorExpected"} {
			if strings.Contains(string(files[p]), bad) {
				t.Errorf("%s: still teaches %s", p, bad)
			}
		}
	}
}

// The plan is dry-run with checkTestPlan until it reports nothing, then recorded once: the skill's
// procedure names checkTestPlan before the final recordPhaseArtifact.
func TestPrompts_TestPlanDryRunsBeforeRecording(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	body := string(files[testingSkillPath])
	c := strings.Index(body, "checkTestPlan")
	r := strings.LastIndex(body, "recordPhaseArtifact")
	if c < 0 || r < 0 || c > r {
		t.Errorf("%s: checkTestPlan must be named before the final recordPhaseArtifact (check=%d record=%d)", testingSkillPath, c, r)
	}
	if !strings.Contains(body, "until it reports nothing") {
		t.Errorf("%s: does not say to call checkTestPlan until it reports nothing", testingSkillPath)
	}
}

// The test-plan steps dry-run a plan with checkTestPlan before recording it.
func TestManifest_TestPlanStepsGrantCheckTestPlan(t *testing.T) {
	ms := Manifests()
	for _, slug := range stpSlugs {
		m, ok := ms[slug]
		if !ok {
			t.Fatalf("no manifest for %s", slug)
		}
		if !slices.Contains(m.MCPTools(), "checkTestPlan") {
			t.Errorf("%s: checkTestPlan not granted", slug)
		}
	}
}

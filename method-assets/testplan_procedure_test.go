package methodassets

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The test engineer fills a generated plan form (SPEC §10.1): the procedure is written once, in the
// testing skill, and the three test-plan commands point to it. These pins hold that shape, the needles
// of the retired binding model out of every test-plan prompt, and the step's tool surface.

const (
	testingSkillPath = ".claude/skills/the-method-testing/SKILL.md"
	testEngineerPath = ".claude/agents/test-engineer.md"
)

// stpSlugs are the test-plan steps: the steps whose tool surface withdraws Bash.
var stpSlugs = []string{"service-test-plan", "frontend-test-plan", "acceptance-test-plan"}

// stpProcedureSteps are the seven steps of the procedure (SPEC §10.1), in order.
var stpProcedureSteps = []string{
	"**Get the form.**",
	"**Build the branch's world.**",
	"**Fill every hole.**",
	"**Take values from the design, never from code.**",
	"**Make every assertion count.**",
	"**Check, then record.**",
	"**When the design blocks the plan.**",
}

// stpPrompts is every prompt a test-plan step reads that teaches the plan: its command, its charter
// and the testing skill.
func stpPrompts() []string {
	return append(slices.Clone(testPlanCommands), testEngineerPath, testingSkillPath)
}

func TestPrompts_TestPlanProcedureWrittenOnce(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	skill := string(files[testingSkillPath])
	at := -1
	for i, step := range stpProcedureSteps {
		want := fmt.Sprintf("%d. %s", i+1, step)
		idx := strings.Index(skill, want)
		if idx < 0 || idx < at {
			t.Errorf("%s: step %q is missing or out of order", testingSkillPath, want)
			continue
		}
		at = idx
	}
	// Written once: no other prompt restates a step of it.
	for path, body := range files {
		if path == testingSkillPath {
			continue
		}
		for _, step := range stpProcedureSteps {
			if strings.Contains(string(body), step) {
				t.Errorf("%s restates the procedure step %q: the commands point to the skill", path, step)
			}
		}
	}
	ruleID := regexp.MustCompile(`\bA?TP-`)
	for _, p := range testPlanCommands {
		body := string(files[p])
		if !strings.Contains(body, "[[the-method-testing]] (§ Writing a test plan)") {
			t.Errorf("%s does not point to the skill's procedure (§ Writing a test plan)", p)
		}
		if m := ruleID.FindString(body); m != "" {
			t.Errorf("%s names a TP-/ATP- rule id (%q): the procedure teaches the form, not the retired rules", p, m)
		}
		if n := len(strings.Fields(body)); n > 600 {
			t.Errorf("%s has %d words: a pointer command carries no procedure of its own", p, n)
		}
	}
}

// The retired binding model's wire tokens are in no test-plan prompt (preflight F-33): the needles are
// word-bounded, so teaching such as "derived skip" stays legal.
func TestPrompts_NoSeedNoSkipNoHook(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	needles := []*regexp.Regexp{
		regexp.MustCompile(`\bseed` + `Resource\b`), // split, so the repo-wide seed scan (conformance TestNoSeedCode) does not find the needle itself
		regexp.MustCompile(`"kind":\s*"skip"`),
		regexp.MustCompile(`\bskipReason\b`),
		regexp.MustCompile(`\barrangeRef\b`),
		regexp.MustCompile(`"hook"`),
		regexp.MustCompile(`\bc[123]\b`),
	}
	for _, p := range stpPrompts() {
		body, ok := files[p]
		if !ok {
			t.Fatalf("no prompt %s", p)
		}
		for i, line := range strings.Split(string(body), "\n") {
			for _, n := range needles {
				if m := n.FindString(line); m != "" {
					t.Errorf("%s:%d carries the retired token %q", p, i+1, m)
				}
			}
		}
	}
}

func TestManifest_StpHasNoBash(t *testing.T) {
	for _, slug := range stpSlugs {
		m, ok := ManifestFor(slug)
		if !ok {
			t.Fatalf("no manifest for %s", slug)
		}
		if slices.Contains(m.Tools, "Bash") {
			t.Errorf("%s grants Bash: the test-plan step writes JSON, it scripts nothing", slug)
		}
		if !slices.Contains(DisallowedBuiltinTools(slug), "Bash") {
			t.Errorf("%s does not deny Bash: %v", slug, DisallowedBuiltinTools(slug))
		}
		if !slices.Contains(WithdrawnTools(slug), "Bash") {
			t.Errorf("%s does not declare Bash withdrawn", slug)
		}
	}
	if slices.Contains(DisallowedBuiltinTools("service-construction"), "Bash") {
		t.Error("service-construction denies Bash: only the test-plan steps withdraw it")
	}
}

func TestManifest_BashDeniedOnlyWhereWithdrawn(t *testing.T) {
	for slug := range Manifests() {
		denied := slices.Contains(DisallowedBuiltinTools(slug), "Bash")
		if want := slices.Contains(stpSlugs, slug); denied != want {
			t.Errorf("%s: Bash denied = %v, want %v (only the test-plan steps withdraw it)", slug, denied, want)
		}
	}
}

func TestManifest_StpTools(t *testing.T) {
	for _, slug := range stpSlugs {
		m, ok := ManifestFor(slug)
		if !ok {
			t.Fatalf("no manifest for %s", slug)
		}
		tools := m.MCPTools()
		want := []string{"getTestPlanForm", "checkTestPlan", "recordPhaseArtifact", "publishDraft", "getOperatorNotes", "run_checks"}
		if slug != "acceptance-test-plan" { // an acceptance plan has no contract, so no blocker of its own
			want = append(want, "reportPlanBlocker")
		}
		for _, w := range want {
			if !slices.Contains(tools, w) {
				t.Errorf("%s does not grant %s: %v", slug, w, tools)
			}
		}
		if slices.Contains(tools, "listComponentScenarios") {
			t.Errorf("%s still grants listComponentScenarios", slug)
		}
		// A large form arrives as a saved file the step pages through with Read, and the fill is a file
		// the step Writes and Edits (fillPath), so the three built-ins are granted.
		for _, w := range []string{"Read", "Write", "Edit"} {
			if !slices.Contains(m.BuiltinTools(), w) {
				t.Errorf("%s does not grant %s: %v", slug, w, m.BuiltinTools())
			}
		}
	}
}

// The plan form can exceed what a tool result carries inline, so it arrives as a saved file path the step
// reads in pages; and the fill is written once to .aiarch/fill/<planKey>.json and passed by path
// (fillPath) to checkTestPlan and recordPhaseArtifact, never resent inline. The skill teaches both, and
// each test-plan command says the form may arrive as a file.
func TestPrompts_StpReadsTheFormInPagesAndFillsByPath(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	skill := string(files[testingSkillPath])
	for _, want := range []string{"offset", "limit", "`fillPath`", "`.aiarch/fill/<planKey>.json`", "`partial: true`"} {
		if !strings.Contains(skill, want) {
			t.Errorf("%s does not teach %s", testingSkillPath, want)
		}
	}
	for _, p := range testPlanCommands {
		body := string(files[p])
		for _, want := range []string{"saved file path", "offset/limit", "`fillPath`"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not teach %q", p, want)
			}
		}
	}
}

func TestManifest_NoCommandGrantsListComponentScenarios(t *testing.T) {
	for slug, m := range Manifests() {
		if slices.Contains(m.MCPTools(), "listComponentScenarios") {
			t.Errorf("%s grants listComponentScenarios, which is retired", slug)
		}
	}
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range files {
		if strings.Contains(string(body), "listComponentScenarios") {
			t.Errorf("%s names listComponentScenarios, which is retired: read the plan form (getTestPlanForm)", path)
		}
	}
}

// Integration never edits the fill (SPEC §8): it alleges, by hole id.
func TestPrompts_IntegrationNamesHoleIDs(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"service-integration", "frontend-integration"} {
		body := commandBody(t, files, slug)
		for _, want := range []string{"`reportPlanDefect`", "the hole ids whose answer is wrong", "You never edit the fill"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not say %q", slug, want)
			}
		}
		for _, stale := range []string{"the failing scenario ids", "binding contradicts", "named binding"} {
			if strings.Contains(body, stale) {
				t.Errorf("%s still says %q: integration names the holes of the fill", slug, stale)
			}
		}
	}
}

func TestLifecycles_ExitCriteriaNameNoRuleIds(t *testing.T) {
	for _, l := range Lifecycles() {
		for _, p := range l.Phases {
			if strings.Contains(p.ExitCriterion, "TP-") || strings.Contains(p.ExitCriterion, "ATP-") {
				t.Errorf("%s/%s: exit criterion %q names a retired rule id", l.Type, p.ID, p.ExitCriterion)
			}
		}
	}
}

// Step 7 is taught against what the check prints (Task 6.13 fix round 1, I-1/I-2): the blocked section
// heading checkTestPlan writes, reportPlanBlocker for a contract's plan only, and the acceptance step,
// which holds no reportPlanBlocker, ending with a summary for the operator. A browser step's items are
// shown as envelopes (I-3), and the commands point reads at the MCP read tools (M-5).
func TestPrompts_StpTeachesTheBlockedSectionAndUIEnvelopes(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	skill := string(files[testingSkillPath])
	for _, want := range []string{
		"Blocked by findings this plan does not own",
		"blocked section is never this plan's own, even when the verdict lists it too",
		"a service or frontend plan calls `reportPlanBlocker`",
		"the acceptance plan has no `reportPlanBlocker`",
		"for the operator to route",
		`{"kind":"uiActions","model":{"items":[`,
		`{"kind":"press","model":{"target":{"element":"new-todo"},"key":"Enter"}}`,
		`{"kind":"uiObservations","model":{"items":[`,
		"a `setup<i>.result…` ref names only\n   an earlier setup call",
		"for a callee with no `errorModel`, one of its layer's error kinds",
		"conflicting expectations of the same chosen probe",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("%s does not say %q", testingSkillPath, want)
		}
	}
	acceptance := string(files[".claude/commands/acceptance-test-plan.md"])
	if !strings.Contains(acceptance, "for the operator to route") || !strings.Contains(acceptance, "holds no `reportPlanBlocker`") {
		t.Error("the acceptance command does not end a blocked plan with a summary for the operator")
	}
	for _, p := range testPlanCommands {
		if !strings.Contains(string(files[p]), "only through the `aiarch-state` MCP read tools") {
			t.Errorf("%s does not point its reads at the MCP read tools", p)
		}
	}
}

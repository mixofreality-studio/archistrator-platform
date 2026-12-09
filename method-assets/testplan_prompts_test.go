package methodassets

import (
	"regexp"
	"strings"
	"testing"
)

// A test plan's key and its values are decided by what these prompts say: no rule can tell a
// literal "id from step 2" from a real value (FIX-021 measured it), so the prompt is the only
// tool, and a rewrite that drops a clause would pass every other test. A contract's layer rules
// are enforced at the record verb, and the prompt is what saves the agent the refused round.
func TestTestPlanAndContractPromptsCarryTheirRules(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	const (
		serviceTestPlan      = ".claude/commands/service-test-plan.md"
		frontendTestPlan     = ".claude/commands/frontend-test-plan.md"
		frontendConstruction = ".claude/commands/frontend-construction.md"
		testEngineer         = ".claude/agents/test-engineer.md"
		reviewRouting        = ".claude/skills/the-method-review-routing/SKILL.md"
		testingSkill         = ".claude/skills/the-method-testing/SKILL.md"
		contractSkill        = ".claude/skills/the-method-service-contract/SKILL.md"
		detailedDesign       = ".claude/commands/service-detailed-design.md"
	)
	for _, tc := range []struct{ path, want string }{
		// The key: FIX-018.
		{serviceTestPlan, "mapKey = the contract key"},
		{frontendTestPlan, "mapKey = the contract key"},
		{testEngineer, "testPlan[<contractKey>]"},
		{testingSkill, "testPlan[<contractKey>]"},
		{reviewRouting, "testPlan[<contractKey>]"},
		// The values: FIX-021, restated for the generated form (Task 6.13): a minted value is a ref, the
		// review still judges blanks, and a refusal is a fails envelope with its code.
		{testingSkill, "`ref`, never a literal"},
		{reviewRouting, "never a blank placeholder"},
		{testingSkill, `{"kind":"fails","model":{"code":"NotFound"}}`},
		{reviewRouting, "a `fails` expect with its code"},
		// The browser behaviour the design owes the user: FIX-062.
		{frontendConstruction, "reflects the user's change in the same interaction (optimistic)"},
		{frontendConstruction, "roll it back and show the user a notice"},
		{frontendConstruction, "A call in flight does not block unrelated input"},
		// Setup reaches state only through the form's setup calls; there is no store to write
		// (the test-plan redesign, R2), and a design that keeps the plan from being written is reported.
		{testingSkill, "no storage to reach"},
		{testingSkill, "Setup runs on the real components"},
		{testingSkill, "`reportPlanBlocker`"},
		{testEngineer, "`reportPlanBlocker`"},
		// The two fault modes (Task 6.12): a decided refusal is sticky, a transient one is a one-shot.
		{testingSkill, "`\"every\": true`"},
		// The contract's layer rules: FIX-019.
		{contractSkill, `never reason "total, so no error"`},
		{detailedDesign, "declares `error: true`"},
	} {
		if !strings.Contains(strings.ToLower(string(files[tc.path])), strings.ToLower(tc.want)) {
			t.Errorf("%s no longer says %q", tc.path, tc.want)
		}
	}
	// No prompt may file a plan under anything but its contract key.
	for path, body := range files {
		for _, stale := range []string{"mapKey = component id", "testPlan[<component>]", "testPlan[component]"} {
			if strings.Contains(string(body), stale) {
				t.Errorf("%s still says %q", path, stale)
			}
		}
	}
}

// The binding is a typed record the platform turns into tests (FPC plan 2): an agent never
// writes a hook, a fill-in, or test code. The words that described the retired escape hatches
// must be in no prompt, skill, agent or doc the platform ships, because a prompt that still
// names `hook: true` invites the record the schema now refuses (VALUE: the fill codec has no hook field).
func TestPrompts_NoHookOrUnobservableMentions(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range files {
		for _, banned := range []string{"hook: true", "unobservable", "hooks.ts", "_hooks_test.go", "Fill the hooks", "fills their hooks"} {
			if strings.Contains(strings.ToLower(string(body)), strings.ToLower(banned)) {
				t.Errorf("%s still mentions %q: the binding is a declarative record, there are no hooks", path, banned)
			}
		}
	}
}

// The Client's surface is one closed field (FPC W6): the two booleans it replaced must be in no
// prompt, skill or agent, because a prompt that still names them invites a record the schema now
// refuses.
func TestPrompts_NoRetiredSurfaceFields(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range files {
		for _, banned := range []string{"uiSurface", "machineProtocol", "SYS-CLIENT-UISURFACE", "SYS-CLIENT-PROTOCOL"} {
			if strings.Contains(string(body), banned) {
				t.Errorf("%s still mentions %q: a Client states one `surface`", path, banned)
			}
		}
	}
}

// The design and construction prompts name the rule ids that enforce what they teach, so a prompt can
// never promise what no gate holds and a rule can be found from the prompt that explains it. The
// test-plan prompts are out of this list (SPEC §10.4): they teach the generated form, whose hole kinds
// are taught by generation (gen-teach, testplan gate 6), not by rule citations.
func TestPrompts_DesignPromptsCiteTheirRules(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	cmd := func(slug string) string { return ".claude/commands/" + slug + ".md" }
	for path, wants := range map[string][]string{
		cmd("frontend-detailed-design"):                       {"UID-ROLE", "UID-NAME", "UID-ID-UNIQUE", "UID-WITHIN", "[VALUE]", "surface check", "latency"},
		cmd("system-draft"):                                   {"surface", "SYS-CLIENT-SURFACE", "mcpApp", "SYS-SURFACE-REQUIRED", "SYS-SURFACE-ENTRY", "GEN-SURFACE-SUPPORTED", "UC-OUTCOME-AT-ASKING-SURFACE", "OBS-E", "read verb"},
		cmd("system-critique"):                                {"OBS-E", "read verb"},
		cmd("service-detailed-design"):                        {"CONTRACT-OP-REACHED", "OBS-E", "DISC-E", "readOnly"},
		".claude/skills/the-method-service-contract/SKILL.md": {"CONTRACT-OP-REACHED", "OBS-E", "DISC-E", "readOnly", "does not count"},
		cmd("mission-draft"):                                  {"deliverySurfaces", "verbatim", "SYS-SURFACE-REQUIRED"},
		cmd("mission-critique"):                               {"deliverySurfaces", "audience"},
		cmd("service-integration"):                            {"ARCH-TEST-COMPOSE", "TP-DISCRIMINATE"},
		cmd("frontend-integration"):                           {"ARCH-TEST-COMPOSE", "TP-DISCRIMINATE", "surface-check"},
		cmd("service-construction"):                           {"ARCH-TEST-COMPOSE"},
		cmd("frontend-construction"):                          {"ARCH-TEST-COMPOSE", "UID-NAME", "surface check"},
		cmd("core-use-cases-critique"): {
			"UC-START-NOT-ACTION", "UC-PATH-OUTCOME", "UC-OUTCOME-AT-ASKING-SURFACE", "CC-DECIDED-BY-ACTOR-STEP",
			"SCN-UNADDRESSED", "SCN-ACTOR-PATH-CLIENT", "CONTRACT-CLIENT", "UC-ACTOR-DOOR", "UC-LANE-RESOLVES", "UC-OUTCOME-TO-ASKER",
		},
		cmd("core-use-cases-draft"):                         {"UC-OUTCOME-TO-ASKER"},
		".claude/skills/the-method-core-use-cases/SKILL.md": {"UC-OUTCOME-TO-ASKER"},
		".claude/skills/the-method-architecture/SKILL.md":   {"UC-LANE-RESOLVES", "UC-OUTCOME-AT-ASKING-SURFACE", "OBS-E", "read verb"},
		".claude/skills/the-method-testing/SKILL.md":        {"ARCH-TEST-COMPOSE", "TP-DISCRIMINATE"},
		".claude/skills/the-method-review-routing/SKILL.md": {"[VALUE]", "vacuous"},
		".claude/agents/test-engineer.md":                   {"ARCH-TEST-COMPOSE"},
	} {
		body := string(files[path])
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not cite %q", path, want)
			}
		}
		// The form fixes the steps to the projected stimuli: no surface may tell a plan to add one.
		if strings.Contains(body, "add a step of") {
			t.Errorf("%s tells the plan to add a step; the form has no hole for an extra step", path)
		}
	}
}

// The surfaces that teach the null-subject run teach the line format testgen -discriminate prints
// (framework-go-app-generator/cmd/testgen/testdata/discriminate.golden): the operation is the unit, a
// survivor is `TP-DISCRIMINATE <component> <op>: no scenario kills it`, an op of only broken scenarios is
// unjudged, and TP-KILLED is evidence. The per-scenario line (`<component> <scenario> <op>`) is gone.
func TestPrompts_TeachTheDiscriminateLineFormat(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		".claude/commands/service-integration.md",
		".claude/commands/frontend-integration.md",
		".claude/skills/the-method-testing/SKILL.md",
	} {
		body := string(files[path])
		for _, want := range []string{": no scenario kills it (stimulated by", ": unjudged — ", "TP-BROKEN <component> <scenario>", "TP-KILLED <component> <op"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not teach %q", path, want)
			}
		}
		if strings.Contains(body, "<component> <scenario> <op") {
			t.Errorf("%s teaches the per-scenario TP-DISCRIMINATE line testgen no longer prints", path)
		}
	}
	// A survivor reaches the stp only through reportPlanDefect, naming the holes its line lists: an
	// integration note re-opens nothing.
	for _, path := range []string{".claude/commands/service-integration.md", ".claude/commands/frontend-integration.md"} {
		body := string(files[path])
		for _, want := range []string{
			"For each survivor, call `reportPlanDefect`",
			`the holes its line lists after "the assertions expected to kill it are"`,
			"lists a surviving operation those holes were expected to kill",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not teach %q", path, want)
			}
		}
		for _, stale := range []string{"should have changed in the integration note", "its flows in the integration note"} {
			if strings.Contains(body, stale) {
				t.Errorf("%s still sends survivors to the integration note (%q)", path, stale)
			}
		}
	}
}

// The core-use-cases critique reads the coverage table (FPC Task 2.14): per derived path, the door
// the actor enters through, the outcome nodes the actor is shown and the derivation's defect codes. The
// table is a tool read (getUseCaseCoverage), derived on read from the draft and stored nowhere, so the
// prompt must name the tool, the columns the PM judges and the floor the PM's send-back is, and the PM's
// charter must grant the tool: an agent without it cannot be asked to read the table.
func TestCoreUseCasesCritique_ReadsTheCoverageTable(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	const (
		critique = ".claude/commands/core-use-cases-critique.md"
		pm       = ".claude/agents/product-manager.md"
	)
	for _, tc := range []struct{ path, want string }{
		{critique, "getUseCaseCoverage"},
		{critique, "Door"},
		{critique, "Replies"},
		{critique, "NONE"},
		{critique, "every review preset"},
		{critique, "override"},
		{pm, "mcp__aiarch-state__getUseCaseCoverage"},
		{pm, "every review preset"},
	} {
		if !strings.Contains(string(files[tc.path]), tc.want) {
			t.Errorf("%s no longer says %q", tc.path, tc.want)
		}
	}
}

// A long poll is no observer (ISS-044-2): every surface that teaches the cure for an unobserved write
// asks for a non-blocking read and says a long poll does not count, none offers subscribe(...), and
// the testing skill says an effect probe is a non-blocking read.
func TestPrompts_LongPollIsNotAReader(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	const notAReader = "a long poll (`Subscribe`, `Await`, `Wait*`) does not count as a reader, because a probe may not call it"
	for _, path := range []string{
		".claude/commands/system-draft.md",
		".claude/commands/system-critique.md",
		".claude/commands/service-detailed-design.md",
		".claude/skills/the-method-architecture/SKILL.md",
		".claude/skills/the-method-service-contract/SKILL.md",
	} {
		body := string(files[path])
		for _, want := range []string{notAReader, "non-blocking", "what was delivered"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not say %q", path, want)
			}
		}
		for _, banned := range []string{"subscribe(...)", "read (subscribe...", "Client's receive or delivered read"} {
			if strings.Contains(body, banned) {
				t.Errorf("%s still offers a long poll as the reader: %q", path, banned)
			}
		}
	}
	// The plan form offers an effect probe only on a non-blocking read (testplan's ProbeVia), so the
	// engineer cannot choose a long poll; the skill's generated table says which reads it offers.
	if says := "a non-blocking read of the surface"; !strings.Contains(string(files[testingSkillPath]), says) {
		t.Errorf("%s does not say an effect probe is a non-blocking read (%q)", testingSkillPath, says)
	}
}

// The database is never seeded (the test-plan redesign): setup reaches state only through the
// contract's designed operations, so no test-plan command, testing skill or test-engineer charter
// may offer a seed. The needles are built by concatenation so this file matches none of them.
func TestPrompts_NoSeedShapes(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	banned := regexp.MustCompile(`\b` + "seed" + "Resource" + `\b|"kind":\s*"(` + "post" + "gres" + `|` + "git" + "hub" + `|` + "git" + "Repo" + `)"`)
	checked := 0
	for path, body := range files {
		if !strings.HasPrefix(path, ".claude/commands/") && !strings.HasPrefix(path, ".claude/skills/") && !strings.HasPrefix(path, ".claude/agents/") {
			continue
		}
		checked++
		for i, line := range strings.Split(string(body), "\n") {
			if banned.MatchString(line) {
				t.Errorf("%s:%d offers a seed shape: %q", path, i+1, banned.FindString(line))
			}
		}
	}
	if checked == 0 {
		t.Fatal("no prompt was checked")
	}
}

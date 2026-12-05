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
		// The values: FIX-021, restated for the declarative record (FPC plan 2).
		{serviceTestPlan, "never leave a blank placeholder"},
		{frontendTestPlan, "never leave a blank placeholder"},
		{testEngineer, "never a blank placeholder"},
		{serviceTestPlan, `{"kind":"fails","model":{"code":"<code>"}}`},
		{testEngineer, `{"kind":"fails","model":{"code":"<code>"}}`},
		{reviewRouting, "a `fails` expect with its code"},
		// The browser behaviour the design owes the user: FIX-062.
		{frontendConstruction, "reflects the user's change in the same interaction (optimistic)"},
		{frontendConstruction, "roll it back and show the user a notice"},
		{frontendConstruction, "A call in flight does not block unrelated input"},
		// Who an arrange contract call runs as: a Manager or a Client authorizes its caller, so the
		// call carries `as`; an Engine or a ResourceAccess reads no principal (ISS-033-3).
		{serviceTestPlan, "it carries `as`, one of the plan's principals"},
		{frontendTestPlan, "it carries `as`, one of the plan's principals"},
		{testEngineer, "it carries `as`, one of the plan's principals"},
		{serviceTestPlan, "into an Engine or a ResourceAccess it carries none"},
		{frontendTestPlan, "into an Engine or a ResourceAccess it carries none"},
		{testEngineer, "carries none `[TP-ARRANGE]`"},
		// Setup reaches state only through designed operations; a gap goes back to the contract's owner.
		{serviceTestPlan, "never by writing to a store"},
		{frontendTestPlan, "never by writing to a store"},
		{testEngineer, "never by writing to a store"},
		{serviceTestPlan, "flag the gap back to the contract's owner"},
		{frontendTestPlan, "flag the gap back to the contract's owner"},
		{testEngineer, "report the gap to the contract's owner"},
		// failNext never targets an Engine: it runs inline in workflow code, so the fault cannot replay (ISS-038-1).
		{serviceTestPlan, "never an Engine (an Engine runs inline in the Manager's workflow code, so the fault cannot be replayed)"},
		{frontendTestPlan, "never an Engine (an Engine runs inline in the Manager's workflow code, so the fault cannot be replayed)"},
		{testEngineer, "never an Engine (an Engine runs inline in the Manager's workflow code, so the fault cannot be replayed)"},
		{serviceTestPlan, "`failNext` targets a ResourceAccess, a Utility reached through an activity, or a Manager"},
		{frontendTestPlan, "`failNext` targets a ResourceAccess, a Utility reached through an activity, or a Manager"},
		{testEngineer, "`failNext` targets a ResourceAccess, a Utility reached through an activity, or a Manager"},
		{serviceTestPlan, "report the design defect upstream instead of planning it"},
		{frontendTestPlan, "report the design defect upstream instead of planning it"},
		{testEngineer, "report the design defect upstream instead of planning it"},
		// Acting on a minted id no earlier step mints: arrange its creation and arrangeRef the result.
		// The web emitter resolves no refs, so frontend-test-plan says none of this.
		{serviceTestPlan, `{"kind":"arrangeRef","model":{"arrange":<0-based arrange index>,"path":"<field path in its result>"}}`},
		{testEngineer, `{"kind":"arrangeRef","model":{"arrange":<0-based arrange index>,"path":"<field path in its result>"}}`},
		{serviceTestPlan, "when a stimulus acts on a minted id and no earlier step mints it"},
		{testEngineer, "when a stimulus acts on a minted id and no earlier step mints it"},
		{serviceTestPlan, "arrange a `contractCall` to the designed operation that creates it"},
		{testEngineer, "arrange a `contractCall` to the designed operation that creates it"},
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
// names `hook: true` invites the record the schema now refuses (TP-HOOK).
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

// readOnlyZeroPhrase pins the TP-NULL-SATISFIED c3 sentence: a read-only operation whose every step
// expects its zero result is what a null subject (zero result, nil error) already passes.
const readOnlyZeroPhrase = "read-only operation whose every step expects its zero result"

// Every sentence that states a rule of the declarative test model names the rule id that
// enforces it, so a prompt can never promise what no gate holds and a rule can be found from
// the prompt that explains it. The ids are the ones framework-go/methodcheck emits
// (emitters.go), framework-go/scenario/problems.go and framework-go/arch (ARCH-TEST-COMPOSE).
func TestPrompts_CiteTheRulesThatEnforceThem(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	cmd := func(slug string) string { return ".claude/commands/" + slug + ".md" }
	for path, wants := range map[string][]string{
		cmd("service-test-plan"): {
			"TP-HOOK", "TP-EXPECT-REQUIRED", "TP-ARG-REF", "TP-ARRANGE", "TP-PROBE", "TP-STATE",
			"TP-ACTOR-OBSERVED", "TP-PRINCIPAL", "TP-PRINCIPAL-RESOLVES", "input.actor", "input.viaActors", "never its `input.from`", "vacuous",
			"TP-PROBE-SELF", "TP-PROBE-POLLING", "TP-PRINCIPAL-DELEGATION", "TP-EXPECT-ZERO", "TP-NULL-SATISFIED", "TP-FALSIFIABLE", "onBehalfOf", "read-only", readOnlyZeroPhrase, "contract error code", "TP-OP-DISTINGUISHABLE", "contract defect for detailedDesign",
		},
		cmd("frontend-test-plan"): {
			"TP-HOOK", "TP-EXPECT-REQUIRED", "TP-UI-TARGET", "TP-UI-ACTION", "UID-ROUTE", "TP-ARG-REF",
			"TP-ARRANGE", "TP-ACTOR-OBSERVED", "TP-PRINCIPAL",
			"TP-PRINCIPAL-DELEGATION", "TP-EXPECT-ZERO", "TP-NULL-SATISFIED", "TP-FALSIFIABLE", "onBehalfOf",
			// a step carries the stimulus's whole gesture: one or more actions, in order
			"whole gesture", "one or more inputs named `action`", "`fill` then `press` Enter", "`dblclick` the label", "TP-STEP", "after the last action",
		},
		cmd("acceptance-test-plan"): {
			"ATP-BOUND", "ATP-REF", "ATP-PROBE-AS", "ATP-BROWSER", "TP-PRINCIPAL", "TP-EXPECT-REQUIRED", "TP-STATE",
			"TP-ARG-REF", "TP-SKIP", "onBehalfOf", "planRef",
		},
		cmd("frontend-detailed-design"):                       {"UID-ROLE", "UID-NAME", "UID-ID-UNIQUE", "UID-WITHIN", "UID-ROUTE", "surface check", "latency"},
		cmd("system-draft"):                                   {"surface", "SYS-CLIENT-SURFACE", "mcpApp", "SYS-SURFACE-REQUIRED", "SYS-SURFACE-ENTRY", "GEN-SURFACE-SUPPORTED", "UC-OUTCOME-AT-ASKING-SURFACE", "SYS-RESOURCE-UNREAD", "SYS-LEAF-UNOBSERVED", "read verb"},
		cmd("system-critique"):                                {"SYS-RESOURCE-UNREAD", "SYS-LEAF-UNOBSERVED", "read verb"},
		cmd("service-detailed-design"):                        {"TP-OP-REACHED", "TP-OP-OBSERVABLE", "TP-OP-DISTINGUISHABLE", "SYS-RESOURCE-UNREAD", "readOnly"},
		".claude/skills/the-method-service-contract/SKILL.md": {"TP-OP-REACHED", "TP-OP-OBSERVABLE", "TP-OP-DISTINGUISHABLE", "SYS-RESOURCE-UNREAD", "readOnly", "does not count"},
		cmd("mission-draft"):                                  {"deliverySurfaces", "verbatim", "SYS-SURFACE-REQUIRED"},
		cmd("mission-critique"):                               {"deliverySurfaces", "audience"},
		cmd("service-integration"):                            {"ARCH-TEST-COMPOSE", "TP-DISCRIMINATE"},
		cmd("frontend-integration"):                           {"ARCH-TEST-COMPOSE", "TP-DISCRIMINATE", "surface-check"},
		cmd("service-construction"):                           {"ARCH-TEST-COMPOSE"},
		cmd("frontend-construction"):                          {"ARCH-TEST-COMPOSE", "UID-NAME", "surface check"},
		cmd("core-use-cases-critique"): {
			"UC-START-NOT-ACTION", "UC-PATH-OUTCOME", "UC-OUTCOME-AT-ASKING-SURFACE", "CC-DECIDED-BY-ACTOR-STEP",
			"SCN-UNADDRESSED", "SCN-ACTOR-PATH-CLIENT", "TP-CLIENT-CONTRACTED", "UC-ACTOR-DOOR", "UC-LANE-RESOLVES", "UC-OUTCOME-TO-ASKER",
		},
		cmd("core-use-cases-draft"):                         {"UC-OUTCOME-TO-ASKER"},
		".claude/skills/the-method-core-use-cases/SKILL.md": {"UC-OUTCOME-TO-ASKER"},
		".claude/skills/the-method-architecture/SKILL.md":   {"UC-LANE-RESOLVES", "UC-OUTCOME-AT-ASKING-SURFACE", "SYS-RESOURCE-UNREAD", "SYS-LEAF-UNOBSERVED", "read verb"},
		".claude/skills/the-method-testing/SKILL.md":        {"writes no test code", "ARCH-TEST-COMPOSE", "TP-DISCRIMINATE", "TP-PROBE-SELF", "TP-PROBE-POLLING", "TP-PRINCIPAL-DELEGATION", "TP-EXPECT-ZERO", "TP-NULL-SATISFIED", "TP-STATE", readOnlyZeroPhrase, "contract error code", "TP-OP-DISTINGUISHABLE", "contract defect for detailedDesign"},
		".claude/skills/the-method-review-routing/SKILL.md": {"TP-HOOK", "vacuous"},
		".claude/agents/test-engineer.md":                   {"TP-HOOK", "TP-EXPECT-REQUIRED", "TP-PROBE-SELF", "TP-PROBE-POLLING", "TP-PRINCIPAL-DELEGATION", "TP-EXPECT-ZERO", "TP-NULL-SATISFIED", "TP-FALSIFIABLE", readOnlyZeroPhrase, "contract error code", "TP-OP-DISTINGUISHABLE", "contract defect for detailedDesign"},
	} {
		body := string(files[path])
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not cite %q", path, want)
			}
		}
		// TP-STEP fixes the steps to the projected stimuli: no surface may tell a plan to add one.
		if strings.Contains(body, "add a step of") {
			t.Errorf("%s tells the plan to add a step; TP-STEP refuses an extra step", path)
		}
		// Every outlet named for the read-only c3 must survive TP-FALSIFIABLE (no probe on a read-only
		// step): the probe is offered only on a mutating step, the arrange call without qualification.
		if strings.Contains(body, readOnlyZeroPhrase) {
			if strings.Contains(body, "arrange call or probe of it") {
				t.Errorf("%s offers a probe of the read as an outlet, which TP-FALSIFIABLE refuses on a read-only step", path)
			}
			if !strings.Contains(body, "arrange call of it whose expectation the null fails") || !strings.Contains(body, "`TP-FALSIFIABLE` refuses a probe on a read-only step") {
				t.Errorf("%s does not name the arrange-call outlet and why a probe is no outlet on a read-only step", path)
			}
		}
	}
}

// TP-HOOK's arrange form refuses a mutating stimulus only: a read-only stimulus may be arranged with
// inputs no step of it has, which is the outlet TP-NULL-SATISFIED names. A prompt that says every
// arranged stimulus is refused leaves an empty-state read scenario unbindable.
func TestPrompts_ArrangeOfAStimulus(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".claude/commands/service-test-plan.md", ".claude/agents/test-engineer.md"} {
		body := string(files[path])
		for _, want := range []string{
			"an arrange call may not perform a MUTATING stimulus of the scenario",
			"a read-only stimulus MAY be arranged with inputs that differ from every step of it",
			"for another subject",
			"`TP-NULL-SATISFIED`",
			"the arrange call is the cure",
			"Only when no input of the contract can make the read answer non-zero or fail",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s no longer says %q", path, want)
			}
		}
		if strings.Contains(body, "the plan cannot cure it") {
			t.Errorf("%s still says an all-reads branch cannot be bound", path)
		}
		if strings.Contains(body, "an arrange call that performs the scenario's own stimulus") {
			t.Errorf("%s still says every arranged stimulus is refused", path)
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
		{critique, "Outcomes the actor sees"},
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
// every surface that describes TP-PROBE-POLLING calls it an Error.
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
		for _, want := range []string{notAReader, "non-blocking", "readDelivered"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not say %q", path, want)
			}
		}
		// A system critique may ask for a revision only on rules its slot can judge, and no test plan
		// exists there, so it states the reason without the TP-PROBE-POLLING tag.
		if path != ".claude/commands/system-critique.md" && !strings.Contains(body, "TP-PROBE-POLLING") {
			t.Errorf("%s does not cite TP-PROBE-POLLING", path)
		}
		for _, banned := range []string{"subscribe(...)", "read (subscribe...", "Client's receive or delivered read"} {
			if strings.Contains(body, banned) {
				t.Errorf("%s still offers a long poll as the reader: %q", path, banned)
			}
		}
	}
	for _, path := range []string{
		".claude/agents/test-engineer.md",
		".claude/commands/service-test-plan.md",
		".claude/skills/the-method-testing/SKILL.md",
	} {
		if !strings.Contains(string(files[path]), "`TP-PROBE-POLLING` is an Error") {
			t.Errorf("%s does not say TP-PROBE-POLLING is an Error", path)
		}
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

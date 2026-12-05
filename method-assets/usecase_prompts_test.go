package methodassets

import (
	"regexp"
	"strings"
	"testing"
)

// RUN-024 committed 101 activity nodes with linkedActorId null: the prompts told the agent to
// set `linkedActor` (the schema field is linkedActorId) as "an actor's ROLE name", so an agent
// following them had no way to write the link the rules read. These tests hold the prompts to the
// schema's vocabulary and to citing the rules that now refuse an unlinked diagram.

// linkedActorBare is the field name without its Id suffix: `linkedActor` followed by anything but
// a further identifier character. `linkedActorId` does not match.
var linkedActorBare = regexp.MustCompile(`linkedActor\b`)

func TestPrompts_UseTheSchemaFieldLinkedActorID(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range files {
		if loc := linkedActorBare.FindIndex(body); loc != nil {
			from := max(loc[0]-40, 0)
			to := min(loc[1]+40, len(body))
			t.Errorf("%s says `linkedActor`; the schema field is `linkedActorId` (an actor's id): ...%s...", path, body[from:to])
		}
	}
}

// The core-use-cases critique runs at slot 4, where no Client and no contract exists: the coverage
// table's Door column reads NONE on every row, and the derivation reports SCN-ACTOR-PATH-CLIENT on
// every path an actor acts on. A critique told to send that back sends back every honest draft
// (RUN-025's class of defect, in prose). So no line of it may make a NONE Door a REVISE, it must not
// claim the contract-surface rules fire when the draft is recorded, and it judges the actor's door
// by what slot 4 has: UC-ACTOR-DOOR, UC-PATH-OUTCOME and UC-START-NOT-ACTION. Which rules a REVISE
// line may cite at all is held against methodcheck's prerequisite registry in
// framework-go-conformance (critique_prerequisites_test.go).
func TestCoreUseCasesCritique_JudgesOnlyWhatExistsAtSlot4(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	const critique = ".claude/commands/core-use-cases-critique.md"
	body := string(files[critique])
	for i, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "Door") && strings.Contains(line, "NONE") && strings.Contains(line, "REVISE") {
			t.Errorf("%s:%d makes a Door of NONE a REVISE; no Client exists at slot 4: %s", critique, i+1, line)
		}
	}
	if regexp.MustCompile(`(?i)fire at record time`).MatchString(body) {
		t.Errorf("%s says the rules fire at record time; the contract-surface rules wait for the architecture and the contracts", critique)
	}
	for _, want := range []string{"UC-ACTOR-DOOR", "UC-PATH-OUTCOME", "UC-START-NOT-ACTION", "judged at the architecture"} {
		if !strings.Contains(body, want) {
			t.Errorf("%s does not say %q", critique, want)
		}
	}
}

func TestCoreUseCasesPrompts_CiteTheActorDoorRules(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for path, wants := range map[string][]string{
		".claude/commands/core-use-cases-critique.md": {"UC-ACTOR-DOOR", "UC-ACTOR-UNSERVED", "UC-LANE-RESOLVES", "linkedActorId", "kind: agent", "kind: system", "owes only its reply"},
		".claude/commands/core-use-cases-draft.md": {
			"UC-ACTOR-DOOR", "UC-ACTOR-UNSERVED", "UC-LANE-RESOLVES", "UC-PATH-OUTCOME", "UC-START-NOT-ACTION", "linkedActorId",
			"kind: agent", "kind: system", "owes only its reply",
		},
		".claude/skills/the-method-core-use-cases/SKILL.md": {
			"UC-ACTOR-DOOR", "UC-LANE-RESOLVES", "UC-PATH-OUTCOME", "UC-START-NOT-ACTION", "linkedActorId",
		},
	} {
		body := string(files[path])
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not cite %q", path, want)
			}
		}
	}
}

// RUN-024 also lost seven putDraftModel calls to a skill that described use cases, actors and
// nodes as identified by name with no ids, `ref` slugs on nodes and `variationOf` by name, when the
// schema keys all of them by `id`. These phrases are the stale vocabulary; the strict decode of the
// skill's example JSON lives in framework-go-conformance (usecase_wire_prompts_test.go).
var staleUseCaseVocabulary = []*regexp.Regexp{
	regexp.MustCompile(`(?i)identity by name \(no ids\)`),
	regexp.MustCompile(`(?i)you (do not|never) emit any (opaque )?id`),
	regexp.MustCompile(`"ref":`),
	regexp.MustCompile(`\{ref,`),
	regexp.MustCompile("(?i)`ref` slug"),
	regexp.MustCompile("(?i)variationOf` by its name"),
	regexp.MustCompile("(?i)variationOf` that does not resolve to a core use case's name"),
	regexp.MustCompile("(?i)every use case and actor is identified by its human-readable name"),
	regexp.MustCompile("(?i)use case names must be unique"),
	regexp.MustCompile("(?i)set `useCase` to that use case's name"),
	regexp.MustCompile("(?i)`activityNode` names a node"),
	regexp.MustCompile("(?i)component names or an actor role"),
}

func TestPrompts_DoNotDescribeUseCasesByNameWhenTheSchemaKeysThemByID(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range files {
		for _, re := range staleUseCaseVocabulary {
			if loc := re.FindIndex(body); loc != nil {
				from := max(loc[0]-40, 0)
				to := min(loc[1]+40, len(body))
				t.Errorf("%s matches stale wire vocabulary %s: ...%s...", path, re, body[from:to])
			}
		}
	}
}

func TestCoreUseCasesSkill_TeachesTheIDKeyedWireShape(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	body := string(files[".claude/skills/the-method-core-use-cases/SKILL.md"])
	for _, want := range []string{"IDENTITY BY ID", "`variationOf`", "`essenceRationale`", "`linkedActorId`", "`decidedBy`", "`rejectionReason`"} {
		if !strings.Contains(body, want) {
			t.Errorf("the core-use-cases skill does not mention %s", want)
		}
	}
}

// The use-case diagram carries sequencing only (SPEC 10.3): who does what in what order, and the
// moments the system replies to an actor. Observed values, object states and reply contents belong to
// the test engineer, so no prompt that teaches the diagram may teach an observation node or field.
// Needles are built by concatenation so this file does not itself match a repo-wide vocabulary gate.
var useCaseDiagramPrompts = []string{
	".claude/commands/core-use-cases-draft.md",
	".claude/commands/core-use-cases-critique.md",
	".claude/commands/add-use-case.md",
	".claude/commands/system-draft.md",
	".claude/skills/the-method-core-use-cases/SKILL.md",
	".claude/skills/the-method-architecture/SKILL.md",
}

func TestUseCasePrompts_NoObservationVocabulary(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	banned := regexp.MustCompile(`(?i)object[ ]?` + `node|in` + `state|expected (?:state|value)|state it shows`)
	anchor := regexp.MustCompile(`(?i)\banch` + `or\b`)
	for _, path := range useCaseDiagramPrompts {
		body, ok := files[path]
		if !ok {
			t.Fatalf("%s is not in the materialized prompts", path)
		}
		text := string(body)
		if loc := banned.FindString(text); loc != "" {
			t.Errorf("%s still mentions %q; the diagram teaches sequencing only", path, loc)
		}
		// The architecture skill's Go struct comment calls a view key a "deep-link anchor"; that is
		// not a node field, so it is the one exemption.
		if path == ".claude/skills/the-method-architecture/SKILL.md" {
			text = strings.ReplaceAll(text, "deep-link anchor", "")
		}
		if loc := anchor.FindString(text); loc != "" {
			t.Errorf("%s still mentions %q; the diagram teaches sequencing only", path, loc)
		}
	}
}

// The critique's procedure is the PM's whole job at slot 4; a rewrite of its coverage wording once
// deleted the ledger read, the verdict discipline, the ch.4 checks and the RUN-025 guard. Pin them.
func TestCoreUseCasesCritique_KeepsItsProcedure(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	const critique = ".claude/commands/core-use-cases-critique.md"
	body := string(files[critique])
	for _, want := range []string{
		"Read the ledger first", "Apply verdict discipline", "Never relitigate a resolved thread",
		"**Count.**", "Rejection trail", "Essence trail", "No channel-shaped use case", "No CRUD core",
		"Volatility exercise", "Abstraction, not restatement", "Realizable actions", "Door, at this slot",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("%s no longer says %q", critique, want)
		}
	}
}

func TestUseCasePrompts_DoctrineSentence(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	const doctrine = "A use-case diagram shows *who does what in what order*: lanes, acts, decisions with guards, events, and the moments the system replies to an actor. It never says what a reply contains, what an object's state is, or what a value is; the test engineer states those."
	const skill = ".claude/skills/the-method-core-use-cases/SKILL.md"
	if !strings.Contains(string(files[skill]), doctrine) {
		t.Errorf("%s does not carry the doctrine sentence verbatim", skill)
	}
}

func TestUseCasePrompts_CoverageColumnIsReplies(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	const critique = ".claude/commands/core-use-cases-critique.md"
	body := string(files[critique])
	if !strings.Contains(body, "**Replies**") {
		t.Errorf("%s does not name the **Replies** column", critique)
	}
	if strings.Contains(body, "Outcomes the actor sees") {
		t.Errorf("%s still names the retired \"Outcomes the actor sees\" column", critique)
	}
	if strings.Contains(body, "UC-PATH-OUTCOME"+"-DISTINCT") {
		t.Errorf("%s still teaches the deleted one-reply-per-branch rule", critique)
	}
}

// A sendSignal is a reply to the linked actor, labelled with an imperative event name; the skill's
// worked example draws two replies, one per branch, not one "told X, or Y" signal.
func TestUseCasePrompts_SkillExampleDrawsTwoReplies(t *testing.T) {
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	body := string(files[".claude/skills/the-method-core-use-cases/SKILL.md"])
	for _, want := range []string{"Tell the customer the assignment", "Tell the customer the escalation", "a reply to the linked actor"} {
		if !strings.Contains(body, want) {
			t.Errorf("the core-use-cases skill does not say %q", want)
		}
	}
	if strings.Contains(body, "or that the request was escalated") {
		t.Error("the core-use-cases skill still draws one shared \"told X, or Y\" reply")
	}
}

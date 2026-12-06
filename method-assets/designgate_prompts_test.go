package methodassets

import (
	"sort"
	"strings"
	"testing"
)

// The design ∃ gates (testplan.Unsatisfiable: OBS-E, PRE-E, RUNAS-E, DISC-E) replaced their twins in S5,
// and the design rules over contracts left the plan's TP- family for CONTRACT-. A prompt that still cites
// an old id sends the agent after a rule no gate reports. The needles are built by concatenation, so a
// grep for the old ids finds no reference here.

// promptPaths is every command, skill and agent prompt, sorted.
func promptPaths(t *testing.T) (map[string][]byte, []string) {
	t.Helper()
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for p := range files {
		for _, dir := range []string{".claude/commands/", ".claude/skills/", ".claude/agents/"} {
			if strings.HasPrefix(p, dir) {
				paths = append(paths, p)
				break
			}
		}
	}
	if len(paths) == 0 {
		t.Fatal("no command, skill or agent prompt: vacuous")
	}
	sort.Strings(paths)
	return files, paths
}

func assertNoPromptCites(t *testing.T, ids []string) {
	t.Helper()
	files, paths := promptPaths(t)
	for _, p := range paths {
		for _, id := range ids {
			if strings.Contains(string(files[p]), id) {
				t.Errorf("%s cites %s", p, id)
			}
		}
	}
}

func TestDesignPrompts_NoTwinIds(t *testing.T) {
	assertNoPromptCites(t, []string{"SYS-LEAF-" + "UNOBSERVED", "SYS-RESOURCE-" + "UNREAD", "TP-OP-" + "OBSERVABLE", "TP-OP-" + "DISTINGUISHABLE"})
}

func TestDesignPrompts_NoRenamedTPIds(t *testing.T) {
	assertNoPromptCites(t, []string{"TP-" + "OP-REACHED", "TP-" + "CLIENT-CONTRACTED", "TP-" + "LABEL-OP", "TP-" + "CLIENT-OPS"})
}

// claudeText is one command, skill or agent prompt by its materialized path.
func claudeText(t *testing.T, path string) string {
	t.Helper()
	files, err := ClaudeFiles()
	if err != nil {
		t.Fatal(err)
	}
	b, ok := files[path]
	if !ok {
		t.Fatalf("no prompt %s", path)
	}
	return string(b)
}

func assertAllContain(t *testing.T, path string, needles []string) {
	t.Helper()
	body := claudeText(t, path)
	for _, n := range needles {
		if !strings.Contains(body, n) {
			t.Errorf("%s does not teach %q", path, n)
		}
	}
}

// The three SPEC §10.2 drawing duties, verbatim.
var existentialDuties = []string{
	"every state-changing call you draw needs a drawn non-blocking read of the same state in the same layer (OBS-E)",
	"every id a use case acts on must be created by a call drawn in the same layer (PRE-E)",
	"a component's decision on an answer needs an answer that can differ between branches (DISC-E)",
}

func TestDesignPrompts_TeachExistentialDuties(t *testing.T) {
	assertAllContain(t, ".claude/commands/system-draft.md", existentialDuties)
	assertAllContain(t, ".claude/agents/system-architect.md", existentialDuties)
}

func TestContractPrompts_TeachBlocking(t *testing.T) {
	for _, p := range []string{".claude/commands/service-detailed-design.md", ".claude/skills/the-method-service-contract/SKILL.md"} {
		assertAllContain(t, p, []string{"blocking: true", "blocking: false", "AmendContract"})
	}
}

// Carry-over teaching: named id defs, CONTRACT-OP-ERROR, the system-actor doctrine, the machine-client
// request, and the typed remedy variants (names from framework-go/testplan/remedy.go).
func TestDesignPrompts_TeachCarryOverItems(t *testing.T) {
	for _, p := range []string{".claude/commands/service-detailed-design.md", ".claude/skills/the-method-service-contract/SKILL.md"} {
		assertAllContain(t, p, []string{"TodoId", "named scalar", "[CONTRACT-OP-ERROR"})
		assertAllContain(t, p, []string{"AddReadOp", "MarkNonBlocking", "AddMintOp", "AddWriterOp", "MarkReadOnly", "WidenResult", "WidenParam", "AddEntryRoute"})
	}
	for _, p := range []string{".claude/commands/system-draft.md", ".claude/agents/system-architect.md"} {
		assertAllContain(t, p, []string{
			"A system actor may enter through a machine Client; it is told nothing through a surface; it is a lane by roleName alone, never linked (a reply may still address it); it never calls a browser surface (web or mcpApp)",
			"UC-SYSTEM-ACTOR", "AmendView", "AmendUseCase", "DrawRead", "DrawWriter", "DrawActorAct", "Relabel", "LinkActor", "DeclareActor",
			"calls its Manager only when its caller asks it to"})
	}
	assertAllContain(t, ".claude/skills/the-method-architecture/SKILL.md", []string{"UC-SYSTEM-ACTOR", "PRE-E", "DISC-E", "calls its Manager only when its caller asks it to"})
}

func TestArchitectureSkill_OneOBSERow(t *testing.T) {
	n := strings.Count(claudeText(t, ".claude/skills/the-method-architecture/SKILL.md"), "| `OBS"+"-E` |")
	if n != 1 {
		t.Errorf("want exactly one OBS-E table row, got %d", n)
	}
}

// OBS-E's surface is the contract's own ops plus same-layer peers sharing its state, never another layer
// (testplan/surface.go): a passage that teaches the OBS-E read must not offer a downstream reader.
func TestDesignPrompts_ObservePassagesNameNoDownstreamReader(t *testing.T) {
	files, paths := promptPaths(t)
	checked := 0
	for _, p := range paths {
		for _, line := range strings.Split(string(files[p]), "\n") {
			if !strings.Contains(line, "OBS"+"-E") {
				continue
			}
			checked++
			if strings.Contains(line, "downstream") {
				t.Errorf("%s: an OBS-E passage offers a downstream reader: %.120s", p, line)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no OBS-E passage: vacuous")
	}
}

// DeclareActor declares a system actor as the node's lane by role; a system actor is never linked.
func TestDesignPrompts_DeclareActorIsNotLinked(t *testing.T) {
	for _, p := range []string{".claude/commands/system-draft.md", ".claude/agents/system-architect.md"} {
		if strings.Contains(claudeText(t, p), "webhook's caller, and link it") {
			t.Errorf("%s teaches DeclareActor as linking the system actor", p)
		}
	}
	assertAllContain(t, ".claude/commands/system-draft.md", []string{"as the node's lane by its role; it is never linked"})
}

// The APP prompt-surface scanner reads a backticked lowerCamel token with a tool verb prefix as a tool
// call. An example op name or a contract field in backticks is not one: reword it at the source. This
// guard names the known offenders only: the registry of real tools lives in APP, so a general regex ban
// here would flag every legitimate tool name; APP's own scanner is the complete gate.
func TestPrompts_NoBackticksOnNonToolTokens(t *testing.T) {
	files, paths := promptPaths(t)
	for _, p := range paths {
		body := string(files[p])
		for _, tok := range []string{"get" + "Sequence", "read" + "Delivered", "`read" + "Only`"} {
			if strings.Contains(body, tok) {
				t.Errorf("%s names %s, which the APP prompt-surface scanner reads as a tool", p, tok)
			}
		}
	}
}

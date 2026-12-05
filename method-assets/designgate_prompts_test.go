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

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
)

// An operation whose scenarios expected to kill it all wait on an unintegrated component is unjudged,
// not a survivor: their assertions count toward the plan, but none ran (final-review F7 a). That holds
// whether the operation has other scenarios that ran and passed with it nulled (they were not expected
// to kill it alone), or no scenario ran at all (it was silent before). A waiting scenario that asserts
// nothing on the operation does not excuse a survivor.
func TestDiscriminate_WaitingKillersLeaveTheOpUnjudged(t *testing.T) {
	ran := testgen.Discrimination{Component: "listManager", Scenario: "add-P1", Op: "AddTodo", NullOp: "ListManager.AddTodo"}
	wait := func(scn, holes string) testgen.DiscriminationWait {
		return testgen.DiscriminationWait{
			Discrimination: testgen.Discrimination{Component: "listManager", Scenario: scn, Op: "AddTodo", NullOp: "ListManager.AddTodo", Holes: holes},
			WaitsOn:        "todo-list-access", Activity: "C-todo-list-access",
		}
	}
	for _, c := range []struct {
		name      string
		survivors int
		want      string
		run       bool
		waits     []testgen.DiscriminationWait
	}{
		{"its killer waits, another ran and passed", 0, "TP-DISCRIMINATE listManager AddTodo: unjudged — waits on todo-list-access (C-todo-list-access): every scenario expected to kill it is skipped until it integrates (add-P2)", true,
			[]testgen.DiscriminationWait{wait("add-P2", "add-P2/s1/expect")}},
		{"every scenario waits", 0, "TP-DISCRIMINATE listManager AddTodo: unjudged — waits on todo-list-access (C-todo-list-access): every scenario expected to kill it is skipped until it integrates (add-P2, add-P3)", false,
			[]testgen.DiscriminationWait{wait("add-P2", "add-P2/s1/expect"), wait("add-P3", "add-P3/s1/effect")}},
		{"the waiting scenario asserts nothing on it", 1, "TP-DISCRIMINATE listManager AddTodo: no scenario kills it (stimulated by add-P1)", true,
			[]testgen.DiscriminationWait{wait("add-P2", "")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var l opLedger
			if c.run {
				l.record(ran, true) // ran, and passed with AddTodo nulled
			}
			for _, w := range c.waits {
				l.wait(w)
			}
			var out bytes.Buffer
			var tl tally
			if err := l.report(&out, &tl); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), c.want) {
				t.Errorf("report = %q, want %q", out.String(), c.want)
			}
			if tl.survivors != c.survivors {
				t.Errorf("survivors = %d, want %d", tl.survivors, c.survivors)
			}
		})
	}
}

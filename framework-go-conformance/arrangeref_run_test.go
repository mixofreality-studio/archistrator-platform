//go:build conformance

package conformance

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// The generated discard scenario of arrangeref_test.go, in the tree a ResourceAccess integrates in
// (no composition root) with the harvested todoListAccess body: the chain builds and vets it, and the scenario host runs it against a real store, where RemoveTodo answers true only
// if the threaded id is the recorded todo's.
func TestArrangeRef_DiscardFirstScenarioRuns(t *testing.T) {
	raw, err := Fixture(arrangeRefFixture)
	if err != nil {
		t.Fatal(err)
	}
	harvest, err := FixtureImpl(arrangeRefFixture)
	if err != nil {
		t.Fatal(err)
	}
	const body = "internal/resourceaccess/todolist/todolistaccess.go"
	src, err := fs.ReadFile(harvest, body)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	if _, err := RunChainOn(ctx, arrangeRefFixture, withArrangeRefTarget(t, raw), dir, WithoutServerComposition(), WithImpl(fstest.MapFS{body: {Data: src}})); err != nil {
		t.Fatalf("RunChain: %v", err)
	}
	const name = "TestScenario_discard_a_todo_P1"
	out, err := run(t, ctx, dir, "go", "test", "-count=1", "-v", "-run", "^"+name+"$", "./internal/resourceaccess/todolist/")
	if err != nil || !strings.Contains(out, "--- PASS: "+name) {
		t.Fatalf("the generated scenario did not pass: %v\n%s", err, tail(out))
	}
}

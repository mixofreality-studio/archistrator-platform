//go:build conformance

package conformance

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
)

// The arrange endpoint of web scenarios (Plan 3 Task 3.5), proved on the built fixture: a browser
// scenario that arranges failNext reaches the booted server through /__scenariohost, and the Manager
// the server composed fails the next call of the named operation.

const (
	// arrangeScenario is the scenario of the web plan the proof arranges a fault before.
	arrangeScenario = "add-a-todo-P1"
	// webSurface is the todomvc fixture's browser surface (its serviceContracts key).
	webSurface = "todoWebApp"
)

// uitestsPackage seats the Playwright project the generated specs run in: the app's own `uitests`
// directory, which the generators write specs into and an app (not the scaffold) installs Playwright in.
const uitestsPackage = `{
  "name": "conformance-uitests",
  "private": true,
  "version": "0.0.0",
  "type": "module",
  "devDependencies": {
    "@playwright/test": "1.60.0"
  }
}
`

// run runs a command in dir under ctx and returns its combined output.
func run(t *testing.T, ctx context.Context, dir string, name string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- fixed argv of the proof
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// seatUITests installs Playwright and its browser in the built app's uitests directory.
func seatUITests(t *testing.T, ctx context.Context, dir string) {
	t.Helper()
	ui := filepath.Join(dir, "uitests")
	if err := os.MkdirAll(ui, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ui, "package.json"), []byte(uitestsPackage), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{
		{"npm", "install", "--no-audit", "--no-fund"},
		{"npx", "playwright", "install", "chromium"},
	} {
		if out, err := run(t, ctx, ui, argv[0], argv[1:]...); err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(argv, " "), err, out)
		}
	}
}

// webscenarios runs the built app's generated scenario under the scenario host: the exit status and
// the combined output of `go tool webscenarios -grep <the scenario's title>`. The fixture's SPA is the
// generated scaffold (the RUN-021 harvest's hand-written bodies are the server's), which cannot satisfy
// the surface check the scenarios project depends on, so the run is made without its dependencies
// (--no-deps): the round trip under proof is the arrange endpoint's, not the surface's.
func webscenarios(t *testing.T, ctx context.Context, dir, scenario string) (int, string) {
	t.Helper()
	grep := `(?:^|\s)` + scenario + ` — `
	out, err := run(t, ctx, dir, "go", "tool", "webscenarios", "-C", "uitests",
		"-config", "generated/"+webSurface+"/playwright.config.gen.ts", "-grep", grep, "--", "--no-deps")
	if err == nil {
		return 0, out
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), out
	}
	t.Fatalf("go tool webscenarios: %v\n%s", err, out)
	return -1, out
}

// The web plan's add-a-todo-P1, as the fault proof rewrites it: the member types a todo and submits it.
// What the page shows is read from the UI design: an added todo appears as a row and the field clears;
// "On an error the field keeps its text so the member can retry" (R-ADD), and no row appears.
const (
	addWording = "Buy milk"
	addReply   = arrangeScenario + "/s1/reply/out-team-member"
)

// observed is a UIObservable of an element of the design: {"kind", "model": {"target", ...}}.
func observed(kind, element string, more map[string]any) map[string]any {
	m := map[string]any{"target": map[string]any{"element": element}}
	for k, v := range more {
		m[k] = v
	}
	return map[string]any{"kind": kind, "model": m}
}

var (
	// servedPage is the page after the Manager kept the todo: the row, and the field cleared.
	servedPage = []any{observed("visible", "todo-item", nil), observed("text", "todo-title", map[string]any{"text": addWording}), observed("value", "new-todo-input", map[string]any{"value": ""})}
	// refusedPage is the page after the Manager refused it: no row, and the field keeps the wording.
	refusedPage = []any{observed("hidden", "todo-item", nil), observed("value", "new-todo-input", map[string]any{"value": addWording})}
)

// fillLiteral is a Literal fill of v.
func fillLiteral(v any) map[string]any { return fillOf("literal", map[string]any{"json": v}) }

// failNextAddTodo is the environment step that makes the next listManager.AddTodo fail as Unavailable
// (ListError: the store stayed unavailable; nothing was kept).
var failNextAddTodo = fillOf("failNext", map[string]any{"component": "list-manager", "op": "AddTodo", "code": "Unavailable"})

// withWebFault is the fixture with the web plan's arrangeScenario rewritten: no setup, env as given,
// the member typing addWording and pressing Enter, and page as what the step's reply shows.
func withWebFault(t *testing.T, raw []byte, env []any, page []any) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	holes := dig(t, doc, "phaseArtifacts", "testPlan", webSurface, "holes")
	for _, id := range []string{arrangeScenario + "/setup", arrangeScenario + "/env", arrangeScenario + "/s1/act", addReply} {
		if _, ok := holes[id]; !ok {
			t.Fatalf("the fixture's %s plan has no hole %s", webSurface, id)
		}
	}
	holes[arrangeScenario+"/setup"] = fillOf("setup", map[string]any{"calls": []any{}})
	holes[arrangeScenario+"/env"] = fillOf("env", map[string]any{"steps": env})
	holes[arrangeScenario+"/s1/act"] = fillOf("uiActions", map[string]any{"items": []any{
		map[string]any{"kind": "fill", "model": map[string]any{"target": map[string]any{"element": "new-todo-input"}, "value": addWording}},
		map[string]any{"kind": "press", "model": map[string]any{"target": map[string]any{"element": "new-todo-input"}, "key": "Enter"}},
	}})
	holes[addReply] = fillOf("uiObservations", map[string]any{"items": page})
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// regenerate writes the one-off model over the built app's state and regenerates its tests.
func regenerate(t *testing.T, ctx context.Context, dir string, model []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".aiarch", "state", "project.json"), model, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, ctx, dir, "go", "tool", "testgen", "-project", ".aiarch/state/project.json",
		"-root", ".", "-uitests", "uitests/generated"); err != nil {
		t.Fatalf("testgen over the one-off fill: %v\n%s", err, out)
	}
}

// A browser scenario whose environment arranges failNext{listManager, AddTodo, Unavailable} reaches the
// booted server through /__scenariohost: the Manager the server composed refuses the member's next add.
// The web plan's add-a-todo-P1 (the member types a todo and presses Enter) is run three ways against
// the harvested SPA:
//
//   - control: no fault; the page shows the kept todo: the scenario PASSES;
//   - fault, refusal shown: the same add after failNext; the page shows no row and keeps the typed
//     wording: the scenario PASSES only if the fault reached the server;
//   - fault, service expected: the same add after failNext, still expecting the kept todo: the scenario
//     FAILS.
//
// Each run goes through the scenario host, which gives back everything it launched (exit 3 names a
// leftover container or volume).
func TestPlaywright_ArrangeFailNextRoundTrip(t *testing.T) {
	raw, err := Fixture("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	impl, err := FixtureImpl("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	if _, err := RunChainOn(ctx, "todomvc", raw, dir, WithImpl(impl)); err != nil {
		t.Fatalf("RunChain: %v", err)
	}
	seatUITests(t, ctx, dir)
	before, err := DockerInventory(ctx)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("control: the add is served", func(t *testing.T) {
		regenerate(t, ctx, dir, withWebFault(t, raw, []any{}, servedPage))
		if code, out := webscenarios(t, ctx, dir, arrangeScenario); code != 0 {
			t.Fatalf("the control exited %d, want 0:\n%s", code, out)
		}
	})

	t.Run("fault: the page shows the add refused", func(t *testing.T) {
		regenerate(t, ctx, dir, withWebFault(t, raw, []any{failNextAddTodo}, refusedPage))
		spec, err := os.ReadFile(filepath.Join(dir, "uitests", "generated", webSurface, arrangeScenario+".spec.gen.ts")) // #nosec G304 -- the tree this test built
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(spec), "kind: 'failNext', component: 'listManager', operation: 'AddTodo', errorCode: 'Unavailable'") {
			t.Fatalf("the regenerated spec does not arrange the fault:\n%s", spec)
		}
		if code, out := webscenarios(t, ctx, dir, arrangeScenario); code != 0 {
			t.Fatalf("the faulted add was not refused (exit %d): the fault did not reach the server\n%s", code, out)
		}
	})

	t.Run("fault: the scenario fails where the add was expected to be served", func(t *testing.T) {
		regenerate(t, ctx, dir, withWebFault(t, raw, []any{failNextAddTodo}, servedPage))
		code, out := webscenarios(t, ctx, dir, arrangeScenario)
		switch code {
		case 0:
			t.Fatalf("the scenario passed with its AddTodo refused: the fault did not reach the booted server\n%s", out)
		case 3:
			t.Fatalf("the scenario host left something behind:\n%s", out)
		}
		// It fails where the page shows the add refused: the row it expected is never shown (todo-item /
		// todo-title), and the field keeps the wording the served page would have cleared.
		if !strings.Contains(out, "todo-item") && !strings.Contains(out, "todo-title") && !strings.Contains(out, "new-todo-input") {
			t.Errorf("the scenario failed (exit %d), but not at the page the served add shows:\n%s", code, out)
		}
	})

	after, err := DockerInventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if left := DockerLeftovers(ctx, before, after); len(left) > 0 {
		t.Errorf("the runs left docker resources behind: %v", left)
	}
}

// goScenario is the generated Go test of the listManager scenario the FailNext proof arranges on
// (add-a-todo-P1: AddTodo, whose workflow reaches todoListAccess.RecordTodo and RecallList, never
// PurgeCompleted), and goScenarioPkg the package it is generated into.
const (
	goScenario    = "TestScenario_add_a_todo_P1"
	goScenarioPkg = "./internal/manager/list"
)

// failNextAccess is the environment step that makes the next call of todoListAccess's op fail as
// StoreUnavailable (AccessError: the store could not be reached), which the Manager reports as
// Unavailable (ListError: "TodoListAccess stayed StoreUnavailable").
func failNextAccess(op string) map[string]any {
	return fillOf("failNext", map[string]any{"component": "todo-list-access", "op": op, "code": "StoreUnavailable"})
}

// withGoFailNext is the fixture with fault as the environment of the listManager fill of
// arrangeScenario (the environment is armed after the setup, so no setup call takes it). When refused,
// the step expects the Manager's mapped error, and its effect the list the refused add left unchanged.
func withGoFailNext(t *testing.T, raw []byte, fault map[string]any, refused bool) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	holes := dig(t, doc, "phaseArtifacts", "testPlan", "listManager", "holes")
	env := dig(t, holes, arrangeScenario+"/env", "model")
	steps, _ := env["steps"].([]any)
	env["steps"] = append(steps, fault)
	if refused {
		holes[arrangeScenario+"/s1/expect"] = fillOf("fails", map[string]any{"code": "Unavailable"})
		effect := dig(t, holes, arrangeScenario+"/s1/effect", "model", "holes")
		expect := dig(t, effect, arrangeScenario+"/s1/effect/expect", "model", "value")
		todos, _ := expect["todos"].([]any)
		expect["todos"] = todos[:len(todos)-1] // the added todo is not kept
		expect["itemsLeft"] = len(todos) - 1
		expect["totalCount"] = len(todos) - 1
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// goTest runs the generated scenario test in the built app: whether it passed, and its output.
func goTest(t *testing.T, ctx context.Context, dir string) (bool, string) {
	t.Helper()
	out, err := run(t, ctx, dir, "go", "test", "-p", "1", "-count=1", "-run", "^"+goScenario+"$", goScenarioPkg)
	return err == nil, out
}

// A Go scenario's failNext reaches the component through the fault wrappers of scenariocompose, and a
// fault no call takes fails the test instead of passing silently (ISS-038-2). Over the built todomvc
// app, the listManager fill add-a-todo-P1 is regenerated twice:
//
//   - failNext{todoListAccess, RecordTodo, StoreUnavailable}, the op AddTodo's workflow calls, with the
//     step expecting the Manager's mapped error (Unavailable): the test PASSES, so the fault
//     reached the ResourceAccess and the Manager mapped it;
//   - failNext{todoListAccess, PurgeCompleted, StoreUnavailable}, an op that path never calls, with the
//     step expecting the normal outcome: the test FAILS, saying that no call took the fault.
func TestGoScenario_FailNextIsTakenOrFailsTheTest(t *testing.T) {
	raw, err := Fixture("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	// The build carries the harvested bodies, as acceptanceBuild does: add-a-todo-P1 sets up a todo
	// through the Manager before the fault is armed, and the null bodies of a plain RunChain build return
	// empty values there, so the scenario would fail at its setup call and never reach the fault. No
	// browser is needed, so Playwright is not seated.
	impl, err := FixtureImpl("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if _, err := RunChainOn(ctx, "todomvc", raw, dir, WithImpl(impl)); err != nil {
		t.Fatalf("RunChain (harvested bodies): %v", err)
	}

	t.Run("a fault on an op the path calls is taken", func(t *testing.T) {
		regenerate(t, ctx, dir, withGoFailNext(t, raw, failNextAccess("RecordTodo"), true))
		if ok, out := goTest(t, ctx, dir); !ok {
			t.Fatalf("the scenario with failNext on todoListAccess.RecordTodo did not pass: the fault did not reach the ResourceAccess\n%s", out)
		}
	})

	t.Run("a fault on an op the path never calls fails the test", func(t *testing.T) {
		regenerate(t, ctx, dir, withGoFailNext(t, raw, failNextAccess("PurgeCompleted"), false))
		ok, out := goTest(t, ctx, dir)
		if ok {
			t.Fatalf("the scenario passed with a failNext nothing took:\n%s", out)
		}
		if !strings.Contains(out, "no call took it") || !strings.Contains(out, "todoListAccess.PurgeCompleted") {
			t.Errorf("the scenario failed, but not naming the untaken fault (todoListAccess.PurgeCompleted, no call took it):\n%s", out)
		}
	})

	// A null-subject run asks only whether the assertions kill. review-the-list-in-a-chosen-view-P1 reads
	// the list (OpenList, whose workflow reads todoListAccess.RecallList) and has no effect probe; with
	// OpenList nulled the callee is never reached, so a fault on RecallList stays untaken, and the host
	// reports nothing (scenariohost.NullRun). Its step here asserts only what the null answer holds, so
	// the run survives.
	t.Run("null run: an untaken fault on a callee earns no kill", func(t *testing.T) {
		regenerate(t, ctx, dir, withReadFault(t, raw, failNextAccess("RecallList"), map[string]any{"itemsLeft": 0}))
		out, err := nullRun(t, ctx, dir, goScenarioPkg, readScenarioTest, "ListManager.OpenList")
		if err != nil || !strings.Contains(out, "--- PASS: "+testgen.DiscriminateTest+"/") {
			t.Fatalf("the vacuous scenario was killed by the null run:\n%s", out)
		}
		if strings.Contains(out, "no call took it") {
			t.Errorf("the untaken-fault check fired in a null-subject run:\n%s", out)
		}
	})

	// A null-subject run is only ever an entry of testgen -discriminate's batch: AIARCH_NULL_OPS exported
	// to a whole `go test` would null the subject and silence the untaken-fault checks, so the package's
	// TestMain refuses to run at all.
	t.Run("a stray AIARCH_NULL_OPS export is refused", func(t *testing.T) {
		out, err := runEnv(t, ctx, dir, []string{"AIARCH_NULL_OPS=ListManager.OpenList"}, "go", "test", "-p", "1", "-count=1", "-v", "-run", "^"+readScenarioTest+"$", goScenarioPkg)
		if err == nil || !strings.Contains(out, "outside testgen -discriminate's batch") {
			t.Fatalf("a run with AIARCH_NULL_OPS exported was not refused (%v):\n%s", err, out)
		}
		if strings.Contains(out, "=== RUN") {
			t.Errorf("the refused package ran a test:\n%s", out)
		}
	})

	// The real run of the same scenario still proves the fault aimed: one on an op its path never calls
	// fails it, and only for that (its own assertions hold).
	t.Run("real run: the same scenario's mis-aimed fault still fails it", func(t *testing.T) {
		regenerate(t, ctx, dir, withReadFault(t, raw, failNextAccess("PurgeCompleted"), nil))
		out, err := run(t, ctx, dir, "go", "test", "-p", "1", "-count=1", "-run", "^"+readScenarioTest+"$", goScenarioPkg)
		if err == nil {
			t.Fatalf("the real run passed with a failNext nothing took:\n%s", out)
		}
		if !strings.Contains(out, "no call took it") || !strings.Contains(out, "todoListAccess.PurgeCompleted") {
			t.Errorf("the real run failed, but not naming the untaken fault:\n%s", out)
		}
		if strings.Contains(out, readScenario+" step 1") {
			t.Errorf("the real run failed at its step, not only on the untaken fault:\n%s", out)
		}
	})
}

// readScenario is a listManager read scenario with no effect probe (OpenList, whose workflow reads
// todoListAccess.RecallList), and readScenarioTest its generated test.
const (
	readScenario     = "review-the-list-in-a-chosen-view-P1"
	readScenarioTest = "TestScenario_review_the_list_in_a_chosen_view_P1"
)

// withReadFault is the fixture with fault as the environment of the listManager fill of readScenario,
// its step expecting value when given (else the fill's own).
func withReadFault(t *testing.T, raw []byte, fault, value map[string]any) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	holes := dig(t, doc, "phaseArtifacts", "testPlan", "listManager", "holes")
	env := dig(t, holes, readScenario+"/env", "model")
	steps, _ := env["steps"].([]any)
	env["steps"] = append(steps, fault)
	if value != nil {
		holes[readScenario+"/s1/expect"] = fillOf("returns", map[string]any{"value": value})
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

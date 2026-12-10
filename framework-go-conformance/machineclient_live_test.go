//go:build conformance

package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// A machine client's scenario runs live against the harvested implementation (Task 6.10, binding): the
// todoApi scenario resume-the-list-P2 (the agent opens alice's list over REST), on the app the chain
// builds with the harvest's bodies and launches per scenario (scenariohost.LaunchDevstack), every call
// made as the principal the fill names (X-Dev-Principal, which the launch allowlists). Its setup adds
// three todos, marks one, and reads the list back through the same operation the step stimulates
// (todoApi.ListOpenList), so the setup and the stimulus share an op:
//
//	(a) the setup calls are made through the arrange mount (the Manager's routes over the real components)
//	    and pass, and the scenario passes;
//	(b) a failNext the environment arms (listManager.OpenList, Unavailable) fires on the stimulus: the
//	    step expecting that refusal passes, and the same step expecting the list fails;
//	(c) with ListOpenList nulled (the AIARCH_NULL_OPS of the -discriminate run of that op), the setup's
//	    ListOpenList still succeeds (setup runs on the arrange mount, outside the null-operation
//	    middleware) while the stimulus is nulled: the scenario fails at step 1, never at a setup call;
//	(d) with ListOpenList nulled, a scenario whose step asserts nothing a null answer misses survives
//	    though a failNext is armed on the nulled op: that fault stays untaken (the null wrapper is no fault
//	    seam), and a null-subject run reports no untaken fault (scenariohost.NullRun), so the untaken-fault
//	    check earns the null run no kill.
const (
	liveClient   = "todoApi"
	liveScenario = "resume-the-list-P2"
	liveOp       = "ListOpenList"
	liveTest     = "TestScenario_resume_the_list_P2"
)

// liveSetupReads is the setup's last call, the same operation as the stimulus: it reads alice's list
// as the setup left it.
var liveSetupRead = map[string]any{
	"op": "setup:todo-api.ListOpenList", "as": "team-agent",
	"inputs": map[string]any{"setup/in/owner": fillLiteral("alice"), "setup/in/view": fillLiteral("all")},
	"expect": fillOf("returns", map[string]any{"value": map[string]any{"owner": "alice", "totalCount": 3, "itemsLeft": 2}}),
}

// liveFill is the fixture with the live scenario's setup extended by liveSetupRead, its environment env
// and its step's expect as given (nil keeps the fill's own).
func liveFill(t *testing.T, raw []byte, env []any, expect map[string]any) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	holes := dig(t, doc, "phaseArtifacts", "testPlan", liveClient, "holes")
	setup := dig(t, holes, liveScenario+"/setup", "model")
	calls, _ := setup["calls"].([]any)
	if len(calls) == 0 {
		t.Fatalf("the fixture's %s %s has no setup to extend", liveClient, liveScenario)
	}
	setup["calls"] = append(calls, liveSetupRead)
	holes[liveScenario+"/env"] = fillOf("env", map[string]any{"steps": env})
	if expect != nil {
		holes[liveScenario+"/s1/expect"] = expect
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	// Every one-off fill is one the plan gate admits (phases 1–6): the runs below judge the generated
	// test, never a fill the platform would refuse.
	p, _, err := methodcheck.DecodeProject(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range testplan.Check(p, liveClient, p.PhaseArtifacts.TestPlan[liveClient], testplan.CheckOptions{}) {
		if f.ToMethodcheck().Severity == methodcheck.SeverityError {
			t.Fatalf("the one-off fill is refused: %s %s at %v: %s", f.Family, f.Code, f.At(), f.Message())
		}
	}
	return out
}

// liveNullOp is the AIARCH_NULL_OPS value the -discriminate run of the live scenario's stimulus uses,
// and the package of its generated test.
func liveNullOp(t *testing.T, model []byte) (nullOp, pkg string) {
	t.Helper()
	out, err := testgen.Generate(model, testgen.Config{ModulePath: "example.com/conformance/todomvc"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range out.Discriminate {
		if d.Component == liveClient && d.Scenario == liveScenario && d.Op == liveOp {
			return d.NullOp, d.Package
		}
	}
	t.Fatalf("testgen -discriminate makes no run of %s %s under %s", liveClient, liveScenario, liveOp)
	return "", ""
}

// liveRun runs the live scenario's generated test in the built app with nullOps nulled ("" runs the
// real subject), as the one entry of the package's TestDiscriminate (nullRun): whether it passed, and
// its output.
func liveRun(t *testing.T, ctx context.Context, dir, pkg, nullOps string) (bool, string) {
	t.Helper()
	out, err := nullRun(t, ctx, dir, "./"+pkg+"/", liveTest, nullOps)
	if !strings.Contains(out, "=== RUN   "+testgen.DiscriminateTest+"/") {
		t.Fatalf("the live scenario did not run (%v):\n%s", err, tail(out))
	}
	return err == nil, out
}

// nullRun runs the generated scenario test of pkg with nullOps nulled ("" runs the real subject) the
// way testgen -discriminate does: as the one entry of the package's TestDiscriminate, whose process
// carries AIARCH_NULL_OPS empty (the scenario host refuses a process that exports it) and whose entry
// sets it, with the package's nullOps, for that run alone.
func nullRun(t *testing.T, ctx context.Context, dir, pkg, test, nullOps string) (string, error) {
	t.Helper()
	list, err := json.Marshal([]map[string]string{{"id": test + "#" + nullOps, "test": test, "nullOps": nullOps}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "runs.json")
	if err := os.WriteFile(file, list, 0o600); err != nil {
		t.Fatal(err)
	}
	return runEnv(t, ctx, dir, []string{"AIARCH_NULL_OPS=", testgen.DiscriminateEnv + "=" + file},
		"go", "test", "-p", "1", "-count=1", "-v", "-run", "^"+testgen.DiscriminateTest+"$", pkg)
}

func TestMachineClient_LiveSetupFailNextAndNull(t *testing.T) {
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
		t.Fatalf("RunChain (harvested bodies): %v", err)
	}
	before, err := DockerInventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	served := liveFill(t, raw, []any{}, nil)
	nullOp, pkg := liveNullOp(t, served)
	src := func() string {
		b, err := os.ReadFile(filepath.Join(dir, pkg, "client_scenarios.gen_test.go")) // #nosec G304 -- the tree this test built
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Run("a: the setup passes through the arrange mount", func(t *testing.T) {
		regenerate(t, ctx, dir, served)
		gen := src()
		for _, want := range []string{
			`scenariohost.RESTClient(t, app, principal("team-agent"), setupRoutes).Call(h.Context(t), "todoApi.listAddTodo", setupArgs1)`,
			`scenariohost.RESTClient(t, app, principal("team-agent"), setupRoutes).Call(h.Context(t), "todoApi.listOpenList", setupArgs5)`,
			`Path: "/__scenariohost/contractCall/`,
		} {
			if !strings.Contains(gen, want) {
				t.Fatalf("the generated test does not make the setup call %s:\n%s", want, gen)
			}
		}
		if ok, out := liveRun(t, ctx, dir, pkg, ""); !ok {
			t.Fatalf("the scenario did not pass against the harvested bodies:\n%s", tail(out))
		}
	})

	t.Run("b: a failNext fires on the stimulus", func(t *testing.T) {
		fault := []any{fillOf("failNext", map[string]any{"component": "list-manager", "op": "OpenList", "code": "Unavailable"})}
		regenerate(t, ctx, dir, liveFill(t, raw, fault, fillOf("fails", map[string]any{"code": "Unavailable"})))
		if !strings.Contains(src(), `h.FailNext(t, "listManager", "OpenList", "Unavailable")`) {
			t.Fatalf("the generated test does not arm the fault:\n%s", src())
		}
		if ok, out := liveRun(t, ctx, dir, pkg, ""); !ok {
			t.Fatalf("the step expecting the armed refusal did not pass: the fault did not fire on the stimulus\n%s", tail(out))
		}
		regenerate(t, ctx, dir, liveFill(t, raw, fault, nil))
		ok, out := liveRun(t, ctx, dir, pkg, "")
		if ok {
			t.Fatalf("the step expecting the list passed with the fault armed: the fault did not fire\n%s", tail(out))
		}
		if !strings.Contains(out, liveScenario+" step 1: ") {
			t.Errorf("the scenario failed, but not at step 1 (the stimulus):\n%s", tail(out))
		}
	})

	t.Run("c: nulled, the setup still succeeds and the stimulus is nulled", func(t *testing.T) {
		if nullOp == "" {
			t.Fatal("the -discriminate run of the stimulus nulls nothing")
		}
		regenerate(t, ctx, dir, served)
		ok, out := liveRun(t, ctx, dir, pkg, nullOp)
		if ok {
			t.Fatalf("the scenario passed with %s nulled: the stimulus was not nulled\n%s", nullOp, tail(out))
		}
		if !strings.Contains(out, liveScenario+" step 1: ") {
			t.Errorf("with %s nulled the scenario failed, but not at step 1 (the stimulus):\n%s", nullOp, tail(out))
		}
		if strings.Contains(out, liveScenario+" setup ") {
			t.Errorf("with %s nulled a setup call failed: setup must run on the real components\n%s", nullOp, tail(out))
		}
		t.Logf("%s nulled: the scenario fails at the stimulus only\n%s", nullOp, tail(out))
	})

	t.Run("d: nulled, a fault armed on the nulled op earns no kill", func(t *testing.T) {
		// The step asserts only what the null answer also holds (itemsLeft 0), so the null-subject run must
		// survive: the fault armed on the call it nulls stays untaken, and the null-subject run reports
		// no untaken fault (scenariohost.NullRun), so the check cannot kill the run for it
		// (TP-DISCRIMINATE would count an unearned kill).
		fault := []any{fillOf("failNext", map[string]any{"component": "list-manager", "op": "OpenList", "code": "Unavailable"})}
		regenerate(t, ctx, dir, liveFill(t, raw, fault, fillOf("returns", map[string]any{"value": map[string]any{"itemsLeft": 0}})))
		ok, out := liveRun(t, ctx, dir, pkg, nullOp)
		if !ok {
			t.Fatalf("with %s nulled the vacuous scenario was killed (the fault armed on the nulled op stayed untaken?)\n%s", nullOp, tail(out))
		}
		if strings.Contains(out, "no call took it") {
			t.Errorf("the untaken-fault check fired on a null-subject run:\n%s", tail(out))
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

// runEnv is run with env added to the command's environment.
func runEnv(t *testing.T, ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	t.Helper()
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		t.Setenv(k, v)
	}
	out, err := run(t, ctx, dir, name, args...)
	if err != nil {
		return out, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}

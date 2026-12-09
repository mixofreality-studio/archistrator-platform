package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
)

// discriminateArgs returns the args that discriminate the testgen fixture in a temp module.
func discriminateArgs(t *testing.T) []string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app/server\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join("..", "..", "testgen", "testdata", "project_tp.json")
	return []string{"-project", project, "-root", root, "-uitests", "uitests/generated", "-discriminate"}
}

// The three things a scenario's `go test -v` run can say, as the go tool prints them.
func passedRun(test string) (string, error) {
	return "=== RUN   " + test + "\n--- PASS: " + test + " (0.01s)\nPASS\nok  \texample.com/app/server/internal/manager/billing\t0.1s\n", nil
}

func failedRun(test string) (string, error) {
	return "=== RUN   " + test + "\n--- FAIL: " + test + " (0.01s)\nFAIL\nFAIL\texample.com/app/server/internal/manager/billing\t0.1s\n", errors.New("exit status 1")
}

// exitedRun is what a package whose TestMain exits before any test ran prints: a bare FAIL line and
// no `--- FAIL:` for any test.
func exitedRun() (string, error) {
	return "scenariohost: Workflows.Register registered no workflow\nFAIL\texample.com/app/server/internal/manager/billing\t0.4s\nFAIL\n", errors.New("exit status 1")
}

// recorder is a go-test runner that answers by the AIARCH_NULL_OPS an entry carries ("" is the real
// subject) and the test it is asked to run. The Go runs reach it as batches (one `go test` process per
// package phase running the generated TestDiscriminate over the list AIARCH_DISCRIMINATE names): it
// answers every entry of a batch as the per-run driver did and replies with the `go test -json` events
// the generated driver's subtests would print. calls and envs hold one record per entry; processes counts
// the runner's batch invocations and batches the ids each held.
type recorder struct {
	calls     []string
	envs      [][]string
	processes int
	batches   [][]string
	batchArgs [][]string
	answer    func(nullOps, test string) (string, error)
}

// batchEvents renders one entry's answer as the -json events its subtest would produce; an answer that
// proves nothing about the entry (a build failure, a TestMain exit) produces no event, only the
// process's own output.
func batchEvents(pkg, id, test, out string, err error) (events []string, raw string) {
	name := "TestDiscriminate/" + id
	event := func(action, output string) string {
		b, _ := json.Marshal(map[string]string{"Action": action, "Package": pkg, "Test": name, "Output": output})
		return string(b)
	}
	switch classify(out, err, test).(type) {
	case ranPassed:
		return []string{event("output", out), event("pass", "")}, ""
	case ranFailed:
		return []string{event("output", out), event("fail", "")}, ""
	case ranInconclusive:
		if strings.Contains(out, "--- SKIP") {
			return []string{event("skip", "")}, ""
		}
	}
	return nil, out
}

// runBatch answers one `go test -json -run ^TestDiscriminate$` of a package.
func (r *recorder) runBatch(env []string, args []string) (string, error) {
	file := ""
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "AIARCH_DISCRIMINATE="); ok {
			file = v
		}
	}
	rawList, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	var list []struct{ ID, Test, NullOps string }
	if err := json.Unmarshal(rawList, &list); err != nil {
		return "", err
	}
	pkg := strings.TrimSuffix(strings.TrimPrefix(args[len(args)-1], "./"), "/")
	r.processes++
	r.batchArgs = append(r.batchArgs, args)
	var ids, lines []string
	var failed bool
	var raws []string
	for _, e := range list {
		ids = append(ids, e.ID)
		r.calls = append(r.calls, e.NullOps+" test -run ^"+e.Test+"$ ./"+pkg+"/")
		r.envs = append(r.envs, env)
		out, err := r.answer(e.NullOps, e.Test)
		events, raw := batchEvents(pkg, e.ID, e.Test, out, err)
		lines = append(lines, events...)
		if raw != "" {
			raws = append(raws, raw)
		}
		failed = failed || err != nil
	}
	r.batches = append(r.batches, ids)
	out := strings.Join(append(lines, raws...), "\n") + "\n"
	if failed {
		return out, errors.New("exit status 1")
	}
	return out, nil
}

func (r *recorder) run(dir string, env []string, args ...string) (string, error) {
	if slices.Contains(args, "^TestDiscriminate$") {
		return r.runBatch(env, args)
	}
	nullOps, test := "", ""
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, "AIARCH_NULL_OPS="); ok {
			nullOps = v
		}
	}
	for i, a := range args {
		if a == "-run" && i+1 < len(args) {
			test = strings.TrimSuffix(strings.TrimPrefix(args[i+1], "^"), "$")
		}
	}
	r.calls = append(r.calls, nullOps+" "+strings.Join(args, " "))
	r.envs = append(r.envs, env)
	return r.answer(nullOps, test)
}

// nulled counts the recorded runs that null an operation.
func (r *recorder) nulled() int {
	n := 0
	for _, c := range r.calls {
		if !strings.HasPrefix(c, " ") {
			n++
		}
	}
	return n
}

// A scenario that passes against its real subject and still passes with its stimulus nulled is a
// survivor: it is named on stdout and the run exits non-zero.
func TestDiscriminate_SurvivorIsAnError(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" || nullOps == "BillingManager.RecordPayment" {
			return passedRun(test) // the real subject passes; RecordPayment nulled survives
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	err := runWith(args, &out, &errOut, r.run)
	if !errors.Is(err, errSurvivors) {
		t.Fatalf("err = %v, want errSurvivors\nout: %s\nerr: %s", err, out.String(), errOut.String())
	}
	if errors.Is(err, errBroken) {
		t.Errorf("every scenario passes against its real subject; none is broken: %v", err)
	}
	if want := "TP-DISCRIMINATE billingManager RecordPayment: no scenario kills it (stimulated by process-order-P2)"; !strings.Contains(out.String(), want) {
		t.Errorf("missing %q in %q", want, out.String())
	}
	if strings.Count(out.String(), "TP-DISCRIMINATE") != 1 {
		t.Errorf("only the surviving pair is named: %q", out.String())
	}
	if r.nulled() < 5 {
		t.Errorf("every (scenario, op) pair runs once nulled; got %d: %v", r.nulled(), r.calls)
	}
	for _, c := range r.calls {
		if !strings.Contains(c, "-run ^TestScenario_") || !strings.Contains(c, "./internal/") {
			t.Errorf("a run is not one scenario in one package: %q", c)
		}
	}
}

// When the real subject passes every scenario and every nulled run fails, the scenarios
// discriminate: green.
func TestDiscriminate_AllFailIsGreen(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	if err := runWith(args, &out, &errOut, r.run); err != nil {
		t.Fatalf("the real subject passes and every nulled run fails, so the scenarios discriminate: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "TP-DISCRIMINATE") || strings.Contains(out.String(), "TP-BROKEN") {
		t.Errorf("no survivors and no broken scenarios expected: %q", out.String())
	}
	// Every operation's kill is stated, positively, with the scenarios that killed it.
	if !strings.Contains(out.String(), "TP-KILLED billingManager RecordPayment: killed by ") {
		t.Errorf("no TP-KILLED line for the killed RecordPayment: %q", out.String())
	}
}

// The null run of a scenario means something only when the scenario passes against its real
// subject. A scenario that fails there fails under the null subject too, and counting that as a
// kill is what let a vacuous binding through: it is TP-BROKEN, its null runs are never made, and
// it is not green.
func TestDiscriminate_RequiresRealPassBeforeNull(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps != "" {
			return passedRun(test) // would be a survivor, if it were ever asked
		}
		if test == "TestScenario_process_order_P2" {
			return failedRun(test) // broken against the real subject
		}
		return passedRun(test)
	}}
	var out, errOut bytes.Buffer
	err := runWith(args, &out, &errOut, r.run)
	if !errors.Is(err, errBroken) {
		t.Fatalf("err = %v, want errBroken\nout: %s", err, out.String())
	}
	if want := "TP-BROKEN billingManager process-order-P2"; !strings.Contains(out.String(), want) {
		t.Errorf("missing %q in %q", want, out.String())
	}
	if strings.Contains(out.String(), "TP-DISCRIMINATE billingManager process-order-P2") {
		t.Errorf("a scenario that fails against its real subject was nulled: %q", out.String())
	}
	for _, c := range r.calls {
		if !strings.HasPrefix(c, " ") && strings.Contains(c, "-run ^TestScenario_process_order_P2$") {
			t.Errorf("a broken scenario was run nulled: %q", c)
		}
	}
}

// The real-subject run must not inherit a null list from the environment: it sets the variable empty.
func TestDiscriminate_RealRunClearsNullOps(t *testing.T) {
	t.Setenv("AIARCH_NULL_OPS", "BillingManager.RecordPayment")
	args := discriminateArgs(t)
	r := &recorder{answer: func(nullOps, test string) (string, error) { return passedRun(test) }}
	var out, errOut bytes.Buffer
	_ = runWith(args, &out, &errOut, r.run)
	real := 0
	for i, c := range r.calls {
		if !strings.HasPrefix(c, " ") {
			continue
		}
		real++
		if !slices.Contains(r.envs[i], "AIARCH_NULL_OPS=") {
			t.Errorf("the real-subject run does not clear AIARCH_NULL_OPS: %q", r.envs[i])
		}
	}
	if real == 0 {
		t.Fatal("no real-subject run was made")
	}
}

// A run that did not execute the scenario proves nothing either way: a build failure, a skip, or a
// test binary that exited before the test reported (a TestMain exit prints a bare FAIL line) is
// reported as the tool's error, never counted as a kill or a survivor. It is checked in the
// real-subject run and in a nulled run.
func TestDiscriminate_InconclusiveRunIsAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		out string
		err error
	}{
		"build failure": {"FAIL\texample.com/app/server/internal/manager/billing [build failed]\n", errors.New("exit status 1")},
		"skip":          {"=== RUN   TestScenario_x\n--- SKIP: TestScenario_x (0.00s)\nPASS\n", nil},
		"no tests":      {"testing: warning: no tests to run\nPASS\n", nil},
		"testmain exit": {"scenariohost: Workflows.Register registered no workflow\nFAIL\texample.com/app/server/internal/manager/billing\t0.4s\nFAIL\n", errors.New("exit status 1")},
	} {
		for _, when := range []string{"real", "nulled"} {
			t.Run(name+"/"+when, func(t *testing.T) {
				args := discriminateArgs(t)
				r := &recorder{answer: func(nullOps, test string) (string, error) {
					if (nullOps == "") == (when == "real") {
						return tc.out, tc.err
					}
					return passedRun(test)
				}}
				var out, errOut bytes.Buffer
				err := runWith(args, &out, &errOut, r.run)
				if err == nil || errors.Is(err, errSurvivors) || errors.Is(err, errBroken) {
					t.Fatalf("err = %v, want an inconclusive-run error", err)
				}
				if when == "real" && strings.Contains(out.String(), "TP-DISCRIMINATE") {
					t.Errorf("an inconclusive run named a survivor: %q", out.String())
				}
			})
		}
	}
}

// A TestMain that exits non-zero for every run (the package cannot start) must not look like every
// scenario being killed: the run is an error, not green.
func TestDiscriminate_PackageThatCannotStartIsNotAKill(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(string, string) (string, error) { return exitedRun() }}
	var out, errOut bytes.Buffer
	if err := runWith(args, &out, &errOut, r.run); err == nil {
		t.Fatalf("every run exited before reporting a test, yet the discrimination is green:\n%s", out.String())
	}
}

// `go test` prints `? pkg [no test files]` and exits 0 for a package that holds no test file: the
// scenario was not run. That is a run that proved nothing, not a pass (a pass would let a package
// whose generated tests were never emitted look like a scenario the real subject satisfies, and a
// nulled run would then count it a survivor for no reason).
func TestDiscriminate_NoTestFilesIsInconclusive(t *testing.T) {
	const noTests = "?   \texample.com/app/server/internal/manager/billing\t[no test files]\n"
	if _, ok := classify(noTests, nil, "TestScenario_x").(ranInconclusive); !ok {
		t.Fatalf("classify(no test files, exit 0) = %T, want ranInconclusive", classify(noTests, nil, "TestScenario_x"))
	}
	for _, when := range []string{"real", "nulled"} {
		t.Run(when, func(t *testing.T) {
			args := discriminateArgs(t)
			r := &recorder{answer: func(nullOps, test string) (string, error) {
				if (nullOps == "") == (when == "real") {
					return noTests, nil
				}
				return passedRun(test)
			}}
			var out, errOut bytes.Buffer
			err := runWith(args, &out, &errOut, r.run)
			if err == nil || errors.Is(err, errSurvivors) || errors.Is(err, errBroken) {
				t.Fatalf("err = %v, want an inconclusive-run error", err)
			}
			if !strings.Contains(err.Error(), "no test files") {
				t.Errorf("the error does not say the package has no test files: %v", err)
			}
		})
	}
}

// A web scenario whose operation reaches no single generated Manager operation has nothing to null:
// it is announced as skipped with that reason, never dropped silently.
func TestDiscriminate_WebOpWithNoManagerRouteIsSkippedWithNotice(t *testing.T) {
	args := seatWeb(t, discriminateArgs(t))
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	if err := runWith(args, &out, &errOut, r.run); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "shopClient") || !strings.Contains(out.String(), "skipped") || !strings.Contains(out.String(), "nothing to null") {
		t.Errorf("the skipped web scenarios are not announced: %q", out.String())
	}
	for _, c := range r.calls {
		if strings.Contains(c, "webscenarios") {
			t.Errorf("a web scenario with nothing to null was run: %s", c)
		}
	}
}

// webArgs discriminates the testgen fixture with its web client's operation renamed to the Manager
// operation it drives (GetOrder), so the web scenario has an operation to null.
func webArgs(t *testing.T) []string { return seatWeb(t, unseatedWebArgs(t)) }

// unseatedWebArgs is webArgs in a module whose web project is not seated.
func unseatedWebArgs(t *testing.T) []string {
	t.Helper()
	args := discriminateArgs(t)
	raw, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "project.json")
	if err := os.WriteFile(project, []byte(strings.ReplaceAll(string(raw), "OpenOrders", "GetOrder")), 0o600); err != nil {
		t.Fatal(err)
	}
	args[1] = project
	return args
}

// seatWeb seats the web project of the module the args run in (webgen bootstrap writes
// webApp/package.json), so its web scenarios are discriminated.
func seatWeb(t *testing.T, args []string) []string {
	t.Helper()
	root := args[slices.Index(args, "-root")+1]
	if err := os.MkdirAll(filepath.Join(root, "webApp"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "webApp", "package.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return args
}

// Until the web client's integration seats the web project, `go tool webscenarios` cannot load a
// browser (the launcher serves no SPA either), so web scenarios are not run: each is recorded as
// skipped with the reason, and the summary line names how many, so the skip is visible. The Go
// scenarios are unaffected, and the run is green.
func TestDiscriminate_WebSkippedUntilSeated(t *testing.T) {
	var webRuns int
	run := withWeb(func([]string) (string, error) {
		webRuns++
		return "  1 failed\n", errors.New("exit status 1")
	})
	var out, errOut bytes.Buffer
	if err := runWith(unseatedWebArgs(t), &out, &errOut, run); err != nil {
		t.Fatalf("an unseated web project must not fail the run: %v\n%s", err, out.String())
	}
	if webRuns != 0 {
		t.Errorf("%d web run(s) were made with no seated web project", webRuns)
	}
	for _, want := range []string{
		"discriminate: skipped shopClient browse-orders-P1: web project not yet seated",
		"1 web skipped (web project not yet seated)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "TP-BROKEN") {
		t.Errorf("unexpected output:\n%s", out.String())
	}
}

// Once the web project is seated web discriminations are mandatory again: the web scenario runs
// through the scenario host and nothing is reported skipped for want of the project.
func TestDiscriminate_WebRunsWhenSeated(t *testing.T) {
	var webRuns int
	run := withWeb(func(env []string) (string, error) {
		webRuns++
		if nullOpsOf(env) == "" {
			return "  1 passed (1s)\n", nil
		}
		return "  1 failed\n", errors.New("exit status 1")
	})
	var out, errOut bytes.Buffer
	if err := runWith(seatWeb(t, webArgs(t)), &out, &errOut, run); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if webRuns < 2 {
		t.Errorf("a seated web project must be discriminated, got %d web run(s)", webRuns)
	}
	if strings.Contains(out.String(), "not yet seated") {
		t.Errorf("nothing is unseated, yet the run says so:\n%s", out.String())
	}
}

// withWeb is a runner that answers the Go scenarios as the real subject passes and every null run
// kills (the recorder's rule), and a `go tool webscenarios` run with web, given the run's environment.
func withWeb(web func(env []string) (string, error)) goTestRunner {
	goRuns := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	return func(dir string, env []string, args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "tool" && args[1] == "webscenarios" {
			return web(env)
		}
		return goRuns.run(dir, env, args...)
	}
}

// nullOpsOf is the AIARCH_NULL_OPS a run's environment carries ("" when unset or empty).
func nullOpsOf(env []string) string {
	v := ""
	for _, e := range env {
		if s, ok := strings.CutPrefix(e, "AIARCH_NULL_OPS="); ok {
			v = s
		}
	}
	return v
}

// webRun is one run of the stub: the arguments and environment of a command.
type webRun struct {
	args []string
	env  []string
}

// Web scenarios run through the scenario host: once against the real subject, then once per stimulus
// operation with that Manager operation nulled in the launched server, each as
// `go tool webscenarios -C <uitests> -config generated/<contract>/playwright.config.gen.ts -grep <id>`
// with AIARCH_NULL_OPS in the environment the launched app inherits. A pass with the operation nulled
// is a survivor, as it is for Go.
func TestDiscriminate_WebRunsThroughWebscenarios(t *testing.T) {
	var runs []webRun
	run := withWeb(func(env []string) (string, error) {
		runs = append(runs, webRun{env: env})
		if nullOpsOf(env) == "" {
			return "  1 passed (2.1s)\n", nil
		}
		return "  1 failed\n", errors.New("exit status 1")
	})
	capture := func(dir string, env []string, args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "tool" {
			out, err := run(dir, env, args...)
			runs[len(runs)-1].args = args
			return out, err
		}
		return run(dir, env, args...)
	}
	var out, errOut bytes.Buffer
	if err := runWith(webArgs(t), &out, &errOut, capture); err != nil {
		t.Fatalf("every null run failed, so nothing survived: %v\n%s", err, out.String())
	}
	if len(runs) < 2 {
		t.Fatalf("want a real-subject run and a null run of the web scenario, got %d runs", len(runs))
	}
	first := runs[0]
	joined := strings.Join(first.args, " ")
	for _, want := range []string{"tool webscenarios -C uitests -config generated/shopClient/playwright.config.gen.ts -grep ", "browse-orders-P1", " — "} {
		if !strings.Contains(joined, want) {
			t.Errorf("the run is %q, want it to contain %q", joined, want)
		}
	}
	var nulled bool
	for _, r := range runs[1:] {
		for _, e := range r.env {
			if e == "AIARCH_NULL_OPS=OrderManager.GetOrder" {
				nulled = true
			}
		}
	}
	if !nulled {
		t.Errorf("no run nulled OrderManager.GetOrder: %+v", runs)
	}
	if strings.Contains(out.String(), "TP-DISCRIMINATE shopClient") {
		t.Errorf("a failing null run is a kill, not a survivor:\n%s", out.String())
	}
}

// A web scenario that still passes with its operation nulled is a survivor, and one that fails against
// the real subject is broken, exactly as for Go; a run that did not execute the scenario is the tool's
// error.
func TestDiscriminate_WebVerdicts(t *testing.T) {
	cases := map[string]struct {
		real, null string
		realErr    error
		want       string
		wantErr    error
	}{
		"survivor": {real: "  1 passed (1s)\n", null: "  1 passed (1s)\n", want: "TP-DISCRIMINATE shopClient GetOrder: no scenario kills it (stimulated by browse-orders-P1)", wantErr: errSurvivors},
		"broken":   {real: "  1 failed\n", realErr: errors.New("exit status 1"), want: "TP-BROKEN shopClient browse-orders-P1", wantErr: errBroken},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			run := withWeb(func(env []string) (string, error) {
				if nullOpsOf(env) == "" {
					return c.real, c.realErr
				}
				return c.null, nil
			})
			var out, errOut bytes.Buffer
			err := runWith(webArgs(t), &out, &errOut, run)
			if !errors.Is(err, c.wantErr) || !strings.Contains(out.String(), c.want) {
				t.Errorf("err = %v, out = %q; want %v and %q", err, out.String(), c.wantErr, c.want)
			}
		})
	}
	for name, output := range map[string]string{
		"nothing matched": "Error: No tests found\n",
		"skipped":         "  1 skipped\n",
	} {
		t.Run(name, func(t *testing.T) {
			run := withWeb(func([]string) (string, error) { return output, nil })
			var out, errOut bytes.Buffer
			err := runWith(webArgs(t), &out, &errOut, run)
			if err == nil || errors.Is(err, errSurvivors) || errors.Is(err, errBroken) {
				t.Errorf("err = %v, want an inconclusive-run error", err)
			}
		})
	}
}

// A launch failure of the scenario host is retried like a Go scenario's, and is never the scenario's
// failure.
func TestDiscriminate_WebLaunchFlakeIsRetried(t *testing.T) {
	attempts := 0
	run := withWeb(func(env []string) (string, error) {
		attempts++
		if attempts == 1 {
			return "webscenarios: launch: temporal: dev server did not start\n", errors.New("exit status 1")
		}
		if nullOpsOf(env) == "" {
			return "  1 passed (1s)\n", nil
		}
		return "  1 failed\n", errors.New("exit status 1")
	})
	var out, errOut bytes.Buffer
	if err := runWith(webArgs(t), &out, &errOut, run); err != nil {
		t.Fatalf("a launch flake must be retried, got %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "TP-BROKEN") {
		t.Errorf("a launch failure is not the scenario's failure:\n%s", out.String())
	}
}

// bootFailedRun is what a scenario prints when the host it launches does not come up: the test fails
// on the host's own error, before any step ran.
func bootFailedRun(test string) (string, error) {
	return "=== RUN   " + test + "\n    manager_scenarios.gen_test.go:30: scenariohost: temporal: testinfra.StartDevServer: failed connecting after timeout\n--- FAIL: " + test + " (60.10s)\nFAIL\nFAIL\texample.com/app/server/internal/manager/billing\t60.5s\n", errors.New("exit status 1")
}

// A host that fails to boot once is not the scenario's failure: the run is made again, and the
// scenario is judged on the run that executed it.
func TestDiscriminate_HostBootFlakeIsRetried(t *testing.T) {
	args := discriminateArgs(t)
	flaked := map[string]bool{}
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		key := nullOps + "/" + test
		if !flaked[key] {
			flaked[key] = true
			return bootFailedRun(test) // every distinct run flakes once
		}
		if nullOps == "" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	if err := runWith(args, &out, &errOut, r.run); err != nil {
		t.Fatalf("each run's first boot flaked and its retry judged the scenario: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "TP-BROKEN") || strings.Contains(out.String(), "TP-DISCRIMINATE") {
		t.Errorf("a boot flake is neither broken nor a survivor: %q", out.String())
	}
}

// A host that never boots is the tool's error, not a verdict: not TP-BROKEN, not a kill.
func TestDiscriminate_HostThatNeverBootsIsInconclusive(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(_, test string) (string, error) { return bootFailedRun(test) }}
	var out, errOut bytes.Buffer
	err := runWith(args, &out, &errOut, r.run)
	if err == nil || errors.Is(err, errBroken) || errors.Is(err, errSurvivors) || !strings.Contains(err.Error(), "did not boot") {
		t.Fatalf("err = %v, want the tool's own error naming the host that did not boot", err)
	}
	if strings.Contains(out.String(), "TP-BROKEN") {
		t.Errorf("a host that never boots is not a broken scenario: %q", out.String())
	}
	if r.processes != hostBootAttempts {
		t.Errorf("%d processes, want %d attempts at the first package's baselines", r.processes, hostBootAttempts)
	}
}

// nulledIn returns the ids of a batch that null an operation (those not ending in "#").
func nulledIn(batch []string) []string {
	var nulled []string
	for _, id := range batch {
		if !strings.HasSuffix(id, "#") {
			nulled = append(nulled, id)
		}
	}
	return nulled
}

// A package's scenarios are run as two processes, not one per run: the baselines of all its scenarios
// in one `go test -run ^TestDiscriminate$`, then the nulled runs of the scenarios that passed in a
// second; the verdicts are the per-run driver's on the same answers.
func TestDiscriminate_OneProcessPerPackagePhase(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" || nullOps == "BillingManager.RecordPayment" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	err := runWith(args, &out, &errOut, r.run)
	if !errors.Is(err, errSurvivors) {
		t.Fatalf("err = %v, want errSurvivors\n%s", err, out.String())
	}
	if want := "TP-DISCRIMINATE billingManager RecordPayment: no scenario kills it (stimulated by process-order-P2)"; !strings.Contains(out.String(), want) || strings.Count(out.String(), "TP-DISCRIMINATE") != 1 {
		t.Errorf("verdicts differ from the per-run driver's: %q", out.String())
	}
	pkgs := map[string]bool{}
	for _, c := range r.calls {
		pkgs[c[strings.Index(c, "./"):]] = true
	}
	if r.processes != 2*len(pkgs) {
		t.Errorf("%d processes for %d packages, want exactly 2 each (baselines, then mutants)", r.processes, len(pkgs))
	}
	for _, a := range r.batchArgs {
		if !slices.Contains(a, "-json") || !slices.Contains(a, "^TestDiscriminate$") || !slices.Contains(a, "-count=1") {
			t.Errorf("a batch is not `go test -count=1 -json -run ^TestDiscriminate$`: %v", a)
		}
	}
	for i, b := range r.batches {
		nulled := nulledIn(b)
		switch {
		case i%2 == 0 && len(nulled) != 0:
			t.Errorf("batch %d is a baseline batch but nulls %v", i, nulled)
		case i%2 == 1 && len(nulled) != len(b):
			t.Errorf("batch %d is a mutant batch but holds a baseline: %v", i, b)
		}
	}
}

// A scenario that fails against its real subject is TP-BROKEN, and none of its mutants is in the second
// batch.
func TestDiscriminate_BrokenBaselineRunsNoMutants(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" && test == "TestScenario_process_order_P2" {
			return failedRun(test)
		}
		if nullOps == "" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	err := runWith(args, &out, &errOut, r.run)
	if !errors.Is(err, errBroken) || !strings.Contains(out.String(), "TP-BROKEN billingManager process-order-P2") {
		t.Fatalf("err = %v, out = %q", err, out.String())
	}
	for _, b := range r.batches {
		for _, id := range nulledIn(b) {
			if strings.HasPrefix(id, "TestScenario_process_order_P2#") {
				t.Errorf("a broken scenario's mutant %q was run", id)
			}
		}
	}
}

// Entries whose output says the host did not boot are run again, in a batch of only those entries; the
// entries that ran are judged on their first run.
func TestDiscriminate_HostBootFailureRetriesOnlyThoseEntries(t *testing.T) {
	args := discriminateArgs(t)
	const flaky = "TestScenario_process_order_P2"
	flaked := false
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" && test == flaky && !flaked {
			flaked = true
			return bootFailedRun(test)
		}
		if nullOps == "" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	if err := runWith(args, &out, &errOut, r.run); err != nil {
		t.Fatalf("the retry judged the scenario: %v\n%s", err, out.String())
	}
	retried := -1
	for i, b := range r.batches {
		if len(b) == 1 && b[0] == flaky+"#" {
			retried = i
		}
	}
	if retried < 1 {
		t.Fatalf("no retry batch holding only the flaky entry: %v", r.batches)
	}
	if prev := r.batches[retried-1]; !slices.Contains(prev, flaky+"#") || len(prev) < 2 {
		t.Errorf("the batch before the retry should have held the flaky entry among others: %v", prev)
	}
	if strings.Contains(out.String(), "TP-BROKEN") {
		t.Errorf("a boot flake is not a broken scenario: %q", out.String())
	}
}

// Web scenarios are not batched: each run is one `go tool webscenarios` process, never the generated
// TestDiscriminate.
func TestDiscriminate_WebStaysPerRun(t *testing.T) {
	var webRuns int
	goRuns := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" {
			return passedRun(test)
		}
		return failedRun(test)
	}}
	run := func(dir string, env []string, args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "tool" && args[1] == "webscenarios" {
			webRuns++
			if nullOpsOf(env) == "" {
				return "  1 passed (1s)\n", nil
			}
			return "  1 failed\n", errors.New("exit status 1")
		}
		return goRuns.run(dir, env, args...)
	}
	var out, errOut bytes.Buffer
	if err := runWith(webArgs(t), &out, &errOut, run); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if webRuns != 2 {
		t.Errorf("%d web runs, want one real-subject run and one nulled run", webRuns)
	}
	for _, c := range goRuns.calls {
		if strings.Contains(c, "browse-orders") {
			t.Errorf("a web scenario went through the Go driver: %q", c)
		}
	}
}

// A survivor is named by its operation, with the scenarios that stimulate it and the expect/effect holes
// whose assertions were expected to kill it.
func TestDiscriminate_SurvivorNamesOpAndHoles(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: func(nullOps, test string) (string, error) {
		if nullOps == "" || nullOps == "OrderManager.PlaceOrder" {
			return passedRun(test) // PlaceOrder nulled survives in both of its scenarios
		}
		return failedRun(test)
	}}
	var out, errOut bytes.Buffer
	err := runWith(args, &out, &errOut, r.run)
	if !errors.Is(err, errSurvivors) {
		t.Fatalf("err = %v, want errSurvivors\n%s", err, out.String())
	}
	if n := strings.Count(out.String(), "TP-DISCRIMINATE"); n != 1 {
		t.Fatalf("one operation survives, one line expected, got %d: %q", n, out.String())
	}
	for _, want := range []string{
		"TP-DISCRIMINATE orderManager PlaceOrder",
		"process-order-P1", "process-order-P2",
		"process-order-P1/s1/expect", "process-order-P1/s1/effect",
		"process-order-P2/s1/expect", "process-order-P2/s1/effect",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
}

// brokenP2 answers the fixture with process-order-P2 broken against its real subject and every
// operation's null run passing, except that no other scenario is killed either way: PlaceOrder and
// RecordPayment both survive wherever they are judged.
func brokenP2(nullOps, test string) (string, error) {
	if nullOps == "" && test == "TestScenario_process_order_P2" {
		return failedRun(test)
	}
	if nullOps == "" || nullOps == "OrderManager.PlaceOrder" || nullOps == "BillingManager.RecordPayment" {
		return passedRun(test)
	}
	return failedRun(test)
}

// TP-BROKEN is unchanged: a scenario that fails against its real subject is reported and is never
// nulled. The operations it stimulates are judged by the scenarios that did run: PlaceOrder, driven by
// P1 (passes with the null) and the broken P2, is a survivor, and says it was not judged in P2.
func TestDiscriminate_BrokenUnchanged(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: brokenP2}
	var out, errOut bytes.Buffer
	err := runWith(args, &out, &errOut, r.run)
	if !errors.Is(err, errBroken) || !errors.Is(err, errSurvivors) {
		t.Fatalf("err = %v, want errBroken and errSurvivors\n%s", err, out.String())
	}
	for _, want := range []string{
		"TP-BROKEN orderManager process-order-P2",
		"TP-DISCRIMINATE orderManager PlaceOrder: no scenario kills it (stimulated by process-order-P1)",
		"(not judged in broken scenario(s): process-order-P2)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
	for i, c := range r.calls {
		if !strings.HasPrefix(c, " ") && strings.Contains(c, "-run ^TestScenario_process_order_P2$") && strings.Contains(c, "/order/") {
			t.Errorf("a nulled run was made for the broken scenario: %q (%v)", c, r.envs[i])
		}
	}
}

// An operation whose only scenarios are broken has nothing to judge it by: it is named unjudged, not
// silently absent. billingManager's RecordPayment is stimulated only by the broken process-order-P2.
func TestDiscriminate_OpOfOnlyBrokenScenariosIsUnjudged(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: brokenP2}
	var out, errOut bytes.Buffer
	if err := runWith(args, &out, &errOut, r.run); !errors.Is(err, errBroken) {
		t.Fatalf("err = %v, want errBroken\n%s", err, out.String())
	}
	want := "TP-DISCRIMINATE billingManager RecordPayment: unjudged — every scenario stimulating it is broken (process-order-P2)"
	if !strings.Contains(out.String(), want) {
		t.Errorf("missing %q in %q", want, out.String())
	}
	if strings.Contains(out.String(), "billingManager RecordPayment: no scenario kills it") {
		t.Errorf("an unjudged op was reported as a survivor: %q", out.String())
	}
}

// An operation is judged across every scenario that stimulates it: orderManager.PlaceOrder is driven by
// process-order-P1 and process-order-P2, and it survives only when the null leaves both passing. One
// scenario that kills it is enough, whichever of the two it is (the order of the runs decides nothing).
func TestDiscriminate_UnitIsOp(t *testing.T) {
	for _, killer := range []string{"TestScenario_process_order_P1", "TestScenario_process_order_P2"} {
		t.Run(killer, func(t *testing.T) {
			args := discriminateArgs(t)
			r := &recorder{answer: func(nullOps, test string) (string, error) {
				if nullOps == "OrderManager.PlaceOrder" && test == killer {
					return failedRun(test) // the one scenario that kills PlaceOrder
				}
				if nullOps == "" || nullOps == "OrderManager.PlaceOrder" {
					return passedRun(test)
				}
				return failedRun(test)
			}}
			var out, errOut bytes.Buffer
			if err := runWith(args, &out, &errOut, r.run); err != nil {
				t.Fatalf("PlaceOrder is killed by %s, so no operation survives: %v\n%s", killer, err, out.String())
			}
			if strings.Contains(out.String(), "TP-DISCRIMINATE") {
				t.Errorf("a survivor was named for an operation one scenario kills: %q", out.String())
			}
		})
	}
}

// updateGolden rewrites the golden from the run TestDiscriminate_OutputGolden makes.
var updateGolden = flag.Bool("update", false, "rewrite ../../testgen/testdata/discriminate.golden")

// TestDiscriminate_OutputGolden pins the whole -discriminate log of one fake run that prints every line
// kind a consumer parses: TP-BROKEN, a TP-DISCRIMINATE survivor naming its holes and the broken scenario
// it was not judged in, a TP-DISCRIMINATE unjudged op, TP-KILLED, the skip notices and the summary.
//
// The golden is the published sample of the format, testgen.DiscriminateSampleLog (embedded from
// testgen/testdata/discriminate.golden). archistrator's check runner parses it in its own test, so a
// change to any line here breaks that test too, at its next pin bump. Rewrite it with -update and
// change every parser with it.
func TestDiscriminate_OutputGolden(t *testing.T) {
	args := discriminateArgs(t)
	r := &recorder{answer: brokenP2}
	var out, errOut bytes.Buffer
	if err := runWith(args, &out, &errOut, r.run); !errors.Is(err, errBroken) || !errors.Is(err, errSurvivors) {
		t.Fatalf("err = %v, want errBroken and errSurvivors\n%s", err, out.String())
	}
	for _, kind := range []string{"TP-BROKEN ", ": no scenario kills it (", "; the assertions expected to kill it are ", "(not judged in broken scenario(s): ", ": unjudged — ", "TP-KILLED "} {
		if !strings.Contains(out.String(), kind) {
			t.Fatalf("the golden run prints no %q line; it must show every line kind:\n%s", kind, out.String())
		}
	}
	golden := filepath.Join("..", "..", "testgen", "testdata", "discriminate.golden")
	if *updateGolden {
		if err := os.WriteFile(golden, out.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (write it with go test -run TestDiscriminate_OutputGolden -update)", err)
	}
	if out.String() != string(want) {
		t.Fatalf("the -discriminate log changed: rewrite %s with -update and change every parser of it (archistrator's parseDiscriminateOutput)\ngot:\n%s\nwant:\n%s", golden, out.String(), want)
	}
	if testgen.DiscriminateSampleLog() != string(want) {
		t.Fatal("testgen.DiscriminateSampleLog is not the golden on disk")
	}
}

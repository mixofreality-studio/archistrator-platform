//go:build conformance

package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/appgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// run021Fixture is the todomvc fixture: the RUN-021 harvest migrated to binding model v2.
const run021Fixture = "todomvc"

// TestConformance_RUN021Proof replays RUN-021 through the new chain (FPC plan 2, Task 2.13).
//
// The subtests are independent: each runs alone under -run 'TestConformance_RUN021Proof/<name>$', and
// CI runs them as parallel jobs (platform-checks.yml: conformance-proof, conformance-discriminate,
// conformance-discriminate-impl), because run in one process they outlast the runner (measured: the
// browser scenarios put discriminate_impl alone near 73 minutes, the whole proof past 100).
//
// The harvest passed every gate and built an app whose reword-an-abandoned-todo path had no
// test, whose delete test asserted what was already true before the click, and whose checkbox
// test waited for the server. Each subtest pins one of those defects shut:
//
//	derive        reword-a-todo-P1 reaches todo-web-app and the derivation reports no Problem
//	methodcheck   the fixture, with no waiver, has zero Error findings
//	testgen       the generated mark-a-todo spec asserts the checked box immediately
//	chain         the fixture scaffolds, generates and builds (needs the released platform pins)
//	discriminate  on the null build no scenario survives, and exactly the scenarios that assert
//	              behavior are TP-BROKEN (the null build cannot satisfy them; they are never nulled)
//	vacuous       a vacuous read (GetSequence expecting the zero it always answers), left in place, is a
//	              survivor op (needs the chain)
//	discriminate_impl
//	              over the RUN-021 harvest's hand-written bodies (testdata/todomvc/impl, overlaid
//	              in place of null.gen.go and the nullgen hooks.go) every generated Go scenario
//	              passes against its real subject (component and machine client alike, the clients over
//	              the wire) and none survives its stimulus being nulled (survivors == 0): the proof
//	              that the generated tests discriminate a real implementation, which the null
//	              build alone cannot give. The browser scenarios run too, through the scenario
//	              host: the fixture's SPA is the harvest's hand-written one, against which
//	              webPasses pass and are nulled and the rest are TP-BROKEN, never nulled
func TestConformance_RUN021Proof(t *testing.T) {
	raw, err := Fixture(run021Fixture)
	if err != nil {
		t.Fatalf("Fixture: %v", err)
	}

	t.Run("derive", func(t *testing.T) { run021Derive(t, raw) })
	t.Run("methodcheck", func(t *testing.T) { run021Methodcheck(t, raw) })
	t.Run("testgen", func(t *testing.T) { run021Testgen(t, raw) })

	// The built tree belongs to the parent test and is built on first need. Every subtest that reads
	// it (chain, vet, discriminate) asks for it through built, so each runs on its own under
	// -run 'TestConformance_RUN021Proof/<name>$' (the CI jobs split the proof that way), and the tree
	// outlives the subtest that happened to build it (a subtest's own TempDir is gone when it
	// returns). A failed build fails every subtest that needs the tree; none is skipped.
	var (
		chainTried bool
		chainDir   string
		chainErr   error
	)
	parent := t
	built := func(t *testing.T) string {
		t.Helper()
		if !chainTried {
			chainTried = true
			dir := parent.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
			defer cancel()
			if _, chainErr = RunChainOn(ctx, run021Fixture, raw, dir); chainErr == nil {
				chainDir = dir
			}
		}
		if chainErr != nil {
			t.Fatalf("RunChain: %v", chainErr)
		}
		return chainDir
	}
	t.Run("chain", func(t *testing.T) { built(t) })
	// Independent of the null build: it builds its own tree from the harvested bodies.
	t.Run("discriminate_impl", func(t *testing.T) { run021DiscriminateImpl(t) })
	t.Run("vet", func(t *testing.T) { run021Vet(t, built(t)) })
	t.Run("discriminate", func(t *testing.T) {
		dir := built(t)
		got := discriminate(t, dir)
		for _, s := range got.list {
			t.Errorf("%s scenario %s op %s survives the null subject", s.component, s.scenario, s.op)
		}
		if got.survivors != 0 {
			t.Errorf("null build: %d survivor(s), want 0", got.survivors)
		}
		if want := goScenarios(t, dir) + len(browserScenarios(t, dir)); got.scenarios != want {
			t.Errorf("null build: %d scenario(s) discriminated, but %d were generated (Go components and machine clients, and browser scenarios)", got.scenarios, want)
		}
		// The null build is all-null: its "real subject" returns zero results, so every Go scenario
		// that asserts behavior fails there (TP-BROKEN) and is not nulled. Only the scenarios whose
		// assertions the zero results satisfy reach the null runs; pinning the count makes a change
		// in what the generators emit (or in the fixture) show up here. The browser scenarios are
		// judged by the survivor check only: whether a zero-result server leaves one passing is not
		// what this subtest pins.
		goBroken := 0
		for _, b := range got.brokenList {
			if !browserSurfaces[b.component] {
				goBroken++
			}
		}
		if goBroken != nullBuildBroken {
			t.Errorf("null build: %d broken Go scenario(s), want %d", goBroken, nullBuildBroken)
		}
	})
	t.Run("vacuous", func(t *testing.T) {
		dir := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
		defer cancel()
		if _, err := RunChainOn(ctx, run021Fixture, vacuousRead(t, raw), dir); err != nil {
			t.Fatalf("RunChain (vacuous read): %v", err)
		}
		for _, s := range discriminate(t, dir).list {
			if s.component == "messageBus" && s.op == "GetSequence" && s.scenario == "resume-the-list-P3" {
				return
			}
		}
		t.Error("the vacuous GetSequence step passes a null subject, and no other scenario stimulates GetSequence, yet the op was not listed as a survivor")
	})
}

// nullBuildBroken is how many Go scenarios of the todomvc fixture, components (78) and machine clients
// (28, which drive the launched null build over the wire) alike, fail against the null build's own
// (all-null) real subject. The browser scenarios, the web app's and the MCP App's (Plan 5 Task 5.4: its
// 16 scenarios are specs run in the harness host), are not Go scenarios and are not in this count.
const nullBuildBroken = 106

// harvestedResult is the one discrimination over the harvested bodies a test process makes, and what the
// built tree held: the browser scenarios and the count of generated Go scenarios. The tree itself is gone
// once the test that built it returns.
type harvestedResult struct {
	run     discriminateRun
	web     []browserScenario
	goCount int
}

// harvestedMemo holds harvestedDiscrimination's one result. tried and ok are set by the first caller;
// a failed run fails every later caller at once instead of running again (the run is the release job's
// long pole).
var harvestedMemo struct {
	mu        sync.Mutex
	tried, ok bool
	by        string
	res       harvestedResult
}

// harvestedDiscrimination builds the fixture with the harvest's hand-written component bodies in place of
// the null implementations and runs testgen -discriminate over it, once per test process:
// TestConformance_RUN021Proof/discriminate_impl and gate 9 (TestGate9_StaticDiscAgreesWithRuntime) both
// read it, so the job that runs both pays for one discrimination. It reads the fixture itself: there is one
// harvest, of run021Fixture, so the memo has no other key.
func harvestedDiscrimination(t *testing.T) harvestedResult {
	t.Helper()
	harvestedMemo.mu.Lock()
	defer harvestedMemo.mu.Unlock()
	if harvestedMemo.tried {
		if !harvestedMemo.ok {
			t.Fatalf("the discrimination over the harvested bodies already failed in %s", harvestedMemo.by)
		}
		return harvestedMemo.res
	}
	harvestedMemo.tried, harvestedMemo.by = true, t.Name()
	raw, err := Fixture(run021Fixture)
	if err != nil {
		t.Fatalf("Fixture: %v", err)
	}
	impl, err := FixtureImpl(run021Fixture)
	if err != nil {
		t.Fatalf("FixtureImpl: %v", err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	if _, err := RunChainOn(ctx, run021Fixture, raw, dir, WithImpl(impl)); err != nil {
		t.Fatalf("RunChain (harvested bodies): %v", err)
	}
	res := harvestedResult{run: discriminate(t, dir)}
	res.web, res.goCount = browserScenarios(t, dir), goScenarios(t, dir)
	harvestedMemo.ok, harvestedMemo.res = true, res
	return res
}

// The conformance build gives gate 9 the harvested discrimination, by op: each verdict as the run stated
// it (a kill by its TP-KILLED line, never by the absence of a survivor line), from a run that skipped no web
// scenario.
func init() {
	gate9Harvest = func(t *testing.T) harvestedRun {
		t.Helper()
		res := harvestedDiscrimination(t)
		if res.run.webSkipped != 0 {
			t.Fatalf("the discrimination skipped %d web scenario(s) (the web project was not seated): their ops have no runtime verdict", res.run.webSkipped)
		}
		out := harvestedRun{killed: map[discOp]bool{}, survivors: map[discOp]bool{}, unjudged: map[discOp]bool{}}
		for _, k := range res.run.killed {
			out.killed[k] = true
		}
		for _, s := range res.run.list {
			out.survivors[discOp{s.component, s.op}] = true
		}
		for _, line := range res.run.unjudged {
			if m := unjudgedLine.FindStringSubmatch(line); m != nil {
				out.unjudged[discOp{m[1], m[2]}] = true
			}
		}
		return out
	}
}

// run021DiscriminateImpl requires the discrimination over the harvested bodies (harvestedDiscrimination)
// to be clean: every generated Go scenario passes against the real subject, and nulling any stimulus
// operation fails it.
func run021DiscriminateImpl(t *testing.T) {
	res := harvestedDiscrimination(t)
	got := res.run
	for _, s := range got.list {
		t.Errorf("%s scenario %s op %s survives the null subject over the real bodies", s.component, s.scenario, s.op)
	}
	// Every Go scenario, machine clients included (they run over the wire since Plan 3 Task 3.3), passes
	// against the harvested bodies. The browser scenarios mostly do not: the fixture's SPA is the
	// harvest's hand-written one, against which webPasses pass and the rest are TP-BROKEN. So TP-BROKEN
	// names exactly the browser scenarios outside webPasses, on the web surface and on the MCP App (which
	// reuses the same SPA and runs in the harness MCP host): both are browser surfaces, never Go ones.
	web := res.web
	broken := map[browserScenario]bool{}
	for _, b := range got.brokenList {
		if !browserSurfaces[b.component] {
			t.Errorf("Go scenario %s/%s fails against the harvested bodies (TP-BROKEN)", b.component, b.scenario)
			continue
		}
		broken[browserScenario{surface: b.component, id: b.scenario}] = true
	}
	for _, sc := range web {
		if webPasses(sc.surface, sc.id) == broken[sc] {
			t.Errorf("browser scenario %s/%s: pinned as passing = %v but TP-BROKEN = %v against the harvested SPA: pin which browser scenarios are TP-BROKEN again", sc.surface, sc.id, webPasses(sc.surface, sc.id), broken[sc])
		}
	}
	if got.survivors != 0 {
		t.Errorf("%d survivor(s), want 0", got.survivors)
	}
	if want := res.goCount; want != implScenarios {
		t.Errorf("%d Go scenario(s) generated, want %d: a scenario was dropped or added", want, implScenarios)
	}
	if want := implScenarios + len(web); got.scenarios != want {
		t.Errorf("%d scenario(s) discriminated over the harvested bodies, want %d (%d Go and %d browser): a scenario was dropped or added", got.scenarios, want, implScenarios, len(web))
	}
}

// implScenarios is how many Go scenarios the todomvc fixture generates: 78 of its components and
// 28 of its machine clients (todoApi 8, todoMcpServer 20, which run over the wire since Plan 3 Task
// 3.3, and pass since the fixture's client bindings were rebound in Task 3.6). Every one passes
// against the harvested bodies and none survives its stimulus being nulled.
const implScenarios = 106

// goScenarios counts the TestScenario_ functions testgen generated for Go components and machine
// clients under dir (-discriminate runs both).
func goScenarios(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(filepath.Join(dir, "internal"), func(path string, d os.DirEntry, err error) error {
		base := filepath.Base(path)
		if err != nil || d.IsDir() || !strings.HasSuffix(base, "_scenarios.gen_test.go") {
			return err
		}
		// The acceptance variants (internal/acceptance) are not null-discriminated (earmark E22).
		if filepath.Base(filepath.Dir(path)) == acceptanceResults {
			return nil
		}
		src, err := os.ReadFile(path) // #nosec G304 -- the chain's own output
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(line, "func TestScenario_") {
				n++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("counting generated scenarios: %v", err)
	}
	return n
}

func run021Derive(t *testing.T, raw []byte) {
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		t.Fatalf("DecodeProject: ok=%v err=%v", ok, err)
	}
	in, err := methodcheck.ScenarioInput(p)
	if err != nil {
		t.Fatalf("ScenarioInput: %v", err)
	}
	rep, err := scenario.DeriveReport(in)
	if err != nil {
		t.Fatalf("DeriveReport: %v", err)
	}
	for _, pr := range rep.Problems {
		t.Errorf("derivation problem %s (%s): %s", pr.Code, pr.Scenario, pr.Message)
	}
	want := scenario.Normalize("todo-web-app")
	for _, sc := range rep.Scenarios {
		if sc.ID != "reword-a-todo-P1" {
			continue
		}
		for _, st := range sc.Stimuli {
			if st.Input.To == want && st.Input.Kind != "call" {
				return
			}
		}
		t.Fatalf("reword-a-todo-P1 has no actor stimulus into todo-web-app: %+v", sc.Stimuli)
	}
	t.Fatal("reword-a-todo-P1 is not derived: the abandon path is dropped again")
}

func run021Methodcheck(t *testing.T, raw []byte) {
	findings, err := methodcheck.ValidateProjectJSON(raw, methodcheck.ValidateOptions{SupportedSurfaces: appgen.SupportedSurfaces()})
	if err != nil {
		t.Fatalf("ValidateProjectJSON: %v", err)
	}
	for _, f := range findings {
		if f.Severity == methodcheck.SeverityError {
			t.Errorf("error finding %s: %s", f.RuleID, f.Message)
		}
	}
}

func run021Testgen(t *testing.T, raw []byte) {
	out, err := testgen.Generate(raw, testgen.Config{ModulePath: "example.com/conformance/" + run021Fixture})
	if err != nil {
		t.Fatalf("testgen.Generate: %v", err)
	}
	for _, w := range out.Warnings {
		t.Logf("testgen warning: %s", w)
	}
	// The generated tree is written to a temp dir so the file the proof reads is the file
	// an app would hold.
	dir := t.TempDir()
	var toggle string
	for path, content := range out.Generated {
		dest := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(path, "/mark-a-todo-completed-or-active-P1.spec.gen.ts") {
			toggle = dest
		}
	}
	if toggle == "" {
		t.Fatalf("no generated mark-a-todo-completed-or-active-P1 spec among %d files", len(out.Generated))
	}
	spec, err := os.ReadFile(toggle) // #nosec G304 -- written above
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(spec), "toBeChecked(immediate)") {
		t.Errorf("%s does not assert the checkbox immediately (toBeChecked(immediate)):\n%s", toggle, spec)
	}
}

// run021Vet vets the built app, test files included, in the scaffolded module whose platform
// requirements are replaced by this checkout. The generated client_scenarios.gen_test.go launch the
// built app and drive it over the wire (scenariohost.LaunchDevstack, MCPSession, RESTClient), so
// compose.gen.go carries no constructor for either machine client: vet proves the files compile
// against the real host, and a constructor creeping back in fails here.
func run021Vet(t *testing.T, dir string) {
	t.Helper()
	compose, err := os.ReadFile(filepath.Join(dir, "internal", "scenariocompose", "compose.gen.go")) // #nosec G304 -- the chain's own output
	if err != nil {
		t.Fatalf("no scenario subject: %v", err)
	}
	for _, ctor := range []string{"func NewTodoApiList(", "func NewTodoMcpServerList("} {
		if strings.Contains(string(compose), ctor) {
			t.Errorf("compose.gen.go carries %s: a machine client runs over the wire", ctor)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "vet", "./...") // #nosec G204 -- fixed argv
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go vet ./... over the generated tests: %v\n%s", err, out)
	}
}

// survivor is one TP-DISCRIMINATE survivor line: an operation of a component no scenario stimulating
// it kills (testgen -discriminate judges each operation across all its scenarios), and the scenarios
// that stimulate it, comma-joined. A TP-BROKEN line names a component and a scenario, and no op.
type survivor struct{ component, scenario, op string }

// survivorLine is testgen -discriminate's survivor line: `TP-DISCRIMINATE <component> <op>: no scenario
// kills it (stimulated by <scenarios>)...`; unjudgedLine its line for an operation every scenario of
// which is broken (no null run judged it; not a survivor); killedLine its line for an operation a scenario
// failed on with it nulled.
var (
	survivorLine = regexp.MustCompile(`^TP-DISCRIMINATE (\S+) (\S+): no scenario kills it \(stimulated by ([^)]*)\)`)
	unjudgedLine = regexp.MustCompile(`^TP-DISCRIMINATE (\S+) (\S+): unjudged`)
	killedLine   = regexp.MustCompile(`^TP-KILLED (\S+) (\S+): killed by `)
)

// discriminateRun is what one `testgen -discriminate` run reported: the counts of its summary line
// `discriminate: N scenario(s), M null run(s), S survivor(s), B broken[, W web skipped (web project not
// yet seated)]`, and the survivors it named.
type discriminateRun struct {
	scenarios, nullRuns, survivors, broken, webSkipped int
	list                                               []survivor
	unjudged                                           []string   // operations no null run judged (every scenario broken)
	killed                                             []discOp   // operations some null run killed (TP-KILLED)
	brokenList                                         []survivor // component and scenario only; op is empty
}

// discriminate runs `testgen -discriminate` in the built app dir and returns what it reported. Exit 1
// with TP-DISCRIMINATE or TP-BROKEN lines is the run's answer, not a failure of the runner; a run with
// no summary line did not complete (an inconclusive scenario run is the tool's error) and fails the
// test. On a null build a scenario that asserts behavior is TP-BROKEN (it fails against the real
// subject, which is the null one) and is not nulled; only an operation whose every scenario the null
// subject satisfies, such as the vacuous read's GetSequence, is a survivor.
func discriminate(t *testing.T, dir string) discriminateRun {
	t.Helper()
	// Bounded below the CI job that runs the longest discrimination (conformance-discriminate-impl: go
	// test -timeout 145m, measured 73 minutes), so the go test timeout, not this, is what ends a stuck run.
	ctx, cancel := context.WithTimeout(context.Background(), 140*time.Minute)
	defer cancel()
	// The browser scenarios run in the app's own uitests project, which an app (not the scaffold)
	// installs Playwright and its browser in.
	if _, err := os.Stat(filepath.Join(dir, "uitests", "node_modules")); err != nil {
		seatUITests(t, ctx, dir)
	}
	cmd := exec.CommandContext(ctx, "go", "tool", "testgen", "-project", ".aiarch/state/project.json", // #nosec G204 -- fixed argv
		"-root", ".", "-uitests", "uitests/generated", "-discriminate")
	cmd.Dir = dir
	// A browser scenario that cannot pass (TP-BROKEN) waits out its Playwright test timeout, 300s by
	// default and once per scenario: the harvested SPA seated, that alone is most of the budget. A
	// scenario that passes needs well under a minute.
	cmd.Env = append(os.Environ(), "GOWORK=off", "AIARCH_SCENARIO_TIMEOUT_MS=90000")
	out, err := cmd.CombinedOutput()
	var got discriminateRun
	summarized := false
	named, brokenNamed := 0, 0
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		switch m := survivorLine.FindStringSubmatch(line); {
		case m != nil:
			got.list = append(got.list, survivor{component: m[1], op: m[2], scenario: m[3]})
			named++
		case unjudgedLine.MatchString(line):
			got.unjudged = append(got.unjudged, line)
		case killedLine.MatchString(line):
			k := killedLine.FindStringSubmatch(line)
			got.killed = append(got.killed, discOp{k[1], k[2]})
		case len(f) == 3 && f[0] == "TP-BROKEN":
			got.brokenList = append(got.brokenList, survivor{component: f[1], scenario: f[2]})
			brokenNamed++
		default:
			var n [5]int
			// The web field is present only while the web project is not yet seated.
			if c, _ := fmt.Sscanf(line, "discriminate: %d scenario(s), %d null run(s), %d survivor(s), %d broken, %d web skipped", &n[0], &n[1], &n[2], &n[3], &n[4]); c >= 4 {
				got.scenarios, got.nullRuns, got.survivors, got.broken, got.webSkipped = n[0], n[1], n[2], n[3], n[4]
				summarized = true
			}
		}
	}
	if !summarized {
		t.Fatalf("testgen -discriminate did not complete (%v); no summary line in:\n%s", err, out)
	}
	if named != got.survivors || brokenNamed != got.broken {
		t.Fatalf("testgen -discriminate named %d survivor(s) and %d broken but summarized %d and %d:\n%s", named, brokenNamed, got.survivors, got.broken, out)
	}
	return got
}

// vacuousRead is raw with messageBus's resume-the-list-P3, the only scenario stimulating Subscribe and
// GetSequence, put back to what RUN-021's delete asserted: nothing. It reads an owner nobody published
// for: step 1's notice holds sequence 0 and step 2's counter is 0, which a working bus answers and the
// null one does too (its zero results), so the scenario passes on the null build the subtest runs on.
// Both ops are Reads, so the steps owe no effect: no scenario kills GetSequence, a survivor.
// (testplan.Check refuses it: a notice's sequence is at least 1, and DISC finds no kill of GetSequence;
// the chain does not run Check.)
func vacuousRead(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	holes := dig(t, doc, "phaseArtifacts", "testPlan", "messageBus", "holes")
	const scn = "resume-the-list-P3"
	for _, id := range []string{scn + "/s1/in/owner", scn + "/s1/expect", scn + "/s2/in/owner", scn + "/s2/expect"} {
		if _, ok := holes[id]; !ok {
			t.Fatalf("messageBus has no hole %s to make vacuous", id)
		}
	}
	holes[scn+"/s1/in/owner"] = fillLiteral("nobody-published")
	holes[scn+"/s1/expect"] = fillOf("returns", map[string]any{"value": map[string]any{"sequence": 0}})
	holes[scn+"/s2/in/owner"] = fillLiteral("nobody-published")
	holes[scn+"/s2/expect"] = fillOf("returns", map[string]any{"value": 0})
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

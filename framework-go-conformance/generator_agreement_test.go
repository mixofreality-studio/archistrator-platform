package conformance

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Gate 9, generator agreement (SPEC §12.9): what the plan judges statically is what the generator builds
// and what the built tests do.
//   - Tier 1 (lower, emit, go/types) is clean for the witness of every contract of every fixture: a plan
//     Check admits is a plan the generator emits.
//   - On todomvc, the static DISC verdict (testplan.KillVerdicts over its recorded plans: the ops each plan
//     kills) equals the runtime one (testgen -discriminate over the harvested impl/: the ops a scenario
//     fails on when they are nulled). A disagreement fails the release job (platform-checks.yml
//     conformance-discriminate-impl, which sets AIARCH_CONFORMANCE_IMPL=1).

// implEnv gates the runtime half: it builds the todomvc chain over the harvested bodies and discriminates
// every scenario, which only the release job's budget affords.
const implEnv = "AIARCH_CONFORMANCE_IMPL"

// gate9Fixture is the fixture whose recorded plans gate 9 compares with their runtime discrimination.
const gate9Fixture = "todomvc"

// testplanKits is framework-go's testplan kits (the fixtures gate 1 witnesses beside the embedded ones).
var testplanKits = filepath.Join("..", "framework-go", "testplan", "testdata")

// gate9Fixtures is every embedded fixture and every testplan kit, by name, each kit with a goPackage on
// every contract that is no Client (a kit states none: its contracts are design only), so the Go emitter
// runs for it.
func gate9Fixtures(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, name := range FixtureNames() {
		raw, err := Fixture(name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = raw
	}
	kits, err := filepath.Glob(filepath.Join(testplanKits, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kits {
		if strings.HasSuffix(k, ".golden.json") {
			continue
		}
		raw, err := os.ReadFile(k) // #nosec G304 -- the repo's own kits
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(k)] = withGoPackages(t, raw)
	}
	return out
}

// withGoPackages is raw with a goPackage on every contract that is no Client and states none.
func withGoPackages(t *testing.T, raw []byte) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	contracts, _ := doc["serviceContracts"].(map[string]any)
	for key, c := range contracts {
		c := c.(map[string]any)
		layer, _ := c["layer"].(string)
		if _, ok := c["goPackage"]; ok || strings.EqualFold(layer, "client") {
			continue
		}
		c["goPackage"] = "internal/" + strings.ToLower(layer) + "/" + strings.ToLower(key)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestGate9_Tier1CleanOnEveryWitness: the witness of every contract of every fixture passes testplan.Check
// with phase 7 (testgen.Tier1) injected, with no finding. A contract with no legal plan (a gap kit's: gate
// 1 holds its gap) has no witness to emit.
func TestGate9_Tier1CleanOnEveryWitness(t *testing.T) {
	fx := gate9Fixtures(t)
	n := 0
	for _, name := range slices.Sorted(maps.Keys(fx)) {
		raw := fx[name]
		p, ok, err := methodcheck.DecodeProject(raw)
		if err != nil || !ok {
			t.Fatalf("%s: DecodeProject: ok=%v err=%v", name, ok, err)
		}
		tier1 := testgen.Tier1(raw)
		for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
			w, err := testplan.Witness(p, key)
			var unsat testplan.ErrUnsatisfiable
			switch {
			case errors.As(err, &unsat):
				continue
			case err != nil:
				t.Errorf("%s/%s: Witness: %v", name, key, err)
				continue
			}
			rec, err := json.Marshal(w)
			if err != nil {
				t.Fatal(err)
			}
			n++
			if fs := testplan.Check(p, key, rec, testplan.CheckOptions{Tier1: tier1}); len(fs) > 0 {
				t.Errorf("%s/%s: Check(witness) with Tier 1 = %s, want none", name, key, renderGate9Findings(fs))
			}
		}
	}
	if n < 40 {
		t.Fatalf("only %d witnesses checked: vacuous", n)
	}
}

func renderGate9Findings(fs []testplan.Finding) string {
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "\n  %s: %s", f.Code, f.Message())
	}
	return b.String()
}

// discOp is the unit both verdicts judge: one operation of one contract's plan, as the plan names it.
type discOp struct{ contract, op string }

// harvestedRun is what testgen -discriminate reported over the harvested bodies, by op, each verdict as the
// run stated it: the ops a scenario killed (TP-KILLED), the ops no scenario killed (TP-DISCRIMINATE
// survivors) and the ops none of whose scenarios could be run (unjudged: every one of them TP-BROKEN
// against the harvested subject).
type harvestedRun struct {
	killed, survivors, unjudged map[discOp]bool
}

// gate9Harvest runs (once per test process) the discrimination over the harvested bodies. The conformance
// build (run021_test.go) sets it; an untagged build cannot run the chain, and leaves it nil.
var gate9Harvest func(t *testing.T) harvestedRun

// gate9Unjudged is the reviewed set of todomvc ops the runtime cannot judge over the harvested bodies, each
// with why: every browser scenario stimulating it is TP-BROKEN against the harvested SPA (outside
// browserPasses, which discriminate_impl pins), so no null run is made. An op unjudged and not listed
// here, or listed here and judged, fails gate 9: the pin moves only with a reviewed edit.
var gate9Unjudged = map[discOp]string{
	{"todoWebApp", "ClearCompleted"}: "clear-completed scenarios TP-BROKEN on the harvested SPA",
	{"todoWebApp", "DiscardTodo"}:    "discard scenarios TP-BROKEN on the harvested SPA",
	{"todoWebApp", "MarkTodo"}:       "mark scenarios TP-BROKEN on the harvested SPA",
	{"todoMcpApp", "ClearCompleted"}: "clear-completed scenarios TP-BROKEN on the harvested SPA in the MCP host",
	{"todoMcpApp", "DiscardTodo"}:    "discard scenarios TP-BROKEN on the harvested SPA in the MCP host",
	{"todoMcpApp", "MarkTodo"}:       "mark scenarios TP-BROKEN on the harvested SPA in the MCP host",
	{"todoMcpApp", "RewordTodo"}:     "reword scenarios TP-BROKEN on the harvested SPA in the MCP host (the web app's reword-a-todo passes)",
}

// gate9Row is one op of the comparison: its static verdict, its runtime verdict, and whether they agree.
type gate9Row struct {
	discOp
	static, runtime string
	agree           bool
}

// Static verdicts (testplan.KillVerdicts) and runtime ones (testgen -discriminate).
const (
	verdictKilled    = "killed"
	verdictNotKilled = "not killed"
	verdictNoKill    = "no Kill owed"
	verdictSurvives  = "survives"
	verdictUnjudged  = "unjudged"
	verdictNotRun    = "not run"
	verdictNoVerdict = "no verdict"
)

// gate9Table is every op either side judges, in (contract, op) order. A row agrees when both kill it, or
// neither does (static not killed, runtime survives), or when the runtime could not judge it and pinned
// (gate9Unjudged: no runtime verdict to disagree with). Any other pair disagrees: an op the runtime ran
// but stated no verdict for, an unpinned unjudged op, and an op one side judges and the other never runs.
func gate9Table(static, ran map[discOp]bool, run harvestedRun, pinned map[discOp]string) []gate9Row {
	ops := map[discOp]bool{}
	for o := range static {
		ops[o] = true
	}
	for o := range ran {
		ops[o] = true
	}
	keys := slices.SortedFunc(maps.Keys(ops), func(a, b discOp) int {
		return strings.Compare(a.contract+"\x00"+a.op, b.contract+"\x00"+b.op)
	})
	rows := make([]gate9Row, 0, len(keys))
	for _, o := range keys {
		r := gate9Row{discOp: o, static: verdictNoKill, runtime: verdictNotRun}
		if k, owed := static[o]; owed {
			r.static = verdictNotKilled
			if k {
				r.static = verdictKilled
			}
		}
		switch {
		case !ran[o]:
		case run.unjudged[o]:
			r.runtime = verdictUnjudged
		case run.survivors[o]:
			r.runtime = verdictSurvives
		case run.killed[o]:
			r.runtime = verdictKilled
		default:
			r.runtime = verdictNoVerdict
		}
		_, pin := pinned[o]
		switch {
		case r.runtime == verdictUnjudged:
			r.agree = pin && r.static != verdictNoKill
		case r.static == verdictKilled:
			r.agree = r.runtime == verdictKilled
		case r.static == verdictNotKilled:
			r.agree = r.runtime == verdictSurvives
		}
		rows = append(rows, r)
	}
	return rows
}

// gate9StalePins is every pinned op the runtime judged (or never ran): a pin that no longer describes the
// run, as "<contract>.<op>: <runtime verdict>".
func gate9StalePins(rows []gate9Row, pinned map[discOp]string) []string {
	runtime := map[discOp]string{}
	for _, r := range rows {
		runtime[r.discOp] = r.runtime
	}
	var out []string
	for o := range pinned {
		if v := cmp.Or(runtime[o], verdictNotRun); v != verdictUnjudged {
			out = append(out, o.contract+"."+o.op+": "+v)
		}
	}
	slices.Sort(out)
	return out
}

// gate9Static is testplan.KillVerdicts over every recorded contract plan of raw. The acceptance plan is
// not null-discriminated (earmark E22), so it is left out on both sides.
func gate9Static(t *testing.T, raw []byte) map[discOp]bool {
	t.Helper()
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		t.Fatalf("DecodeProject: ok=%v err=%v", ok, err)
	}
	out := map[discOp]bool{}
	for key, rec := range testplan.RecordedFills(raw) {
		if key == testplan.AcceptanceKey {
			continue
		}
		v, err := testplan.KillVerdicts(p, key, rec)
		if err != nil {
			t.Fatalf("KillVerdicts(%s): %v", key, err)
		}
		for op, k := range v {
			out[discOp{key, op}] = k
		}
	}
	return out
}

// gate9Ran is every op testgen -discriminate nulls over raw: the (component, operation) of every run the
// generator plans (testgen.Output.Discriminate), the very list the discrimination executes.
func gate9Ran(t *testing.T, raw []byte) map[discOp]bool {
	t.Helper()
	out, err := testgen.Generate(raw, testgen.Config{ModulePath: "example.com/conformance/" + gate9Fixture})
	if err != nil {
		t.Fatalf("testgen.Generate: %v", err)
	}
	ran := map[discOp]bool{}
	for _, d := range out.Discriminate {
		ran[discOp{d.Component, d.Op}] = true
	}
	return ran
}

// TestGate9_StaticDiscAgreesWithRuntime: on todomvc, the ops the recorded plans kill statically are the ops
// the generated scenarios kill at runtime over the harvested bodies (SPEC §12.9). It runs only under
// AIARCH_CONFORMANCE_IMPL=1, as the release job sets it, in the conformance build (the discrimination is
// shared with TestConformance_RUN021Proof/discriminate_impl, run once per process). Each runtime verdict
// is the run's own statement (TP-KILLED, a survivor line, an unjudged line), never inferred from absence,
// and a run that skipped web scenarios is refused.
func TestGate9_StaticDiscAgreesWithRuntime(t *testing.T) {
	if os.Getenv(implEnv) != "1" {
		t.Skip(implEnv + " is not 1: the discrimination over the harvested bodies runs in the release job")
	}
	if gate9Harvest == nil {
		t.Fatal(implEnv + "=1 needs the conformance build (go test -tags conformance): an untagged build cannot run the chain")
	}
	raw, err := Fixture(gate9Fixture)
	if err != nil {
		t.Fatal(err)
	}
	static, ran := gate9Static(t, raw), gate9Ran(t, raw)
	if len(static) == 0 || len(ran) == 0 {
		t.Fatalf("%d static verdict(s), %d runtime run(s): vacuous", len(static), len(ran))
	}
	rows := gate9Table(static, ran, gate9Harvest(t), gate9Unjudged)
	var b strings.Builder
	b.WriteString("| contract | op | static | runtime | agree |\n|---|---|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %v |\n", r.contract, r.op, r.static, r.runtime, r.agree)
	}
	t.Logf("gate 9, static vs runtime DISC on %s:\n%s", gate9Fixture, b.String())
	for _, r := range rows {
		if !r.agree {
			t.Errorf("%s.%s: static DISC says %s, the runtime discrimination %s (an unjudged op agrees only when gate9Unjudged pins it)", r.contract, r.op, r.static, r.runtime)
		}
	}
	for _, stale := range gate9StalePins(rows, gate9Unjudged) {
		t.Errorf("gate9Unjudged pins %s: the pin is stale, remove it", stale)
	}
}

// TestGate9Table_EveryBranch: each runtime verdict against each static one, as gate9Table judges it, and
// the stale-pin check.
func TestGate9Table_EveryBranch(t *testing.T) {
	op := func(n string) discOp { return discOp{"c", n} }
	static := map[discOp]bool{
		op("killedKilled"): true, op("killedSurvives"): true, op("killedNoVerdict"): true, op("killedNotRun"): true,
		op("notKilledSurvives"): false, op("notKilledKilled"): false,
		op("unjudgedPinned"): true, op("unjudgedUnpinned"): true,
	}
	ran := map[discOp]bool{}
	for o := range static {
		if o.op != "killedNotRun" {
			ran[o] = true
		}
	}
	ran[op("noKillOwed")] = true
	run := harvestedRun{
		killed:    map[discOp]bool{op("killedKilled"): true, op("notKilledKilled"): true, op("noKillOwed"): true},
		survivors: map[discOp]bool{op("killedSurvives"): true, op("notKilledSurvives"): true},
		unjudged:  map[discOp]bool{op("unjudgedPinned"): true, op("unjudgedUnpinned"): true},
	}
	pinned := map[discOp]string{op("unjudgedPinned"): "pinned", op("judgedPin"): "stale"}
	want := map[string]gate9Row{
		"killedKilled":      {static: verdictKilled, runtime: verdictKilled, agree: true},
		"killedSurvives":    {static: verdictKilled, runtime: verdictSurvives},
		"killedNoVerdict":   {static: verdictKilled, runtime: verdictNoVerdict},
		"killedNotRun":      {static: verdictKilled, runtime: verdictNotRun},
		"notKilledSurvives": {static: verdictNotKilled, runtime: verdictSurvives, agree: true},
		"notKilledKilled":   {static: verdictNotKilled, runtime: verdictKilled},
		"unjudgedPinned":    {static: verdictKilled, runtime: verdictUnjudged, agree: true},
		"unjudgedUnpinned":  {static: verdictKilled, runtime: verdictUnjudged},
		"noKillOwed":        {static: verdictNoKill, runtime: verdictKilled},
	}
	rows := gate9Table(static, ran, run, pinned)
	if len(rows) != len(want) {
		t.Fatalf("%d rows, want %d", len(rows), len(want))
	}
	for _, r := range rows {
		w := want[r.op]
		if r.static != w.static || r.runtime != w.runtime || r.agree != w.agree {
			t.Errorf("%s: static %s, runtime %s, agree %v; want %s, %s, %v", r.op, r.static, r.runtime, r.agree, w.static, w.runtime, w.agree)
		}
	}
	if got := gate9StalePins(rows, pinned); !slices.Equal(got, []string{"c.judgedPin: not run"}) {
		t.Errorf("stale pins = %q, want the never-run pin", got)
	}
	if got := gate9StalePins(gate9Table(static, ran, harvestedRun{killed: map[discOp]bool{op("unjudgedPinned"): true}}, pinned), map[discOp]string{op("unjudgedPinned"): "x"}); !slices.Equal(got, []string{"c.unjudgedPinned: killed"}) {
		t.Errorf("stale pins = %q, want the now-judged pin", got)
	}
}

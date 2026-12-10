package testgen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// The fixtures testplan's own tests witness: the conformance todomvc and greenfield projects and every
// kit of framework-go/testplan/testdata.
const (
	todomvcProject    = "../../framework-go-conformance/testdata/todomvc/project.json"
	greenfieldProject = "../../framework-go-conformance/testdata/greenfield/project.json"
	testplanKits      = "../../framework-go/testplan/testdata"
)

func decodeProjectFile(t *testing.T, path string) methodcheck.Project {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		t.Fatalf("decode %s: ok=%v err=%v", path, ok, err)
	}
	return p
}

// lowerFixtures is every fixture by name.
func lowerFixtures(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := map[string]methodcheck.Project{
		"todomvc":    decodeProjectFile(t, todomvcProject),
		"greenfield": decodeProjectFile(t, greenfieldProject),
	}
	kits, err := filepath.Glob(filepath.Join(testplanKits, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kits {
		if !strings.HasSuffix(k, ".golden.json") {
			out[filepath.Base(k)] = decodeProjectFile(t, k)
		}
	}
	return out
}

// witnessed is the form and witness fill of every fixture contract that has a witness, by
// "<fixture>/<contract>".
type witnessed struct {
	p    methodcheck.Project
	key  string
	form testplan.PlanForm
	fill testplan.TestPlanRecord
}

func everyWitness(t *testing.T) map[string]witnessed {
	t.Helper()
	out := map[string]witnessed{}
	for name, p := range lowerFixtures(t) {
		for key := range p.ServiceContracts {
			w, err := testplan.Witness(p, key)
			if err != nil {
				continue // a gap kit's contract: no legal plan to lower
			}
			f, err := testplan.Form(p, key)
			if err != nil {
				t.Fatalf("%s/%s: Form: %v", name, key, err)
			}
			out[name+"/"+key] = witnessed{p: p, key: key, form: f, fill: w}
		}
	}
	return out
}

func mustLower(t *testing.T, w witnessed) LoweredPlan {
	t.Helper()
	lp, err := Lower(w.form, w.fill)
	if err != nil {
		t.Fatalf("%s: Lower: %v", w.key, err)
	}
	return lp
}

// Every witness of every fixture lowers, and the lowering carries every answer of the fill: each step's
// principal, inputs, expect, probe and UI, each scenario's setup (the free calls, then one mint per
// Precondition) and environment.
func TestLower_WitnessLowersEveryFixture(t *testing.T) {
	all := everyWitness(t)
	for _, id := range sortedKeys(all) {
		w := all[id]
		t.Run(id, func(t *testing.T) {
			lp := mustLower(t, w)
			checkLowered(t, w.form, w.fill, lp)
		})
	}
	if len(all) < 20 {
		t.Fatalf("lowered %d witnesses; the fixtures hold more than 20", len(all))
	}
}

func checkLowered(t *testing.T, f testplan.PlanForm, r testplan.TestPlanRecord, lp LoweredPlan) {
	t.Helper()
	if lp.Contract != f.Contract {
		t.Errorf("contract %q, want %q", lp.Contract, f.Contract)
	}
	for actor, pr := range r.Principals {
		if got := lp.Principals[actor]; got.Subject != pr.Subject || !slices.Equal(got.Roles, pr.Roles) || got.OnBehalfOf != pr.OnBehalfOf {
			t.Errorf("principal %s = %+v, want %+v", actor, got, pr)
		}
	}
	if len(lp.Scenarios) != len(f.Scenarios) {
		t.Fatalf("%d scenarios, want %d", len(lp.Scenarios), len(f.Scenarios))
	}
	for i, sf := range f.Scenarios {
		ls := lp.Scenarios[i]
		if ls.ID != sf.ID || ls.Entry != sf.Entry {
			t.Errorf("scenario %d = %s entry %q, want %s entry %q", i, ls.ID, ls.Entry, sf.ID, sf.Entry)
		}
		setup := r.Holes[sf.Setup.ID].(testplan.Setup)
		if want := len(setup.Calls) + countMints(sf.Pre, r.Holes); len(ls.Setup) != want {
			t.Errorf("%s: %d setup calls, want %d (free) + mints", sf.ID, len(ls.Setup), want)
		}
		if env := r.Holes[sf.Env.ID].(testplan.Env); len(ls.Env) != len(env.Steps) {
			t.Errorf("%s: %d env steps, want %d", sf.ID, len(ls.Env), len(env.Steps))
		}
		if len(ls.Steps) != len(sf.Steps) {
			t.Fatalf("%s: %d steps, want %d", sf.ID, len(ls.Steps), len(sf.Steps))
		}
		for j, st := range sf.Steps {
			checkLoweredStep(t, sf, st, r, ls.Steps[j])
		}
	}
}

// countMints is the mint calls a scenario's Precondition choices make, nested ones included.
func countMints(pre []testplan.Hole, holes map[testplan.HoleID]testplan.Fill) int {
	n := 0
	for _, h := range pre {
		ch, ok := holes[h.ID].(testplan.Choose)
		if !ok {
			continue
		}
		n++
		for _, o := range h.Options {
			if o.ID != ch.Option {
				continue
			}
			var nested []testplan.Hole
			for _, oh := range o.Holes {
				if oh.Kind == testplan.HoleKindPre {
					nested = append(nested, oh)
				}
			}
			n += countMints(nested, ch.Holes)
		}
	}
	return n
}

func checkLoweredStep(t *testing.T, sf testplan.ScenarioForm, st testplan.StepForm, r testplan.TestPlanRecord, ls LoweredStep) {
	t.Helper()
	where := sf.ID + " step " + strconv.Itoa(st.Seq)
	if ls.Seq != st.Seq || ls.Op != st.Op || ls.Principal != st.Principal {
		t.Errorf("%s: lowered %d %s as %q, want %d %s as %q", where, ls.Seq, ls.Op, ls.Principal, st.Seq, st.Op, st.Principal)
	}
	if len(st.Expect.Accepts) > 0 && !reflect.DeepEqual(ls.Expect, r.Holes[st.Expect.ID]) {
		t.Errorf("%s: expect %#v, want %#v", where, ls.Expect, r.Holes[st.Expect.ID])
	}
	for _, h := range st.Inputs {
		switch fill := r.Holes[h.ID].(type) {
		case testplan.UIActions:
			if ls.UI == nil || !reflect.DeepEqual(ls.UI.Actions, fill.Items) {
				t.Errorf("%s: UI actions %+v, want %+v", where, ls.UI, fill.Items)
			}
		case testplan.Literal:
			if a, ok := loweredArgNamed(ls.Inputs, paramOf(h.ID)); !ok || !reflect.DeepEqual(a, LoweredArg(ArgLiteral{Name: paramOf(h.ID), JSON: fill.JSON})) {
				t.Errorf("%s: input %s = %#v, want literal %s", where, h.ID, a, fill.JSON)
			}
		case testplan.Ref:
			from, path, err := testplan.ParseRefTargetID(fill.Target)
			if err != nil {
				t.Fatal(err)
			}
			if a, ok := loweredArgNamed(ls.Inputs, paramOf(h.ID)); !ok || !reflect.DeepEqual(a, LoweredArg(ArgRef{Name: paramOf(h.ID), From: from, Path: path})) {
				t.Errorf("%s: input %s = %#v, want ref %s", where, h.ID, a, fill.Target)
			}
		case testplan.Omit:
			if _, ok := loweredArgNamed(ls.Inputs, paramOf(h.ID)); ok {
				t.Errorf("%s: an omitted input %s is lowered", where, h.ID)
			}
		}
	}
	for _, h := range sf.Pre {
		if seq, param := preStep(sf.ID, h.ID); seq == st.Seq {
			a, ok := loweredArgNamed(ls.Inputs, param)
			ref, isRef := a.(ArgRef)
			if _, minted := ref.From.(testplan.SetupResult); !ok || !isRef || !minted {
				t.Errorf("%s: input %s is fixed by its Precondition to a setup result, got %#v", where, param, a)
			}
		}
	}
	wantProbes := 0
	if st.Effect != nil {
		if _, ok := r.Holes[st.Effect.ID].(testplan.Choose); ok {
			wantProbes = 1
		}
	}
	if len(ls.Probes) != wantProbes {
		t.Errorf("%s: %d probes, want %d", where, len(ls.Probes), wantProbes)
	}
	var obs []methodcheck.UIObservable
	var immediate, final []bool // each observation marked as its reply on the scenario's path is
	for _, h := range st.Replies {
		if o, ok := r.Holes[h.ID].(testplan.UIObservations); ok {
			obs = append(obs, o.Items...)
			for range o.Items {
				rp := pathReply(sf, lastSegment(h.ID))
				immediate, final = append(immediate, rp.Immediate), append(final, rp.Final)
			}
		}
	}
	if len(obs) > 0 && (ls.UI == nil || !reflect.DeepEqual(ls.UI.Observations, obs) ||
		!reflect.DeepEqual(ls.UI.Immediate, immediate) || !reflect.DeepEqual(ls.UI.Final, final)) {
		t.Errorf("%s: UI observations %+v, want %+v (Immediate %v, Final %v)", where, ls.UI, obs, immediate, final)
	}
}

func paramOf(id testplan.HoleID) string { return string(id[strings.LastIndex(string(id), "/")+1:]) }

// preStep is the step seq and parameter of a step Precondition hole <scn>/pre/s<seq>/<param>.
func preStep(scn string, id testplan.HoleID) (int, string) {
	rest := strings.TrimPrefix(string(id), scn+"/pre/s")
	seq, param, _ := strings.Cut(rest, "/")
	n := 0
	for _, c := range seq {
		n = n*10 + int(c-'0')
	}
	return n, param
}

// Every step runs as the principal of the actor behind its stimulus (InputEv.Actor, testplan.PrincipalKey),
// never its immediate caller: for a stimulus a Client makes on a Manager, the caller is a component.
func TestLower_PrincipalByInputActor(t *testing.T) {
	p := decodeProjectFile(t, todomvcProject)
	all, err := methodcheck.DeriveScenarios(p)
	if err != nil {
		t.Fatal(err)
	}
	const key = "listManager"
	w := witnessed{p: p, key: key}
	if w.form, err = testplan.Form(p, key); err != nil {
		t.Fatal(err)
	}
	if w.fill, err = testplan.Witness(p, key); err != nil {
		t.Fatal(err)
	}
	lp := mustLower(t, w)
	behindAComponent := 0
	for _, sn := range scenario.ForComponentAs(all, key, false) {
		for _, st := range sn.Stimuli {
			got, ok := loweredStepAt(lp, sn.ID, st.Seq)
			if !ok {
				t.Fatalf("%s step %d is not lowered", sn.ID, st.Seq)
			}
			if got.Principal != testplan.PrincipalKey(st) {
				t.Errorf("%s step %d runs as %q, want PrincipalKey %q", sn.ID, st.Seq, got.Principal, testplan.PrincipalKey(st))
			}
			if st.Input.Actor != "" && scenario.Normalize(st.Input.From) != scenario.Normalize(st.Input.Actor) {
				behindAComponent++
				if got.Principal == st.Input.From {
					t.Errorf("%s step %d runs as its caller %q", sn.ID, st.Seq, st.Input.From)
				}
			}
		}
	}
	if behindAComponent == 0 {
		t.Fatal("no stimulus of listManager is made by a component on behalf of an actor; the test proves nothing")
	}
}

func loweredStepAt(lp LoweredPlan, scn string, seq int) (LoweredStep, bool) {
	for _, ls := range lp.Scenarios {
		if ls.ID != scn {
			continue
		}
		for _, st := range ls.Steps {
			if st.Seq == seq {
				return st, true
			}
		}
	}
	return LoweredStep{}, false
}

// The differential is on for every probe (Before is gone) except a probe that reads the step's own
// result, which cannot be read before the step, and a probe after a step expected to fail, whose state
// must NOT change (carry 1).
func TestLower_DifferentialAlwaysOn(t *testing.T) {
	all := everyWitness(t)
	on := 0
	for _, id := range sortedKeys(all) {
		lp := mustLower(t, all[id])
		for _, ls := range lp.Scenarios {
			for _, st := range ls.Steps {
				_, fails := st.Expect.(testplan.Fails)
				for _, pr := range st.Probes {
					want := !fails && !readsStepResult(pr.Inputs, st.Seq)
					if pr.Differential != want {
						t.Errorf("%s %s step %d: probe %s.%s Differential = %v, want %v", id, ls.ID, st.Seq, pr.Component, pr.Op, pr.Differential, want)
					}
					if pr.Differential {
						on++
					}
				}
			}
		}
	}
	if on == 0 {
		t.Fatal("no witness probe is differential; the fixtures prove nothing")
	}

	// A probe reading the step's own result is not differenced; neither is one after a refusal.
	readsOwn, afterRefusal := 0, 0
	for _, id := range sortedKeys(all) {
		w := all[id]
		for _, sf := range w.form.Scenarios {
			for _, st := range sf.Steps {
				if st.Effect == nil {
					continue
				}
				ch, ok := w.fill.Holes[st.Effect.ID].(testplan.Choose)
				if !ok {
					continue
				}
				if h, target, ok := ownResultInput(st, ch); ok && readsOwn == 0 {
					rec := cloneFill(t, w.fill)
					nested := cloneHoles(ch.Holes)
					nested[h] = testplan.Ref{Target: target}
					rec.Holes[st.Effect.ID] = testplan.Choose{Option: ch.Option, Holes: nested}
					if pr := probeOf(t, w.form, rec, sf.ID, st.Seq); pr.Differential {
						t.Errorf("%s %s step %d: a probe reading %s is differenced", id, sf.ID, st.Seq, target)
					}
					readsOwn++
				}
				if slices.Contains(st.Expect.Accepts, testplan.FillFails) && afterRefusal == 0 {
					rec := cloneFill(t, w.fill)
					rec.Holes[st.Expect.ID] = testplan.Fails{Code: "refused"}
					if pr := probeOf(t, w.form, rec, sf.ID, st.Seq); pr.Differential {
						t.Errorf("%s %s step %d: a probe after a refusal is differenced", id, sf.ID, st.Seq)
					}
					afterRefusal++
				}
			}
		}
	}
	if readsOwn == 0 || afterRefusal == 0 {
		t.Fatalf("found %d probes that may read their step's result and %d steps with a probe that may fail; want both", readsOwn, afterRefusal)
	}
}

// readsStepResult: an input reads step seq's own result, or a probe of it.
func readsStepResult(args []LoweredArg, seq int) bool {
	for _, a := range args {
		ref, ok := a.(ArgRef)
		if !ok {
			continue
		}
		switch from := ref.From.(type) {
		case testplan.StepResult:
			if from.Seq == seq {
				return true
			}
		case testplan.ProbeResult:
			if from.Seq == seq {
				return true
			}
		case testplan.SetupResult, testplan.PlanLiteral:
		}
	}
	return false
}

// ownResultInput is an input hole of the chosen probe option that may reference the step's own result.
func ownResultInput(st testplan.StepForm, ch testplan.Choose) (testplan.HoleID, testplan.RefTargetID, bool) {
	own := "s" + itoa(st.Seq) + ".result"
	for _, o := range st.Effect.Options {
		if o.ID != ch.Option {
			continue
		}
		for _, h := range o.Holes {
			for _, target := range h.RefTargets {
				if strings.HasPrefix(string(target), own) {
					return h.ID, target, true
				}
			}
		}
	}
	return "", "", false
}

func itoa(n int) string { return strconv.Itoa(n) }

func probeOf(t *testing.T, f testplan.PlanForm, r testplan.TestPlanRecord, scn string, seq int) LoweredProbe {
	t.Helper()
	lp, err := Lower(f, r)
	if err != nil {
		t.Fatalf("Lower: %v", err)
	}
	st, ok := loweredStepAt(lp, scn, seq)
	if !ok || len(st.Probes) != 1 {
		t.Fatalf("%s step %d: want one lowered probe, got %+v", scn, seq, st)
	}
	return st.Probes[0]
}

// cloneFill is a deep copy of a fill (through its wire form).
func cloneFill(t *testing.T, r testplan.TestPlanRecord) testplan.TestPlanRecord {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	out, err := testplan.DecodePlan(raw)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func cloneHoles(m map[testplan.HoleID]testplan.Fill) map[testplan.HoleID]testplan.Fill {
	out := make(map[testplan.HoleID]testplan.Fill, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// todomvcWith is the todomvc document with only the given fills as its test plans, no acceptance plan,
// and every building activity integrated unless held back.
func todomvcWith(t *testing.T, fills map[string]testplan.TestPlanRecord, unintegrated ...string) []byte {
	t.Helper()
	raw, err := os.ReadFile(todomvcProject)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	pa := doc["phaseArtifacts"].(map[string]any)
	delete(pa, "acceptancePlan")
	plans := map[string]any{}
	for key, rec := range fills {
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		plans[key] = json.RawMessage(b)
	}
	pa["testPlan"] = plans
	integrateAll(doc, unintegrated...)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func todomvcWitness(t *testing.T, key string) (methodcheck.Project, testplan.PlanForm, testplan.TestPlanRecord) {
	t.Helper()
	p := decodeProjectFile(t, todomvcProject)
	f, err := testplan.Form(p, key)
	if err != nil {
		t.Fatal(err)
	}
	w, err := testplan.Witness(p, key)
	if err != nil {
		t.Fatal(err)
	}
	return p, f, w
}

// Every browser scenario opens its surface's entry route (HarnessCapabilities.BrowserEntry) before its
// first step: the form's generated precondition, never emitter folklore.
func TestLower_BrowserEntryPrecondition(t *testing.T) {
	const key = "todoWebApp"
	p, f, w := todomvcWitness(t, key)
	entry := testplan.DefaultCapabilities(p).BrowserEntry[key]
	if entry == "" {
		t.Fatalf("%s has no entry route", key)
	}
	lp := mustLower(t, witnessed{p: p, key: key, form: f, fill: w})
	for _, ls := range lp.Scenarios {
		if ls.Entry != entry {
			t.Errorf("%s: entry %q, want %q", ls.ID, ls.Entry, entry)
		}
	}
	out, err := Generate(todomvcWith(t, map[string]testplan.TestPlanRecord{key: w}), Config{ModulePath: "example.com/todomvc/server"})
	if err != nil {
		t.Fatal(err)
	}
	specs := 0
	open := "await page.goto(" + tsStr(entry) + ");"
	for _, ls := range lp.Scenarios {
		spec := string(out.Generated["uitests/generated/"+key+"/"+ls.ID+".spec.gen.ts"])
		first := strings.Index(spec, "// step ")
		if first < 0 {
			t.Fatalf("%s: no step in\n%s", ls.ID, spec)
		}
		if !strings.Contains(spec[:first], open) {
			t.Errorf("%s: the spec does not open %s before its first step:\n%s", ls.ID, entry, spec)
		}
		specs++
	}
	if specs == 0 {
		t.Fatal("no browser scenario")
	}
}

// A scenario whose setup or probe calls a component whose building activity has not integrated is
// skipped, naming that activity; once it integrates the scenario runs.
func TestLower_DerivedSkipNamesActivity(t *testing.T) {
	const key = "todoWebApp"
	// The fixture records every activity integrated; todo-api's building activity is left out here.
	const blocked = "C-todo-api"
	p, _, err := methodcheck.DecodeProject(todomvcWith(t, nil, blocked))
	if err != nil {
		t.Fatal(err)
	}
	f, err := testplan.Form(p, key)
	if err != nil {
		t.Fatal(err)
	}
	w, err := testplan.Witness(p, key)
	if err != nil {
		t.Fatal(err)
	}
	sf := f.Scenarios[0]
	opt, call := setupCallOn(t, f, "todo-api")
	rec := cloneFill(t, w)
	rec.Holes[sf.Setup.ID] = testplan.Setup{Calls: []testplan.SetupCall{call}}

	if f.Blocking["todo-api"] != blocked {
		t.Fatalf("todo-api waits on %q, want %s; blocking = %v", f.Blocking["todo-api"], blocked, f.Blocking)
	}
	lp := mustLower(t, witnessed{p: p, key: key, form: f, fill: rec})
	if got := lp.Scenarios[0].Skip; got != testplan.DerivedSkip(testplan.WaitsOn{Blocking: blocked, Component: "todo-api"}) {
		t.Fatalf("%s: skip %+v, want {%s todo-api} (setup %s)", sf.ID, got, blocked, opt)
	}
	for _, ls := range lp.Scenarios[1:] {
		if ls.Skip != nil {
			t.Errorf("%s calls no unintegrated component, skip %+v", ls.ID, ls.Skip)
		}
	}

	// The emitted spec is skipped and names the activity; with the activity integrated it runs.
	spec := func(unintegrated ...string) string {
		out, err := Generate(todomvcWith(t, map[string]testplan.TestPlanRecord{key: rec}, unintegrated...), Config{ModulePath: "example.com/todomvc/server"})
		if err != nil {
			t.Fatal(err)
		}
		return string(out.Generated["uitests/generated/"+key+"/"+sf.ID+".spec.gen.ts"])
	}
	if s := spec(blocked); !strings.Contains(s, "test.skip(") || !strings.Contains(s, blocked) {
		t.Errorf("a scenario waiting on %s is not skipped naming it:\n%s", blocked, s)
	}
	if s := spec(); strings.Contains(s, "test.skip(") {
		t.Errorf("with %s integrated the scenario still skips:\n%s", blocked, s)
	}
}

// An acceptance step waits on the component its contract answers for, by its System id: a facet's
// contract (a key that is not its component's) waits on its component's building activity.
func TestLower_AcceptanceStepWaitsOnItsComponent(t *testing.T) {
	form := testplan.PlanForm{
		Contract: testplan.AcceptanceKey,
		Blocking: map[string]string{"billing-client": "U-SPA-billing-client"},
		Scenarios: []testplan.ScenarioForm{{
			ID:    "pay@billingClientAdmin",
			Setup: testplan.Hole{ID: "pay@billingClientAdmin/setup", Kind: testplan.HoleKindSetup, Accepts: []testplan.FillKind{testplan.FillSetup}},
			Env:   testplan.Hole{ID: "pay@billingClientAdmin/env", Kind: testplan.HoleKindEnv, Accepts: []testplan.FillKind{testplan.FillEnv}},
			Steps: []testplan.StepForm{{
				Seq: 1, Op: "Pay", Contract: "billingClientAdmin", Component: "billing-client",
				Inputs: []testplan.Hole{}, Expect: testplan.Hole{ID: "pay@billingClientAdmin/s1/expect", Kind: testplan.HoleKindExpect, Accepts: []testplan.FillKind{testplan.FillSucceeds}},
			}},
		}},
	}
	rec := testplan.TestPlanRecord{Contract: testplan.AcceptanceKey, Principals: map[string]testplan.Principal{}, Subjects: map[string]testplan.ExtraSubject{},
		Holes: map[testplan.HoleID]testplan.Fill{
			"pay@billingClientAdmin/setup":     testplan.Setup{Calls: []testplan.SetupCall{}},
			"pay@billingClientAdmin/env":       testplan.Env{Steps: []testplan.EnvStep{}},
			"pay@billingClientAdmin/s1/expect": testplan.Succeeds{},
		}}
	lp, err := Lower(form, rec)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := lp.Scenarios[0].Skip, testplan.DerivedSkip(testplan.WaitsOn{Blocking: "U-SPA-billing-client", Component: "billing-client"}); got != want {
		t.Fatalf("skip %+v, want %+v: the facet's step waits on its component", got, want)
	}
}

// setupCallOn is a filled setup call of the first catalog setup option on component, its inputs the
// witness's kind of value (a literal of its schema's type is not needed: Lower does not validate values).
func setupCallOn(t *testing.T, f testplan.PlanForm, component string) (testplan.OptionID, testplan.SetupCall) {
	t.Helper()
	for _, o := range f.Catalog {
		if !strings.HasPrefix(string(o.ID), "setup:"+component+".") {
			continue
		}
		call := testplan.SetupCall{Op: o.ID, Inputs: map[testplan.HoleID]testplan.Fill{}, Expect: testplan.Succeeds{}}
		for _, h := range o.Holes {
			switch h.Kind {
			case testplan.HoleKindInput:
				call.Inputs[h.ID] = testplan.Literal{JSON: json.RawMessage(`"x"`)}
			case testplan.HoleKindPrincipal:
				if len(h.Catalog) > 0 {
					call.As = strings.TrimPrefix(string(h.Catalog[0]), "principal:")
				}
			}
		}
		return o.ID, call
	}
	t.Fatalf("the form offers no setup call on %s", component)
	return "", testplan.SetupCall{}
}

// The emitted Go carries no "before" pre-assertion: a step's probe is read before and after the step,
// and a step whose probe already held before it ran fails as vacuous.
func TestEmit_NoBeforeField(t *testing.T) {
	out := generate(t)
	before := regexp.MustCompile("expectProbe\\(t, \"[^\"]* before\"|`before`")
	for p, src := range out.Generated {
		if strings.HasSuffix(p, ".go") && before.Match(src) {
			t.Errorf("%s carries a before pre-assertion:\n%s", p, src)
		}
	}
	src := string(out.Generated[billingGen])
	if !strings.Contains(src, "differential(t, \"process-order-P2\", 1, pre1_1)") {
		t.Fatalf("the probed step is not differenced:\n%s", src)
	}
	// The probe expects state "paid"; a subject already paid before RecordPayment ran is vacuous.
	got, err := runGenerated(t, out.Generated[billingGen], out.Generated[billingNull], "^TestScenario_process_order_P2$", "null") // the null stub reads "paid" before and after
	if err == nil || !strings.Contains(got, "vacuous") {
		t.Fatalf("a probe already true before the step must fail as vacuous; err=%v\n%s", err, got)
	}
}

// Every expectation Lower carries is of a kind its hole takes: a step's, a probe's and a setup call's.
func TestLower_ExpectKindMustBeAccepted(t *testing.T) {
	for name, edit := range map[string]func(doc map[string]any){
		"step": func(doc map[string]any) { // RecordPayment has no result: fails | succeeds
			setHole(t, doc, "billingManager", "process-order-P2/s1/expect", returnsFill(map[string]any{"id": "x"}))
		},
		"probe": func(doc map[string]any) { // GetInvoice has a result: returns | fails
			effectHoles(t, doc, "billingManager", "process-order-P2/s1/effect")["process-order-P2/s1/effect/expect"] = succeedsFill()
		},
		"setup": func(doc map[string]any) { // a setup call never fails
			setHole(t, doc, "billingManager", "process-order-P2/setup", setupFill(setupCallFill("setup:billing-manager.GetInvoice", "customer",
				map[string]any{"invoiceId": litFill("inv-o-2")}, failsFill("NotFound"))))
		},
	} {
		doc := fixtureDoc(t)
		edit(doc)
		if _, err := generateDoc(t, doc); err == nil || !strings.Contains(err.Error(), "but the hole takes") {
			t.Errorf("%s: err %v, want a refusal of an expectation the hole does not take", name, err)
		}
	}
}

// A step whose expectation is missing where the emitter needs one is a generation error, never a test
// that asserts nothing about the step.
func TestEmit_NilExpectIsAGenerationError(t *testing.T) {
	raw, err := os.ReadFile("testdata/project_tp.json")
	if err != nil {
		t.Fatal(err)
	}
	p := designOfDoc(t, raw)
	all, err := methodcheck.DeriveScenarios(p)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := recordedPlans(raw)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planOf(p, all, "billingManager", plans.plans["billingManager"])
	if err != nil {
		t.Fatal(err)
	}
	plan.Scenarios[0].Steps[0].Low.Expect = nil
	err = emitGo(&Output{Generated: map[string][]byte{}}, Config{ModulePath: "example.com/app/server"}, "internal/manager/billing", "manager", []componentPlan{plan}, p.ServiceContracts)
	if err == nil || !strings.Contains(err.Error(), "states no outcome") {
		t.Fatalf("err %v, want a generation error for a step with no expectation", err)
	}
}

// loweredArgNamed is the lowered argument of parameter name.
func loweredArgNamed(args []LoweredArg, name string) (LoweredArg, bool) {
	for _, a := range args {
		switch v := a.(type) {
		case ArgLiteral:
			if v.Name == name {
				return a, true
			}
		case ArgRef:
			if v.Name == name {
				return a, true
			}
		}
	}
	return nil, false
}

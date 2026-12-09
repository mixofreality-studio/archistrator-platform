package testgen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// tier1Fixtures is every fixture's raw document by name: the conformance todomvc and greenfield projects
// and every kit of framework-go/testplan/testdata (the fixtures lowerFixtures decodes), each kit with a
// goPackage on every contract that is no Client (withGoPackages), so the Go emitter runs for it.
func tier1Fixtures(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for name, path := range map[string]string{"todomvc": todomvcProject, "greenfield": greenfieldProject} {
		out[name] = readFile(t, path)
	}
	kits, err := filepath.Glob(filepath.Join(testplanKits, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range kits {
		if !strings.HasSuffix(k, ".golden.json") {
			out[filepath.Base(k)] = withGoPackages(t, readFile(t, k))
		}
	}
	return out
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestTier1_WitnessIsClean: phase 7 admits the witness of every contract of every fixture: each lowers,
// emits on its surface (Go, REST, MCP, Playwright) and the Go it emits typechecks.
func TestTier1_WitnessIsClean(t *testing.T) {
	n := 0
	for name, raw := range tier1Fixtures(t) {
		p := designOfDoc(t, raw)
		tier1 := Tier1(raw)
		for _, key := range sortedKeys(p.ServiceContracts) {
			w, err := testplan.Witness(p, key)
			if err != nil {
				continue // a gap kit's contract: no legal plan to emit
			}
			f, err := testplan.Form(p, key)
			if err != nil {
				t.Fatalf("%s/%s: Form: %v", name, key, err)
			}
			n++
			if fs := tier1(f, w); len(fs) != 0 {
				t.Errorf("%s/%s: Tier1(witness) = %s, want none", name, key, renderTier1(fs))
			}
		}
	}
	if n < 20 {
		t.Fatalf("checked %d witnesses; the fixtures hold more than 20", n)
	}
}

// withGoPackages is raw with a goPackage on every contract that is no Client and states none, so the
// Go emitter runs for it (a kit states none: its contracts are design only).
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

// keywordOpKit is the engine_zero_refusal kit with the Engine's op Evaluate renamed to the Go keyword
// "go": the design is unchanged in every other respect, so every phase before 7 admits its witness, but
// no generated Go test can spell the call.
func keywordOpKit(t *testing.T) []byte {
	t.Helper()
	raw := readFile(t, filepath.Join(testplanKits, "engine_zero_refusal.json"))
	s := string(raw)
	for _, spell := range []string{`"Evaluate"`, `"Evaluate(resource)"`} {
		if !strings.Contains(s, spell) {
			t.Fatalf("engine_zero_refusal no longer names %s: the keyword kit is vacuous", spell)
		}
	}
	s = strings.ReplaceAll(s, `"Evaluate"`, `"go"`)
	return withGoPackages(t, []byte(strings.ReplaceAll(s, `"Evaluate(resource)"`, `"go(resource)"`)))
}

// TestTier1_EmitFailureIsPlatformOwned: a fill the earlier phases admit and the generator cannot emit is
// refused at record, by a finding the platform owns (Platform{testgen-emit}, PlatformGap its only
// remedy), naming the stage and the scenario; Check runs it as phase 7.
func TestTier1_EmitFailureIsPlatformOwned(t *testing.T) {
	refusedAtStage(t, keywordOpKit(t), "policyEngine", stageEmit)
}

// TestTier1_TypecheckFailureIsPlatformOwned: Go that formats but does not typecheck is refused at the
// typecheck stage. The Engine's package is named testing, like the standard package every generated test
// imports, so the two imports collide: only go/types sees it.
func TestTier1_TypecheckFailureIsPlatformOwned(t *testing.T) {
	raw := withGoPackages(t, readFile(t, filepath.Join(testplanKits, "engine_zero_refusal.json")))
	const pkg = `"internal/engine/policyengine"`
	if !strings.Contains(string(raw), pkg) {
		t.Fatalf("the kit has no %s: vacuous", pkg)
	}
	raw = []byte(strings.Replace(string(raw), pkg, `"internal/engine/testing"`, 1))
	fs := refusedAtStage(t, raw, "policyEngine", stageTypecheck)
	for _, x := range fs {
		if !strings.Contains(x.Message(), "testing redeclared") {
			t.Errorf("message %q does not carry the type error", x.Message())
		}
	}
}

// refusedAtStage asserts that phases 1–6 admit contract key's witness in raw and that Check with Tier1
// refuses it, every finding a phase-7 finding naming stage and a scenario of the form, and on one line.
func refusedAtStage(t *testing.T, raw []byte, key, stage string) []testplan.Finding {
	t.Helper()
	p := designOfDoc(t, raw)
	w, err := testplan.Witness(p, key)
	if err != nil {
		t.Fatalf("Witness: %v", err)
	}
	wire := mustMarshalPlan(t, w)
	if fs := testplan.Check(p, key, wire, testplan.CheckOptions{}); len(fs) != 0 {
		t.Fatalf("phases 1–6 refuse the witness: %s", renderTier1(fs))
	}
	fs := testplan.Check(p, key, wire, testplan.CheckOptions{Tier1: Tier1(raw)})
	if len(fs) == 0 {
		t.Fatalf("Check with Tier1 admits a plan the generator cannot %s", stage)
	}
	f, err := testplan.Form(p, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range fs {
		assertEmitFinding(t, x)
		if !strings.Contains(x.Message(), "Tier 1 ("+stage+")") {
			t.Errorf("message %q does not name the %s stage", x.Message(), stage)
		}
		if !mentionsAScenario(x.Message(), f) {
			t.Errorf("message %q names none of the form's scenarios", x.Message())
		}
		if strings.Contains(x.Message(), "\n") {
			t.Errorf("message %q spans lines", x.Message())
		}
	}
	return fs
}

// TestTier1_LowerFailureIsPlatformOwned: a fill Lower refuses reaches phase 7 only if Check let it
// through, so it is the platform's: the finding names the lower stage and the scenario.
func TestTier1_LowerFailureIsPlatformOwned(t *testing.T) {
	raw := readFile(t, filepath.Join(testplanKits, "engine_zero_refusal.json"))
	p := designOfDoc(t, raw)
	const key = "policyEngine"
	w, f := witnessAndForm(t, p, key)
	// An unanswered hole of the current form is a skip (Incomplete), not a refusal; an answer of a kind
	// the hole does not take is one.
	wrong := f.Scenarios[1].Steps[0].Expect.ID
	w.Holes[wrong] = testplan.Env{}
	fs := Tier1(raw)(f, w)
	if len(fs) != 1 {
		t.Fatalf("Tier1 = %s, want one finding for the one scenario whose expect Lower refuses", renderTier1(fs))
	}
	assertEmitFinding(t, fs[0])
	if want := "Tier 1 (lower) cannot generate scenario " + f.Scenarios[1].ID + " of policyEngine"; !strings.HasPrefix(fs[0].Message(), want) {
		t.Errorf("message %q, want it to start %q", fs[0].Message(), want)
	}
}

// TestTier1_PlanWideFailure: a failure no scenario shows alone is still refused, as the plan's. The form
// lists one scenario twice: each generates alone, the two together declare its test twice.
func TestTier1_PlanWideFailure(t *testing.T) {
	raw := withGoPackages(t, readFile(t, filepath.Join(testplanKits, "engine_zero_refusal.json")))
	p := designOfDoc(t, raw)
	w, f := witnessAndForm(t, p, "policyEngine")
	f.Scenarios = append(f.Scenarios, f.Scenarios[0])
	fs := Tier1(raw)(f, w)
	if len(fs) != 1 {
		t.Fatalf("Tier1 = %s, want one plan-wide finding", renderTier1(fs))
	}
	assertEmitFinding(t, fs[0])
	if want := "cannot generate the plan of policyEngine, though each scenario generates alone"; !strings.Contains(fs[0].Message(), want) {
		t.Errorf("message %q does not say %q", fs[0].Message(), want)
	}
}

// TestTier1_UnreadableDesignIsPlatformOwned: a document the emitters cannot read refuses every plan
// judged against it, as the platform's.
func TestTier1_UnreadableDesignIsPlatformOwned(t *testing.T) {
	raw := readFile(t, filepath.Join(testplanKits, "engine_zero_refusal.json"))
	w, f := witnessAndForm(t, designOfDoc(t, raw), "policyEngine")
	fs := Tier1([]byte(`{"slots": `))(f, w)
	if len(fs) != 1 {
		t.Fatalf("Tier1 over an unreadable document = %s, want one finding", renderTier1(fs))
	}
	assertEmitFinding(t, fs[0])
	if !strings.Contains(fs[0].Message(), "policyEngine") {
		t.Errorf("message %q does not name the plan", fs[0].Message())
	}
}

func witnessAndForm(t *testing.T, p methodcheck.Project, key string) (testplan.TestPlanRecord, testplan.PlanForm) {
	t.Helper()
	w, err := testplan.Witness(p, key)
	if err != nil {
		t.Fatalf("Witness: %v", err)
	}
	f, err := testplan.Form(p, key)
	if err != nil {
		t.Fatal(err)
	}
	return w, f
}

// TestTier1_TypecheckIsTheEmissions: the in-memory typecheck reports what the emitted source gets wrong
// and nothing an opaque import explains.
func TestTier1_TypecheckIsTheEmissions(t *testing.T) {
	const head = "package x_test\n\nimport (\n\t\"testing\"\n\n\t\"tier1.invalid/app/internal/engine/policy-v2\"\n\t\"tier1.invalid/app/internal/unused\"\n)\n\n"
	cases := map[string]struct {
		body string
		want string // "" for clean
	}{
		"selectors on an import are opaque":               {body: "func TestA(t *testing.T) {\n\tvar s policy.Engine = policy.New(t)\n\t_ = s.Evaluate(1, \"x\")\n}\n"},
		"an elided literal of an imported type is opaque": {body: "var xs = []policy.Pair{{A: 1}}\n\nfunc TestA(t *testing.T) { _ = xs; _ = policy.X }\n"},
		"a name never declared":                           {body: "func TestA(t *testing.T) { _ = policy.X; _ = missing }\n", want: "undefined: missing"},
		"a local declared and not used":                   {body: "func TestA(t *testing.T) { _ = policy.X; v := 1 }\n", want: "declared and not used: v"},
		"a duplicate declaration":                         {body: "func TestA(t *testing.T) { _ = policy.X }\n\nfunc TestA(t *testing.T) {}\n", want: "TestA redeclared"},
		"a mistyped local":                                {body: "func TestA(t *testing.T) { _ = policy.X; var n int = \"s\"; _ = n }\n", want: "cannot use \"s\""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := typecheckGo(map[string][]byte{"internal/x/a_test.go": []byte(head + c.body), "internal/x/spec.ts": []byte("not go")})
			switch {
			case c.want == "" && err != nil:
				t.Errorf("typecheck = %v, want clean", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("typecheck = %v, want %q", err, c.want)
			}
		})
	}
	if err := typecheckGo(map[string][]byte{"internal/x/a_test.go": []byte("package x_test\n\nfunc (")}); err == nil {
		t.Error("a file that does not parse typechecks")
	}
	// A directory's package and its external test package are two packages: each may declare a name.
	if err := typecheckGo(map[string][]byte{
		"internal/x/a_test.go": []byte("package x\n\nfunc helper() {}\n\nvar _ = helper\n"),
		"internal/x/b_test.go": []byte("package x_test\n\nfunc helper() {}\n\nvar _ = helper\n"),
	}); err != nil {
		t.Errorf("a package and its external test package typecheck as one: %v", err)
	}
}

// TestTier1_EmitRefusalsArePlatformOwned: every way the emitters refuse a lowered plan is a phase-7
// finding naming the emit stage: a plan whose contract the document lacks, a scenario off the contract's
// projection, a component the local profile does not build.
func TestTier1_EmitRefusalsArePlatformOwned(t *testing.T) {
	raw := withGoPackages(t, readFile(t, filepath.Join(testplanKits, "engine_zero_refusal.json")))
	const key = "policyEngine"
	cases := map[string]func(e *tier1Env, f *testplan.PlanForm, w *testplan.TestPlanRecord){
		"no such contract": func(_ *tier1Env, f *testplan.PlanForm, w *testplan.TestPlanRecord) {
			f.Contract, w.Contract = "ghostEngine", "ghostEngine"
		},
		"a scenario off the projection": func(_ *tier1Env, f *testplan.PlanForm, _ *testplan.TestPlanRecord) {
			f.Scenarios[0].ID = "ghost-P1"
		},
		"no local subject": func(e *tier1Env, _ *testplan.PlanForm, _ *testplan.TestPlanRecord) {
			e.web.noSubject = map[string]bool{key: true}
		},
	}
	causes := map[string]string{
		"no such contract":              `"ghostEngine" is not a serviceContracts key`,
		"a scenario off the projection": `"ghost-P1" is not projected onto the component`,
		"no local subject":              "no local-profile arm",
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			e, err := newTier1Env(raw)
			if err != nil {
				t.Fatal(err)
			}
			w, f := witnessAndForm(t, e.p, key)
			if fs := e.check(f, w); len(fs) != 0 {
				t.Fatalf("the unedited witness is refused: %s", renderTier1(fs))
			}
			edit(&e, &f, &w)
			fs := e.check(f, w)
			if len(fs) == 0 {
				t.Fatal("Tier1 admits it")
			}
			for _, x := range fs {
				assertEmitFinding(t, x)
				if !strings.HasPrefix(x.Message(), "Tier 1 (emit) ") {
					t.Errorf("message %q does not name the emit stage", x.Message())
				}
				if !strings.Contains(x.Message(), causes[name]) {
					t.Errorf("message %q does not carry the emitter's cause %q", x.Message(), causes[name])
				}
			}
		})
	}
}

// assertEmitFinding asserts x is a phase-7 finding: VALUE/emit, an Error, owned by the platform's
// testgen-emit capability with exactly that gap as its remedy.
func assertEmitFinding(t *testing.T, x testplan.Finding) {
	t.Helper()
	if x.Code != testplan.CodeValueEmit || x.Family != testplan.VALUE {
		t.Errorf("finding %s/%s, want VALUE/%s", x.Family, x.Code, testplan.CodeValueEmit)
	}
	if got, want := x.Owner(), (testplan.Platform{Capability: "testgen-emit"}); got != want {
		t.Errorf("owner %#v, want %#v", got, want)
	}
	if got, want := x.Remedies(), []testplan.Remedy{testplan.PlatformGap{Capability: "testgen-emit"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("remedies %#v, want %#v", got, want)
	}
	if _, ok := x.At().(testplan.HoleLocus); !ok {
		t.Errorf("locus %#v, want a HoleLocus", x.At())
	}
	if x.ToMethodcheck().Severity != methodcheck.SeverityError {
		t.Errorf("severity %v, want Error", x.ToMethodcheck().Severity)
	}
}

func mentionsAScenario(msg string, f testplan.PlanForm) bool {
	for _, sf := range f.Scenarios {
		if strings.Contains(msg, "scenario "+sf.ID) {
			return true
		}
	}
	return false
}

func renderTier1(fs []testplan.Finding) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString("\n  " + f.Code + ": " + f.Message())
	}
	return b.String()
}

func mustMarshalPlan(t *testing.T, r testplan.TestPlanRecord) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// BenchmarkTier1_Todomvc is phase 7 over each todomvc contract's witness, the largest fixture, as a plan
// write pays it: a fresh Tier1 over the document (reading the design once), then the contract's plan.
// "design" is the document read alone, "<contract>/plan" the plan alone over a read design, and
// "<contract>/typecheck" go/types alone over the contract's emitted Go.
func BenchmarkTier1_Todomvc(b *testing.B) {
	raw, err := os.ReadFile(todomvcProject)
	if err != nil {
		b.Fatal(err)
	}
	e, err := newTier1Env(raw)
	if err != nil {
		b.Fatal(err)
	}
	p := e.p
	b.Run("design", func(b *testing.B) {
		for b.Loop() {
			if _, err := newTier1Env(raw); err != nil {
				b.Fatal(err)
			}
		}
	})
	for _, key := range sortedKeys(p.ServiceContracts) {
		w, err := testplan.Witness(p, key)
		if err != nil {
			continue
		}
		f, err := testplan.Form(p, key)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(key, func(b *testing.B) {
			for b.Loop() {
				if fs := Tier1(raw)(f, w); len(fs) != 0 {
					b.Fatal(renderTier1(fs))
				}
			}
		})
		b.Run(key+"/plan", func(b *testing.B) {
			for b.Loop() {
				if fs := e.check(f, w); len(fs) != 0 {
					b.Fatal(renderTier1(fs))
				}
			}
		})
		lp, err := Lower(f, w)
		if err != nil {
			b.Fatal(err)
		}
		out, err := e.emit(key, lp)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(key+"/typecheck", func(b *testing.B) {
			for b.Loop() {
				if err := typecheckGo(out.Generated); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

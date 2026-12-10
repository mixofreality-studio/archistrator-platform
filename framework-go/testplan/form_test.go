package testplan

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

var update = flag.Bool("update", false, "rewrite the form golden files")

// todomvcPath is the conformance fixture, read from the sibling module's tree (no module dependency).
const todomvcPath = "../../framework-go-conformance/testdata/todomvc/project.json"

func loadProjectFile(t *testing.T, path string) methodcheck.Project {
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

func formOf(t *testing.T, p methodcheck.Project, contractKey string) PlanForm {
	t.Helper()
	f, err := Form(p, contractKey)
	if err != nil {
		t.Fatalf("Form(%s): %v", contractKey, err)
	}
	return f
}

// fixtures is every kit plus todomvc, by name.
func fixtures(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := map[string]methodcheck.Project{"todomvc": loadProjectFile(t, todomvcPath)}
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, ".golden.json") {
			continue
		}
		out[filepath.Base(f)] = loadKit(t, filepath.Base(f))
	}
	return out
}

// everyForm is the form of every contract of every fixture, by "<fixture>/<contract>", in key order.
func everyForm(t *testing.T) ([]string, map[string]PlanForm) {
	t.Helper()
	forms := map[string]PlanForm{}
	for name, p := range fixtures(t) {
		for key := range p.ServiceContracts {
			forms[name+"/"+key] = formOf(t, p, key)
		}
	}
	keys := make([]string, 0, len(forms))
	for k := range forms {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys, forms
}

// allHoles is every hole of the form, top level and nested in options, depth first in form order.
func allHoles(f PlanForm) []Hole {
	var out []Hole
	var walk func(hs ...Hole)
	walk = func(hs ...Hole) {
		for _, h := range hs {
			out = append(out, h)
			for _, o := range h.Options {
				walk(o.Holes...)
			}
		}
	}
	walk(f.Principals...)
	walk(f.Subjects)
	for _, o := range f.Catalog {
		walk(o.Holes...)
	}
	for _, sf := range f.Scenarios {
		walk(sf.Setup, sf.Env)
		walk(sf.Pre...)
		for _, st := range sf.Steps {
			walk(st.Inputs...)
			walk(st.Expect)
			if st.Effect != nil {
				walk(*st.Effect)
			}
			walk(st.Replies...)
		}
	}
	return out
}

func holeIDs(hs []Hole) []HoleID {
	out := make([]HoleID, 0, len(hs))
	for _, h := range hs {
		out = append(out, h.ID)
	}
	return out
}

func stepOf(t *testing.T, f PlanForm, scn string, seq int) StepForm {
	t.Helper()
	for _, sf := range f.Scenarios {
		if sf.ID != scn {
			continue
		}
		for _, st := range sf.Steps {
			if st.Seq == seq {
				return st
			}
		}
	}
	t.Fatalf("form %s has no step %s/s%d", f.Contract, scn, seq)
	return StepForm{}
}

func scenarioOf(t *testing.T, f PlanForm, scn string) ScenarioForm {
	t.Helper()
	for _, sf := range f.Scenarios {
		if sf.ID == scn {
			return sf
		}
	}
	t.Fatalf("form %s has no scenario %s", f.Contract, scn)
	return ScenarioForm{}
}

func TestForm_OneScenarioFormPerProjectedScenario(t *testing.T) {
	for name, p := range fixtures(t) {
		for key := range p.ServiceContracts {
			s, err := newSubject(newDesign(p), key)
			if err != nil {
				t.Fatal(err)
			}
			f := formOf(t, p, key)
			var want []string
			for _, sn := range s.scenarios {
				want = append(want, sn.ID)
			}
			slices.Sort(want)
			var got []string
			for _, sf := range f.Scenarios {
				got = append(got, sf.ID)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s/%s scenarios = %v, want %v (id order)", name, key, got, want)
			}
			for _, sn := range s.scenarios {
				sf := scenarioOf(t, f, sn.ID)
				if len(sf.Steps) != len(sn.Stimuli) {
					t.Fatalf("%s/%s/%s: %d steps, want one per stimulus (%d)", name, key, sn.ID, len(sf.Steps), len(sn.Stimuli))
				}
				for i, st := range sn.Stimuli {
					if sf.Steps[i].Seq != st.Seq || sf.Steps[i].Op != st.Input.Op {
						t.Fatalf("%s/%s/%s step %d = %d %s, want %d %s", name, key, sn.ID, i, sf.Steps[i].Seq, sf.Steps[i].Op, st.Seq, st.Input.Op)
					}
				}
				if sf.Setup.ID != SetupHole(sn.ID) || sf.Env.ID != EnvHole(sn.ID) {
					t.Fatalf("%s/%s/%s setup/env holes = %s %s", name, key, sn.ID, sf.Setup.ID, sf.Env.ID)
				}
			}
		}
	}
	// todomvc listManager: the five projected use cases' paths, in id order.
	f := formOf(t, loadProjectFile(t, todomvcPath), "listManager")
	if len(f.Scenarios) == 0 || f.Contract != "listManager" {
		t.Fatalf("listManager form = %d scenarios, contract %q", len(f.Scenarios), f.Contract)
	}
}

func TestForm_OneInputHolePerUnfixedParam(t *testing.T) {
	p := loadKit(t, "first_stimulus_minted.json")
	f := formOf(t, p, "listManager")

	// first_stimulus_minted: RenameList(listId) is the first stimulus and nothing earlier mints ListId, so
	// listId is fixed by a Precondition: a pre hole and no input hole.
	st := stepOf(t, f, "rename-list-P1", 1)
	if len(st.Inputs) != 0 {
		t.Fatalf("rename-list s1 inputs = %v, want none (listId is fixed by its Precondition)", holeIDs(st.Inputs))
	}
	sf := scenarioOf(t, f, "rename-list-P1")
	if got, want := holeIDs(sf.Pre), []HoleID{"rename-list-P1/pre/s1/listId"}; !slices.Equal(got, want) {
		t.Fatalf("rename-list pre holes = %v, want %v", got, want)
	}
	pre := sf.Pre[0]
	if pre.Kind != HoleKindPre || !slices.Equal(pre.Accepts, []FillKind{FillChoose}) {
		t.Fatalf("pre hole = %s %v, want pre [choose]", pre.Kind, pre.Accepts)
	}
	// Its option CreateList(ownerId, title): ownerId is itself fixed by a nested Precondition, title is an
	// input of the mint call, and the call runs as a principal of the form.
	var create *Option
	for i := range pre.Options {
		if pre.Options[i].ID == "mint:list-manager.CreateList#/" {
			create = &pre.Options[i]
		}
	}
	if create == nil {
		t.Fatalf("pre options = %v, want mint:list-manager.CreateList#/", optionIDs(pre.Options))
	}
	wantOpt := []HoleID{
		"rename-list-P1/pre/s1/listId/in/title",
		"rename-list-P1/pre/s1/listId/as",
		"rename-list-P1/pre/s1/listId/pre/ownerId",
	}
	if got := holeIDs(create.Holes); !slices.Equal(got, wantOpt) {
		t.Fatalf("CreateList option holes = %v, want %v", got, wantOpt)
	}

	// create-and-rename: step 1 CreateList(ownerId, title) has ownerId fixed; step 2 RenameList(listId)
	// takes the list step 1 created, so its listId is an ordinary input hole.
	s1 := stepOf(t, f, "create-and-rename-P1", 1)
	if got, want := holeIDs(s1.Inputs), []HoleID{"create-and-rename-P1/s1/in/title"}; !slices.Equal(got, want) {
		t.Fatalf("create-and-rename s1 inputs = %v, want %v", got, want)
	}
	s2 := stepOf(t, f, "create-and-rename-P1", 2)
	if got, want := holeIDs(s2.Inputs), []HoleID{"create-and-rename-P1/s2/in/listId"}; !slices.Equal(got, want) {
		t.Fatalf("create-and-rename s2 inputs = %v, want %v", got, want)
	}

	// Every fixture: a step's input holes are exactly its op's parameters minus the ones its own
	// Preconditions fix, in parameter order; a browser step has one act hole instead.
	for name, p := range fixtures(t) {
		for key, sc := range p.ServiceContracts {
			s, err := newSubject(newDesign(p), key)
			if err != nil {
				t.Fatal(err)
			}
			obs := obligationsOf(t, p, key)
			f := formOf(t, p, key)
			for _, sf := range f.Scenarios {
				for _, st := range sf.Steps {
					fixed := map[string]bool{}
					for _, pr := range only[Precondition](obs) {
						if pr.Nested == nil && pr.At == (StepRef{Scenario: sf.ID, Seq: st.Seq}) {
							fixed[pr.Param] = true
						}
					}
					var want []HoleID
					if s.browser {
						want = []HoleID{ActHole(sf.ID, st.Seq)}
					} else if op, ok := contractOp(sc, st.Op); ok {
						for _, prm := range op.Params {
							if !fixed[prm.Name] {
								want = append(want, InputHole(sf.ID, st.Seq, prm.Name))
							}
						}
					}
					if got := holeIDs(st.Inputs); !slices.Equal(got, want) {
						t.Fatalf("%s/%s %s/s%d inputs = %v, want %v", name, key, sf.ID, st.Seq, got, want)
					}
				}
			}
		}
	}
}

// checkEarlierFitting: target rt of hole h, read before step seq, comes from a step or probe result
// earlier than seq, and its schema fits the hole's.
func checkEarlierFitting(t *testing.T, f PlanForm, k string, h Hole, seq int, rt RefTarget) {
	t.Helper()
	from, err := rt.From()
	if err != nil {
		t.Fatalf("%s %s: %v", k, h.ID, err)
	}
	var at int
	switch src := from.(type) {
	case StepResult:
		at = src.Seq
	case ProbeResult:
		at = src.Seq
	case SetupResult, PlanLiteral:
		t.Fatalf("%s %s: target %s from %T, want a step or probe result", k, h.ID, rt.ID, src)
	}
	if at >= seq {
		t.Fatalf("%s %s: target %s is from s%d, not earlier than s%d", k, h.ID, rt.ID, at, seq)
	}
	param, target := f.Schemas[h.Schema], f.Schemas[rt.Schema]
	if len(param) == 0 || len(target) == 0 {
		t.Fatalf("%s %s: schema keys %q / %q are not in the form's table", k, h.ID, h.Schema, rt.Schema)
	}
	if !schemaFits(param, target) {
		t.Fatalf("%s %s: target %s schema %s does not fit %s", k, h.ID, rt.ID, target, param)
	}
}

// Render then parse gives back the source and path: every target of every form (its path re-resolved
// in its source's result schema to the target's own schema), and the grammar's edge cases.
func TestRefTargetID_RoundTrip(t *testing.T) {
	cases := []struct {
		from RefSource
		path []PathSeg
		id   RefTargetID
	}{
		{StepResult{Seq: 3}, []PathSeg{}, "s3.result"},
		{StepResult{Seq: 1}, []PathSeg{Member{"todo"}, Member{"id"}}, "s1.result.todo.id"},
		{StepResult{Seq: 12}, []PathSeg{Member{"todos"}, Index{0}, Member{"id"}}, "s12.result.todos[0].id"},
		{SetupResult{Index: 2}, []PathSeg{Member{"items"}, Index{10}}, "setup2.result.items[10]"},
		{ProbeResult{Seq: 4, N: 2}, []PathSeg{Member{"a"}, Member{"b_c"}, Index{3}, Index{0}}, "probe4.2.result.a.b_c[3][0]"},
		{StepResult{Seq: 1}, []PathSeg{Member{"a.b"}, Member{"x[0]"}, Member{""}}, `s1.result["a.b"]["x[0]"][""]`},
		{PlanLiteral{Component: "list-api", Scenario: "add-P1", Hole: "add-P1/s1/in/title"}, []PathSeg{}, "plan:list-api:add-P1/s1/in/title.result"},
		// HTML characters stay literal; a quote and a backslash are JSON-escaped.
		{StepResult{Seq: 2}, []PathSeg{Member{"a<b&c>"}, Member{`q"\`}}, `s2.result["a<b&c>"]["q\"\\"]`},
		{SetupResult{Index: 1}, []PathSeg{Member{"a.b"}, Index{0}}, `setup1.result["a.b"][0]`},
	}
	setupRef := regexp.MustCompile(setupRefPattern)
	for _, c := range cases {
		if got := refTargetID(c.from, c.path); got != c.id {
			t.Fatalf("render %v %v = %s, want %s", c.from, c.path, got, c.id)
		}
		from, path, err := ParseRefTargetID(c.id)
		if err != nil || !reflect.DeepEqual(from, c.from) || !reflect.DeepEqual(path, c.path) {
			t.Fatalf("parse %s = %v %v %v, want %v %v", c.id, from, path, err, c.from, c.path)
		}
		// The setup-ref pattern and the parser are one grammar.
		_, isSetup := c.from.(SetupResult)
		if setupRef.MatchString(string(c.id)) != isSetup {
			t.Fatalf("setupRefPattern on %s = %v, want %v", c.id, !isSetup, isSetup)
		}
	}
	bad := []RefTargetID{
		"", "x1.result", "s0.result", "s01.result", "s1", "s1.res", "probe1.result", "s1.result.", "s1.result[",
		"s1.result[01]", "s1.result[-1]", `s1.result["ok"]`, "s1.result.a..b", "plan:x.result",
		"s1.result[\"a\\" + "u003cb\"]", // not canonical: a \u-escaped "<" renders as ["a<b"]
		`s1.result["a\/b"]`,             // not canonical: renders as ["a/b"]
		"setup1.result.a b",
	}
	for _, id := range bad {
		if _, _, err := ParseRefTargetID(id); err == nil {
			t.Fatalf("ParseRefTargetID(%q) accepted a malformed or non-canonical id", id)
		}
	}
	for _, id := range []string{"setup1.result.a b", "setup0.result", "setup1.result.", "s1.result", "setup1.result[01]"} {
		if setupRef.MatchString(id) {
			t.Fatalf("setupRefPattern admitted %q", id)
		}
	}
	n := 0
	for name, p := range fixtures(t) {
		for key := range p.ServiceContracts {
			f := formOf(t, p, key)
			for _, sf := range f.Scenarios {
				for _, rt := range sf.Targets {
					n++
					from, path, err := ParseRefTargetID(rt.ID)
					if err != nil {
						t.Fatalf("%s/%s %s: %v", name, key, sf.ID, err)
					}
					if refTargetID(from, path) != rt.ID {
						t.Fatalf("%s/%s %s: %s re-renders as %s", name, key, sf.ID, rt.ID, refTargetID(from, path))
					}
					if got := resolveTarget(t, p, key, sf, from, path); !bytes.Equal(got, f.Schemas[rt.Schema]) {
						t.Fatalf("%s/%s %s: %s resolves to %s, want its schema %s", name, key, sf.ID, rt.ID, got, f.Schemas[rt.Schema])
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no ref target in any form: vacuous")
	}
}

// resolveTarget is the schema at path in the result of source from, rebuilt from the contracts.
func resolveTarget(t *testing.T, p methodcheck.Project, key string, sf ScenarioForm, from RefSource, path []PathSeg) json.RawMessage {
	t.Helper()
	var sc methodcheck.ServiceContract
	var op methodcheck.ContractOperation
	switch src := from.(type) {
	case StepResult:
		st := sf.Steps[slices.IndexFunc(sf.Steps, func(s StepForm) bool { return s.Seq == src.Seq })]
		sc = p.ServiceContracts[key]
		op, _ = contractOp(sc, st.Op)
	case ProbeResult:
		st := sf.Steps[slices.IndexFunc(sf.Steps, func(s StepForm) bool { return s.Seq == src.Seq })]
		pv := st.Effect.Options[src.N-1].Discharge.(ProbeVia)
		sc, op, _ = declaredContractOp(newDesign(p), pv.Component, pv.Op)
	case SetupResult, PlanLiteral:
		t.Fatalf("unexpected source %T", src)
	}
	v, err := inlineDecoded(sc.Defs, op.Result)
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range subSchemas(v) {
		if reflect.DeepEqual(sub.path, path) {
			raw, _ := json.Marshal(sub.schema)
			return raw
		}
	}
	t.Fatalf("path %v not in the result schema", path)
	return nil
}

func TestForm_RefTargetsOnlyEarlier(t *testing.T) {
	f := formOf(t, loadProjectFile(t, todomvcPath), "listManager")
	// work-the-list-P1: AddTodo, RewordTodo, DiscardTodo(owner, todoId), MarkTodo, …
	st := stepOf(t, f, "work-the-list-P1", 3)
	var todoID *Hole
	for i := range st.Inputs {
		if st.Inputs[i].ID == InputHole("work-the-list-P1", 3, "todoId") {
			todoID = &st.Inputs[i]
		}
	}
	if todoID == nil {
		t.Fatalf("s3 inputs = %v, want a todoId hole", holeIDs(st.Inputs))
	}
	ids := todoID.RefTargets
	for _, want := range []RefTargetID{"s1.result.todo.id", "s2.result.todo.id"} {
		if !slices.Contains(ids, want) {
			t.Fatalf("s3 todoId targets = %v, want %s among them", ids, want)
		}
	}
	// Every target of every input hole of every form is in its scenario's target table, comes from an
	// earlier step or an earlier step's probe (never the step itself or a later one), and its schema fits
	// the hole's. Every table entry is referenced.
	keys, forms := everyForm(t)
	for _, k := range keys {
		for _, sf := range forms[k].Scenarios {
			table := map[RefTargetID]RefTarget{}
			for _, rt := range sf.Targets {
				table[rt.ID] = rt
			}
			used := map[RefTargetID]bool{}
			for _, st := range sf.Steps {
				for _, h := range st.Inputs {
					for _, id := range h.RefTargets {
						rt, ok := table[id]
						if !ok {
							t.Fatalf("%s %s: target %s is not in the scenario's table", k, h.ID, id)
						}
						used[id] = true
						checkEarlierFitting(t, forms[k], k, h, st.Seq, rt)
					}
				}
				if st.Effect != nil { // a probe reads after its step: it may take the step's own result
					for _, o := range st.Effect.Options {
						for _, h := range o.Holes {
							for _, id := range h.RefTargets {
								used[id] = true
								checkEarlierFitting(t, forms[k], k, h, st.Seq+1, table[id])
							}
						}
					}
				}
			}
			if len(used) != len(sf.Targets) {
				t.Fatalf("%s %s: %d targets in the table, %d referenced", k, sf.ID, len(sf.Targets), len(used))
			}
		}
	}
	for _, id := range ids {
		if strings.HasPrefix(string(id), "s3.") || strings.HasPrefix(string(id), "s4.") || strings.HasPrefix(string(id), "probe3.") {
			t.Fatalf("s3 todoId target %s is not earlier", id)
		}
	}
}

func TestForm_EffectHoleIffObserveEffect(t *testing.T) {
	n := 0
	for name, p := range fixtures(t) {
		for key := range p.ServiceContracts {
			want := map[StepRef]bool{}
			for _, oe := range only[ObserveEffect](obligationsOf(t, p, key)) {
				want[oe.At] = true
			}
			f := formOf(t, p, key)
			for _, sf := range f.Scenarios {
				for _, st := range sf.Steps {
					at := StepRef{Scenario: sf.ID, Seq: st.Seq}
					if (st.Effect != nil) != want[at] {
						t.Fatalf("%s/%s %v: effect hole present=%v, ObserveEffect=%v", name, key, at, st.Effect != nil, want[at])
					}
					if st.Effect == nil {
						continue
					}
					n++
					e := *st.Effect
					if e.ID != EffectHole(sf.ID, st.Seq) || e.Kind != HoleKindEffect || !slices.Equal(e.Accepts, []FillKind{FillChoose}) {
						t.Fatalf("%s/%s effect hole = %s %s %v", name, key, e.ID, e.Kind, e.Accepts)
					}
					var wantOpts []OptionID
					for _, d := range Discharges(p, key, ObserveEffect{At: at}, DefaultCapabilities(p)) {
						pv := d.(ProbeVia)
						wantOpts = append(wantOpts, OptionID("probe:"+pv.Component+"."+pv.Op))
					}
					if got := optionIDs(e.Options); !slices.Equal(got, wantOpts) {
						t.Fatalf("%s/%s effect options = %v, want %v", name, key, got, wantOpts)
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no effect hole in any fixture: the test is vacuous")
	}
}

// holeGrammar is SPEC §5.6's HoleID grammar. An option's own holes extend the hole that offers it:
// /in/<param>, /expect and /as for the call the option makes, /pre/<param> for a nested mint. A setup
// catalog option's holes extend the scenario-free parent "setup".
var holeGrammar = regexp.MustCompile(`^(?:principal/[^/]+|subjects|setup/(?:in/[^/]+|expect|as)|[^/]+/(?:` +
	`s[1-9][0-9]*/(?:in/[^/]+|expect|act|reply/[^/]+|effect(?:/in/[^/]+|/expect|/as)?)` +
	`|pre/s[1-9][0-9]*/[^/]+(?:/pre/[^/]+)*(?:/in/[^/]+|/as)?` +
	`|setup(?:/in/[^/]+|/expect|/as)?` +
	`|env))$`)

func TestForm_HoleIDGrammar(t *testing.T) {
	keys, forms := everyForm(t)
	n := 0
	for _, k := range keys {
		top := map[HoleID]bool{}
		for _, h := range allHoles(forms[k]) {
			n++
			if !holeGrammar.MatchString(string(h.ID)) {
				t.Fatalf("%s: hole id %q does not match the grammar", k, h.ID)
			}
		}
		// Top-level hole ids are unique within a form.
		f := forms[k]
		var tops []Hole
		tops = append(append(tops, f.Principals...), f.Subjects)
		for _, sf := range f.Scenarios {
			tops = append(append(tops, sf.Setup, sf.Env), sf.Pre...)
			for _, st := range sf.Steps {
				tops = append(append(tops, st.Inputs...), st.Expect)
				if st.Effect != nil {
					tops = append(tops, *st.Effect)
				}
				tops = append(tops, st.Replies...)
			}
		}
		for _, h := range tops {
			if top[h.ID] {
				t.Fatalf("%s: duplicate hole id %s", k, h.ID)
			}
			top[h.ID] = true
		}
	}
	// The constructors render the grammar.
	for _, c := range []struct{ got, want HoleID }{
		{InputHole("a-P1", 2, "x"), "a-P1/s2/in/x"},
		{ExpectHole("a-P1", 2), "a-P1/s2/expect"},
		{EffectHole("a-P1", 2), "a-P1/s2/effect"},
		{ReplyHole("a-P1", 2, "n7"), "a-P1/s2/reply/n7"},
		{ActHole("a-P1", 2), "a-P1/s2/act"},
		{PreHole("a-P1", 2, "listId"), "a-P1/pre/s2/listId"},
		{PreHole("a-P1", 2, "listId", "ownerId", "orgId"), "a-P1/pre/s2/listId/pre/ownerId/pre/orgId"},
		{SetupHole("a-P1"), "a-P1/setup"},
		{EnvHole("a-P1"), "a-P1/env"},
		{PrincipalHole("member"), "principal/member"},
		{SubjectsHole, "subjects"},
	} {
		if c.got != c.want {
			t.Fatalf("constructor rendered %q, want %q", c.got, c.want)
		}
	}
	if n == 0 {
		t.Fatal("no holes: vacuous")
	}
}

func TestForm_DeterministicDigest(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	a, b := formOf(t, p, "listManager"), formOf(t, p, "listManager")
	if a.Digest == "" || a.Digest != b.Digest {
		t.Fatalf("two builds: %q vs %q", a.Digest, b.Digest)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if !bytes.Equal(ja, jb) {
		t.Fatal("two builds of the form differ")
	}
	if a.Digest != digestOf(a) {
		t.Fatalf("Digest %q is not digestOf(form) %q", a.Digest, digestOf(a))
	}

	// A contract edit: an op gains a parameter. The structure changes, so does the digest.
	edited := loadProjectFile(t, todomvcPath)
	sc := edited.ServiceContracts["listManager"]
	ops := slices.Clone(sc.Interface.Operations)
	i := slices.IndexFunc(ops, func(o methodcheck.ContractOperation) bool { return o.Name == "DiscardTodo" })
	ops[i].Params = append(slices.Clone(ops[i].Params), methodcheck.ContractParam{Name: "reason", Schema: json.RawMessage(`{"type":"string"}`)})
	sc.Interface.Operations = ops
	edited.ServiceContracts["listManager"] = sc
	if c := formOf(t, edited, "listManager"); c.Digest == a.Digest {
		t.Fatal("a contract edit (DiscardTodo gains a param) left the digest unchanged")
	}

	// An SRS edit and a glossary edit change the form's context, never its digest.
	prose := loadProjectFile(t, todomvcPath)
	if prose.PhaseArtifacts == nil {
		prose.PhaseArtifacts = &methodcheck.PhaseArtifacts{}
	}
	prose.PhaseArtifacts.SRS = map[string]json.RawMessage{"listManager": json.RawMessage(`{"component":"listManager","content":"# edited"}`)}
	glossaryEdited := false
	for k, s := range prose.Slots {
		if g, ok := prose.GlossaryModel(); ok && bytes.Equal(s.Model, g) {
			s.Model = json.RawMessage(`{"items":[{"term":"Todo","definition":"edited","category":"x"}]}`)
			prose.Slots[k] = s
			glossaryEdited = true
		}
	}
	if !glossaryEdited {
		t.Fatal("todomvc has no committed glossary to edit: vacuous")
	}
	c := formOf(t, prose, "listManager")
	if bytes.Equal(c.Context.SRS, a.Context.SRS) || bytes.Equal(c.Context.Glossary, a.Context.Glossary) {
		t.Fatal("the SRS and glossary edits did not reach the form's context: vacuous")
	}
	if c.Digest != a.Digest {
		t.Fatal("an SRS or glossary edit changed the digest")
	}

	// A Teach edit changes the teaching, never the digest.
	taught := formOf(t, p, "listManager")
	if len(taught.Teach) != len(teachFill) {
		t.Fatalf("form teach table has %d lines, want one per FillKind (%d)", len(taught.Teach), len(teachFill))
	}
	taught.Teach[FillReturns] = "edited"
	delete(taught.Teach, FillChoose)
	if digestOf(taught) != a.Digest {
		t.Fatal("a Teach edit changed the digest")
	}
	// A rendered-path edit is not structure either.
	taught.Scenarios[0].Path = nil
	if digestOf(taught) != a.Digest {
		t.Fatal("a Path edit changed the digest")
	}
}

func TestFormSchema_ClosedEverywhere(t *testing.T) {
	keys, forms := everyForm(t)
	objects := 0
	for _, k := range keys {
		raw := FormSchema(forms[k])
		var root any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatalf("%s: FormSchema is not JSON: %v", k, err)
		}
		walkSchema(root, "#", func(at string, n map[string]any) {
			if !isObjectNode(n) {
				return
			}
			objects++
			if ap, ok := n["additionalProperties"]; !ok || ap != false {
				t.Fatalf("%s: object node %s has additionalProperties %v, want false", k, at, ap)
			}
		})
	}
	if objects == 0 {
		t.Fatal("no object node: vacuous")
	}
	// The schema pins the form: its contract, its digest and every top-level hole, all required.
	f := forms["todomvc/listManager"]
	var s struct {
		Required   []string `json:"required"`
		Properties struct {
			Contract   map[string]any `json:"contract"`
			FormDigest map[string]any `json:"formDigest"`
			Holes      struct {
				Required []string `json:"required"`
			} `json:"holes"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(FormSchema(f), &s); err != nil {
		t.Fatal(err)
	}
	if s.Properties.Contract["const"] != "listManager" || s.Properties.FormDigest["const"] != f.Digest {
		t.Fatalf("schema pins contract %v digest %v", s.Properties.Contract, s.Properties.FormDigest)
	}
	if !slices.Contains(s.Properties.Holes.Required, string(ExpectHole("work-the-list-P1", 3))) {
		t.Fatalf("schema holes.required = %v, want work-the-list-P1/s3/expect among them", s.Properties.Holes.Required)
	}
}

// The schema's UI dialect tables cover exactly the dialect's kinds.
// schemaFits is conservative: a parameter constraint fits only a target with the same keyword, equal or
// tighter.
func TestSchemaFits_Constraints(t *testing.T) {
	cases := []struct {
		name          string
		param, target string
		fits          bool
	}{
		{"identical", `{"type":"string","minLength":2,"pattern":"^a"}`, `{"type":"string","pattern":"^a","minLength":2}`, true},
		{"minLength tighter", `{"type":"string","minLength":1}`, `{"type":"string","minLength":3}`, true},
		{"minLength looser", `{"type":"string","minLength":3}`, `{"type":"string","minLength":1}`, false},
		{"minLength absent", `{"type":"string","minLength":1}`, `{"type":"string"}`, false},
		{"pattern equal", `{"type":"string","pattern":"^[a-z]+$"}`, `{"type":"string","pattern":"^[a-z]+$","maxLength":4}`, true},
		{"pattern differs", `{"type":"string","pattern":"^[a-z]+$"}`, `{"type":"string","pattern":"^[a-z]*$"}`, false},
		{"minimum tighter", `{"type":"number","minimum":0}`, `{"type":"integer","minimum":5}`, true},
		{"minimum looser", `{"type":"integer","minimum":5}`, `{"type":"integer","minimum":0}`, false},
		{"maximum tighter", `{"type":"integer","maximum":10}`, `{"type":"integer","maximum":3}`, true},
		{"multipleOf multiple", `{"type":"integer","multipleOf":2}`, `{"type":"integer","multipleOf":6}`, true},
		{"multipleOf not", `{"type":"integer","multipleOf":4}`, `{"type":"integer","multipleOf":6}`, false},
		{"format equal", `{"type":"string","format":"uuid"}`, `{"type":"string","format":"uuid"}`, true},
		{"format absent", `{"type":"string","format":"uuid"}`, `{"type":"string"}`, false},
		{"format differs", `{"type":"string","format":"uuid"}`, `{"type":"string","format":"email"}`, false},
		{"const equal", `{"type":"string","const":"x"}`, `{"type":"string","const":"x","minLength":1}`, true},
		{"const differs", `{"type":"string","const":"x"}`, `{"type":"string","const":"y"}`, false},
		{"const into enum", `{"type":"string","enum":["x","y"]}`, `{"type":"string","const":"x"}`, true},
		{"unconstrained param", `{"type":"string"}`, `{"type":"string","pattern":"^a","format":"uuid"}`, true},
		{"object differs", `{"type":"object","properties":{"a":{"type":"string"}}}`, `{"type":"object"}`, false},
	}
	for _, c := range cases {
		if got := schemaFits(json.RawMessage(c.param), json.RawMessage(c.target)); got != c.fits {
			t.Errorf("%s: schemaFits(%s, %s) = %v, want %v", c.name, c.param, c.target, got, c.fits)
		}
	}
}

// One rule for "as": a SetupCall's as and the Choose on a probe's or mint's as hole both admit the
// catalog principals by enum or an extra-subject key by pattern.
func TestFormSchema_AsRule(t *testing.T) {
	raw := string(FormSchema(formOf(t, loadProjectFile(t, todomvcPath), "listManager")))
	for _, want := range []string{
		`"enum":["team-agent","team-member"]`, `"pattern":"^` + subjectKeyFrag + `$"`, // SetupCall.as
		`"enum":["principal:team-agent","principal:team-member"]`, `"pattern":"^subject:` + subjectKeyFrag + `$"`, // Choose
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("listManager FormSchema lacks %s", want)
		}
	}
}

func TestFormSchema_UIDialectComplete(t *testing.T) {
	var actions, observables []string
	for k := range uiActionModels {
		actions = append(actions, string(k))
	}
	for k := range uiObservableModels {
		observables = append(observables, string(k))
	}
	slices.Sort(actions)
	slices.Sort(observables)
	if !slices.Equal(actions, methodcheck.UIActionKinds()) || !slices.Equal(observables, methodcheck.UIObservableKinds()) {
		t.Fatalf("schema UI kinds %v / %v, dialect %v / %v", actions, observables, methodcheck.UIActionKinds(), methodcheck.UIObservableKinds())
	}
}

func isObjectNode(n map[string]any) bool {
	if _, ok := n["properties"]; ok {
		return true
	}
	switch ty := n["type"].(type) {
	case string:
		return ty == "object"
	case []any:
		return slices.Contains(ty, any("object"))
	}
	return false
}

// walkSchema visits every schema node of a JSON Schema document: the root and every sub-schema under a
// schema keyword (a single schema, a list of them, or a map of name to schema).
func walkSchema(n any, at string, visit func(at string, n map[string]any)) {
	v, ok := n.(map[string]any)
	if !ok {
		return
	}
	visit(at, v)
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		switch {
		case schemaKeywords[k], schemaListKeywords[k]:
			if list, isList := v[k].([]any); isList {
				for i, x := range list {
					walkSchema(x, fmt.Sprintf("%s/%s/%d", at, k, i), visit)
				}
			} else {
				walkSchema(v[k], at+"/"+k, visit)
			}
		case schemaMapKeywords[k]:
			named, _ := v[k].(map[string]any)
			for name, x := range named {
				walkSchema(x, at+"/"+k+"/"+name, visit)
			}
		}
	}
}

func TestForm_Golden(t *testing.T) {
	f := formOf(t, loadProjectFile(t, todomvcPath), "listManager")
	got, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := filepath.Join("testdata", "form_todomvc_listmanager.golden.json")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("todomvc listManager form differs from %s (run with -update after review)", golden)
	}
	// todomvc types its ids as inline strings: listManager owes no Precondition, so no pre hole.
	for _, sf := range f.Scenarios {
		if len(sf.Pre) != 0 {
			t.Fatalf("%s: pre holes %v, want none on todomvc", sf.ID, holeIDs(sf.Pre))
		}
	}
}

// envOptions is the env hole's option ids of every scenario of the form (each scenario references the
// same), each defined in the form's catalog.
func envOptions(t *testing.T, f PlanForm) []OptionID {
	t.Helper()
	if len(f.Scenarios) == 0 {
		t.Fatalf("form %s has no scenario", f.Contract)
	}
	got := f.Scenarios[0].Env.Catalog
	for _, sf := range f.Scenarios[1:] {
		if !slices.Equal(sf.Env.Catalog, got) {
			t.Fatalf("scenario %s env options differ", sf.ID)
		}
	}
	for _, id := range got {
		if !slices.Contains(optionIDs(f.Catalog), id) {
			t.Fatalf("env option %s is not in the form's catalog", id)
		}
	}
	return got
}

func TestForm_FailNextOnlyWithFaultSeam(t *testing.T) {
	// failnext_branch: list-manager draws calls into title-engine (Validate) and list-access (StoreList,
	// UpdateList, FetchList); every op of both declares Error.
	p := loadKit(t, "failnext_branch.json")
	all := HarnessCapabilities{FaultSeam: map[string]bool{"list-access": true, "title-engine": true, "list-manager": true, "list-api": true}}
	f, err := formWith(newDesign(p), "listManager", all)
	if err != nil {
		t.Fatal(err)
	}
	// Never on an Engine (title-engine has a seam in the table and is still not offered), never on the
	// subject itself (list-manager has a seam too).
	want := []OptionID{"failNext:list-access.StoreList", "failNext:list-access.UpdateList", "failNext:list-access.FetchList"}
	if got := envOptions(t, f); !slices.Equal(got, want) {
		t.Fatalf("env options = %v, want %v", got, want)
	}
	// Only where the table has a fault seam.
	none := HarnessCapabilities{FaultSeam: map[string]bool{"title-engine": true, "list-manager": true}}
	f, err = formWith(newDesign(p), "listManager", none)
	if err != nil {
		t.Fatal(err)
	}
	if got := envOptions(t, f); len(got) != 0 {
		t.Fatalf("env options without a list-access seam = %v, want none", got)
	}
	// The default table gives list-access a seam and the engine none.
	if got := envOptions(t, formOf(t, p, "listManager")); !slices.Equal(got, append(slices.Clone(want), "advanceClock")) {
		t.Fatalf("default env options = %v", got)
	}
	// A drawn self-call (list-manager → list-manager CreateList, an op with Error) with a seam on the
	// subject still offers no FailNext on the subject.
	selfCall := withDrawnCall(t, "failnext_branch.json", map[string]any{"from": "list-manager", "to": "list-manager", "mode": "sync", "label": "CreateList(title)"})
	f, err = formWith(newDesign(selfCall), "listManager", all)
	if err != nil {
		t.Fatal(err)
	}
	if got := envOptions(t, f); !slices.Equal(got, want) {
		t.Fatalf("env options with a drawn self-call = %v, want %v", got, want)
	}
	// The subject is never a FailNext target, in any fixture, whatever the table says.
	for name, p := range fixtures(t) {
		for key := range p.ServiceContracts {
			self := subjectComponentID(newDesign(p), key)
			seams := map[string]bool{self: true}
			for k, v := range DefaultCapabilities(p).FaultSeam {
				seams[k] = v
			}
			f, err := formWith(newDesign(p), key, HarnessCapabilities{FaultSeam: seams})
			if err != nil {
				t.Fatal(err)
			}
			for _, sf := range f.Scenarios {
				for _, id := range sf.Env.Catalog {
					if strings.HasPrefix(string(id), "failNext:"+self+".") {
						t.Fatalf("%s/%s offers FailNext on the subject: %s", name, key, id)
					}
				}
			}
		}
	}
}

// withDrawnCall is kit name with call appended to the first step of its first dynamic view.
func withDrawnCall(t *testing.T, name string, call map[string]any) methodcheck.Project {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	added := false
	for _, s := range doc["slots"].(map[string]any) {
		model, _ := s.(map[string]any)["model"].(map[string]any)
		views, _ := model["dynamicViews"].([]any)
		if len(views) == 0 {
			continue
		}
		step := views[0].(map[string]any)["steps"].([]any)[0].(map[string]any)
		step["calls"] = append(step["calls"].([]any), call)
		added = true
	}
	if !added {
		t.Fatalf("%s has no dynamic view", name)
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := methodcheck.DecodeProject(out)
	if err != nil || !ok {
		t.Fatalf("decode edited %s: ok=%v err=%v", name, ok, err)
	}
	return p
}

// scenarioOptionLists is every non-empty option list a scenario's holes embed (recursively), as JSON.
func scenarioOptionLists(t *testing.T, sf ScenarioForm) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	var walk func(hs ...Hole)
	walk = func(hs ...Hole) {
		for _, h := range hs {
			if len(h.Options) == 0 {
				continue
			}
			raw, err := json.Marshal(h.Options)
			if err != nil {
				t.Fatal(err)
			}
			out[string(raw)] = true
			for _, o := range h.Options {
				walk(o.Holes...)
			}
		}
	}
	walk(ScenarioHoles(sf)...)
	return out
}

// No option list is repeated verbatim across scenarios: a list two scenarios embed byte for byte (the
// principals a call runs as, the environment steps) is scenario-independent and belongs in the form's
// catalog, defined once. The setup and env holes reference the catalog and embed nothing. Every catalog
// reference resolves. (A step's probe or mint options carry hole ids and ref targets of their own
// scenario, so they are that scenario's alone.)
func TestForm_NoOptionListRepeatedAcrossScenarios(t *testing.T) {
	keys, forms := everyForm(t)
	catalogRefs := 0
	for _, k := range keys {
		f := forms[k]
		defined := map[OptionID]bool{}
		for _, o := range f.Catalog {
			if defined[o.ID] {
				t.Fatalf("%s: catalog defines %s twice", k, o.ID)
			}
			defined[o.ID] = true
		}
		for _, h := range allHoles(f) {
			for _, id := range h.Catalog {
				catalogRefs++
				if !defined[id] {
					t.Fatalf("%s: hole %s references %s, which the catalog does not define", k, h.ID, id)
				}
			}
		}
		if len(f.Scenarios) < 2 {
			continue
		}
		counts := map[string]int{}
		for _, sf := range f.Scenarios {
			if len(sf.Setup.Options) > 0 || len(sf.Env.Options) > 0 {
				t.Fatalf("%s %s: the setup and env holes embed options; they reference the catalog", k, sf.ID)
			}
			for l := range scenarioOptionLists(t, sf) {
				counts[l]++
			}
		}
		for l, n := range counts {
			if n > 1 {
				t.Fatalf("%s: an option list is repeated verbatim in %d scenarios: %.300s", k, n, l)
			}
		}
	}
	if catalogRefs == 0 {
		t.Fatal("no hole references the catalog: vacuous")
	}
}

// Every schema of the form is in its table once per identity: two keys share a body only as two
// identities (two $defs, or a $def and an inline schema: RUN-047, an inline owner string is not the TodoId
// it looks like), so no two inline keys share one; every key a hole or ref target names resolves, every
// table entry is used, and no schema body appears inline anywhere else in the form. (Context is excluded:
// it is the contract's prose as written, not the form's schemas.)
func TestForm_SchemasInternedOnce(t *testing.T) {
	keys, forms := everyForm(t)
	for _, k := range keys {
		f := forms[k]
		inline := map[string]SchemaKey{}
		for key, body := range f.Schemas {
			if !strings.HasPrefix(string(key), "sha256:") {
				continue
			}
			if other, dup := inline[string(body)]; dup {
				t.Fatalf("%s: inline keys %s and %s share one body", k, key, other)
			}
			inline[string(body)] = key
		}
		used := map[SchemaKey]bool{}
		note := func(at string, key SchemaKey) {
			if key == "" {
				return
			}
			if _, ok := f.Schemas[key]; !ok {
				t.Fatalf("%s %s: schema key %q is not in the table", k, at, key)
			}
			used[key] = true
		}
		for _, h := range allHoles(f) {
			note(string(h.ID), h.Schema)
		}
		for _, sf := range f.Scenarios {
			for _, rt := range sf.Targets {
				note(sf.ID+" "+string(rt.ID), rt.Schema)
			}
		}
		if len(used) != len(f.Schemas) {
			t.Fatalf("%s: %d table schemas, %d used", k, len(f.Schemas), len(used))
		}
		withoutContext := f
		withoutContext.Context = FormContext{}
		withoutContext.Schemas = nil
		raw, err := json.Marshal(withoutContext)
		if err != nil {
			t.Fatal(err)
		}
		for key, body := range f.Schemas {
			if bytes.Contains(raw, body) {
				t.Fatalf("%s: schema %s appears inline outside the table: %s", k, key, body)
			}
		}
	}
	// A pure $ref is keyed by its $def name; anything else by a sha256 prefix.
	f := forms["todomvc/listManager"]
	if _, ok := f.Schemas["ChangeOutcome"]; !ok {
		t.Fatalf("todomvc listManager table has no ChangeOutcome key: %v", slices.Sorted(maps.Keys(f.Schemas)))
	}
	for key := range f.Schemas {
		if strings.HasPrefix(string(key), "sha256:") && len(key) != len("sha256:")+12 {
			t.Fatalf("hash key %s is not a 12-digit prefix", key)
		}
	}
}

func TestForm_AdvanceClockOnlyWithClock(t *testing.T) {
	p := loadKit(t, "failnext_branch.json")
	for _, clock := range []bool{true, false} {
		f, err := formWith(newDesign(p), "listManager", HarnessCapabilities{Clock: clock})
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(envOptions(t, f), "advanceClock"); got != clock {
			t.Fatalf("Clock=%v: advanceClock offered=%v", clock, got)
		}
	}
}

// A form never carries two holes with one id: the witness map would collapse them silently.
func TestForm_RefusesDuplicateHoleIDs(t *testing.T) {
	reply := newHole(ReplyHole("s-P1", 1, "told"), HoleKindReply, nil)
	f := PlanForm{Contract: "c", Scenarios: []ScenarioForm{{ID: "s-P1", Setup: newHole("setup", HoleKindSetup, nil), Env: newHole("env", HoleKindEnv, nil), Steps: []StepForm{{Seq: 1, Replies: []Hole{reply, reply}}}}}}
	err := f.checkUniqueHoleIDs()
	if err == nil || !strings.Contains(err.Error(), string(reply.ID)) {
		t.Fatalf("want a duplicate-hole-id error naming %s, got %v", reply.ID, err)
	}
	f.Scenarios[0].Steps[0].Replies = []Hole{reply}
	if err := f.checkUniqueHoleIDs(); err != nil {
		t.Fatalf("unique ids refused: %v", err)
	}
}

// Every scenario of a browser surface's form carries the generated "open the entry screen" precondition
// (SPEC §8): the surface's own entry route (HarnessCapabilities.BrowserEntry). No other contract's
// scenario has one. Each step names the principal it runs as: PrincipalKey, when the form has a RunAs
// hole for it.
func TestForm_BrowserEntryAndStepPrincipal(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	entries := DefaultCapabilities(p).BrowserEntry
	browsers := 0
	for _, key := range sortedKeys(p.ServiceContracts) {
		f := formOf(t, p, key)
		actors := map[string]bool{}
		for _, h := range f.Principals {
			a, _ := principalActor(h.ID)
			actors[a] = true
		}
		for _, sf := range f.Scenarios {
			if sf.Entry != entries[key] {
				t.Errorf("%s %s: entry %q, want %q", key, sf.ID, sf.Entry, entries[key])
			}
			for _, st := range sf.Steps {
				if st.Principal != "" && !actors[st.Principal] {
					t.Errorf("%s %s step %d runs as %q, which has no RunAs hole", key, sf.ID, st.Seq, st.Principal)
				}
				if len(actors) > 0 && st.Principal == "" {
					t.Errorf("%s %s step %d runs as no principal on a component that authorizes", key, sf.ID, st.Seq)
				}
			}
		}
		if entries[key] != "" && len(f.Scenarios) > 0 {
			browsers++
		}
	}
	if browsers == 0 {
		t.Fatal("todomvc has no browser surface with a scenario; the test proves nothing")
	}
}

// The setup catalog offers only calls a test of the surface can make: never a browser surface's UI op (it
// has no route), and, for a machine client, nothing through another client. A browser surface still sets
// up through its machine siblings, and a machine client through its own tools.
func TestForm_SetupOnlyWhatTheHarnessCanCall(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	sys, _, err := p.System()
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"todoWebApp": "todo-api", "todoMcpApp": "todo-api", "todoMcpServer": "todo-mcp-server", "todoApi": "todo-api"} {
		f := formOf(t, p, key)
		self, _ := findComponent(sys, key)
		offered := false
		for _, o := range f.Catalog {
			rest, isSetup := strings.CutPrefix(string(o.ID), "setup:")
			if !isSetup {
				continue
			}
			component, _, _ := strings.Cut(rest, ".")
			c, found := findComponent(sys, component)
			if !found {
				t.Fatalf("%s: setup option %s names no component", key, o.ID)
			}
			if isBrowserSurface(c) {
				t.Errorf("%s offers setup %s on a browser surface's UI op", key, o.ID)
			}
			if isMachineSurface(self) && c.Kind == "client" && !sameComponent(c, self) {
				t.Errorf("machine client %s offers setup %s through another client", key, o.ID)
			}
			offered = offered || component == want
		}
		if !offered {
			t.Errorf("%s offers no setup through %s", key, want)
		}
	}
}

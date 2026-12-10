package migrate

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// ---- a small hand-built form: the listManager plan of a todo app ----

func strHole(id testplan.HoleID, targets ...testplan.RefTargetID) testplan.Hole {
	return testplan.Hole{ID: id, Kind: testplan.HoleKindInput, Accepts: []testplan.FillKind{testplan.FillLiteral, testplan.FillRef}, Schema: "Str", RefTargets: targets}
}

func asHole(id testplan.HoleID) testplan.Hole {
	return testplan.Hole{ID: id, Kind: testplan.HoleKindPrincipal, Accepts: []testplan.FillKind{testplan.FillChoose}, Catalog: []testplan.OptionID{"principal:team-member"}}
}

func expectHole(id testplan.HoleID, schema testplan.SchemaKey, accepts ...testplan.FillKind) testplan.Hole {
	return testplan.Hole{ID: id, Kind: testplan.HoleKindExpect, Accepts: accepts, Schema: schema}
}

// testForm has two scenarios. add-P1: one AddTodo step (owner, wording, an optional note) whose effect a
// list-manager.OpenList probe observes. edit-P1: one RewordTodo step whose todoId a Precondition fixes,
// minted by list-manager.AddTodo. The setup catalog is list-manager.AddTodo; the env catalog is a
// FailNext of todo-list-access.RecordTodo and AdvanceClock.
func testForm() testplan.PlanForm {
	return testplan.PlanForm{
		Contract: "listManager",
		Digest:   "d1",
		Schemas: map[testplan.SchemaKey]json.RawMessage{
			"Str":           json.RawMessage(`{"type":"string","minLength":1}`),
			"ChangeOutcome": json.RawMessage(`{"type":"object","properties":{"outcome":{"type":"string"},"todo":{"type":"object","properties":{"id":{"type":"string"}}}},"required":["outcome"]}`),
			"ListView":      json.RawMessage(`{"type":"object","properties":{"owner":{"type":"string"}}}`),
			"Principal":     json.RawMessage(`{"type":"object","properties":{"subject":{"type":"string","minLength":1},"roles":{"type":"array","items":{"type":"string"}}},"required":["subject","roles"]}`),
		},
		Principals: []testplan.Hole{{ID: "principal/team-member", Kind: testplan.HoleKindPrincipal, Accepts: []testplan.FillKind{testplan.FillPrincipal}, Schema: "Principal"}},
		Subjects:   testplan.Hole{ID: testplan.SubjectsHole, Kind: testplan.HoleKindSubjects, Accepts: []testplan.FillKind{testplan.FillSubjects}},
		Catalog: []testplan.Option{
			{ID: "principal:team-member"},
			{ID: "setup:list-manager.AddTodo", Holes: []testplan.Hole{
				strHole("setup/in/owner"), strHole("setup/in/wording"),
				expectHole("setup/expect", "ChangeOutcome", testplan.FillSucceeds, testplan.FillReturns),
				asHole("setup/as"),
			}},
			{ID: "failNext:todo-list-access.RecordTodo"},
			{ID: "advanceClock"},
		},
		Scenarios: []testplan.ScenarioForm{
			{
				ID:    "add-P1",
				Setup: testplan.Hole{ID: "add-P1/setup", Kind: testplan.HoleKindSetup, Accepts: []testplan.FillKind{testplan.FillSetup}, Catalog: []testplan.OptionID{"setup:list-manager.AddTodo"}},
				Env:   testplan.Hole{ID: "add-P1/env", Kind: testplan.HoleKindEnv, Accepts: []testplan.FillKind{testplan.FillEnv}, Catalog: []testplan.OptionID{"failNext:todo-list-access.RecordTodo", "advanceClock"}},
				Pre:   []testplan.Hole{},
				Steps: []testplan.StepForm{{
					Seq: 1, Op: "AddTodo", Principal: "team-member",
					Inputs: []testplan.Hole{
						strHole("add-P1/s1/in/owner"), strHole("add-P1/s1/in/wording"),
						{ID: "add-P1/s1/in/note", Kind: testplan.HoleKindInput, Accepts: []testplan.FillKind{testplan.FillLiteral, testplan.FillRef, testplan.FillOmit}, Schema: "Str"},
					},
					Expect: expectHole("add-P1/s1/expect", "ChangeOutcome", testplan.FillReturns, testplan.FillFails),
					Effect: &testplan.Hole{ID: "add-P1/s1/effect", Kind: testplan.HoleKindEffect, Accepts: []testplan.FillKind{testplan.FillChoose}, Options: []testplan.Option{{
						ID: "probe:list-manager.OpenList",
						Holes: []testplan.Hole{
							strHole("add-P1/s1/effect/in/owner", "s1.result.todo.id", "s1.result.tags[0]"),
							expectHole("add-P1/s1/effect/expect", "ListView", testplan.FillReturns, testplan.FillFails),
							asHole("add-P1/s1/effect/as"),
						},
					}}},
					Replies: []testplan.Hole{},
				}},
				Targets: []testplan.RefTarget{{ID: "s1.result.todo.id", Schema: "Str"}},
			},
			{
				ID:    "edit-P1",
				Setup: testplan.Hole{ID: "edit-P1/setup", Kind: testplan.HoleKindSetup, Accepts: []testplan.FillKind{testplan.FillSetup}, Catalog: []testplan.OptionID{"setup:list-manager.AddTodo"}},
				Env:   testplan.Hole{ID: "edit-P1/env", Kind: testplan.HoleKindEnv, Accepts: []testplan.FillKind{testplan.FillEnv}, Catalog: []testplan.OptionID{"failNext:todo-list-access.RecordTodo", "advanceClock"}},
				Pre: []testplan.Hole{{ID: "edit-P1/pre/s1/todoId", Kind: testplan.HoleKindPre, Accepts: []testplan.FillKind{testplan.FillChoose}, Options: []testplan.Option{{
					ID: "mint:list-manager.AddTodo#/todo/id",
					Holes: []testplan.Hole{
						strHole("edit-P1/pre/s1/todoId/in/owner"), strHole("edit-P1/pre/s1/todoId/in/wording"),
						asHole("edit-P1/pre/s1/todoId/as"),
					},
				}}}},
				Steps: []testplan.StepForm{{
					Seq: 1, Op: "RewordTodo", Principal: "team-member",
					Inputs:  []testplan.Hole{strHole("edit-P1/s1/in/owner"), strHole("edit-P1/s1/in/wording")},
					Expect:  expectHole("edit-P1/s1/expect", "ChangeOutcome", testplan.FillReturns, testplan.FillFails),
					Replies: []testplan.Hole{},
				}},
			},
		},
	}
}

// ---- the old (S1–S5) wire, written out ----

func lit(name, value string) string {
	return fmt.Sprintf(`{"name":%q,"value":{"kind":"literal","model":{"json":%s}},"schemaRef":""}`, name, value)
}

func ref(name string, step int, path string) string {
	return fmt.Sprintf(`{"name":%q,"value":{"kind":"ref","model":{"step":%d,"path":%q}},"schemaRef":""}`, name, step, path)
}

func arrangeRef(name string, arrange int, path string) string {
	return fmt.Sprintf(`{"name":%q,"value":{"kind":"arrangeRef","model":{"arrange":%d,"path":%q}},"schemaRef":""}`, name, arrange, path)
}

func returns(v string) string { return `{"kind":"returns","model":{"value":` + v + `}}` }

func fails(code string) string { return fmt.Sprintf(`{"kind":"fails","model":{"code":%q}}`, code) }

func succeeds() string { return `{"kind":"succeeds","model":{}}` }

func call(component, op, as string, expect string, inputs ...string) string {
	e := ""
	if expect != "" {
		e = `,"expect":` + expect
	}
	return fmt.Sprintf(`{"kind":"contractCall","model":{"component":%q,"operation":%q,"as":%q,"inputs":[%s]%s}}`, component, op, as, strings.Join(inputs, ","), e)
}

func probe(component, op, as, expect string, inputs ...string) string {
	return fmt.Sprintf(`{"for":"n4","component":%q,"operation":%q,"as":%q,"inputs":[%s],"expect":%s}`, component, op, as, strings.Join(inputs, ","), expect)
}

type oldStepText struct {
	seq     int
	op      string
	inputs  []string
	expect  string
	probes  []string
	before  string
	omitExp bool
}

func (s oldStepText) String() string {
	extra := ""
	if !s.omitExp {
		extra += `,"expect":` + s.expect
	}
	if s.before != "" {
		extra += `,"before":` + s.before
	}
	return fmt.Sprintf(`{"seq":%d,"operation":%q,"inputs":[%s],"probes":[%s]%s}`, s.seq, s.op, strings.Join(s.inputs, ","), strings.Join(s.probes, ","), extra)
}

func binding(scn string, arrange []string, steps ...oldStepText) string {
	ss := make([]string, 0, len(steps))
	for _, s := range steps {
		ss = append(ss, s.String())
	}
	return fmt.Sprintf(`{"scenario":%q,"arrange":[%s],"steps":[%s]}`, scn, strings.Join(arrange, ","), strings.Join(ss, ","))
}

func planText(bindings ...string) json.RawMessage {
	return json.RawMessage(`{"component":"listManager","principals":{"team-member":{"subject":"alice","roles":["member"]}},"bindings":[` + strings.Join(bindings, ",") + `]}`)
}

// addStep is a well-formed AddTodo step of add-P1.
func addStep() oldStepText {
	return oldStepText{seq: 1, op: "AddTodo",
		inputs: []string{lit("owner", `"alice"`), lit("wording", `"Buy milk"`)},
		expect: returns(`{"outcome":"added","todo":{"id":"t1"}}`)}
}

// anyUI admits every UI fill: the hand-built forms have no UI design (UITargets is tested in testplan).
func anyUI(string, testplan.Fill) error { return nil }

// convertAny is ConvertPlan with every UI target admitted.
func convertAny(old json.RawMessage, form testplan.PlanForm) (testplan.TestPlanRecord, []testplan.HoleID, error) {
	return ConvertPlan(old, form, anyUI)
}

func convert(t *testing.T, old json.RawMessage) (testplan.TestPlanRecord, []testplan.HoleID) {
	t.Helper()
	fill, unfilled, err := convertAny(old, testForm())
	if err != nil {
		t.Fatalf("ConvertPlan: %v", err)
	}
	if fill.Contract != "listManager" || fill.FormDigest != "d1" {
		t.Fatalf("fill names %s/%s, want listManager/d1", fill.Contract, fill.FormDigest)
	}
	for _, id := range unfilled {
		if _, ok := fill.Holes[id]; ok {
			t.Errorf("hole %s is both filled and listed unfilled", id)
		}
	}
	if _, err := json.Marshal(fill); err != nil {
		t.Fatalf("the fill does not encode: %v", err)
	}
	return fill, unfilled
}

func wantFill(t *testing.T, fill testplan.TestPlanRecord, id testplan.HoleID, want testplan.Fill) {
	t.Helper()
	got, ok := fill.Holes[id]
	if !ok {
		t.Errorf("hole %s is not filled; want %#v", id, want)
		return
	}
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	if !jsonEqual(gb, wb) {
		t.Errorf("hole %s = %s, want %s", id, gb, wb)
	}
}

func jsonEqual(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func wantUnfilled(t *testing.T, fill testplan.TestPlanRecord, unfilled []testplan.HoleID, id testplan.HoleID) {
	t.Helper()
	if _, ok := fill.Holes[id]; ok {
		t.Errorf("hole %s is filled (%v); want it unfilled", id, fill.Holes[id])
	}
	if !slices.Contains(unfilled, id) {
		t.Errorf("hole %s is not listed unfilled (%v)", id, unfilled)
	}
}

// ---- the brief's tests ----

// Inputs go to input holes by (scenario, seq, param); a value that breaks the hole's schema, a missing
// required input and a duplicated one are listed, never guessed; a missing optional input is Omit; a ref
// to an earlier result the hole lists becomes a Ref; a principal fills its RunAs hole.
func TestConvert_InputsByScenarioSeqParam(t *testing.T) {
	fill, unfilled := convert(t, planText(binding("add-P1", nil, addStep())))
	wantFill(t, fill, "add-P1/s1/in/owner", testplan.Literal{JSON: json.RawMessage(`"alice"`)})
	wantFill(t, fill, "add-P1/s1/in/wording", testplan.Literal{JSON: json.RawMessage(`"Buy milk"`)})
	wantFill(t, fill, "add-P1/s1/in/note", testplan.Omit{})
	wantFill(t, fill, "add-P1/s1/expect", testplan.Returns{Value: json.RawMessage(`{"outcome":"added","todo":{"id":"t1"}}`)})
	if got := fill.Principals["team-member"]; got.Subject != "alice" || !slices.Equal(got.Roles, []string{"member"}) {
		t.Errorf("principal team-member = %+v, want alice/[member]", got)
	}
	if slices.Contains(unfilled, "principal/team-member") {
		t.Errorf("principal/team-member listed unfilled")
	}
	if fill.Subjects == nil || len(fill.Subjects) != 0 {
		t.Errorf("subjects = %v, want an empty map (the old plan has no extra subjects)", fill.Subjects)
	}
	// Scenario edit-P1 has no binding: every one of its holes is listed.
	for _, id := range []testplan.HoleID{"edit-P1/setup", "edit-P1/env", "edit-P1/pre/s1/todoId", "edit-P1/s1/in/owner", "edit-P1/s1/in/wording", "edit-P1/s1/expect"} {
		wantUnfilled(t, fill, unfilled, id)
	}

	t.Run("a value the schema refuses is listed", func(t *testing.T) {
		st := addStep()
		st.inputs = []string{lit("owner", `""`), lit("wording", `7`)}
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/in/owner")
		wantUnfilled(t, fill, unfilled, "add-P1/s1/in/wording")
	})
	t.Run("a missing required input is listed; an optional one given is a Literal", func(t *testing.T) {
		st := addStep()
		st.inputs = []string{lit("owner", `"alice"`), lit("note", `"soon"`)}
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/in/wording")
		wantFill(t, fill, "add-P1/s1/in/note", testplan.Literal{JSON: json.RawMessage(`"soon"`)})
	})
	t.Run("an input named twice is listed", func(t *testing.T) {
		st := addStep()
		st.inputs = append(st.inputs, lit("owner", `"bob"`))
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/in/owner")
	})
	t.Run("a step whose op is not the form's is listed whole", func(t *testing.T) {
		st := addStep()
		st.op = "RewordTodo"
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		for _, id := range []testplan.HoleID{"add-P1/s1/in/owner", "add-P1/s1/in/wording", "add-P1/s1/in/note", "add-P1/s1/expect", "add-P1/s1/effect"} {
			wantUnfilled(t, fill, unfilled, id)
		}
	})
	t.Run("a step of another seq lands nowhere", func(t *testing.T) {
		st := addStep()
		st.seq = 2
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/in/owner")
	})
	t.Run("the outcome: Fails with a code, never an empty code nor a kind the hole refuses", func(t *testing.T) {
		st := addStep()
		st.expect = fails("unavailable")
		fill, _ := convert(t, planText(binding("add-P1", nil, st)))
		wantFill(t, fill, "add-P1/s1/expect", testplan.Fails{Code: "unavailable"})
		for name, e := range map[string]string{"empty code": fails(""), "succeeds": succeeds(), "empty returns": returns(`{}`), "returns off schema": returns(`{"outcome":1}`)} {
			st.expect = e
			fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
			if _, ok := fill.Holes["add-P1/s1/expect"]; ok || !slices.Contains(unfilled, "add-P1/s1/expect") {
				t.Errorf("%s: expect filled %v, want it listed", name, fill.Holes["add-P1/s1/expect"])
			}
		}
		st.omitExp = true
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/expect")
	})
	t.Run("a ref to an earlier result the hole lists", func(t *testing.T) {
		st := addStep()
		st.probes = []string{probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`), ref("owner", 1, "todo.id"))}
		fill, _ := convert(t, planText(binding("add-P1", nil, st)))
		ch, ok := fill.Holes["add-P1/s1/effect"].(testplan.Choose)
		if !ok {
			t.Fatalf("effect = %v, want a Choose", fill.Holes["add-P1/s1/effect"])
		}
		if got := ch.Holes["add-P1/s1/effect/in/owner"]; !reflect.DeepEqual(got, testplan.Ref{Target: "s1.result.todo.id"}) {
			t.Errorf("probe owner = %#v, want Ref s1.result.todo.id", got)
		}
		// a ref the hole does not list leaves the probe, and so the effect, unfilled
		st.probes = []string{probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`), ref("owner", 1, "outcome"))}
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
	})
	t.Run("a principal the schema refuses is listed", func(t *testing.T) {
		old := json.RawMessage(`{"component":"listManager","principals":{"team-member":{"subject":"","roles":["member"]}},"bindings":[]}`)
		fill, unfilled := convert(t, old)
		if _, ok := fill.Principals["team-member"]; ok || !slices.Contains(unfilled, "principal/team-member") {
			t.Errorf("principal filled %v, want it listed", fill.Principals)
		}
	})
}

// A probe whose op is an option of the step's effect hole becomes that option's Choose, its own holes
// converted (its principal the step's actor when it names none); a probe of a component outside the
// Surface is no option, so the effect is listed.
func TestConvert_ProbeBecomesEffectChoice(t *testing.T) {
	st := addStep()
	surface := probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`), lit("owner", `"alice"`))
	st.probes = []string{surface, surface} // the same observation for two path nodes
	fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
	wantFill(t, fill, "add-P1/s1/effect", testplan.Choose{Option: "probe:list-manager.OpenList", Holes: map[testplan.HoleID]testplan.Fill{
		"add-P1/s1/effect/in/owner": testplan.Literal{JSON: json.RawMessage(`"alice"`)},
		"add-P1/s1/effect/expect":   testplan.Returns{Value: json.RawMessage(`{"owner":"alice"}`)},
		"add-P1/s1/effect/as":       testplan.Choose{Option: "principal:team-member", Holes: map[testplan.HoleID]testplan.Fill{}},
	}})
	if slices.Contains(unfilled, "add-P1/s1/effect") {
		t.Errorf("effect listed unfilled")
	}

	t.Run("a probe below the Surface is no option", func(t *testing.T) {
		st := addStep()
		st.probes = []string{probe("todoListAccess", "RecallList", "", returns(`{"owner":"alice"}`), lit("owner", `"alice"`))}
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
	})
	t.Run("a probe below the Surface beside a surface probe lists the effect", func(t *testing.T) {
		// the Choose could carry only the surface probe: the other observation would vanish
		for _, order := range [][]string{
			{surface, probe("todoListAccess", "RecallList", "", returns(`{"owner":"alice"}`), lit("owner", `"alice"`))},
			{probe("todoListAccess", "RecallList", "", returns(`{"owner":"alice"}`), lit("owner", `"alice"`)), surface},
		} {
			st := addStep()
			st.probes = order
			fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
			wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
		}
	})
	t.Run("two different surface probes are ambiguous", func(t *testing.T) {
		st := addStep()
		st.probes = []string{surface, probe("listManager", "OpenList", "", returns(`{"owner":"bob"}`), lit("owner", `"bob"`))}
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
	})
	t.Run("a probe whose own hole does not convert is listed", func(t *testing.T) {
		st := addStep()
		st.probes = []string{probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`))} // no owner
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
	})
	t.Run("a probe run as no principal of the form is listed", func(t *testing.T) {
		st := addStep()
		st.probes = []string{probe("listManager", "OpenList", "team-agent", returns(`{"owner":"alice"}`), lit("owner", `"alice"`))}
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
	})
	t.Run("a probe ref to another probe's result is listed", func(t *testing.T) {
		st := addStep()
		st.probes = []string{probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`),
			`{"name":"owner","value":{"kind":"ref","model":{"step":1,"path":"todo.id","probe":0}},"schemaRef":""}`)}
		fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
	})
}

// A contractCall arrange into a component of the Surface becomes a Setup call through the catalog
// option, its inputs, expect and principal converted; no arrange at all is the empty setup and env.
func TestConvert_SurfaceArrangeBecomesSetup(t *testing.T) {
	arrange := []string{call("listManager", "AddTodo", "team-member", returns(`{"outcome":"added"}`), lit("owner", `"alice"`), lit("wording", `"Walk dog"`))}
	fill, unfilled := convert(t, planText(binding("add-P1", arrange, addStep())))
	wantFill(t, fill, "add-P1/setup", testplan.Setup{Calls: []testplan.SetupCall{{
		Op: "setup:list-manager.AddTodo", As: "team-member",
		Inputs: map[testplan.HoleID]testplan.Fill{"setup/in/owner": testplan.Literal{JSON: json.RawMessage(`"alice"`)}, "setup/in/wording": testplan.Literal{JSON: json.RawMessage(`"Walk dog"`)}},
		Expect: testplan.Returns{Value: json.RawMessage(`{"outcome":"added"}`)},
	}}})
	wantFill(t, fill, "add-P1/env", testplan.Env{Steps: []testplan.EnvStep{}})
	if slices.Contains(unfilled, "add-P1/setup") || slices.Contains(unfilled, "add-P1/env") {
		t.Errorf("setup or env listed unfilled: %v", unfilled)
	}

	t.Run("no arrange is the empty setup", func(t *testing.T) {
		fill, _ := convert(t, planText(binding("add-P1", nil, addStep())))
		wantFill(t, fill, "add-P1/setup", testplan.Setup{Calls: []testplan.SetupCall{}})
		wantFill(t, fill, "add-P1/env", testplan.Env{Steps: []testplan.EnvStep{}})
	})
	t.Run("a call with no expect succeeds", func(t *testing.T) {
		arrange := []string{call("listManager", "AddTodo", "team-member", "", lit("owner", `"alice"`), lit("wording", `"Walk dog"`))}
		fill, _ := convert(t, planText(binding("add-P1", arrange, addStep())))
		s, ok := fill.Holes["add-P1/setup"].(testplan.Setup)
		if !ok || len(s.Calls) != 1 || !reflect.DeepEqual(s.Calls[0].Expect, testplan.Succeeds{}) {
			t.Errorf("setup = %#v, want one call expecting Succeeds", fill.Holes["add-P1/setup"])
		}
	})
	for name, a := range map[string]string{
		"a call that fails sets nothing up": call("listManager", "AddTodo", "team-member", fails("x"), lit("owner", `"alice"`), lit("wording", `"w"`)),
		"a call run as no principal":        call("listManager", "AddTodo", "", succeeds(), lit("owner", `"alice"`), lit("wording", `"w"`)),
		"a call missing an input":           call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`)),
		"a call with an input off schema":   call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `""`)),
		"a call with an unknown input":      call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `"w"`), lit("color", `"red"`)),
		"a call ref to another call":        call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), arrangeRef("wording", 0, "todo.id")),
		"an op outside the catalog":         call("listManager", "OpenList", "team-member", succeeds(), lit("owner", `"alice"`)),
	} {
		t.Run(name+" is listed", func(t *testing.T) {
			good := call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `"w"`))
			fill, unfilled := convert(t, planText(binding("add-P1", []string{good, a}, addStep())))
			wantUnfilled(t, fill, unfilled, "add-P1/setup")
		})
	}
}

// A Manager plan's arrange into todoListAccess (a lower layer the Surface excludes) is no setup option:
// the setup is listed, never converted (and never partly: the calls that do map are not kept alone).
func TestConvert_LowerLayerArrangeIsUnfilled(t *testing.T) {
	arrange := []string{
		call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `"w"`)),
		call("todoListAccess", "RecordTodo", "", returns(`{"id":"t1"}`), lit("owner", `"alice"`), lit("todoId", `"t1"`), lit("title", `"Walk dog"`)),
	}
	fill, unfilled := convert(t, planText(binding("add-P1", arrange, addStep())))
	wantUnfilled(t, fill, unfilled, "add-P1/setup")
	// the rest of the scenario still converts
	wantFill(t, fill, "add-P1/s1/in/owner", testplan.Literal{JSON: json.RawMessage(`"alice"`)})
	wantFill(t, fill, "add-P1/env", testplan.Env{Steps: []testplan.EnvStep{}})
}

// An input an arrange call minted (arrangeRef) whose parameter a Precondition fixes becomes that
// Precondition's mint Choose, its holes converted from the arrange call; the call is the mint, so it is no
// free setup call.
func TestConvert_ArrangeRefBecomesPreChoice(t *testing.T) {
	mint := call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `"Walk dog"`))
	step := oldStepText{seq: 1, op: "RewordTodo",
		inputs: []string{lit("owner", `"alice"`), arrangeRef("todoId", 0, "todo.id"), lit("wording", `"Walk the dog"`)},
		expect: returns(`{"outcome":"reworded"}`)}
	fill, unfilled := convert(t, planText(binding("edit-P1", []string{mint}, step)))
	wantFill(t, fill, "edit-P1/pre/s1/todoId", testplan.Choose{Option: "mint:list-manager.AddTodo#/todo/id", Holes: map[testplan.HoleID]testplan.Fill{
		"edit-P1/pre/s1/todoId/in/owner":   testplan.Literal{JSON: json.RawMessage(`"alice"`)},
		"edit-P1/pre/s1/todoId/in/wording": testplan.Literal{JSON: json.RawMessage(`"Walk dog"`)},
		"edit-P1/pre/s1/todoId/as":         testplan.Choose{Option: "principal:team-member", Holes: map[testplan.HoleID]testplan.Fill{}},
	}})
	wantFill(t, fill, "edit-P1/setup", testplan.Setup{Calls: []testplan.SetupCall{}})
	wantFill(t, fill, "edit-P1/s1/in/wording", testplan.Literal{JSON: json.RawMessage(`"Walk the dog"`)})
	if slices.Contains(unfilled, "edit-P1/pre/s1/todoId") {
		t.Errorf("pre hole listed unfilled")
	}

	t.Run("a literal where a Precondition fixes the parameter is listed", func(t *testing.T) {
		st := step
		st.inputs = []string{lit("owner", `"alice"`), lit("todoId", `"t1"`), lit("wording", `"w"`)}
		fill, unfilled := convert(t, planText(binding("edit-P1", nil, st)))
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
	})
	t.Run("a mint path that is no option is listed", func(t *testing.T) {
		st := step
		st.inputs = []string{lit("owner", `"alice"`), arrangeRef("todoId", 0, "outcome"), lit("wording", `"w"`)}
		fill, unfilled := convert(t, planText(binding("edit-P1", []string{mint}, st)))
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
	})
	t.Run("a mint ahead of a free setup call reorders the setup, so both are listed", func(t *testing.T) {
		free := call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"bob"`), lit("wording", `"w"`))
		fill, unfilled := convert(t, planText(binding("edit-P1", []string{mint, free}, step)))
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
		wantUnfilled(t, fill, unfilled, "edit-P1/setup")
	})
	t.Run("an arrangeRef naming no contractCall is listed", func(t *testing.T) {
		st := step
		st.inputs = []string{lit("owner", `"alice"`), arrangeRef("todoId", 3, "todo.id"), lit("wording", `"w"`)}
		fill, unfilled := convert(t, planText(binding("edit-P1", []string{mint}, st)))
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
	})
	t.Run("a mint with no expect converts", func(t *testing.T) {
		noExpect := call("listManager", "AddTodo", "team-member", "", lit("owner", `"alice"`), lit("wording", `"Walk dog"`))
		fill, _ := convert(t, planText(binding("edit-P1", []string{noExpect}, step)))
		if _, ok := fill.Holes["edit-P1/pre/s1/todoId"]; !ok {
			t.Errorf("pre hole not filled")
		}
	})
	// A mint has no expect hole: a Returns or Fails it asserted would become an implicit Succeeds.
	for name, e := range map[string]string{"a Returns": returns(`{"outcome":"added"}`), "a Fails": fails("x")} {
		t.Run("a mint asserting "+name+" is listed", func(t *testing.T) {
			asserting := call("listManager", "AddTodo", "team-member", e, lit("owner", `"alice"`), lit("wording", `"Walk dog"`))
			fill, unfilled := convert(t, planText(binding("edit-P1", []string{asserting}, step)))
			wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
		})
	}
	t.Run("a mint naming no principal is listed, never run as the step's actor", func(t *testing.T) {
		noAs := call("listManager", "AddTodo", "", succeeds(), lit("owner", `"alice"`), lit("wording", `"Walk dog"`))
		fill, unfilled := convert(t, planText(binding("edit-P1", []string{noAs}, step)))
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
	})
}

// failNext and advanceClock arranges become the environment list, in their order, through the catalog;
// one the catalog does not offer, a FailNext with no code or a clock that does not move leaves the
// whole list unfilled.
func TestConvert_FailNextAndClockBecomeEnv(t *testing.T) {
	arrange := []string{
		`{"kind":"failNext","model":{"component":"todoListAccess","operation":"RecordTodo","errorCode":"unavailable"}}`,
		`{"kind":"advanceClock","model":{"duration":"90s"}}`,
	}
	fill, unfilled := convert(t, planText(binding("add-P1", arrange, addStep())))
	wantFill(t, fill, "add-P1/env", testplan.Env{Steps: []testplan.EnvStep{
		testplan.FailNext{Component: "todo-list-access", Op: "RecordTodo", Code: "unavailable"},
		testplan.AdvanceClock{Duration: "90s"},
	}})
	wantFill(t, fill, "add-P1/setup", testplan.Setup{Calls: []testplan.SetupCall{}})
	if slices.Contains(unfilled, "add-P1/env") {
		t.Errorf("env listed unfilled")
	}
	for name, a := range map[string]string{
		"a FailNext the catalog does not offer": `{"kind":"failNext","model":{"component":"todoListAccess","operation":"RecallList","errorCode":"unavailable"}}`,
		"a FailNext with no code":               `{"kind":"failNext","model":{"component":"todoListAccess","operation":"RecordTodo","errorCode":""}}`,
		"a clock that does not move":            `{"kind":"advanceClock","model":{"duration":"0s"}}`,
	} {
		t.Run(name+" is listed", func(t *testing.T) {
			fill, unfilled := convert(t, planText(binding("add-P1", []string{arrange[1], a}, addStep())))
			wantUnfilled(t, fill, unfilled, "add-P1/env")
		})
	}
	t.Run("an env step ahead of a setup call reorders them, so both are listed", func(t *testing.T) {
		free := call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"bob"`), lit("wording", `"w"`))
		fill, unfilled := convert(t, planText(binding("add-P1", []string{arrange[0], free}, addStep())))
		wantUnfilled(t, fill, unfilled, "add-P1/env")
		wantUnfilled(t, fill, unfilled, "add-P1/setup")
	})
	t.Run("no harness clock: advanceClock is no option", func(t *testing.T) {
		f := testForm()
		f.Scenarios[0].Env.Catalog = []testplan.OptionID{"failNext:todo-list-access.RecordTodo"}
		fill, unfilled, err := convertAny(planText(binding("add-P1", arrange, addStep())), f)
		if err != nil {
			t.Fatal(err)
		}
		wantUnfilled(t, fill, unfilled, "add-P1/env")
	})
}

// Before was deleted (SPEC §5.7): it has no hole, so it is converted into nothing, and the step's
// effect, whose differential now replaces it, is listed for the engineer to re-choose rather than
// carried over without its pre-state.
func TestConvert_BeforeIsUnfilled(t *testing.T) {
	st := addStep()
	st.probes = []string{probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`), lit("owner", `"alice"`))}
	st.before = returns(`{"owner":"nobody-before"}`)
	fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
	wantUnfilled(t, fill, unfilled, "add-P1/s1/effect")
	raw, err := json.Marshal(fill)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "nobody-before") {
		t.Errorf("the Before value reached the fill: %s", raw)
	}
	// the rest of the step converts
	wantFill(t, fill, "add-P1/s1/expect", testplan.Returns{Value: json.RawMessage(`{"outcome":"added","todo":{"id":"t1"}}`)})
}

// ---- decoding ----

// The old wire decodes strictly: an unknown field or kind is an error, never a silently dropped value.
func TestConvert_OldWireIsStrict(t *testing.T) {
	for name, old := range map[string]string{
		"unknown field":   `{"component":"listManager","principals":{},"bindings":[],"hook":true}`,
		"unknown kind":    `{"component":"listManager","principals":{},"bindings":[` + binding("add-P1", []string{`{"kind":"insertRow","model":{"x":1}}`}) + `]}`,
		"another plan":    `{"component":"todoApi","principals":{},"bindings":[]}`,
		"not a plan":      `[]`,
		"unknown arg":     `{"component":"listManager","principals":{},"bindings":[` + binding("add-P1", nil, oldStepText{seq: 1, op: "AddTodo", inputs: []string{`{"name":"owner","value":{"kind":"secret","model":{}},"schemaRef":""}`}, expect: succeeds()}) + `]}`,
		"unknown expect":  `{"component":"listManager","principals":{},"bindings":[` + binding("add-P1", nil, oldStepText{seq: 1, op: "AddTodo", expect: `{"kind":"maybe","model":{}}`}) + `]}`,
		"duplicate field": `{"component":"listManager","component":"listManager","principals":{},"bindings":[]}`,
	} {
		if _, _, err := convertAny(json.RawMessage(old), testForm()); err == nil {
			t.Errorf("%s: ConvertPlan accepted %s", name, old)
		}
	}
}

// A skipped binding converts nothing of its scenario.
func TestConvert_SkippedBindingIsUnfilled(t *testing.T) {
	b := strings.TrimSuffix(binding("add-P1", nil, addStep()), "}") + `,"skip":{"reason":"waits","until":"A-1"}}`
	fill, unfilled := convert(t, planText(b))
	for _, id := range []testplan.HoleID{"add-P1/setup", "add-P1/env", "add-P1/s1/in/owner", "add-P1/s1/expect", "add-P1/s1/effect"} {
		wantUnfilled(t, fill, unfilled, id)
	}
}

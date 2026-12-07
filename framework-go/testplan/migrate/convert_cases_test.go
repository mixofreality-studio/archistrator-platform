package migrate

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// browserForm is an acceptance-shaped form with one browser step: an act hole, an expect that accepts
// nothing, and the given observable replies, under a browser hole over team-member.
func browserForm(replies ...testplan.HoleID) testplan.PlanForm {
	rs := []testplan.Hole{}
	for _, id := range replies {
		rs = append(rs, testplan.Hole{ID: id, Kind: testplan.HoleKindReply, Accepts: []testplan.FillKind{testplan.FillUIObservations}})
	}
	browser := asHole("web-P1/browser")
	return testplan.PlanForm{
		Contract: testplan.AcceptanceKey, Digest: "d2",
		Catalog: []testplan.Option{{ID: "principal:team-member"}},
		Scenarios: []testplan.ScenarioForm{{
			ID:      "web-P1",
			Setup:   testplan.Hole{ID: "web-P1/setup", Kind: testplan.HoleKindSetup, Accepts: []testplan.FillKind{testplan.FillSetup}},
			Env:     testplan.Hole{ID: "web-P1/env", Kind: testplan.HoleKindEnv, Accepts: []testplan.FillKind{testplan.FillEnv}},
			Browser: &browser,
			Pre:     []testplan.Hole{},
			Steps: []testplan.StepForm{{
				Seq: 1, Op: "AddTodo", Principal: "team-member",
				Inputs:  []testplan.Hole{{ID: "web-P1/s1/act", Kind: testplan.HoleKindAct, Accepts: []testplan.FillKind{testplan.FillUIActions}}},
				Expect:  testplan.Hole{ID: "web-P1/s1/expect", Kind: testplan.HoleKindExpect, Accepts: []testplan.FillKind{}},
				Replies: rs,
			}},
		}},
	}
}

const (
	fillAction  = `{"kind":"fill","model":{"target":{"element":"new-todo"},"value":"Buy milk"}}`
	pressAction = `{"kind":"press","model":{"target":{"element":"new-todo"},"key":"Enter"}}`
	shownText   = `[{"kind":"text","model":{"target":{"element":"items-left"},"text":"1 item left"}}]`
)

func acceptancePlan(steps ...oldStepText) json.RawMessage {
	return json.RawMessage(`{"principals":{"team-member":{"subject":"alice","roles":["member"]}},"browserActor":"team-member","bindings":[` + binding("web-P1", nil, steps...) + `]}`)
}

// A browser step's action literals fill its act hole; its expect (the screen after it) fills its one
// observable reply; the browser actor fills the variant's browser hole. Two observable replies make the
// screen's node ambiguous, and a value that is no UI action or observable is listed.
func TestConvert_BrowserStepActsAndShows(t *testing.T) {
	st := oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction), lit("action", pressAction)}, expect: returns(shownText)}
	fill, unfilled, err := ConvertPlan(acceptancePlan(st), browserForm("web-P1/s1/reply/n5"))
	if err != nil {
		t.Fatal(err)
	}
	if acts, ok := fill.Holes["web-P1/s1/act"].(testplan.UIActions); !ok || len(acts.Items) != 2 {
		t.Errorf("act = %#v, want the two actions", fill.Holes["web-P1/s1/act"])
	}
	if obs, ok := fill.Holes["web-P1/s1/reply/n5"].(testplan.UIObservations); !ok || len(obs.Items) != 1 {
		t.Errorf("reply = %#v, want the one observation", fill.Holes["web-P1/s1/reply/n5"])
	}
	wantFill(t, fill, "web-P1/browser", testplan.Choose{Option: "principal:team-member", Holes: map[testplan.HoleID]testplan.Fill{}})
	if _, ok := fill.Holes["web-P1/s1/expect"]; ok || slices.Contains(unfilled, "web-P1/s1/expect") {
		t.Errorf("the expect accepts nothing, yet it is filled or listed")
	}

	t.Run("two observable replies are ambiguous", func(t *testing.T) {
		fill, unfilled, err := ConvertPlan(acceptancePlan(st), browserForm("web-P1/s1/reply/n5", "web-P1/s1/reply/n6"))
		if err != nil {
			t.Fatal(err)
		}
		wantUnfilled(t, fill, unfilled, "web-P1/s1/reply/n5")
		wantUnfilled(t, fill, unfilled, "web-P1/s1/reply/n6")
	})
	for name, c := range map[string]struct {
		st   oldStepText
		hole testplan.HoleID
	}{
		"an input that is no UI action":    {oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction), lit("owner", `"alice"`)}, expect: returns(shownText)}, "web-P1/s1/act"},
		"an action that is no literal":     {oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction), ref("action", 1, "x")}, expect: returns(shownText)}, "web-P1/s1/act"},
		"no action at all":                 {oldStepText{seq: 1, op: "AddTodo", expect: returns(shownText)}, "web-P1/s1/act"},
		"a shown value that is no list":    {oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction)}, expect: returns(`{"text":"1 item left"}`)}, "web-P1/s1/reply/n5"},
		"a shown item that is no UI state": {oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction)}, expect: returns(`[{"kind":"smell","model":{}}]`)}, "web-P1/s1/reply/n5"},
		"nothing shown":                    {oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction)}, expect: returns(`[]`)}, "web-P1/s1/reply/n5"},
		"a failure shown":                  {oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction)}, expect: fails("x")}, "web-P1/s1/reply/n5"},
	} {
		t.Run(name+" is listed", func(t *testing.T) {
			fill, unfilled, err := ConvertPlan(acceptancePlan(c.st), browserForm("web-P1/s1/reply/n5"))
			if err != nil {
				t.Fatal(err)
			}
			wantUnfilled(t, fill, unfilled, c.hole)
		})
	}
	t.Run("a browser actor the hole does not offer is listed", func(t *testing.T) {
		old := json.RawMessage(strings.Replace(string(acceptancePlan(st)), `"browserActor":"team-member"`, `"browserActor":"team-agent"`, 1))
		fill, unfilled, err := ConvertPlan(old, browserForm("web-P1/s1/reply/n5"))
		if err != nil {
			t.Fatal(err)
		}
		wantUnfilled(t, fill, unfilled, "web-P1/browser")
	})
}

// nestedForm is testForm with the AddTodo mint of edit-P1 owing a nested Precondition: its listId,
// minted by list-manager.OpenList.
func nestedForm() testplan.PlanForm {
	f := testForm()
	f.Scenarios = slices.Clone(f.Scenarios)
	mint := f.Scenarios[1].Pre[0]
	mint.Options = []testplan.Option{{ID: mint.Options[0].ID, Holes: append(slices.Clone(mint.Options[0].Holes), testplan.Hole{
		ID: "edit-P1/pre/s1/todoId/pre/listId", Kind: testplan.HoleKindPre, Accepts: []testplan.FillKind{testplan.FillChoose},
		Options: []testplan.Option{{ID: "mint:list-manager.OpenList#/listId", Holes: []testplan.Hole{strHole("edit-P1/pre/s1/todoId/pre/listId/in/owner")}}},
	})}}
	f.Scenarios[1].Pre = []testplan.Hole{mint}
	return f
}

// A mint call whose own input a nested Precondition fixes converts with that nested mint among its
// holes; the nested call is a mint too, and must come before its parent.
func TestConvert_NestedPreChoice(t *testing.T) {
	openList := call("listManager", "OpenList", "", returns(`{"listId":"l1"}`), lit("owner", `"alice"`))
	addTodo := func(listFrom int) string {
		return call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `"w"`), arrangeRef("listId", listFrom, "listId"))
	}
	step := func(todoFrom int) oldStepText {
		return oldStepText{seq: 1, op: "RewordTodo",
			inputs: []string{lit("owner", `"alice"`), arrangeRef("todoId", todoFrom, "todo.id"), lit("wording", `"w2"`)},
			expect: returns(`{"outcome":"reworded"}`)}
	}
	fill, unfilled, err := ConvertPlan(planText(binding("edit-P1", []string{openList, addTodo(0)}, step(1))), nestedForm())
	if err != nil {
		t.Fatal(err)
	}
	wantFill(t, fill, "edit-P1/pre/s1/todoId", testplan.Choose{Option: "mint:list-manager.AddTodo#/todo/id", Holes: map[testplan.HoleID]testplan.Fill{
		"edit-P1/pre/s1/todoId/in/owner":   testplan.Literal{JSON: json.RawMessage(`"alice"`)},
		"edit-P1/pre/s1/todoId/in/wording": testplan.Literal{JSON: json.RawMessage(`"w"`)},
		"edit-P1/pre/s1/todoId/as":         testplan.Choose{Option: "principal:team-member", Holes: map[testplan.HoleID]testplan.Fill{}},
		"edit-P1/pre/s1/todoId/pre/listId": testplan.Choose{Option: "mint:list-manager.OpenList#/listId", Holes: map[testplan.HoleID]testplan.Fill{
			"edit-P1/pre/s1/todoId/pre/listId/in/owner": testplan.Literal{JSON: json.RawMessage(`"alice"`)},
		}},
	}})
	wantFill(t, fill, "edit-P1/setup", testplan.Setup{Calls: []testplan.SetupCall{}})
	if slices.Contains(unfilled, "edit-P1/pre/s1/todoId") {
		t.Errorf("pre hole listed")
	}

	t.Run("a mint call that does not name its nested id is listed", func(t *testing.T) {
		noList := call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `"w"`))
		fill, unfilled, err := ConvertPlan(planText(binding("edit-P1", []string{noList}, step(0))), nestedForm())
		if err != nil {
			t.Fatal(err)
		}
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
	})
	t.Run("a nested mint after its parent is listed", func(t *testing.T) {
		fill, unfilled, err := ConvertPlan(planText(binding("edit-P1", []string{addTodo(1), openList}, step(0))), nestedForm())
		if err != nil {
			t.Fatal(err)
		}
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
		wantUnfilled(t, fill, unfilled, "edit-P1/setup")
	})
	t.Run("one call minting for two Preconditions is listed", func(t *testing.T) {
		f := nestedForm()
		f.Scenarios[1].Pre = append(f.Scenarios[1].Pre, testplan.Hole{ID: "edit-P1/pre/s1/listId", Kind: testplan.HoleKindPre, Accepts: []testplan.FillKind{testplan.FillChoose},
			Options: []testplan.Option{{ID: "mint:list-manager.OpenList#/listId", Holes: []testplan.Hole{strHole("edit-P1/pre/s1/listId/in/owner")}}}})
		st := step(1)
		st.inputs = append(st.inputs, arrangeRef("listId", 0, "listId"))
		fill, unfilled, err := ConvertPlan(planText(binding("edit-P1", []string{openList, addTodo(0)}, st)), f)
		if err != nil {
			t.Fatal(err)
		}
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/listId")
	})
}

// A null literal on an optional parameter was an omitted one; on a required one it is listed.
func TestConvert_NullOptionalIsOmit(t *testing.T) {
	st := addStep()
	st.inputs = append(st.inputs, lit("note", `null`))
	fill, _ := convert(t, planText(binding("add-P1", nil, st)))
	wantFill(t, fill, "add-P1/s1/in/note", testplan.Omit{})
	st.inputs = []string{lit("owner", `null`), lit("wording", `"w"`)}
	fill, unfilled := convert(t, planText(binding("add-P1", nil, st)))
	wantUnfilled(t, fill, unfilled, "add-P1/s1/in/owner")
}

// On an op with no result the outcome is Succeeds or Fails: a Returns has no hole to go to, and an absent
// expect on a step is not a Succeeds (only a setup call had to succeed).
func TestConvert_OutcomeOfAnOpWithNoResult(t *testing.T) {
	f := testForm()
	f.Scenarios = slices.Clone(f.Scenarios)
	f.Scenarios[0].Steps = slices.Clone(f.Scenarios[0].Steps)
	f.Scenarios[0].Steps[0].Expect = expectHole("add-P1/s1/expect", "", testplan.FillSucceeds, testplan.FillFails)
	for name, st := range map[string]oldStepText{
		"a returns":        {seq: 1, op: "AddTodo", inputs: addStep().inputs, expect: returns(`{"outcome":"added"}`)},
		"an absent expect": {seq: 1, op: "AddTodo", inputs: addStep().inputs, omitExp: true},
	} {
		fill, unfilled, err := ConvertPlan(planText(binding("add-P1", nil, st)), f)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := fill.Holes["add-P1/s1/expect"]; ok || !slices.Contains(unfilled, "add-P1/s1/expect") {
			t.Errorf("%s: expect = %v, want it listed", name, fill.Holes["add-P1/s1/expect"])
		}
	}
	st := addStep()
	st.expect = succeeds()
	fill, _, err := ConvertPlan(planText(binding("add-P1", nil, st)), f)
	if err != nil {
		t.Fatal(err)
	}
	wantFill(t, fill, "add-P1/s1/expect", testplan.Succeeds{})
}

// Two old steps of one seq: which one the form's step is is ambiguous.
func TestConvert_TwoStepsOfOneSeqAreListed(t *testing.T) {
	fill, unfilled := convert(t, planText(binding("add-P1", nil, addStep(), addStep())))
	wantUnfilled(t, fill, unfilled, "add-P1/s1/in/owner")
	wantUnfilled(t, fill, unfilled, "add-P1/s1/expect")
}

// Two options whose component ids both normalize to the old component's name: which one is ambiguous.
func TestConvert_TwoMatchingOptionsAreListed(t *testing.T) {
	f := testForm()
	f.Scenarios = slices.Clone(f.Scenarios)
	f.Scenarios[0].Env.Catalog = []testplan.OptionID{"failNext:todo-list-access.RecordTodo", "failNext:todolistaccess.RecordTodo"}
	arrange := []string{`{"kind":"failNext","model":{"component":"todoListAccess","operation":"RecordTodo","errorCode":"unavailable"}}`}
	fill, unfilled, err := ConvertPlan(planText(binding("add-P1", arrange, addStep())), f)
	if err != nil {
		t.Fatal(err)
	}
	wantUnfilled(t, fill, unfilled, "add-P1/env")
}

// An old path's "[]" was the first item of an array: it becomes the explicit index [0].
func TestConvert_OldArrayPathIsIndexZero(t *testing.T) {
	st := addStep()
	st.probes = []string{probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`), ref("owner", 1, "tags[]"))}
	fill, _ := convert(t, planText(binding("add-P1", nil, st)))
	ch, ok := fill.Holes["add-P1/s1/effect"].(testplan.Choose)
	if !ok || !reflect.DeepEqual(ch.Holes["add-P1/s1/effect/in/owner"], testplan.Ref{Target: "s1.result.tags[0]"}) {
		t.Errorf("effect = %#v, want the owner Ref s1.result.tags[0]", fill.Holes["add-P1/s1/effect"])
	}
}

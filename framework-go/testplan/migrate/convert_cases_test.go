package migrate

import (
	"encoding/json"
	"errors"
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
	fill, unfilled, err := convertAny(acceptancePlan(st), browserForm("web-P1/s1/reply/n5"))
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
		fill, unfilled, err := convertAny(acceptancePlan(st), browserForm("web-P1/s1/reply/n5", "web-P1/s1/reply/n6"))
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
			fill, unfilled, err := convertAny(acceptancePlan(c.st), browserForm("web-P1/s1/reply/n5"))
			if err != nil {
				t.Fatal(err)
			}
			wantUnfilled(t, fill, unfilled, c.hole)
		})
	}
	t.Run("a browser actor the hole does not offer is listed", func(t *testing.T) {
		old := json.RawMessage(strings.Replace(string(acceptancePlan(st)), `"browserActor":"team-member"`, `"browserActor":"team-agent"`, 1))
		fill, unfilled, err := convertAny(old, browserForm("web-P1/s1/reply/n5"))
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
	openList := call("listManager", "OpenList", "", "", lit("owner", `"alice"`))
	addTodo := func(listFrom int) string {
		return call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`), lit("wording", `"w"`), arrangeRef("listId", listFrom, "listId"))
	}
	step := func(todoFrom int) oldStepText {
		return oldStepText{seq: 1, op: "RewordTodo",
			inputs: []string{lit("owner", `"alice"`), arrangeRef("todoId", todoFrom, "todo.id"), lit("wording", `"w2"`)},
			expect: returns(`{"outcome":"reworded"}`)}
	}
	fill, unfilled, err := convertAny(planText(binding("edit-P1", []string{openList, addTodo(0)}, step(1))), nestedForm())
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
		fill, unfilled, err := convertAny(planText(binding("edit-P1", []string{noList}, step(0))), nestedForm())
		if err != nil {
			t.Fatal(err)
		}
		wantUnfilled(t, fill, unfilled, "edit-P1/pre/s1/todoId")
	})
	t.Run("a nested mint after its parent is listed", func(t *testing.T) {
		fill, unfilled, err := convertAny(planText(binding("edit-P1", []string{addTodo(1), openList}, step(0))), nestedForm())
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
		fill, unfilled, err := convertAny(planText(binding("edit-P1", []string{openList, addTodo(0)}, st)), f)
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
		fill, unfilled, err := convertAny(planText(binding("add-P1", nil, st)), f)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := fill.Holes["add-P1/s1/expect"]; ok || !slices.Contains(unfilled, "add-P1/s1/expect") {
			t.Errorf("%s: expect = %v, want it listed", name, fill.Holes["add-P1/s1/expect"])
		}
	}
	st := addStep()
	st.expect = succeeds()
	fill, _, err := convertAny(planText(binding("add-P1", nil, st)), f)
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
	fill, unfilled, err := convertAny(planText(binding("add-P1", arrange, addStep())), f)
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

// UI targets are judged as Check judges them, by the step's contract: an act or reply whose targets the
// judge refuses is listed; ConvertPlan refuses to run without a judge.
func TestConvert_UITargetsAreJudged(t *testing.T) {
	st := oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction)}, expect: returns(shownText)}
	form := browserForm("web-P1/s1/reply/n5")
	form.Scenarios[0].Steps[0].Contract = "todoWebApp"
	var judged []string
	refuse := func(kind testplan.FillKind) testplan.UIJudge {
		return func(contract string, f testplan.Fill) error {
			judged = append(judged, contract)
			raw, _ := json.Marshal(f)
			if strings.Contains(string(raw), `"kind":"`+string(kind)+`"`) {
				return errors.New("unresolved")
			}
			return nil
		}
	}
	fill, unfilled, err := ConvertPlan(acceptancePlan(st), form, refuse(testplan.FillUIActions))
	if err != nil {
		t.Fatal(err)
	}
	wantUnfilled(t, fill, unfilled, "web-P1/s1/act")
	if _, ok := fill.Holes["web-P1/s1/reply/n5"]; !ok {
		t.Errorf("reply not filled")
	}
	if len(judged) != 2 || judged[0] != "todoWebApp" || judged[1] != "todoWebApp" {
		t.Errorf("the judge saw contracts %v, want the step's todoWebApp for its act and its reply", judged)
	}
	fill, unfilled, err = ConvertPlan(acceptancePlan(st), form, refuse(testplan.FillUIObservations))
	if err != nil {
		t.Fatal(err)
	}
	wantUnfilled(t, fill, unfilled, "web-P1/s1/reply/n5")
	if _, ok := fill.Holes["web-P1/s1/act"]; !ok {
		t.Errorf("act not filled")
	}
	if _, _, err := ConvertPlan(acceptancePlan(st), form, nil); err == nil {
		t.Errorf("ConvertPlan ran with no UI judge")
	}
}

// LostAssertions names every old assertion no hole of the form can hold, and none whose hole is listed.
func TestLostAssertions(t *testing.T) {
	f := testForm()
	f.Scenarios = slices.Clone(f.Scenarios)
	f.Scenarios[1].Steps = slices.Clone(f.Scenarios[1].Steps)
	f.Scenarios[1].Steps[0].Expect = expectHole("edit-P1/s1/expect", "") // an unresolved op: it takes nothing
	surface := probe("listManager", "OpenList", "", returns(`{"owner":"alice"}`), lit("owner", `"alice"`))
	lower := probe("todoListAccess", "RecallList", "", returns(`{"owner":"alice"}`), lit("owner", `"alice"`))
	add := addStep()
	add.probes = []string{surface, lower} // the effect is listed: nothing lost
	reword := oldStepText{seq: 1, op: "RewordTodo", inputs: []string{lit("owner", `"alice"`)}, expect: returns(`{}`),
		probes: []string{lower}, before: returns(`{}`)} // no effect hole: the probe and Before are lost; so is the expect
	extra := oldStepText{seq: 2, op: "AddTodo", expect: succeeds(), probes: []string{lower}}
	gone := binding("gone-P1", nil, addStep())
	skipped := strings.TrimSuffix(binding("gone-P2", nil), "}") + `,"skip":{"reason":"r","until":"A"}}`
	lost, err := LostAssertions(planText(binding("add-P1", nil, add), binding("edit-P1", nil, reword, extra), gone, skipped), f)
	if err != nil {
		t.Fatal(err)
	}
	want := []Lost{
		{Scenario: "edit-P1", Seq: 1, What: "expect: the step's expect hole takes nothing"},
		{Scenario: "edit-P1", Seq: 1, What: "probe todoListAccess.RecallList (for n4): the step has no effect hole"},
		{Scenario: "edit-P1", Seq: 1, What: "before: the step has no effect hole"},
		{Scenario: "edit-P1", Seq: 2, What: "step AddTodo: 2 assertions; the form has no step s2 of AddTodo"},
		{Scenario: "gone-P1", What: "binding: 1 assertions; the form has no scenario gone-P1"},
	}
	if !reflect.DeepEqual(lost, want) {
		t.Errorf("lost =\n%v\nwant\n%v", lost, want)
	}

	t.Run("a browser screen with no observable reply is lost", func(t *testing.T) {
		st := oldStepText{seq: 1, op: "AddTodo", inputs: []string{lit("action", fillAction)}, expect: returns(shownText)}
		lost, err := LostAssertions(acceptancePlan(st), browserForm())
		if err != nil {
			t.Fatal(err)
		}
		if len(lost) != 1 || lost[0].What != "expect: the screen the step shows; the step has no observable reply" {
			t.Errorf("lost = %v", lost)
		}
		if lost, _ := LostAssertions(acceptancePlan(st), browserForm("web-P1/s1/reply/n5", "web-P1/s1/reply/n6")); len(lost) != 0 {
			t.Errorf("an ambiguous reply is listed, not lost: %v", lost)
		}
	})
	t.Run("a skipped binding or two bindings of a scenario lose nothing", func(t *testing.T) {
		st := oldStepText{seq: 9, op: "Nope", expect: succeeds()}
		skippedHere := strings.TrimSuffix(binding("add-P1", nil, st), "}") + `,"skip":{"reason":"r","until":"A"}}`
		for _, old := range []json.RawMessage{planText(skippedHere), planText(binding("edit-P1", nil, st), binding("edit-P1", nil, st))} {
			if lost, err := LostAssertions(old, testForm()); err != nil || len(lost) != 0 {
				t.Errorf("lost = %v (%v)", lost, err)
			}
		}
	})
	t.Run("two old steps of one seq lose nothing (their holes are listed)", func(t *testing.T) {
		if lost, err := LostAssertions(planText(binding("edit-P1", nil, reword, reword)), f); err != nil || len(lost) != 0 {
			t.Errorf("lost = %v (%v)", lost, err)
		}
	})
	t.Run("a binding of a scenario the form lays out no hole for is lost, skipped or not, arrange expects counted", func(t *testing.T) {
		g := testForm()
		g.Scenarios = append(slices.Clone(g.Scenarios), testplan.ScenarioForm{ID: "host-P1",
			Skip:  testplan.NoHost{Capability: "mcpapp-acceptance-host", Surface: "todoMcpApp"},
			Setup: testplan.Hole{ID: "host-P1/setup", Kind: testplan.HoleKindSetup, Accepts: []testplan.FillKind{}},
			Env:   testplan.Hole{ID: "host-P1/env", Kind: testplan.HoleKindEnv, Accepts: []testplan.FillKind{}}})
		arrange := []string{
			call("listManager", "AddTodo", "team-member", returns(`{"outcome":"added"}`), lit("owner", `"alice"`)),
			call("listManager", "AddTodo", "team-member", succeeds(), lit("owner", `"alice"`)), // asserts only success
		}
		live := binding("host-P1", arrange, addStep())
		skipped := strings.TrimSuffix(live, "}") + `,"skip":{"reason":"r","until":"A"}}`
		want := []Lost{{Scenario: "host-P1", What: "binding: 2 assertions; the form lays out no hole for scenario host-P1"}}
		for _, b := range []string{live, skipped} {
			if lost, err := LostAssertions(planText(b), g); err != nil || !reflect.DeepEqual(lost, want) {
				t.Errorf("lost = %v (%v), want %v", lost, err, want)
			}
		}
	})
	t.Run("a step of another op at the form's seq is lost", func(t *testing.T) {
		st := addStep()
		st.op = "ToggleAll"
		lost, err := LostAssertions(planText(binding("add-P1", nil, st)), testForm())
		if err != nil || len(lost) != 1 || lost[0].What != "step ToggleAll: 1 assertions; the form has no step s1 of ToggleAll" {
			t.Errorf("lost = %v (%v)", lost, err)
		}
	})
	t.Run("an old plan of another contract is refused", func(t *testing.T) {
		if _, err := LostAssertions(json.RawMessage(`{"component":"todoApi","principals":{},"bindings":[]}`), testForm()); err == nil {
			t.Error("accepted")
		}
	})
}

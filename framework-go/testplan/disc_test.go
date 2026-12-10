package testplan

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// TestKillVerdicts_AreDISCs: KillVerdicts is DISC's own verdict, op by op. The witness of
// ra_empty_list~required's todoListAccess kills every op it owes a Kill; with RecallList's outcomes zeroed
// (zeroExpect: its null now passes every step on it) RecallList alone is not killed, and Check's DISC/kill
// names exactly it.
func TestKillVerdicts_AreDISCs(t *testing.T) {
	m := newMutationSubject(t, contradictionKit(t, "ra_empty_list.json~required"), "todoListAccess")
	got, err := KillVerdicts(m.p, m.key, m.w)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"RecallList": true, "RecordTodo": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("KillVerdicts(witness) = %v, want %v", got, want)
	}
	out := zeroExpect(t, m)
	if out.skip != "" || !strings.HasPrefix(out.target, "RecallList ") {
		t.Fatalf("zeroExpect = %+v, want RecallList's outcomes zeroed", out)
	}
	if got, err = KillVerdicts(m.p, m.key, out.r); err != nil || !reflect.DeepEqual(got, map[string]bool{"RecallList": false, "RecordTodo": true}) {
		t.Fatalf("KillVerdicts(zeroed) = %v, %v; want RecallList unkilled", got, err)
	}
	var kills []string
	for _, f := range m.check(t, out.r) {
		if f.Code == CodeDiscKill {
			kills = append(kills, f.Message())
		}
	}
	if len(kills) != 1 || !strings.Contains(kills[0], "kills RecallList") {
		t.Fatalf("Check DISC/kill = %q, want exactly RecallList's", kills)
	}
}

// ---- kits ----

// opOf is operation op of contract key in a kit document.
func opOf(t *testing.T, doc map[string]any, key, op string) map[string]any {
	t.Helper()
	ops := doc["serviceContracts"].(map[string]any)[key].(map[string]any)["interface"].(map[string]any)["operations"].([]any)
	for _, o := range ops {
		if m := o.(map[string]any); m["name"] == op {
			return m
		}
	}
	t.Fatalf("%s has no op %s", key, op)
	return nil
}

// zeroRefusalKit is RUN-039's shape (engine_zero_refusal): PolicyEngine.Evaluate answers
// {permitted: boolean}, permitted required, so the null's result is {permitted:false}: the refusal
// branch's own answer.
func zeroRefusalKit(t *testing.T) methodcheck.Project {
	return loadKitJSON(t, "engine_zero_refusal.json", func(doc map[string]any) {
		opOf(t, doc, "policyEngine", "Evaluate")["result"].(map[string]any)["required"] = []any{"permitted"}
	})
}

// emptyListKit is RUN-043's shape (ra_empty_list): TodoListAccess.RecallList answers {active, total},
// both required, so the null's result is {active:0,total:0}: the empty list's own answer.
func emptyListKit(t *testing.T, edit func(doc map[string]any)) methodcheck.Project {
	return loadKitJSON(t, "ra_empty_list.json", func(doc map[string]any) {
		opOf(t, doc, "todoListAccess", "RecallList")["result"].(map[string]any)["required"] = []any{"active", "total"}
		if edit != nil {
			edit(doc)
		}
	})
}

// controlKit is browser_surface with void, infallible ops (nothing but a reply can kill them) and a
// checkbox on the screen.
func controlKit(t *testing.T) methodcheck.Project {
	return loadKitJSON(t, "browser_surface.json", func(doc map[string]any) {
		for _, op := range []string{"AddRequest", "CancelRequest"} {
			o := opOf(t, doc, "webApp", op)
			o["error"] = false
			delete(o, "result")
		}
		screen := doc["phaseArtifacts"].(map[string]any)["uiDesign"].(map[string]any)["webApp"].(map[string]any)["screens"].([]any)[0].(map[string]any)
		screen["elements"] = append(screen["elements"].([]any),
			map[string]any{"id": "urgent", "role": "checkbox", "name": "Urgent", "repeats": false})
	})
}

// twoFlatProbesKit is ra_empty_list with show-list's separated step made a void, infallible write
// (RecordTodo) whose effect can be probed by two reads (RecallList, PeekList) that each answer one
// value: the pair's only route to separation would be choosing different probes, which separates
// nothing.
func twoFlatProbesKit(t *testing.T) methodcheck.Project {
	flat := map[string]any{"type": "object", "properties": map[string]any{"k": map[string]any{"const": 1}}, "required": []any{"k"}}
	return loadKitJSON(t, "ra_empty_list.json", func(doc map[string]any) {
		rec := opOf(t, doc, "todoListAccess", "RecordTodo")
		rec["error"] = false
		delete(rec, "result")
		recall := opOf(t, doc, "todoListAccess", "RecallList")
		recall["error"] = false
		recall["result"] = flat
		iface := doc["serviceContracts"].(map[string]any)["todoListAccess"].(map[string]any)["interface"].(map[string]any)
		iface["operations"] = append(iface["operations"].([]any), map[string]any{
			"name": "PeekList", "params": []any{}, "result": flat, "error": false, "readOnly": true, "blocking": false,
		})
		views := systemOf(doc)["dynamicViews"].([]any)
		for _, v := range views {
			if v.(map[string]any)["useCaseId"] != "show-list" {
				continue
			}
			calls := v.(map[string]any)["steps"].([]any)[0].(map[string]any)["calls"].([]any)
			calls[1].(map[string]any)["label"] = "RecordTodo(title)"
		}
	})
}

func discOnly(fs []Finding) []Finding {
	return slices.DeleteFunc(slices.Clone(fs), func(f Finding) bool { return f.Family != DISC })
}

func returnsOf(raw string) Returns { return Returns{Value: json.RawMessage(raw)} }

// ---- the brief's tests ----

// RUN-039: the refusal scenario's {permitted:false} is the null's own answer and kills nothing; the
// sibling scenario's {permitted:true} kills Evaluate for the whole plan.
func TestDisc_Run039_KilledByPermittedTrue(t *testing.T) { proveRun039Closes(t) }

// proveRun039Closes is RUN-039's closing reason (SPEC §13) on its shape, zeroRefusalKit: Evaluate is
// killed by the {permitted:true} scenario, and the decision's Separate is satisfied by true against
// false, so the plan needs no contrived contrast and passes Check with no finding.
func proveRun039Closes(t *testing.T) {
	t.Helper()
	const key, granted, refused = "policyEngine", "request-access-P1", "request-access-P2"
	p := zeroRefusalKit(t)
	sep := Separate{A: granted, B: refused, Decision: "d1", From: 1}
	if !slices.Contains(only[Separate](obligationsOf(t, p, key)), sep) {
		t.Fatalf("no Separate %+v among %s's obligations", sep, key)
	}
	r := witnessOf(t, p, key)
	r.Holes[ExpectHole(granted, 1)] = returnsOf(`{"permitted":true}`)
	r.Holes[ExpectHole(refused, 1)] = returnsOf(`{"permitted":false}`)
	if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("findings = %s, want none: the granted scenario kills Evaluate", renderFindings(fs))
	}
	// The kill is the granted scenario's: the refusal alone kills nothing.
	f := formOf(t, p, key)
	if !killed(f, r, IncompleteScenarios(f, r), "Evaluate") {
		t.Fatal("killed(Evaluate) = false, want true")
	}
	if !separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("separated(true vs false) = false, want true: no contrast is needed")
	}
	r.Holes[ExpectHole(granted, 1)] = returnsOf(`{"permitted":false}`)
	if killed(f, r, IncompleteScenarios(f, r), "Evaluate") {
		t.Fatal("two {permitted:false} kill Evaluate, want not: the null answers exactly that")
	}
	if separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("separated(false vs false) = true, want not")
	}
}

// RUN-043: the empty-list branch's {active:0,total:0} needs no contrived contrast; any scenario with
// items kills RecallList.
func TestDisc_Run043_EmptyBranchNeedsNoContrast(t *testing.T) {
	const key = "todoListAccess"
	p := emptyListKit(t, nil)
	r := witnessOf(t, p, key)
	r.Holes[ExpectHole("show-list-P1", 1)] = returnsOf(`{"active":0,"total":0}`)
	r.Holes[ExpectHole("show-list-P2", 1)] = returnsOf(`{"active":2,"total":3}`)
	if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("findings = %s, want none", renderFindings(fs))
	}
	proveRun043Closes(t)
}

// A plan whose every assertion on an op is the null's own answer is DISC/kill on that op, the plan's,
// with a FillHole per expect hole of the op.
func TestDisc_OnlyZeroExpectationsIsKillFinding(t *testing.T) {
	const key, granted, refused = "policyEngine", "request-access-P1", "request-access-P2"
	p := zeroRefusalKit(t)
	r := witnessOf(t, p, key)
	r.Holes[ExpectHole(granted, 1)] = returnsOf(`{"permitted":false}`)
	r.Holes[ExpectHole(refused, 1)] = returnsOf(`{"permitted":false}`)
	kills := withCode(checkRecord(t, p, key, r, CheckOptions{}), CodeDiscKill)
	if len(kills) != 1 {
		t.Fatalf("DISC/kill findings = %s, want exactly one", renderFindings(kills))
	}
	k := kills[0]
	assertPlanFinding(t, k, CodeDiscKill, ExpectHole(granted, 1))
	if !strings.Contains(k.Message(), "Evaluate") || !strings.Contains(k.Message(), `{"permitted":false}`) {
		t.Fatalf("message %q: want it to name the op and the null's answer", k.Message())
	}
	var holes []HoleID
	for _, rem := range k.Remedies() {
		fh, ok := rem.(FillHole)
		if !ok {
			t.Fatalf("remedy %+v, want FillHole", rem)
		}
		holes = append(holes, fh.Hole)
	}
	if want := []HoleID{ExpectHole(granted, 1), ExpectHole(refused, 1)}; !slices.Equal(holes, want) {
		t.Fatalf("remedies on %v, want a FillHole on each expect hole %v", holes, want)
	}
}

// k3: a step with an effect probe kills its op, whatever its own expect says.
func TestDisc_EffectProbeKills(t *testing.T) {
	const key, scn = "todoListAccess", "add-todo-P1"
	p := emptyListKit(t, func(doc map[string]any) {
		o := opOf(t, doc, "todoListAccess", "RecordTodo")
		o["error"] = false
		delete(o, "result")
	})
	r := witnessOf(t, p, key)
	if _, ok := r.Holes[ExpectHole(scn, 1)].(Succeeds); !ok {
		t.Fatalf("RecordTodo's expect = %+v, want Succeeds (void, infallible)", r.Holes[ExpectHole(scn, 1)])
	}
	if fs := discOnly(checkRecord(t, p, key, r, CheckOptions{})); len(fs) != 0 {
		t.Fatalf("DISC findings = %s, want none: the effect probe kills RecordTodo", renderFindings(fs))
	}
	f := formOf(t, p, key)
	if !killed(f, r, IncompleteScenarios(f, r), "RecordTodo") {
		t.Fatal("killed(RecordTodo) = false, want true (k3)")
	}
	delete(r.Holes, EffectHole(scn, 1))
	if killed(f, r, IncompleteScenarios(f, r), "RecordTodo") {
		t.Fatal("killed(RecordTodo) without its probe = true, want false: Succeeds kills nothing")
	}
}

// k3 counts an effect probe only when it can tell the null from the real step: a probe that reads the
// step's own result (or its own probe's) is lowered with no differential (testgen's stepProbe), so under
// the null it reads with a zero id and can pass. Static DISC does not count it, as the runtime run does
// not (final-review F7 b).
func TestDisc_ProbeOfTheStepsOwnResultDoesNotKill(t *testing.T) {
	probeOpt := Option{ID: "probe:store.Read", Discharge: ProbeVia{Component: "store", Op: "Read"},
		Holes: []Hole{newHole("s-P1/s2/effect/in/id", HoleKindInput, []FillKind{FillLiteral, FillRef})}}
	effect := newHole(EffectHole("s-P1", 2), HoleKindEffect, []FillKind{FillChoose})
	effect.Options = []Option{probeOpt}
	st := StepForm{Seq: 2, Op: "Write", Expect: newHole(ExpectHole("s-P1", 2), HoleKindExpect, []FillKind{FillSucceeds}), Effect: &effect}
	with := func(in Fill) TestPlanRecord {
		return TestPlanRecord{Holes: map[HoleID]Fill{
			st.Expect.ID: Succeeds{},
			effect.ID:    Choose{Option: probeOpt.ID, Holes: map[HoleID]Fill{"s-P1/s2/effect/in/id": in}},
		}}
	}
	own := Ref{Target: refTargetID(StepResult{Seq: 2}, []PathSeg{Member{Name: "id"}})}
	ownProbe := Ref{Target: refTargetID(ProbeResult{Seq: 2, N: 1}, []PathSeg{Member{Name: "id"}})}
	earlier := Ref{Target: refTargetID(StepResult{Seq: 1}, []PathSeg{Member{Name: "id"}})}
	for name, c := range map[string]struct {
		in   Fill
		kill bool
	}{
		"a literal":                {lit(`"t1"`), true},
		"an earlier step's result": {earlier, true},
		"the step's own result":    {own, false},
		"the step's own probe's":   {ownProbe, false},
		"a setup call's result":    {Ref{Target: refTargetID(SetupResult{Index: 1}, []PathSeg{Member{Name: "id"}})}, true},
	} {
		if got := stepKillsOp(PlanForm{}, with(c.in), st); got != c.kill {
			t.Errorf("probe input %s: k3 kills = %v, want %v", name, got, c.kill)
		}
	}
}

// k4: a browser reply observing only the gesture's own control state (the box it just checked) holds
// under the null; any other observation kills.
func TestDisc_BrowserControlStateDoesNotKill(t *testing.T) {
	const key, scn = "webApp", "request-P1"
	p := controlKit(t)
	urgent := methodcheck.UITarget{Element: "urgent"}
	r := witnessOf(t, p, key)
	r.Holes[ActHole(scn, 1)] = UIActions{Items: []methodcheck.UIAction{methodcheck.UICheck{Target: urgent}}}
	r.Holes[ReplyHole(scn, 1, "r")] = UIObservations{Items: []methodcheck.UIObservable{methodcheck.UIChecked{Target: urgent}}}
	kills := withCode(checkRecord(t, p, key, r, CheckOptions{}), CodeDiscKill)
	if len(kills) != 1 {
		t.Fatalf("DISC/kill = %s, want one on AddRequest", renderFindings(kills))
	}
	assertPlanFinding(t, kills[0], CodeDiscKill, ExpectHole(scn, 1))
	if !strings.Contains(kills[0].Message(), "AddRequest") {
		t.Fatalf("message %q: want it to name AddRequest", kills[0].Message())
	}
	if !slices.ContainsFunc(kills[0].Remedies(), func(rem Remedy) bool { fh, ok := rem.(FillHole); return ok && fh.Hole == ReplyHole(scn, 1, "r") }) {
		t.Fatalf("remedies %+v: want a FillHole on the reply", kills[0].Remedies())
	}
	status := methodcheck.UITarget{Element: "request-status"}
	cases := []struct {
		name  string
		act   methodcheck.UIAction
		obs   methodcheck.UIObservable
		kills bool
	}{
		// The gesture's own state, which the web null leaves true (6.3 review, reproduced): no kill.
		{"click a box, observe it checked", methodcheck.UIClick{Target: urgent}, methodcheck.UIChecked{Target: urgent}, false},
		{"navigate, observe the URL", methodcheck.UINavigate{Route: "#/"}, methodcheck.UIURL{Route: "#/"}, false},
		{"check a box, observe its focus", methodcheck.UICheck{Target: urgent}, methodcheck.UIFocused{Target: urgent}, false},
		{"check a box, observe it unchecked", methodcheck.UICheck{Target: urgent}, methodcheck.UIUnchecked{Target: urgent}, false},
		// What the server confirms: another element's state.
		{"check a box, observe the status text", methodcheck.UICheck{Target: urgent}, methodcheck.UIText{Target: status, Text: "requested"}, true},
		{"navigate, observe an element", methodcheck.UINavigate{Route: "#/"}, methodcheck.UIText{Target: status, Text: "requested"}, true},
		// ESCALATED to the founder (6.3 review): a static observation of an untouched element kills as
		// SPEC §5.11 reads today, though the null may leave it true. Pinned until the founder rules.
		{"check a box, observe another element visible", methodcheck.UICheck{Target: urgent}, methodcheck.UIVisible{Target: status}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r.Holes[ActHole(scn, 1)] = UIActions{Items: []methodcheck.UIAction{c.act}}
			r.Holes[ReplyHole(scn, 1, "r")] = UIObservations{Items: []methodcheck.UIObservable{c.obs}}
			fs := checkRecord(t, p, key, r, CheckOptions{})
			if got := len(withCode(fs, CodeDiscKill)) == 0; got != c.kills || len(fs) != len(withCode(fs, CodeDiscKill)) {
				t.Fatalf("findings = %s, want a kill: %v (and no other finding)", renderFindings(fs), c.kills)
			}
		})
	}
}

// k4 at design and in the witness reads the same rule (killGesture): a design with two elements admits
// a killing reply, and the witness writes it (a click on one, the text of another); a design whose only
// observable is the URL it navigates to admits none, and DISC-E says so for an op nothing else kills.
func TestDisc_K4DesignAndWitnessAgree(t *testing.T) {
	const key, scn = "webApp", "request-P1"
	p := controlKit(t)
	if fs := Unsatisfiable(p, ContractScope{Contract: key}); len(fs) != 0 {
		t.Fatalf("Unsatisfiable = %s, want none", renderFindings(fs))
	}
	r := witnessOf(t, p, key)
	act := r.Holes[ActHole(scn, 1)].(UIActions).Items
	obs := r.Holes[ReplyHole(scn, 1, "r")].(UIObservations).Items
	if !slices.ContainsFunc(obs, func(o methodcheck.UIObservable) bool { return !ownState(act, o) }) {
		t.Fatalf("witness acts %+v and observes %+v: its reply kills nothing", act, obs)
	}
	if fs := discOnly(checkRecord(t, p, key, r, CheckOptions{})); len(fs) != 0 {
		t.Fatalf("Check(witness) DISC = %s, want none", renderFindings(fs))
	}

	// One element: the witness navigates to the entry route and observes the element, which kills.
	oneEl := loadKitJSON(t, "browser_surface.json", func(doc map[string]any) {
		for _, op := range []string{"AddRequest", "CancelRequest"} {
			o := opOf(t, doc, "webApp", op)
			o["error"] = false
			delete(o, "result")
		}
	})
	r = witnessOf(t, oneEl, key)
	if _, isNav := r.Holes[ActHole(scn, 1)].(UIActions).Items[0].(methodcheck.UINavigate); !isNav {
		t.Fatalf("witness act on a one-element design = %+v, want a navigate", r.Holes[ActHole(scn, 1)])
	}
	if fs := discOnly(checkRecord(t, oneEl, key, r, CheckOptions{})); len(fs) != 0 {
		t.Fatalf("one element: Check(witness) DISC = %s, want none", renderFindings(fs))
	}

	// No element: the only observation is the URL the gesture navigates to.
	bare := loadKitJSON(t, "browser_surface.json", func(doc map[string]any) {
		for _, op := range []string{"AddRequest", "CancelRequest"} {
			o := opOf(t, doc, "webApp", op)
			o["error"] = false
			delete(o, "result")
		}
		screen := doc["phaseArtifacts"].(map[string]any)["uiDesign"].(map[string]any)["webApp"].(map[string]any)["screens"].([]any)[0].(map[string]any)
		screen["elements"] = []any{}
	})
	fs := withCode(Unsatisfiable(bare, ContractScope{Contract: key}), CodeDiscNoKill)
	if len(fs) != 2 {
		t.Fatalf("DISC-E/no-kill = %s, want one per op (AddRequest, CancelRequest)", renderFindings(fs))
	}
	if _, err := Witness(bare, key); err == nil {
		t.Fatal("Witness of a design admitting no kill succeeded, want ErrUnsatisfiable")
	}
	if _, _, ok := killGesture(surfaceDesigns(newDesign(bare), key), "#/"); ok {
		t.Fatal("killGesture on a design without elements = ok")
	}
	nav := []methodcheck.UIAction{methodcheck.UINavigate{Route: "#/a"}}
	if !ownState(nav, methodcheck.UIURL{Route: "#/a"}) || ownState(nav, methodcheck.UIURL{Route: "#/b"}) {
		t.Fatal("ownState: the URL a navigate went to is own state, another URL (a redirect) is not")
	}
	// Two distinct elements: a click on one, the text of the other. One design found twice (under two names
	// of its surface) still has one element: it admits a navigate, not a click on itself.
	twoEls := []methodcheck.UIDesignRecord{{Screens: []methodcheck.UIScreen{{Route: "#/", Elements: []methodcheck.UIElement{{ID: "x"}, {ID: "y"}}}}}}
	if a, el, ok := killGesture(twoEls, ""); !ok || el != "y" || !reflect.DeepEqual(a, methodcheck.UIAction(methodcheck.UIClick{Target: methodcheck.UITarget{Element: "x"}})) {
		t.Fatalf("killGesture(two elements) = %+v %q %v, want a click on x and the text of y", a, el, ok)
	}
	once := methodcheck.UIDesignRecord{Screens: []methodcheck.UIScreen{{Route: "#/", Elements: []methodcheck.UIElement{{ID: "only"}}}}}
	if a, _, ok := killGesture([]methodcheck.UIDesignRecord{once, once}, "#/entry"); !ok || !reflect.DeepEqual(a, methodcheck.UIAction(methodcheck.UINavigate{Route: "#/entry"})) {
		t.Fatalf("killGesture(one design twice, entry) = %+v %v, want a navigate to the entry route", a, ok)
	}
	single := []methodcheck.UIDesignRecord{{Screens: []methodcheck.UIScreen{{Route: "#/", Elements: []methodcheck.UIElement{{ID: "only"}}}}}}
	a, el, ok := killGesture(single, "")
	if !ok || el != "only" || ownState([]methodcheck.UIAction{a}, methodcheck.UIText{Target: methodcheck.UITarget{Element: el}}) {
		t.Fatalf("killGesture(one element) = %+v %q %v, want a navigate and that element", a, el, ok)
	}
}

// A Separate pair asserting the same values at and after the separating step is DISC/separate, the
// plan's, at the later scenario's step.
func TestDisc_SeparateEqualAssertionsFinding(t *testing.T) {
	const key, granted, refused = "policyEngine", "request-access-P1", "request-access-P2"
	p := loadKit(t, "engine_zero_refusal.json")
	r := witnessOf(t, p, key)
	r.Holes[ExpectHole(granted, 1)] = returnsOf(`{"permitted":true}`)
	r.Holes[ExpectHole(refused, 1)] = returnsOf(`{"permitted":true}`)
	fs := checkRecord(t, p, key, r, CheckOptions{})
	f := onlyFinding(t, fs, CodeDiscSeparateFill, ExpectHole(refused, 1))
	for _, want := range []string{granted, refused, "d1"} {
		if !strings.Contains(f.Message(), want) {
			t.Fatalf("message %q: want it to name %s", f.Message(), want)
		}
	}
	if rs := f.Remedies(); len(rs) != 1 || rs[0].(FillHole).Hole != ExpectHole(refused, 1) {
		t.Fatalf("remedies %+v, want exactly a FillHole on %s (the later scenario's)", rs, ExpectHole(refused, 1))
	}
	// A Fails against a Returns differs: Separate falls back to Fails where the result cannot vary.
	sep := Separate{A: granted, B: refused, Decision: "d1", From: 1}
	form := formOf(t, p, key)
	if separated(form, r, IncompleteScenarios(form, r), sep) {
		t.Fatal("separated(equal) = true")
	}
	r.Holes[ExpectHole(refused, 1)] = returnsOf(`{"permitted":false}`)
	if !separated(form, r, IncompleteScenarios(form, r), sep) {
		t.Fatal("separated(true vs false) = false")
	}
}

// ---- carry-over rulings ----

// The plan evaluator and DISC-E agree (carry 1): wherever the design admits a kill and a separation,
// the witness the design builds is one the plan evaluator accepts.
func TestDisc_AgreesWithDesign(t *testing.T) {
	fx := witnessFixtures(t)
	checked := 0
	for _, name := range sortedKeys(fx) {
		p := fx[name]
		for _, key := range sortedKeys(p.ServiceContracts) {
			if slices.ContainsFunc(Unsatisfiable(p, ContractScope{Contract: key}), func(f Finding) bool { return f.Family == DISCE }) {
				continue
			}
			r, err := Witness(p, key)
			if err != nil {
				continue // another family's gap: no plan to judge
			}
			if fs := discOnly(checkRecord(t, p, key, r, CheckOptions{})); len(fs) > 0 {
				t.Errorf("%s/%s: DISC-E is clean but Check(witness) = %s", name, key, renderFindings(fs))
			}
			checked++
		}
	}
	if checked < 20 {
		t.Fatalf("only %d contracts checked: vacuous", checked)
	}
}

// k1 requires a reachable failure (carry 3, ruled in RUN-047 review round 4): a declared error alone is
// no failure branch. RecordTodo declares an error and no step on it can honestly fail (no decision it
// affects refuses there, it takes no minted id, the env offers no failNext on it), so the witness expects
// it to succeed, with no Fails and no environment step, and DISC-E and the witness agree (failCauseAt).
// A Fails a plan writes is still judged as k1 by stepKillsOp: Check steers by its remedies (no Fails is
// offered on such a step: TestK1_PlanRemedyOffersNoFailsOnASuccessPath), it does not refuse one.
func TestDisc_K1RequiresAReachableFailure(t *testing.T) {
	const key, scn = "todoListAccess", "add-todo-P1"
	p := emptyListKit(t, nil)
	r := witnessOf(t, p, key)
	if _, fails := r.Holes[ExpectHole(scn, 1)].(Fails); fails || len(r.Holes[EnvHole(scn)].(Env).Steps) != 0 {
		t.Fatalf("witness: expect %+v env %+v, want no Fails and no environment step", r.Holes[ExpectHole(scn, 1)], r.Holes[EnvHole(scn)])
	}
	u, err := newUnsat(newDesign(p), key, true)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := u.failCauseAt(StepRef{Scenario: scn, Seq: 1}); c != noFail {
		t.Fatalf("failCauseAt(%s/s1) = %v, want noFail", scn, c)
	}
	// A plan's own Fails is still credited as k1 (the evaluator judges what is written).
	r.Holes[ExpectHole(scn, 1)] = Fails{Code: "Unavailable"}
	delete(r.Holes, EffectHole(scn, 1))
	f := formOf(t, p, key)
	sf, _ := scenarioFormOf(f, scn)
	if !stepKillsOp(f, r, sf.Steps[0]) {
		t.Fatal("stepKillsOp(RecordTodo) with a written Fails = false, want true")
	}
}

// ---- the evaluator over hand-made forms ----

// synthForm is two scenarios a and b, each with a step on op X at every seq of steps (its replies
// copied, re-keyed to the scenario), whose expect takes Returns over schema "r" ({n: integer}, required).
// Its digest is one no hand-made record answers (their FormDigest is ""), so the evaluator judges each
// record whole, partial answers included: a partial fill of the current form is incomplete
// (IncompleteScenarios), which these tests of the per-assertion evaluator do not exercise.
func synthForm(steps ...StepForm) PlanForm {
	f := PlanForm{Digest: "synth", Schemas: map[SchemaKey]json.RawMessage{"r": json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"]}`)}}
	for _, scn := range []string{"a", "b"} {
		sf := ScenarioForm{ID: scn}
		for _, st := range steps {
			s := StepForm{Seq: st.Seq, Op: "X", Expect: Hole{ID: ExpectHole(scn, st.Seq), Kind: HoleKindExpect, Accepts: []FillKind{FillReturns}, Schema: "r"}}
			for _, h := range st.Replies {
				h.ID = ReplyHole(scn, st.Seq, "r")
				s.Replies = append(s.Replies, h)
			}
			sf.Steps = append(sf.Steps, s)
		}
		f.Scenarios = append(f.Scenarios, sf)
	}
	return f
}

func TestDisc_SeparatedReadsFromTheSeparatingStepOnly(t *testing.T) {
	f := synthForm(StepForm{Seq: 1}, StepForm{Seq: 2})
	sep := Separate{A: "a", B: "b", Decision: "d", From: 2}
	r := TestPlanRecord{Holes: map[HoleID]Fill{
		ExpectHole("a", 1): returnsOf(`{"n":1}`), ExpectHole("b", 1): returnsOf(`{"n":2}`), // before From
		ExpectHole("a", 2): returnsOf(`{"n":3}`), ExpectHole("b", 2): returnsOf(`{"n":3}`),
	}}
	if separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("a difference before From separates, want not: the decision is read at From")
	}
	delete(r.Holes, ExpectHole("b", 2))
	r.Holes[ExpectHole("a", 2)] = returnsOf(`{"n":4}`)
	if separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("an assertion B lacks separates, want not: undecidable")
	}
	r.Holes[ExpectHole("b", 2)] = returnsOf(`{"n":5}`)
	if !separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("different values at From do not separate")
	}
}

// Separate is read under subset semantics (the 6.3 erratum to §5.11's "differ as JSON values"): two
// assertions separate only when no one outcome satisfies both.
func TestDisc_SeparateNeedsAConflict(t *testing.T) {
	urgent := methodcheck.UITarget{Element: "urgent"}
	status := methodcheck.UITarget{Element: "status"}
	obs := func(os ...methodcheck.UIObservable) UIObservations { return UIObservations{Items: os} }
	cases := []struct {
		name     string
		a, b     Fill
		conflict bool
	}{
		// The three reproduced vacuous pairs: one outcome satisfies both.
		{"a superset", returnsOf(`{"permitted":true}`), returnsOf(`{"permitted":true,"reason":"x"}`), false},
		{"an added member", returnsOf(`{"a":{"b":1}}`), returnsOf(`{"a":{"b":1,"c":2}}`), false},
		{"a reordered observation list", obs(methodcheck.UIChecked{Target: urgent}, methodcheck.UIText{Target: status, Text: "ok"}),
			obs(methodcheck.UIText{Target: status, Text: "ok"}, methodcheck.UIChecked{Target: urgent}), false},
		{"observations of different elements", obs(methodcheck.UIChecked{Target: urgent}), obs(methodcheck.UIText{Target: status, Text: "ok"}), false},
		{"hidden and absent", obs(methodcheck.UIHidden{Target: status}), obs(methodcheck.UIAbsent{Target: status}), false},
		{"two successes", Succeeds{}, Succeeds{}, false},
		{"the same error", Fails{Code: "x"}, Fails{Code: "x"}, false},
		// Round 2: as the generated comparators match (errorHasCode: the text contains the code or a
		// kind's wire code; toHaveText: whitespace normalized; toHaveURL: a bare path takes any query).
		{"one code containing the other", Fails{Code: "invalid"}, Fails{Code: "invalid title"}, false},
		{"a kind and its wire code", Fails{Code: "NotFound"}, Fails{Code: "not_found"}, false},
		{"a kind and a code holding its wire code", Fails{Code: "NotFound"}, Fails{Code: "list not_found"}, false},
		{"texts that differ in whitespace", obs(methodcheck.UIText{Target: status, Text: " Hello \n world"}), obs(methodcheck.UIText{Target: status, Text: "Hello world"}), false},
		{"a bare path and its query", obs(methodcheck.UIURL{Route: "/a"}), obs(methodcheck.UIURL{Route: "/a?x=1"}), false},
		{"a bare path and an absolute URL of it", obs(methodcheck.UIURL{Route: "/a"}), obs(methodcheck.UIURL{Route: "http://h/a#f"}), false},
		{"absent and none counted", obs(methodcheck.UIAbsent{Target: status}), obs(methodcheck.UICount{Target: status, N: 0}), false},
		{"absent and another element's text", obs(methodcheck.UIAbsent{Target: status}), obs(methodcheck.UIText{Target: urgent, Text: "x"}), false},
		// True conflicts.
		{"two error kinds", Fails{Code: "NotFound"}, Fails{Code: "Unauthorized"}, true},
		{"a bare path and another path's query", obs(methodcheck.UIURL{Route: "/a"}), obs(methodcheck.UIURL{Route: "/b?x=1"}), true},
		{"two queries", obs(methodcheck.UIURL{Route: "/a?x=1"}), obs(methodcheck.UIURL{Route: "/a?x=2"}), true},
		{"absent and its text", obs(methodcheck.UIAbsent{Target: status}), obs(methodcheck.UIText{Target: status, Text: "x"}), true},
		{"absent and its check", obs(methodcheck.UIAbsent{Target: urgent}), obs(methodcheck.UIChecked{Target: urgent}), true},
		{"absent and its focus", obs(methodcheck.UIAbsent{Target: urgent}), obs(methodcheck.UIFocused{Target: urgent}), true},
		{"absent and some counted", obs(methodcheck.UIAbsent{Target: status}), obs(methodcheck.UICount{Target: status, N: 1}), true},
		{"a scalar at a shared member", returnsOf(`{"permitted":true}`), returnsOf(`{"permitted":false,"reason":"x"}`), true},
		{"an array of another length", returnsOf(`{"todos":[1]}`), returnsOf(`{"todos":[1,2]}`), true},
		{"an array element", returnsOf(`[1,2]`), returnsOf(`[1,3]`), true},
		{"another kind", returnsOf(`{"a":{"b":1}}`), returnsOf(`{"a":[1]}`), true},
		{"a success against a Fails", Succeeds{}, Fails{Code: "x"}, true},
		{"a Returns against a Fails", Fails{Code: "x"}, returnsOf(`{"a":1}`), true},
		{"two error codes", Fails{Code: "x"}, Fails{Code: "y"}, true},
		// Fails separate only by codes the callee declares (F1 c): a code it does not declare, or a kind
		// beside a modelled code, may be the very error the other names.
		{"an undeclared code", Fails{Code: "x"}, Fails{Code: "undeclared"}, false},
		{"one box in two states", obs(methodcheck.UIChecked{Target: urgent}), obs(methodcheck.UIUnchecked{Target: urgent}), true},
		{"one element's two texts", obs(methodcheck.UIText{Target: status, Text: "a"}), obs(methodcheck.UIText{Target: status, Text: "b"}), true},
		{"shown and absent", obs(methodcheck.UIVisible{Target: status}), obs(methodcheck.UIAbsent{Target: status}), true},
		{"focus on two elements", obs(methodcheck.UIFocused{Target: status}), obs(methodcheck.UIFocused{Target: urgent}), true},
		{"two URLs", obs(methodcheck.UIURL{Route: "#/a"}), obs(methodcheck.UIURL{Route: "#/b"}), true},
		{"two counts", obs(methodcheck.UICount{Target: status, N: 1}), obs(methodcheck.UICount{Target: status, N: 2}), true},
	}
	declared := []string{"x", "y", "invalid", "invalid title", "NotFound", "not_found", "list not_found", "Unauthorized"}
	for _, c := range cases {
		if got := fillsConflict(declared, c.a, c.b); got != c.conflict {
			t.Errorf("%s: fillsConflict = %v, want %v", c.name, got, c.conflict)
		}
		if got := fillsConflict(declared, c.b, c.a); got != c.conflict {
			t.Errorf("%s (swapped): fillsConflict = %v, want %v", c.name, got, c.conflict)
		}
	}
	if fillsConflict(declared, returnsOf(`{"a":1}`), nil) || fillsConflict(declared, nil, Fails{Code: "x"}) {
		t.Error("an absent assertion conflicts, want not: undecidable")
	}

	// In Check: a superset refused, a true conflict admitted, and the remedy asks for a conflict.
	const key, granted, refused = "policyEngine", "request-access-P1", "request-access-P2"
	p := loadKitJSON(t, "engine_zero_refusal.json", func(doc map[string]any) {
		props := opOf(t, doc, "policyEngine", "Evaluate")["result"].(map[string]any)["properties"].(map[string]any)
		props["reason"] = map[string]any{"type": "string"}
	})
	r := witnessOf(t, p, key)
	r.Holes[ExpectHole(granted, 1)] = returnsOf(`{"permitted":true}`)
	r.Holes[ExpectHole(refused, 1)] = returnsOf(`{"permitted":true,"reason":"policy"}`)
	f := onlyFinding(t, checkRecord(t, p, key, r, CheckOptions{}), CodeDiscSeparateFill, ExpectHole(refused, 1))
	if c := f.Remedies()[0].(FillHole).Constraint; !strings.Contains(c, "conflicts with "+granted) {
		t.Fatalf("remedy %q: want it to ask for an outcome that conflicts with %s's", c, granted)
	}
	r.Holes[ExpectHole(refused, 1)] = returnsOf(`{"permitted":false,"reason":"policy"}`)
	if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("a conflicting pair: %s, want none", renderFindings(fs))
	}
}

// The witness's error codes are declared codes (the callee's error model's, else its layer's kinds), and
// two variants separate by their codes only where those codes conflict: a callee with one code separates
// nothing by its error.
func TestDisc_WitnessFailCodesConflict(t *testing.T) {
	codes := []string{"Gone", "Taken"}
	for v := range 5 {
		if c := failCode(codes, v); !slices.Contains(codes, c) {
			t.Fatalf("failCode(%v, %d) = %q, want a declared code", codes, v, c)
		}
	}
	if !failCodesConflict(codes, 0, 1) || failCodesConflict(codes, 0, 2) {
		t.Fatal("two declared codes: variants 0,1 conflict and 0,2 (one code) do not")
	}
	if failCodesConflict([]string{"Denied"}, 0, 1) || failCodesConflict(nil, 0, 1) {
		t.Fatal("one code (or none) separates no pair")
	}
	if failCodesConflict([]string{"NotFound", "TodoNotFound"}, 0, 1) {
		t.Fatal("a code containing another is no conflict (codesConflict)")
	}
	// A pair separated only by Fails (RUN-039's engine with an error and a result that cannot vary):
	// DISC-E clean, and the witness separates it with two of the Engine's kinds.
	errorOnly := func(doc map[string]any) {
		o := opOf(t, doc, "policyEngine", "Evaluate")
		o["error"] = true
		o["result"] = map[string]any{"type": "object", "properties": map[string]any{"permitted": map[string]any{"const": true}}, "required": []any{"permitted"}}
	}
	p := loadKitJSON(t, "engine_zero_refusal.json", errorOnly)
	if fs := Unsatisfiable(p, ContractScope{Contract: "policyEngine"}); len(fs) != 0 {
		t.Fatalf("Unsatisfiable = %s, want none", renderFindings(fs))
	}
	r := witnessOf(t, p, "policyEngine")
	if fs := checkRecord(t, p, "policyEngine", r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("Check(witness) = %s, want none", renderFindings(fs))
	}
	// The same pair over an error model of one code cannot separate: DISC-E says so.
	p = loadKitJSON(t, "engine_zero_refusal.json", func(doc map[string]any) {
		errorOnly(doc)
		sc := doc["serviceContracts"].(map[string]any)["policyEngine"].(map[string]any)
		defs, _ := sc["$defs"].(map[string]any)
		if defs == nil {
			defs = map[string]any{}
			sc["$defs"] = defs
		}
		defs["PolicyError"] = map[string]any{"type": "object", "properties": map[string]any{"kind": map[string]any{"type": "string", "enum": []any{"Denied"}}}, "required": []any{"kind"}}
		sc["errorModel"] = map[string]any{"def": "PolicyError", "discriminator": "kind"}
		sc["errorKinds"] = map[string]any{"Denied": "InvalidInput"}
	})
	if fs := withCode(Unsatisfiable(p, ContractScope{Contract: "policyEngine"}), CodeDiscSeparate); len(fs) == 0 {
		t.Fatal("a pair separated only by an error of one declared code: DISC-E silent, want DISC/separate")
	}
}

// A pair whose only route to separation is choosing between two probes that each answer one value
// cannot separate: DISC-E says so (probesCanDiffer counts one probe's varying outcome, never two probes).
func TestDisc_TwoFlatProbesDoNotSeparateAtDesign(t *testing.T) {
	p := twoFlatProbesKit(t)
	fs := withCode(Unsatisfiable(p, ContractScope{Contract: "todoListAccess"}), CodeDiscSeparate)
	if len(fs) != 1 {
		t.Fatalf("DISC-E/separate = %s, want one for show-list-P1/P2", renderFindings(fs))
	}
	// An undeclared probe is a read to come, which can be designed to vary: DISC-E and the witness read
	// one predicate.
	if !probeOutcomeVaries(newDesign(p), ProbeVia{Component: "todo-list-access", Op: "NotYetDeclared"}, 0, 1) {
		t.Fatal("an undeclared probe's outcome cannot vary, want it can")
	}
}

// One design found under several names of its surface is listed once, so a remedy naming the design's
// elements names each once.
func TestDisc_SurfaceDesignListedOnce(t *testing.T) {
	const key, scn = "webApp", "request-P1"
	p := controlKit(t)
	if ds := surfaceDesigns(newDesign(p), key); len(ds) != 1 {
		t.Fatalf("surfaceDesigns = %d designs, want 1", len(ds))
	}
	r := witnessOf(t, p, key)
	r.Holes[ReplyHole(scn, 1, "r")] = UIObservations{Items: []methodcheck.UIObservable{methodcheck.UIText{Target: methodcheck.UITarget{Element: "nope"}, Text: "x"}}}
	f := onlyFinding(t, checkRecord(t, p, key, r, CheckOptions{}), CodeValueUITarget, ReplyHole(scn, 1, "r"))
	if c := f.Remedies()[0].(FillHole).Constraint; strings.Count(c, "request-status (") != 1 {
		t.Fatalf("remedy %q: want each element named once", c)
	}
}

// A pair separates on one probe's two expectations: two different probes do not separate on their own.
func TestDisc_DifferentProbesDoNotSeparate(t *testing.T) {
	probe := func(id OptionID, scn string) Option {
		return Option{ID: id, Holes: []Hole{{ID: EffectHole(scn, 1) + "/expect", Kind: HoleKindExpect}}}
	}
	f := synthForm(StepForm{Seq: 1})
	for i, scn := range []string{"a", "b"} {
		eff := Hole{ID: EffectHole(scn, 1), Kind: HoleKindEffect, Accepts: []FillKind{FillChoose}, Options: []Option{probe("probe:x.P", scn), probe("probe:x.Q", scn)}}
		f.Scenarios[i].Steps[0].Effect = &eff
	}
	choose := func(scn string, o OptionID, val string) Choose {
		return Choose{Option: o, Holes: map[HoleID]Fill{EffectHole(scn, 1) + "/expect": returnsOf(val)}}
	}
	sep := Separate{A: "a", B: "b", Decision: "d", From: 1}
	r := TestPlanRecord{Holes: map[HoleID]Fill{
		ExpectHole("a", 1): returnsOf(`{"n":1}`), ExpectHole("b", 1): returnsOf(`{"n":1}`),
		EffectHole("a", 1): choose("a", "probe:x.P", `{"v":1}`), EffectHole("b", 1): choose("b", "probe:x.Q", `{"v":2}`),
	}}
	if separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("two different probes with conflicting values separate, want not")
	}
	r.Holes[EffectHole("b", 1)] = choose("b", "probe:x.P", `{"v":2}`)
	if !separated(f, r, IncompleteScenarios(f, r), sep) {
		t.Fatal("one probe's two conflicting expectations do not separate")
	}
}

// A nested assertion an earlier phase refuses (a probe's expect inside the effect choice) holds its
// obligation back like a refused top-level hole: its finding comes first.
func TestDisc_RefusedNestedProbeExpectHoldsBackSeparate(t *testing.T) {
	const key, a, b = "messageBus", "reword-a-todo-P2", "reword-a-todo-P3"
	p := todomvc(t)
	r := witnessOf(t, p, key)
	// B separates from A only on its probe's expectation; break that expectation.
	ch := r.Holes[EffectHole(b, 1)].(Choose)
	nested := EffectHole(b, 1) + "/expect"
	ch.Holes[nested] = returnsOf(`{"bogus":true}`)
	r.Holes[EffectHole(b, 1)] = ch
	fs := checkRecord(t, p, key, r, CheckOptions{})
	if len(fs) != 1 || fs[0].Family != VALUE || fs[0].At() != Locus(HoleLocus{Hole: nested}) {
		t.Fatalf("findings = %s, want only the nested VALUE finding (no DISC/separate for %s/%s)", renderFindings(fs), a, b)
	}
}

func TestDisc_ReplyTheHarnessCannotObserveKillsNothing(t *testing.T) {
	f := synthForm(StepForm{Seq: 1, Replies: []Hole{{Kind: HoleKindReply}}}) // accepts nothing: no UI observation
	r := TestPlanRecord{Holes: map[HoleID]Fill{
		ReplyHole("a", 1, "r"): UIObservations{Items: []methodcheck.UIObservable{methodcheck.UIVisible{Target: methodcheck.UITarget{Element: "x"}}}},
	}}
	if killed(f, r, IncompleteScenarios(f, r), "X") {
		t.Fatal("an observation on a reply hole that takes none kills, want not")
	}
	f.Scenarios[0].Steps[0].Replies[0].Accepts = []FillKind{FillUIObservations}
	if !killed(f, r, IncompleteScenarios(f, r), "X") {
		t.Fatal("an observation past the gesture on an observable reply does not kill (k4)")
	}
}

// returnsKill is the one k2 predicate: undecidable, empty and null assert nothing the null fails, and a
// contract's $defs resolve its result.
func TestDisc_ReturnsKillIsDecidableNonZero(t *testing.T) {
	obj := json.RawMessage(`{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"]}`)
	for _, c := range []struct {
		schema, val string
		want        bool
	}{
		{string(obj), `{"n":1}`, true},
		{string(obj), `{"n":0}`, false},
		{string(obj), `{}`, false},
		{string(obj), `null`, false},
		{`{"type":"object"}`, `{"n":1}`, false}, // undecidable zero
	} {
		if got := returnsKill(json.RawMessage(c.schema), json.RawMessage(c.val)); got != c.want {
			t.Fatalf("returnsKill(%s, %s) = %v, want %v", c.schema, c.val, got, c.want)
		}
	}
	sc := methodcheck.ServiceContract{Defs: map[string]json.RawMessage{"V": obj}}
	op := methodcheck.ContractOperation{Result: json.RawMessage(`{"$ref":"#/$defs/V"}`)}
	if !returnsKills(sc, op, json.RawMessage(`{"n":1}`)) || returnsKills(sc, op, json.RawMessage(`{"n":0}`)) {
		t.Fatal("returnsKills over a $ref result does not resolve the contract's $defs")
	}
}

// ---- the one null model ----

func TestZeroResult_ResolvesDefsAndSaysUndecidable(t *testing.T) {
	cases := []struct{ schema, want string }{
		{`{"type":"string"}`, `""`},
		{`{"type":"array","items":{"type":"string"}}`, `null`},
		{`{"type":"object","properties":{"n":{"type":"integer"},"note":{"type":"string"}},"required":["n"]}`, `{"n":0}`},
		{`{"$ref":"#/$defs/V","$defs":{"V":{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}}}`, `{"ok":false}`},
	}
	for _, c := range cases {
		got := ZeroResult(json.RawMessage(c.schema))
		if !jsonEqual(mustJSONAny(t, json.RawMessage(got)), mustJSONAny(t, json.RawMessage(c.want))) {
			t.Fatalf("ZeroResult(%s) = %s, want %s", c.schema, got, c.want)
		}
	}
	for _, undecidable := range []string{`{"type":"object"}`, `{"oneOf":[{"type":"string"},{"type":"integer"}]}`, `{"$ref":"#/$defs/Missing"}`} {
		if got := ZeroResult(json.RawMessage(undecidable)); got != nil {
			t.Fatalf("ZeroResult(%s) = %s, want nil (undecidable)", undecidable, got)
		}
	}
}

func TestSatisfies_IsTheSubsetComparator(t *testing.T) {
	cases := []struct {
		actual, expected string
		want             bool
	}{
		{`{"a":1,"b":2}`, `{"a":1}`, true},
		{`{"a":1}`, `{"a":1,"b":2}`, false},
		{`{"a":[1,2]}`, `{"a":[1,2]}`, true},
		{`{"a":[1,2]}`, `{"a":[1]}`, false},
		{`null`, `[]`, false},
		{`0`, `0.0`, true},
		{`{"a":{"b":true,"c":1}}`, `{"a":{"b":true}}`, true},
		{`not json`, `{}`, false},
	}
	for _, c := range cases {
		if got := Satisfies(json.RawMessage(c.actual), json.RawMessage(c.expected)); got != c.want {
			t.Fatalf("Satisfies(%s, %s) = %v, want %v", c.actual, c.expected, got, c.want)
		}
	}
}

// Two spellings of one code are one code (carry 5): codes are compared lowercased with every
// non-alphanumeric dropped, so no one error separates "NotFound" from "not found" or "not_found".
func TestDisc_CodesConflictNormalizes(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"NotFound", "not found", false},
		{"not found", "NotFound", false},
		{"not_found", "Not-Found", false},
		{"NotFound", "forbidden", true},
		{"Invalid Title", "invalid", false},
		{"w1-fail", "w2-fail", true},
	} {
		if got := codesConflict(c.a, c.b); got != c.want {
			t.Errorf("codesConflict(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// A relative route resolves against "/" (carry 5): "#/" and "/#/" name one page, and a bare relative
// path is the root-relative one.
func TestDisc_URLRouteResolvesRelativeAgainstRoot(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"#/", "/#/", true},
		{"/#/", "#/", true},
		{"orders", "/orders", true},
		{"#/active", "/#/completed", false},
		{"https://app.example/#/", "#/", true},
	} {
		if got := urlCompatible(c.a, c.b); got != c.want {
			t.Errorf("urlCompatible(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// A browser step states no outcome of its own: its expect accepts nothing, so k1/k2 never kill a browser
// op (the page never returns the op's error or result). browser_surface's webApp ops have an error, which
// killed them through k1 alone; its witness is still clean, now through a reply observed past the gesture
// (k4). With every reply reduced to the gesture's own state, nothing kills the ops, and an answer at the
// expect neither is admitted nor kills.
func TestDisc_BrowserExpectNeverKills(t *testing.T) {
	const key = "webApp"
	p := loadKit(t, "browser_surface.json")
	f := formOf(t, p, key)
	r, err := Witness(p, key)
	if err != nil {
		t.Fatalf("Witness: %v", err)
	}
	if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("Check(witness) = %s, want none", renderFindings(fs))
	}
	if gaps := withCode(Unsatisfiable(p, ContractScope{Contract: key}), CodeDiscNoKill); len(gaps) != 0 {
		t.Fatalf("DISC-E = %s, want none: the design admits a killing reply", renderFindings(gaps))
	}
	entry := DefaultCapabilities(p).BrowserEntry[key]
	steps := 0
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			steps++
			if len(st.Expect.Accepts) != 0 {
				t.Fatalf("%s step %d: a browser step's expect accepts %v, want nothing", sf.ID, st.Seq, st.Expect.Accepts)
			}
			if _, answered := r.Holes[st.Expect.ID]; answered {
				t.Fatalf("%s step %d: the witness answers a browser step's expect", sf.ID, st.Seq)
			}
			killed := false
			for _, h := range st.Replies {
				if obs, ok := r.Holes[h.ID].(UIObservations); ok && slices.ContainsFunc(obs.Items, func(o methodcheck.UIObservable) bool { return !ownState(gesture(r, st), o) }) {
					killed = true
				}
				// the gesture's own state: what the page shows under the null too
				r.Holes[h.ID] = UIObservations{Items: []methodcheck.UIObservable{methodcheck.UIURL{Route: entry}}}
			}
			if !killed {
				t.Errorf("%s step %d: the witness kills no browser op through a reply past the gesture", sf.ID, st.Seq)
			}
			for _, h := range st.Inputs {
				r.Holes[h.ID] = UIActions{Items: []methodcheck.UIAction{methodcheck.UINavigate{Route: entry}}}
			}
		}
	}
	if steps == 0 {
		t.Fatal("webApp has no step; the test proves nothing")
	}
	if fs := checkRecord(t, p, key, r, CheckOptions{}); len(withCode(fs, CodeDiscKill)) == 0 {
		t.Errorf("an op whose replies observe only the gesture's own state is still killed: %s", renderFindings(fs))
	}
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			r.Holes[st.Expect.ID] = Fails{Code: "Refused"}
		}
	}
	fs := checkRecord(t, p, key, r, CheckOptions{})
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			if !slices.ContainsFunc(fs, func(x Finding) bool { return reflect.DeepEqual(x.At(), HoleLocus{Hole: st.Expect.ID}) }) {
				t.Errorf("%s step %d: an answer at a browser step's expect is admitted: %s", sf.ID, st.Seq, renderFindings(fs))
			}
		}
	}
}

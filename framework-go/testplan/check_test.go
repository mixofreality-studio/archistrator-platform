package testplan

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// ---- helpers ----

// witnessOf is the witness of contract key, which must exist.
func witnessOf(t *testing.T, p methodcheck.Project, key string) TestPlanRecord {
	t.Helper()
	r, err := Witness(p, key)
	if err != nil {
		t.Fatalf("Witness(%s): %v", key, err)
	}
	return r
}

// checkRecord runs Check over the record's wire form.
func checkRecord(t *testing.T, p methodcheck.Project, key string, r TestPlanRecord, o CheckOptions) []Finding {
	t.Helper()
	return Check(p, key, mustJSON(t, r), o)
}

// onlyFinding is the single finding of fs, which must have code and sit at hole h, owned by the plan.
func onlyFinding(t *testing.T, fs []Finding, code string, h HoleID) Finding {
	t.Helper()
	if len(fs) != 1 {
		t.Fatalf("findings = %s, want exactly one %s at %s", renderFindings(fs), code, h)
	}
	assertPlanFinding(t, fs[0], code, h)
	return fs[0]
}

// assertPlanFinding: f has code (and the family its code leads with), sits at hole h, is the plan's, and
// offers at least one plan remedy and a message.
func assertPlanFinding(t *testing.T, f Finding, code string, h HoleID) {
	t.Helper()
	fam, _, _ := strings.Cut(code, "/")
	if string(f.Family) != fam || f.Code != code || f.At() != Locus(HoleLocus{Hole: h}) || f.Owner() != Owner(ThisPlan{}) ||
		len(f.Remedies()) == 0 || f.Message() == "" {
		t.Fatalf("finding = %s at %+v owned by %T, want %s at hole %s owned by the plan", renderFindings([]Finding{f}), f.At(), f.Owner(), code, h)
	}
}

func lit(raw string) Literal { return Literal{JSON: json.RawMessage(raw)} }

const (
	lm        = "listManager"
	agentScn  = "drive-the-list-from-agent-tooling-P1"
	addScn    = "add-a-todo-P1"
	lmProbe   = OptionID("probe:list-manager.OpenList")
	lmAddTodo = OptionID("setup:list-manager.AddTodo")
)

func todomvc(t *testing.T) methodcheck.Project {
	t.Helper()
	return loadProjectFile(t, todomvcPath)
}

// ---- the brief's tests ----

// TestCheck_WitnessIsClean is the soundness anchor: no false positive on a generated witness, for every
// contract of every fixture that has one.
func TestCheck_WitnessIsClean(t *testing.T) {
	fx := witnessFixtures(t)
	checked := 0
	for _, name := range sortedKeys(fx) {
		p := fx[name]
		for _, key := range sortedKeys(p.ServiceContracts) {
			if len(Unsatisfiable(p, ContractScope{Contract: key})) > 0 {
				continue
			}
			r := witnessOf(t, p, key)
			if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) > 0 {
				t.Errorf("%s/%s: Check(witness) = %s, want none", name, key, renderFindings(fs))
			}
			checked++
		}
	}
	if checked < 20 {
		t.Fatalf("only %d contracts checked: vacuous", checked)
	}
}

func TestCheck_StaleMissingIsError(t *testing.T) {
	p := todomvc(t)
	hole := ExpectHole(addScn, 1)

	r := witnessOf(t, p, lm)
	r.FormDigest = "an-older-form"
	delete(r.Holes, hole)
	f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeStaleMissing, hole)
	if sev := f.ToMethodcheck().Severity; sev != methodcheck.SeverityError {
		t.Fatalf("STALE/missing severity = %v, want Error", sev)
	}
	if !reflect.DeepEqual(f.Remedies()[0].(FillHole).Hole, hole) {
		t.Fatalf("remedy = %+v, want FillHole of %s", f.Remedies(), hole)
	}

	// The same hole missing from a fill of the current form is the shape phase's.
	r = witnessOf(t, p, lm)
	delete(r.Holes, hole)
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueShape, hole)
}

func TestCheck_StaleExtraIsWarning(t *testing.T) {
	p := todomvc(t)
	ghost := ExpectHole("a-scenario-that-is-gone-P1", 1)

	r := witnessOf(t, p, lm)
	r.FormDigest = "an-older-form"
	r.Holes[ghost] = Succeeds{}
	f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeStaleExtra, ghost)
	if sev := f.ToMethodcheck().Severity; sev != methodcheck.SeverityWarning {
		t.Fatalf("STALE/extra severity = %v, want Warning", sev)
	}

	// An extra hole in a fill of the current form is the shape phase's, and an Error.
	r = witnessOf(t, p, lm)
	r.Holes[ghost] = Succeeds{}
	f = onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueShape, ghost)
	if sev := f.ToMethodcheck().Severity; sev != methodcheck.SeverityError {
		t.Fatalf("extra hole on the current form: severity = %v, want Error", sev)
	}
}

func TestCheck_StringEncodedJSONRefused(t *testing.T) {
	p := loadKit(t, "first_stimulus_minted.json")
	editOps(p, lm, func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		for i := range ops {
			if ops[i].Name == "SaveList" {
				ops[i].Params[0].Schema = json.RawMessage(`{"type":"object","properties":{"a":{"type":"integer"}},"required":["a"]}`)
			}
		}
		return ops
	})
	hole := InputHole("save-list-P1", 1, "list")
	r := witnessOf(t, p, lm)
	if _, ok := r.Holes[hole]; !ok {
		t.Fatalf("the witness has no hole %s", hole)
	}

	r.Holes[hole] = lit(`"{\"a\":1}"`)
	f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueSchema, hole)
	if !strings.Contains(f.Message(), "/a") || !strings.Contains(f.Message(), "string") {
		t.Fatalf("message %q: want it to say the value is a JSON-in-a-string and name /a", f.Message())
	}

	// A violation inside the value names its JSON pointer.
	r.Holes[hole] = lit(`{"a":"one"}`)
	f = onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueSchema, hole)
	if !strings.Contains(f.Message(), `"/a"`) {
		t.Fatalf("message %q: want the pointer \"/a\"", f.Message())
	}
}

func TestCheck_RefNotInCatalogRefused(t *testing.T) {
	p := todomvc(t)
	hole := InputHole(agentScn, 2, "owner")
	r := witnessOf(t, p, lm)
	r.Holes[hole] = Ref{Target: "s3.result.todo.id"}
	f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueRefTarget, hole)
	if !strings.Contains(f.Message(), "s3.result.todo.id") {
		t.Fatalf("message %q: want it to name the target", f.Message())
	}

	// A listed target is clean.
	r.Holes[hole] = Ref{Target: "s1.result.todo.id"}
	if fs := checkRecord(t, p, lm, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("a listed target: %s", renderFindings(fs))
	}
}

func TestCheck_EmptyReturnsRefused(t *testing.T) {
	p := todomvc(t)
	hole := ExpectHole(addScn, 1)
	r := witnessOf(t, p, lm)
	r.Holes[hole] = Returns{Value: json.RawMessage(`{}`)}
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueEmptyReturns, hole)

	// A non-empty Returns that breaks the result's schema is VALUE/schema; required members are not
	// required of a subset.
	r.Holes[hole] = Returns{Value: json.RawMessage(`{"outcome":"exploded"}`)}
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueSchema, hole)
	r.Holes[hole] = Returns{Value: json.RawMessage(`{"outcome":"added"}`)}
	if fs := checkRecord(t, p, lm, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("a subset of the result: %s", renderFindings(fs))
	}
	// The schema is closed, as FormSchema closes it: a member the result does not have is refused.
	r.Holes[hole] = Returns{Value: json.RawMessage(`{"outcome":"added","bogus":1}`)}
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueSchema, hole)
}

// Fails on an op that declares no error is outside its error model, a Fails must name a code, and the
// code is one the callee fails with (TestCheck_FailsCodeIsTheCalleesErrorModel): listManager's
// "notAdded" is no ListError code and no Manager kind; Refused is.
func TestCheck_FailsCodeOutsideErrorModel(t *testing.T) {
	p := todomvc(t)
	const bus = "messageBus"
	hole := ExpectHole(addScn, 1)
	r := witnessOf(t, p, bus)
	r.Holes[hole] = Fails{Code: "boom"}
	onlyFinding(t, checkRecord(t, p, bus, r, CheckOptions{}), CodeValueFailsCode, hole)

	r = witnessOf(t, p, lm)
	r.Holes[hole] = Fails{Code: ""}
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueFailsCode, hole)
	r.Holes[hole] = Fails{Code: "notAdded"}
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueFailsCode, hole)
	r.Holes[hole] = Fails{Code: "Refused"}
	if fs := checkRecord(t, p, lm, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("Fails with a declared code on an op with an error: %s", renderFindings(fs))
	}
}

// The form never offers the step's own op as a probe (an effect is owed by a write, a probe is a read),
// so a probe of it is a forged option; probe-self is named before illegal-option because it says why.
func TestCheck_ProbeSelfRefused(t *testing.T) {
	p := todomvc(t)
	effect := EffectHole(addScn, 1)
	r := witnessOf(t, p, lm)
	holes := map[HoleID]Fill{effect.expect(): Returns{Value: json.RawMessage(`{"outcome":"added"}`)}, effect.as(): Choose{Option: "principal:team-member", Holes: map[HoleID]Fill{}}}
	for _, param := range []string{"owner", "wording", "requestId"} {
		holes[effect.in(param)] = r.Holes[InputHole(addScn, 1, param)]
	}
	r.Holes[effect] = Choose{Option: probeOption("list-manager", "AddTodo"), Holes: holes}
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeObsProbeSelf, effect)

	// Another op with the step's inputs does not re-read the step; it is only an option the hole does
	// not offer. So is the step's op with other inputs.
	r.Holes[effect] = Choose{Option: probeOption("list-manager", "RewordTodo"), Holes: holes}
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeObsIllegalOption, effect)
	r.Holes[effect] = Choose{Option: probeOption("list-manager", "AddTodo"), Holes: holes}
	holes[effect.in("wording")] = lit(`"something else"`)
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeObsIllegalOption, effect)
}

func TestCheck_AgentPrincipalNeedsOnBehalfOf(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, lm)
	agent := r.Principals["team-agent"]
	agent.OnBehalfOf = ""
	r.Principals["team-agent"] = agent
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeRunAsDelegation, PrincipalHole("team-agent"))

	// A human principal acts for nobody.
	r = witnessOf(t, p, lm)
	human := r.Principals["team-member"]
	human.OnBehalfOf = "someone"
	r.Principals["team-member"] = human
	onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeRunAsDelegation, PrincipalHole("team-member"))
}

func TestCheck_PartialSummarisesMissing(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, lm)
	ids := slices.Sorted(func(yield func(HoleID) bool) {
		for id := range r.Holes {
			if !yield(id) {
				return
			}
		}
	})
	if len(ids) < 40 {
		t.Fatalf("listManager's witness has %d holes, want at least 40", len(ids))
	}
	for _, id := range ids[:40] {
		delete(r.Holes, id)
	}
	if fs := checkRecord(t, p, lm, r, CheckOptions{}); len(fs) != 40 {
		t.Fatalf("a full check: %d findings, want 40 (one per missing hole)", len(fs))
	}
	fs := checkRecord(t, p, lm, r, CheckOptions{Partial: true})
	if len(fs) != 1 {
		t.Fatalf("a partial check: %s, want one summary", renderFindings(fs))
	}
	f := fs[0]
	var fixes []HoleID
	for _, rem := range f.Remedies() {
		fixes = append(fixes, rem.(FillHole).Hole)
	}
	if !strings.Contains(f.Message(), "40") || !slices.Equal(slices.Sorted(slices.Values(fixes)), ids[:40]) {
		t.Fatalf("summary %q fixes %v: want the count 40 and a FillHole per missing hole", f.Message(), fixes)
	}
	assertPlanFinding(t, f, CodeValueShape, fixes[0]) // at the first missing hole, in form order
	// Holes missing from a fill of an older form summarise as STALE/missing.
	stale := r
	stale.FormDigest = "an-older-form"
	if fs := checkRecord(t, p, lm, stale, CheckOptions{Partial: true}); len(fs) != 1 || fs[0].Code != CodeStaleMissing {
		t.Fatalf("a partial check of a stale fill: %s, want one STALE/missing summary", renderFindings(fs))
	}
	// Partial summarises only what is missing: a defect is still reported on its own.
	r.Holes[ids[len(ids)-1]] = lit(`42`)
	if fs := checkRecord(t, p, lm, r, CheckOptions{Partial: true}); len(fs) != 2 {
		t.Fatalf("partial with a defect: %s, want the summary and the defect", renderFindings(fs))
	}
}

func TestCheck_AllFindingsAtOnce(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, lm)
	owner := InputHole(addScn, 1, "owner")
	expect := ExpectHole("clear-completed-todos-P1", 1)
	r.Holes[owner] = lit(`42`)
	r.Holes[expect] = Returns{Value: json.RawMessage(`{}`)}
	agent := r.Principals["team-agent"]
	agent.OnBehalfOf = ""
	r.Principals["team-agent"] = agent

	fs := checkRecord(t, p, lm, r, CheckOptions{})
	if len(fs) != 3 {
		t.Fatalf("findings = %s, want 3", renderFindings(fs))
	}
	// In SPEC §5.8 phase order: VALUE (phase 4) before RUNAS (phase 5).
	assertPlanFinding(t, fs[0], CodeValueSchema, owner)
	assertPlanFinding(t, fs[1], CodeValueEmptyReturns, expect)
	assertPlanFinding(t, fs[2], CodeRunAsDelegation, PrincipalHole("team-agent"))
}

func TestPrincipalKey_ByInputActor(t *testing.T) {
	st := scenario.Stimulus{Seq: 2, Input: scenario.InputEv{Kind: "call", From: "todo-web-app", To: "list-manager", Op: "AddTodo", Actor: "user"}}
	if got := PrincipalKey(st); got != "user" {
		t.Fatalf("PrincipalKey = %q, want the originating actor %q (not the caller %q)", got, "user", st.Input.From)
	}
}

// ---- the carried rules ----

// setupCall is a call of listManager's AddTodo catalog option.
func addTodoCall(as string, owner Fill, expect Fill) SetupCall {
	return SetupCall{Op: lmAddTodo, As: as, Inputs: map[HoleID]Fill{"setup/in/owner": owner, "setup/in/wording": lit(`"milk"`), "setup/in/requestId": lit(`"r1"`)}, Expect: expect}
}

func TestCheck_SetupCallsAgainstTheCatalog(t *testing.T) {
	p := todomvc(t)
	setup := SetupHole(addScn)
	added := Returns{Value: json.RawMessage(`{"outcome":"added"}`)}
	clean := []SetupCall{
		addTodoCall("team-member", lit(`"ann"`), added),
		addTodoCall("team-member", Ref{Target: "setup1.result.todo.id"}, Succeeds{}),
	}
	run := func(calls ...SetupCall) []Finding {
		r := witnessOf(t, p, lm)
		r.Holes[setup] = Setup{Calls: calls}
		return checkRecord(t, p, lm, r, CheckOptions{})
	}
	if fs := run(clean...); len(fs) != 0 {
		t.Fatalf("a legal setup list: %s", renderFindings(fs))
	}
	cases := []struct {
		name string
		call SetupCall
		code string
		says string // the reason the message gives
	}{
		{"an op off the catalog", SetupCall{Op: "setup:list-manager.Nope", As: "team-member", Inputs: map[HoleID]Fill{}, Expect: Succeeds{}}, CodeValueShape, "not a setup op"},
		{"a setup that fails", addTodoCall("team-member", lit(`"ann"`), Fails{Code: "x"}), CodeValueShape, "sets nothing up"},
		{"a value off the schema", addTodoCall("team-member", lit(`7`), Succeeds{}), CodeValueSchema, "input setup/in/owner"},
		{"a ref to itself", addTodoCall("team-member", Ref{Target: "setup2.result.todo.id"}, Succeeds{}), CodeValueRefTarget, "earlier call"},
		{"a ref to a later call", addTodoCall("team-member", Ref{Target: "setup3.result.todo.id"}, Succeeds{}), CodeValueRefTarget, "setup list has 2 calls"},
		{"a path the result lacks", addTodoCall("team-member", Ref{Target: "setup1.result.nope"}, Succeeds{}), CodeValueRefTarget, "has no .nope"},
		{"a ref that does not fit", addTodoCall("team-member", Ref{Target: "setup1.result.itemsLeft"}, Succeeds{}), CodeValueRefTarget, "does not fit"},
		{"a non-canonical ref", addTodoCall("team-member", Ref{Target: `setup1.result["todo"].id`}, Succeeds{}), CodeValueRefTarget, "setup1.result.todo.id"},
		{"an undeclared principal", addTodoCall("stranger", lit(`"ann"`), Succeeds{}), CodeRunAsMissing, "team-member"},
		{"no principal", addTodoCall("", lit(`"ann"`), Succeeds{}), CodeValueShape, "as: not filled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := run(clean[0], c.call)
			f := onlyFinding(t, fs, c.code, setup)
			if !strings.Contains(f.Message(), "setup call 2") || !strings.Contains(f.Message(), c.says) {
				t.Fatalf("message %q: want it to name the call and say %q", f.Message(), c.says)
			}
		})
	}
	// A missing input and an extra one.
	call := addTodoCall("team-member", lit(`"ann"`), Succeeds{})
	delete(call.Inputs, SetupInputHole("wording"))
	call.Inputs[SetupInputHole("colour")] = lit(`"red"`)
	if fs := run(call); len(fs) != 2 || fs[0].Code != CodeValueShape || fs[1].Code != CodeValueShape {
		t.Fatalf("a missing and an extra input: %s, want two VALUE/shape", renderFindings(fs))
	}
}

func TestCheck_SetupRefToAResultlessCallRefused(t *testing.T) {
	p := todomvc(t)
	const bus = "messageBus"
	setup := SetupHole(addScn)
	r := witnessOf(t, p, bus)
	publish := SetupCall{Op: "setup:message-bus.Publish", Inputs: map[HoleID]Fill{"setup/in/event": lit(`{"owner":"ann"}`)}, Expect: Succeeds{}}
	r.Holes[setup] = Setup{Calls: []SetupCall{publish}}
	if fs := checkRecord(t, p, bus, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("a legal setup call: %s", renderFindings(fs))
	}
	r.Holes[InputHole(addScn, 1, "event")] = Ref{Target: "setup1.result"}
	f := onlyFinding(t, checkRecord(t, p, bus, r, CheckOptions{}), CodeValueRefTarget, InputHole(addScn, 1, "event"))
	if !strings.Contains(f.Message(), "has no result") {
		t.Fatalf("message %q: want the reason", f.Message())
	}
}

// probeRefKit is failnext_branch's listManager, whose import-lists-P1 probes step 1 (GetList) and whose
// step 2 takes a listId a ref may read from that probe's result. (todomvc's only such scenario was an
// alternation laid out as a sequence, RUN-053: its first alternatives owe no effect now.)
const probeRefKit, probeRefKey, probeRefScn = "failnext_branch.json", "listManager", "import-lists-P1"

func TestCheck_ProbeRefNeedsItsOption(t *testing.T) {
	p := loadKit(t, probeRefKit)
	effect, listID := EffectHole(probeRefScn, 1), InputHole(probeRefScn, 2, "listId")
	r := witnessOf(t, p, probeRefKey)
	r.Holes[listID] = Ref{Target: "probe1.1.result.listId"}
	if fs := checkRecord(t, p, probeRefKey, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("a probe target whose option was chosen: %s", renderFindings(fs))
	}
	r.Holes[effect] = Choose{Option: "probe:list-manager.Nope", Holes: map[HoleID]Fill{}}
	fs := checkRecord(t, p, probeRefKey, r, CheckOptions{})
	if len(fs) != 2 {
		t.Fatalf("findings = %s, want the ref and the illegal option", renderFindings(fs))
	}
	assertPlanFinding(t, fs[0], CodeValueRefTarget, listID)
	assertPlanFinding(t, fs[1], CodeObsIllegalOption, effect)
}

func TestCheck_NonCanonicalStepRefRefused(t *testing.T) {
	p := todomvc(t)
	hole := InputHole(agentScn, 2, "owner")
	r := witnessOf(t, p, lm)
	r.Holes[hole] = Ref{Target: `s1.result["todo"].id`}
	f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueRefTarget, hole)
	if !strings.Contains(f.Message(), "s1.result.todo.id") {
		t.Fatalf("message %q: want the canonical spelling", f.Message())
	}
}

func TestCheck_PrincipalKeysOnEveryCall(t *testing.T) {
	p := todomvc(t)
	effect := EffectHole(addScn, 1)
	setup := SetupHole(addScn)
	other := ExtraSubject{Actor: "team-member", Subject: "bob", Roles: []string{"team-member"}}
	asOf := func(r TestPlanRecord, option OptionID) TestPlanRecord {
		c := r.Holes[effect].(Choose)
		c.Holes[effect.as()] = Choose{Option: option, Holes: map[HoleID]Fill{}}
		return r
	}

	// A declared extra subject is a principal of a setup call and of a probe.
	r := witnessOf(t, p, lm)
	r.Subjects["other"] = other
	r.Holes[setup] = Setup{Calls: []SetupCall{addTodoCall("other", lit(`"ann"`), Succeeds{})}}
	if fs := checkRecord(t, p, lm, asOf(r, "subject:other"), CheckOptions{}); len(fs) != 0 {
		t.Fatalf("declared extra subjects: %s", renderFindings(fs))
	}

	// An undeclared one is not.
	r = witnessOf(t, p, lm)
	onlyFinding(t, checkRecord(t, p, lm, asOf(r, "subject:other"), CheckOptions{}), CodeRunAsMissing, effect.as())
	r = witnessOf(t, p, lm)
	onlyFinding(t, checkRecord(t, p, lm, asOf(r, "principal:stranger"), CheckOptions{}), CodeRunAsMissing, effect.as())

	// A subject key that is an actor key makes a bare "as" ambiguous.
	r = witnessOf(t, p, lm)
	r.Subjects["team-agent"] = other
	f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueShape, SubjectsHole)
	if strings.Count(f.Message(), "team-agent") < 2 {
		t.Fatalf("message %q: want it to name the subject key and the actor", f.Message())
	}
}

func TestCheck_IllegalPreOptionRefused(t *testing.T) {
	p := loadKit(t, "first_stimulus_minted.json")
	pre := PreHole("rename-list-P1", 1, "listId")
	r := witnessOf(t, p, lm)
	if _, ok := r.Holes[pre]; !ok {
		t.Fatalf("the witness has no hole %s", pre)
	}
	r.Holes[pre] = Choose{Option: "mint:list-manager.Nope#/", Holes: map[HoleID]Fill{}}
	f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodePreIllegalOption, pre)
	if _, ok := f.Remedies()[0].(PickOption); !ok {
		t.Fatalf("remedies %+v: want PickOption first", f.Remedies())
	}

	// A legal option with a nested hole missing is the shape phase's.
	r = witnessOf(t, p, lm)
	c := r.Holes[pre].(Choose)
	for id := range c.Holes {
		delete(c.Holes, id)
		onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueShape, id)
		break
	}
}

func TestCheck_UITargetsResolveInTheDesign(t *testing.T) {
	p := todomvc(t)
	const web = "todoWebApp"
	r := witnessOf(t, p, web)
	design, ok := methodcheck.FindUIDesign(p, "todo-web-app")
	if !ok {
		t.Fatal("todo-web-app has no UI design")
	}
	button := ""
	for _, s := range design.Screens {
		for _, e := range s.Elements {
			if e.Role == methodcheck.UIRoleButton && button == "" {
				button = e.ID
			}
		}
	}
	if button == "" {
		t.Fatal("the design has no button")
	}
	act := ActHole(addScn, 1)
	if _, ok := r.Holes[act]; !ok {
		t.Fatalf("the witness has no hole %s", act)
	}
	for name, a := range map[string]methodcheck.UIAction{
		"an element the design lacks":  methodcheck.UIClick{Target: methodcheck.UITarget{Element: "no-such-element"}},
		"a role the action cannot use": methodcheck.UIFill{Target: methodcheck.UITarget{Element: button}, Value: "x"},
		"a route the design lacks":     methodcheck.UINavigate{Route: "/no-such-route"},
	} {
		r.Holes[act] = UIActions{Items: []methodcheck.UIAction{a}}
		fs := withCode(checkRecord(t, p, web, r, CheckOptions{}), CodeValueUITarget) // the gesture no longer kills: DISC too
		if len(fs) != 1 {
			t.Fatalf("%s: %s, want one VALUE/ui-target", name, renderFindings(fs))
		}
		assertPlanFinding(t, fs[0], CodeValueUITarget, act)
	}
	r.Holes[act] = UIActions{Items: []methodcheck.UIAction{}}
	onlyFinding(t, checkRecord(t, p, web, r, CheckOptions{}), CodeValueShape, act)

	// With no UI design recorded, no target resolves.
	r = witnessOf(t, p, web)
	delete(p.PhaseArtifacts.UIDesign, "todo-web-app")
	fs := withCode(checkRecord(t, p, web, r, CheckOptions{}), CodeValueUITarget)
	if len(fs) == 0 || !strings.Contains(fs[0].Message(), "no UI design") {
		t.Fatalf("no design: %s, want VALUE/ui-target saying the surface has no UI design", renderFindings(fs))
	}
	r.Holes[act] = UIActions{Items: []methodcheck.UIAction{methodcheck.UINavigate{Route: "/"}}}
	fs = withCode(checkRecord(t, p, web, r, CheckOptions{}), CodeValueUITarget)
	if !slices.ContainsFunc(fs, func(f Finding) bool {
		return f.At() == Locus(HoleLocus{Hole: act}) && strings.Contains(f.Message(), "no UI design")
	}) {
		t.Fatalf("navigate with no design: %s, want VALUE/ui-target at %s", renderFindings(fs), act)
	}
}

func TestCheck_DecodeFindsEveryBadHole(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, lm)
	var doc map[string]any
	if err := json.Unmarshal(mustJSON(t, r), &doc); err != nil {
		t.Fatal(err)
	}
	a, b := ExpectHole(addScn, 1), ExpectHole("clear-completed-todos-P1", 1)
	holes := doc["holes"].(map[string]any)
	holes[string(a)] = map[string]any{"kind": "maybe", "model": map[string]any{}}
	holes[string(b)] = map[string]any{"kind": "succeeds", "model": map[string]any{"hook": true}}
	doc["extra"] = true
	fs := Check(p, lm, mustJSON(t, doc), CheckOptions{})
	if len(fs) != 3 {
		t.Fatalf("findings = %s, want one per undecodable part", renderFindings(fs))
	}
	assertPlanFinding(t, fs[0], CodeValueShape, RecordHole)
	assertPlanFinding(t, fs[1], CodeValueShape, a)
	assertPlanFinding(t, fs[2], CodeValueShape, b)
	if !strings.Contains(fs[1].Message(), "literal") || !strings.Contains(fs[2].Message(), "hook") {
		t.Fatalf("messages %q / %q: want the kind list and the unknown field", fs[1].Message(), fs[2].Message())
	}
	if fs := Check(p, lm, json.RawMessage(`[1]`), CheckOptions{}); len(fs) != 1 || fs[0].Code != CodeValueShape {
		t.Fatalf("not an object: %s", renderFindings(fs))
	}

	// A principal that does not decode is located at its principal hole, and is not also missing.
	delete(doc, "extra")
	holes[string(a)], holes[string(b)] = json.RawMessage(mustWire(r.Holes[a])), json.RawMessage(mustWire(r.Holes[b]))
	doc["principals"].(map[string]any)["team-member"] = map[string]any{"roles": []any{}}
	fs = Check(p, lm, mustJSON(t, doc), CheckOptions{})
	onlyFinding(t, fs, CodeValueShape, PrincipalHole("team-member"))

	// An extra subject that does not decode is located at the subjects hole.
	delete(doc["principals"].(map[string]any), "team-member")
	doc["principals"].(map[string]any)["team-member"] = mustJSONAny(t, r.Principals["team-member"])
	doc["subjects"] = map[string]any{"other": map[string]any{"actor": "team-member"}}
	onlyFinding(t, Check(p, lm, mustJSON(t, doc), CheckOptions{}), CodeValueShape, SubjectsHole)

	// A defect only the whole record shows (a top-level key written twice) is still refused.
	clean := string(mustJSON(t, r))
	dup := strings.Replace(clean, `{"contract":`, `{"authoredAt":"x","authoredAt":"y","contract":`, 1)
	if dup == clean {
		t.Fatal("the record does not start with its contract")
	}
	onlyFinding(t, Check(p, lm, json.RawMessage(dup), CheckOptions{}), CodeValueShape, RecordHole)
}

func TestCheck_Tier1RunsOnACleanFill(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, lm)
	calls := 0
	tier1 := func(f PlanForm, got TestPlanRecord) []Finding {
		calls++
		if f.Contract != lm || got.FormDigest != f.Digest {
			t.Errorf("Tier1 got form %s / record digest %s", f.Contract, got.FormDigest)
		}
		return nil
	}
	if fs := checkRecord(t, p, lm, r, CheckOptions{Tier1: tier1}); len(fs) != 0 || calls != 1 {
		t.Fatalf("clean fill: %s, Tier1 called %d times", renderFindings(fs), calls)
	}
	r.Holes[ExpectHole(addScn, 1)] = Returns{Value: json.RawMessage(`{}`)}
	if checkRecord(t, p, lm, r, CheckOptions{Tier1: tier1}); calls != 1 {
		t.Fatalf("Tier1 ran on a fill with findings")
	}
}

func TestCheck_UnknownContract(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, lm)
	// The caller of checkTestPlan names the contract: a key that names none is the plan's to fix.
	f := onlyFinding(t, checkRecord(t, p, "noSuchContract", r, CheckOptions{}), CodeValueUnknownContract, RecordHole)
	if !strings.Contains(f.Message(), "noSuchContract") || !strings.Contains(f.Message(), lm) {
		t.Fatalf("message %q: want the key and the project's contracts", f.Message())
	}

	// A known contract whose form the design cannot derive (a recursive $def) is the platform's.
	sc := p.ServiceContracts[lm]
	sc.Defs = maps.Clone(sc.Defs)
	sc.Defs["Loop"] = json.RawMessage(`{"type":"object","properties":{"next":{"$ref":"#/$defs/Loop"}}}`)
	p.ServiceContracts[lm] = sc
	editOps(p, lm, func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params[0].Schema = json.RawMessage(`{"$ref":"#/$defs/Loop"}`)
		return ops
	})
	fs := checkRecord(t, p, lm, r, CheckOptions{})
	if len(fs) != 1 || fs[0].Code != CodeStaleNoForm || fs[0].At() != Locus(ContractLocus{Contract: lm}) || fs[0].Owner() != Owner(Platform{Capability: "plan-form"}) {
		t.Fatalf("findings = %s, want one platform %s", renderFindings(fs), CodeStaleNoForm)
	}
}

// TestCheck_FixRound1 covers the first review's fixes.
func TestCheck_FixRound1(t *testing.T) {
	p := todomvc(t)
	setup, env := SetupHole(addScn), EnvHole(addScn)

	t.Run("Tier1 runs past a Warning and its findings are appended", func(t *testing.T) {
		r := witnessOf(t, p, lm)
		r.FormDigest = "an-older-form"
		r.Holes[ExpectHole("a-scenario-that-is-gone-P1", 1)] = Succeeds{}
		tier1 := func(PlanForm, TestPlanRecord) []Finding {
			return []Finding{planFinding(DISC, "DISC/tier1", ExpectHole(addScn, 1), "the generated test does not compile", FillHole{Hole: ExpectHole(addScn, 1)})}
		}
		fs := checkRecord(t, p, lm, r, CheckOptions{Tier1: tier1})
		if len(fs) != 2 || fs[0].Code != CodeStaleExtra || fs[1].Code != "DISC/tier1" {
			t.Fatalf("findings = %s, want the STALE/extra warning, then Tier1's error", renderFindings(fs))
		}
	})

	t.Run("a written setup call's missing parts are never collapsed", func(t *testing.T) {
		r := witnessOf(t, p, lm)
		call := addTodoCall("", lit(`"ann"`), Succeeds{})
		delete(call.Inputs, SetupInputHole("wording"))
		r.Holes[setup] = Setup{Calls: []SetupCall{call}}
		delete(r.Holes, ExpectHole(addScn, 1))
		fs := checkRecord(t, p, lm, r, CheckOptions{Partial: true})
		if len(fs) != 3 {
			t.Fatalf("findings = %s, want the summary of the one unfilled hole and the call's two missing parts", renderFindings(fs))
		}
		for _, want := range []string{"setup call 1 (setup:list-manager.AddTodo): input setup/in/wording: not filled", "setup call 1 (setup:list-manager.AddTodo): as: not filled"} {
			if !slices.ContainsFunc(fs, func(f Finding) bool {
				return f.Code == CodeValueShape && f.At() == Locus(HoleLocus{Hole: setup}) && strings.HasPrefix(f.Message(), want)
			}) {
				t.Fatalf("findings = %s, want one starting %q", renderFindings(fs), want)
			}
		}
		if !slices.ContainsFunc(fs, func(f Finding) bool { return strings.HasPrefix(f.Message(), "1 hole is not filled") }) {
			t.Fatalf("findings = %s, want a summary counting 1 hole", renderFindings(fs))
		}
	})

	t.Run("every failing part of a value is reported", func(t *testing.T) {
		const engine = "accessGrantingEngine"
		hole := InputHole(addScn, 1, "question")
		r := witnessOf(t, p, engine)
		r.Holes[hole] = lit(`{"requesterSubject":7,"requesterKind":"robot","owner":"ann","intent":"add","bogus":true}`)
		f := onlyFinding(t, checkRecord(t, p, engine, r, CheckOptions{}), CodeValueSchema, hole)
		for _, want := range []string{"3 parts", `"/requesterSubject"`, `"/requesterKind"`, "bogus"} {
			if !strings.Contains(f.Message(), want) {
				t.Fatalf("message %q: want it to name %s", f.Message(), want)
			}
		}
	})

	t.Run("AdvanceClock takes a positive duration", func(t *testing.T) {
		for _, d := range []string{"soon", "0s", "-5m"} {
			r := witnessOf(t, p, lm)
			r.Holes[env] = Env{Steps: []EnvStep{AdvanceClock{Duration: d}}}
			onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueSchema, env)
		}
		r := witnessOf(t, p, lm)
		r.Holes[env] = Env{Steps: []EnvStep{AdvanceClock{Duration: "90s"}}}
		if fs := checkRecord(t, p, lm, r, CheckOptions{}); len(fs) != 0 {
			t.Fatalf("90s: %s", renderFindings(fs))
		}
	})

	t.Run("a record-level refusal says what a record is", func(t *testing.T) {
		r := witnessOf(t, p, lm)
		var doc map[string]any
		if err := json.Unmarshal(mustJSON(t, r), &doc); err != nil {
			t.Fatal(err)
		}
		doc["extra"] = true
		f := onlyFinding(t, Check(p, lm, mustJSON(t, doc), CheckOptions{}), CodeValueShape, RecordHole)
		if c := f.Remedies()[0].(FillHole).Constraint; c != recordConstraint {
			t.Fatalf("constraint %q, want the record's", c)
		}
	})

	t.Run("an extra subject that does not decode is still declared", func(t *testing.T) {
		r := witnessOf(t, p, lm)
		r.Holes[setup] = Setup{Calls: []SetupCall{addTodoCall("other", lit(`"ann"`), Succeeds{})}}
		var doc map[string]any
		if err := json.Unmarshal(mustJSON(t, r), &doc); err != nil {
			t.Fatal(err)
		}
		doc["subjects"] = map[string]any{"other": map[string]any{"actor": "team-member"}}
		f := onlyFinding(t, Check(p, lm, mustJSON(t, doc), CheckOptions{}), CodeValueShape, SubjectsHole)
		if c := f.Remedies()[0].(FillHole).Constraint; c != subjectConstraint {
			t.Fatalf("constraint %q, want the extra subject's", c)
		}
	})

	t.Run("a probe ref whose effect is not filled says so", func(t *testing.T) {
		q := loadKit(t, probeRefKit)
		r := witnessOf(t, q, probeRefKey)
		r.Holes[InputHole(probeRefScn, 2, "listId")] = Ref{Target: "probe1.1.result.listId"}
		delete(r.Holes, EffectHole(probeRefScn, 1))
		fs := withCode(checkRecord(t, q, probeRefKey, r, CheckOptions{}), CodeValueRefTarget)
		if len(fs) != 1 || !strings.Contains(fs[0].Message(), "effect is not filled") {
			t.Fatalf("findings = %s, want one VALUE/ref-target saying the effect is not filled", renderFindings(fs))
		}
	})
}

// TestCheck_EveryRefusalIsReported drives each remaining refusal of phases 2–5 on its own: one defect,
// one finding, at its hole.
func TestCheck_EveryRefusalIsReported(t *testing.T) {
	p := todomvc(t)
	effect, setup, env := EffectHole(addScn, 1), SetupHole(addScn), EnvHole(addScn)
	other := ExtraSubject{Actor: "team-member", Subject: "bob", Roles: []string{"team-member"}}
	added := Returns{Value: json.RawMessage(`{"outcome":"added"}`)}
	cases := []struct {
		name  string
		edit  func(r *TestPlanRecord)
		code  string
		at    HoleID
		holds string // the message names it
	}{
		{"the record names another contract", func(r *TestPlanRecord) { r.Contract = "todoApi" }, CodeValueShape, RecordHole, "todoApi"},
		{"a missing principal", func(r *TestPlanRecord) { delete(r.Principals, "team-member") }, CodeValueShape, PrincipalHole("team-member"), "not filled"},
		{"a principal for no actor", func(r *TestPlanRecord) { r.Principals["ghost"] = Principal{Subject: "g", Roles: []string{}} }, CodeValueShape, PrincipalHole("ghost"), "ghost"},
		{"a principal off its schema", func(r *TestPlanRecord) {
			pr := r.Principals["team-member"]
			pr.Roles = []string{""}
			r.Principals["team-member"] = pr
		}, CodeValueSchema, PrincipalHole("team-member"), "/roles/0"},
		{"intents without a delegator", func(r *TestPlanRecord) {
			pr := r.Principals["team-member"]
			pr.Intents = []string{"add"}
			r.Principals["team-member"] = pr
		}, CodeRunAsDelegation, PrincipalHole("team-member"), "intents"},
		{"a subject key that is no key", func(r *TestPlanRecord) { r.Subjects["-x"] = other }, CodeValueShape, SubjectsHole, "-x"},
		{"a subject of no actor", func(r *TestPlanRecord) {
			r.Subjects["other"] = ExtraSubject{Actor: "nobody", Subject: "bob", Roles: []string{}}
		}, CodeValueShape, SubjectsHole, "nobody"},
		{"a chosen option's extra hole", func(r *TestPlanRecord) { r.Holes[effect].(Choose).Holes[effect+"/bogus"] = Succeeds{} }, CodeValueShape, effect + "/bogus", "bogus"},
		{"a principal choice with holes", func(r *TestPlanRecord) {
			r.Holes[effect].(Choose).Holes[effect.as()] = Choose{Option: "principal:team-member", Holes: map[HoleID]Fill{"x": Omit{}}}
		}, CodeValueShape, "x", "x"},
		{"a missing option hole", func(r *TestPlanRecord) { delete(r.Holes[effect].(Choose).Holes, effect.expect()) }, CodeValueShape, effect.expect(), string(effect.expect())},
		{"the first setup call references a setup", func(r *TestPlanRecord) {
			r.Holes[setup] = Setup{Calls: []SetupCall{addTodoCall("team-member", Ref{Target: "setup1.result.todo.id"}, added)}}
		}, CodeValueRefTarget, setup, "first setup call"},
		{"a FailNext off the catalog", func(r *TestPlanRecord) {
			r.Holes[env] = Env{Steps: []EnvStep{FailNext{Component: "list-manager", Op: "AddTodo", Code: "x"}}}
		}, CodeValueShape, env, "env step 1"},
		{"a FailNext without a code", func(r *TestPlanRecord) {
			r.Holes[env] = Env{Steps: []EnvStep{FailNext{Component: "todo-list-access", Op: "RecallList"}}}
		}, CodeValueFailsCode, env, "env step 1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := witnessOf(t, p, lm)
			c.edit(&r)
			f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), c.code, c.at)
			if !strings.Contains(f.Message(), c.holds) {
				t.Fatalf("message %q: want it to name %q", f.Message(), c.holds)
			}
		})
	}

	// A ref to a setup call whose op is off the catalog: the call's op and the ref are refused each.
	r := witnessOf(t, p, lm)
	r.Holes[setup] = Setup{Calls: []SetupCall{{Op: "setup:list-manager.Nope", Inputs: map[HoleID]Fill{}, Expect: Succeeds{}}}}
	r.Holes[InputHole(addScn, 1, "owner")] = Ref{Target: "setup1.result"}
	fs := checkRecord(t, p, lm, r, CheckOptions{})
	if len(fs) != 2 {
		t.Fatalf("findings = %s, want the op and the ref", renderFindings(fs))
	}
	assertPlanFinding(t, fs[0], CodeValueShape, setup)
	assertPlanFinding(t, fs[1], CodeValueRefTarget, InputHole(addScn, 1, "owner"))
	if !strings.Contains(fs[1].Message(), "no setup op") {
		t.Fatalf("message %q: want the reason", fs[1].Message())
	}

	// A setup call of an authorizing op with no inputs and no as: each missing part is reported.
	r = witnessOf(t, p, lm)
	r.Holes[setup] = Setup{Calls: []SetupCall{{Op: lmAddTodo, Inputs: map[HoleID]Fill{}, Expect: added}}}
	fs = checkRecord(t, p, lm, r, CheckOptions{})
	if len(fs) != 4 { // owner, wording, requestId, as
		t.Fatalf("findings = %s, want the three inputs and the principal", renderFindings(fs))
	}
	for _, f := range fs {
		assertPlanFinding(t, f, CodeValueShape, setup)
	}

	// A setup call of an op whose callee does not authorize takes no as.
	const bus = "messageBus"
	r = witnessOf(t, p, bus)
	r.Holes[setup] = Setup{Calls: []SetupCall{{Op: "setup:message-bus.Publish", As: "team-member", Inputs: map[HoleID]Fill{"setup/in/event": lit(`{"owner":"ann"}`)}, Expect: Succeeds{}}}}
	onlyFinding(t, checkRecord(t, p, bus, r, CheckOptions{}), CodeValueShape, setup)
}

func TestCheck_UIObservationsResolveInTheDesign(t *testing.T) {
	p := todomvc(t)
	const web = "todoWebApp"
	f := formOf(t, p, web)
	r := witnessOf(t, p, web)
	var reply HoleID
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			for _, h := range st.Replies {
				if reply == "" && slices.Contains(h.Accepts, FillUIObservations) {
					reply = h.ID
				}
			}
		}
	}
	if reply == "" {
		t.Fatal("todoWebApp has no observable reply")
	}
	design, _ := methodcheck.FindUIDesign(p, "todo-web-app")
	unique := ""
	for _, s := range design.Screens {
		for _, e := range s.Elements {
			if !e.Repeats && unique == "" {
				unique = e.ID
			}
		}
	}
	for name, o := range map[string]methodcheck.UIObservable{
		"an element the design lacks":   methodcheck.UIVisible{Target: methodcheck.UITarget{Element: "no-such-element"}},
		"a count of a unique element":   methodcheck.UICount{Target: methodcheck.UITarget{Element: unique}, N: 2},
		"a url the design has no route": methodcheck.UIURL{Route: "/no-such-route"},
	} {
		r.Holes[reply] = UIObservations{Items: []methodcheck.UIObservable{o}}
		fs := withCode(checkRecord(t, p, web, r, CheckOptions{}), CodeValueUITarget) // the reply no longer kills: DISC too
		if len(fs) != 1 {
			t.Fatalf("%s: %s, want one VALUE/ui-target", name, renderFindings(fs))
		}
		assertPlanFinding(t, fs[0], CodeValueUITarget, reply)
	}
	r.Holes[reply] = UIObservations{Items: []methodcheck.UIObservable{}}
	onlyFinding(t, checkRecord(t, p, web, r, CheckOptions{}), CodeValueShape, reply)
}

// mustJSONAny is v as a decoded JSON value.
func mustJSONAny(t *testing.T, v any) any {
	t.Helper()
	var out any
	if err := json.Unmarshal(mustJSON(t, v), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestCheck_FoldIn63 is the 6.2 review's fold-in (Task 6.3 carry 4): messages an engineer can act on.
func TestCheck_FoldIn63(t *testing.T) {
	p := todomvc(t)

	t.Run("a setup call missing its as names the keys it may run as", func(t *testing.T) {
		r := witnessOf(t, p, lm)
		r.Holes[SetupHole(addScn)] = Setup{Calls: []SetupCall{addTodoCall("", lit(`"ann"`), Succeeds{})}}
		f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueShape, SetupHole(addScn))
		if strings.Contains(f.Message(), "choose") || !strings.Contains(f.Message(), "team-member") || !strings.Contains(f.Message(), "team-agent") {
			t.Fatalf("message %q: want the principal keys (team-member, team-agent), not the fill kind", f.Message())
		}
	})

	t.Run("a setup call missing its as, with no principal to run as, says so", func(t *testing.T) {
		c := &checker{r: TestPlanRecord{Subjects: map[string]ExtraSubject{}}}
		c.setupAsMissing(site{loc: SetupHole(addScn), inSetup: true, label: "setup call 1 (x): as: "}, Hole{ID: "x/as", Kind: HoleKindPrincipal})
		es := c.out[phaseShape]
		if len(es) != 1 || !strings.Contains(es[0].f.Message(), "no principal is declared") {
			t.Fatalf("findings = %+v, want one saying no principal is declared", es)
		}
		if fh := es[0].f.Remedies()[0].(FillHole); fh.Hole != SubjectsHole {
			t.Fatalf("remedy %+v, want a FillHole on subjects", fh)
		}
	})

	t.Run("a bound is rendered from the value, not as a rational", func(t *testing.T) {
		r := witnessOf(t, p, lm)
		hole := ExpectHole(addScn, 1)
		r.Holes[hole] = Returns{Value: json.RawMessage(`{"itemsLeft":-1}`)}
		f := onlyFinding(t, checkRecord(t, p, lm, r, CheckOptions{}), CodeValueSchema, hole)
		if !strings.Contains(f.Message(), "minimum: -1 is less than 0") || strings.Contains(f.Message(), "-1/1") || strings.Contains(f.Message(), "0.000000") {
			t.Fatalf("message %q: want %q", f.Message(), "minimum: -1 is less than 0")
		}
	})

	t.Run("one missing hole is counted in the singular", func(t *testing.T) {
		r := witnessOf(t, p, lm)
		delete(r.Holes, ExpectHole(addScn, 1))
		fs := checkRecord(t, p, lm, r, CheckOptions{Partial: true})
		if len(fs) != 1 || !strings.HasPrefix(fs[0].Message(), "1 hole is not filled yet") {
			t.Fatalf("findings = %s, want one summary of 1 hole", renderFindings(fs))
		}
	})
}

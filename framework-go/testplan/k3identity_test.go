package testplan

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// RUN-047 review round 2: k3′ is matched on field identity, counts only fresh written values, and a
// not-found refusal takes an id no step minted.

// withTodoDefs is p with todosAccess's Todo $def replaced.
func withTodoDef(t *testing.T, p methodcheck.Project, todo string) methodcheck.Project {
	t.Helper()
	sc := p.ServiceContracts[todosKey]
	defs := map[string]json.RawMessage{}
	for k, v := range sc.Defs {
		defs[k] = v
	}
	defs["Todo"] = json.RawMessage(todo)
	sc.Defs = defs
	contracts := map[string]methodcheck.ServiceContract{}
	for k, v := range p.ServiceContracts {
		contracts[k] = v
	}
	contracts[todosKey] = sc
	p.ServiceContracts = contracts
	return p
}

// stampKit is the review's repro: id-keyed reads that answer {id, keptAt} only, a timestamp the store
// stamps, so nothing the step wrote (owner, wording) can be read back.
func stampKit(t *testing.T) methodcheck.Project {
	t.Helper()
	return withTodoDef(t, idKeyedKit(t), `{"type":"object","properties":{"id":{"$ref":"#/$defs/TodoId"},"keptAt":{"type":"string"}},"required":["id","keptAt"]}`)
}

// TestK3Prime_TheWrittenValueAtItsOwnMember (ruling 1): k3′ needs the written value at an answer member of
// the same identity as the step parameter it was written from (the same $def, or for an inline schema the
// same member name and an equal schema). With the answer {id, keptAt}, no member is owner's or wording's:
// the design admits no honest kill (DISC-E/no-kill), there is no witness, and a Returns that puts the owner
// literal in keptAt kills nothing.
func TestK3Prime_TheWrittenValueAtItsOwnMember(t *testing.T) {
	p := stampKit(t)
	fs := Unsatisfiable(p, ContractScope{Contract: todosKey})
	if !slices.ContainsFunc(fs, func(f Finding) bool { return f.Code == CodeDiscNoKill && strings.Contains(f.Message(), "RecordTodo") }) {
		t.Fatalf("Unsatisfiable = %s, want DISC-E/no-kill on RecordTodo", renderFindings(fs))
	}
	if _, err := Witness(p, todosKey); err == nil {
		t.Error("a witness exists: it can only state a written value at a member of another identity")
	}

	// On the honest kit, the owner literal at the wording member is no k3′; the wording literal is.
	q := idKeyedKit(t)
	r := witnessOf(t, q, todosKey)
	f := formOf(t, q, todosKey)
	st := stepsOn(f, "RecordTodo")[0].st
	if !stepKillsOp(f, r, st) {
		t.Fatalf("the witness's probe at %s does not kill by k3′", st.Effect.ID)
	}
	owner, wording := literalOf(t, r, st, "owner"), literalOf(t, r, st, "wording")
	setProbeReturns(t, f, r, st, `{"todos":[{"wording":`+owner+`}]}`)
	if stepKillsOp(f, r, st) {
		t.Error("the owner literal at the wording member kills RecordTodo")
	}
	setProbeReturns(t, f, r, st, `{"todos":[{"wording":`+wording+`}]}`)
	if !stepKillsOp(f, r, st) {
		t.Error("the wording literal at the wording member does not kill RecordTodo")
	}
}

// TestK3Prime_NumberAndBoolWritten (ruling 1, N3): a written boolean is a written value: with RecordTodo
// taking done and the answer {id, done}, the design admits k3′ and the witness kills through it.
func TestK3Prime_NumberAndBoolWritten(t *testing.T) {
	p := withTodoDef(t, withTodosOps(t, func(ops map[string]*methodcheck.ContractOperation) {
		ops["RecordTodo"].Error = false
		ops["RecordTodo"].Params = append(ops["RecordTodo"].Params, methodcheck.ContractParam{Name: "done", Schema: json.RawMessage(`{"type":"boolean"}`)})
		keyedByID(ops["RetrieveList"])
		keyedByID(ops["RetrieveItemsLeft"])
	}), `{"type":"object","properties":{"id":{"$ref":"#/$defs/TodoId"},"done":{"type":"boolean"}},"required":["id","done"]}`)
	if fs := Unsatisfiable(p, ContractScope{Contract: todosKey}); len(fs) != 0 {
		t.Fatalf("Unsatisfiable = %s, want none (done is written and read back)", renderFindings(fs))
	}
	r := witnessOf(t, p, todosKey)
	verdicts, err := KillVerdicts(p, todosKey, r)
	if err != nil || !verdicts["RecordTodo"] {
		t.Fatalf("KillVerdicts = %v, %v; want RecordTodo killed", verdicts, err)
	}
}

// TestK3Prime_OnlyFreshWrittenValues (ruling 3, N2): a value the scenario's setup also writes is no proof
// the step wrote it: the null of the step leaves the setup's write, which the read still answers.
func TestK3Prime_OnlyFreshWrittenValues(t *testing.T) {
	p := idKeyedKit(t)
	r := witnessOf(t, p, todosKey)
	f := formOf(t, p, todosKey)
	s := stepsOn(f, "RecordTodo")[0]
	wording := literalOf(t, r, s.st, "wording")
	r.Holes[SetupHole(s.sf.ID)] = Setup{Calls: []SetupCall{{
		Op:     setupOption("todos-access", "RecordTodo"),
		Inputs: map[HoleID]Fill{SetupInputHole("owner"): lit(`"another"`), SetupInputHole("wording"): lit(wording)},
		Expect: Succeeds{},
	}}}
	if stepKillsOp(f, r, s.st) {
		t.Error("a wording the setup also writes kills RecordTodo")
	}
}

// TestMinted_NotFoundTakesALiteralID (ruling 2, N1): a step expected to fail may take a literal at a minted-id
// input (an id no step minted, to reach a not-found refusal); expected to succeed, it may not.
func TestMinted_NotFoundTakesALiteralID(t *testing.T) {
	p := loadHalt(t, "run047.json")
	f := formOf(t, p, todosKey)
	var st StepForm
	var in Hole
	for _, s := range stepsOn(f, "ReviseWording") {
		if i := slices.IndexFunc(s.st.Inputs, func(h Hole) bool { return lastSegment(h.ID) == "todoId" }); i >= 0 {
			st, in = s.st, s.st.Inputs[i]
			break
		}
	}
	if in.ID == "" {
		t.Fatal("no ReviseWording step takes its todoId as an input")
	}
	r := witnessOf(t, p, todosKey)
	r.Holes[in.ID] = lit(`"absent-1"`)
	r.Holes[st.Expect.ID] = Fails{Code: "TodoNotFound"}
	for _, fd := range checkRecord(t, p, todosKey, r, CheckOptions{}) {
		if fd.Code == CodeValueMinted || fd.Code == CodeValueShape && fd.At() == Locus(HoleLocus{Hole: in.ID}) {
			t.Errorf("a not-found refusal's literal id: %s", renderFindings([]Finding{fd}))
		}
	}
	r.Holes[st.Expect.ID] = Succeeds{}
	if !slices.ContainsFunc(checkRecord(t, p, todosKey, r, CheckOptions{}), func(fd Finding) bool {
		return fd.Code == CodeValueMinted && fd.At() == Locus(HoleLocus{Hole: in.ID})
	}) {
		t.Error("a literal id on a step expected to succeed is not VALUE/minted")
	}
}

// TestNoReader_OffersMarkReadOnly (ruling 4): a write no read observes is offered MarkReadOnly beside
// AddReadOp, whatever the stateful-component guess says, when marking it readOnly takes nothing else away
// (it mints nothing, and another write keeps the state written): the designer picks. RUN-047's
// ReviseWording with every todosAccess read declared a write. A write that mints an id (recorded/run010's
// RecognizeActingParty mints MemberID) is not offered it: as a read it would leave that id unminted
// (PRE-E, which gate 3 refuses of any remedy).
func TestNoReader_OffersMarkReadOnly(t *testing.T) {
	p := loadHalt(t, "run047.json")
	sc := p.ServiceContracts[todosKey]
	ops := slices.Clone(sc.Interface.Operations)
	for i := range ops {
		ops[i].ReadOnly = false
	}
	sc.Interface.Operations = ops
	contracts := map[string]methodcheck.ServiceContract{}
	for k, v := range p.ServiceContracts {
		contracts[k] = v
	}
	contracts[todosKey] = sc
	p.ServiceContracts = contracts
	fs := Unsatisfiable(p, ContractScope{Contract: todosKey})
	i := slices.IndexFunc(fs, func(f Finding) bool {
		return f.Code == CodeObsNoReader && f.At() == Locus(ContractLocus{Contract: todosKey, Op: "ReviseWording"})
	})
	if i < 0 {
		t.Fatalf("Unsatisfiable = %s, want OBS-E/no-reader on ReviseWording", renderFindings(fs))
	}
	if run010 := Unsatisfiable(loadKit(t, "recorded/run010.json"), ContractScope{Contract: "identityAccess"}); slices.ContainsFunc(run010, func(f Finding) bool {
		return slices.ContainsFunc(f.Remedies(), func(r Remedy) bool {
			ac, ok := r.(AmendContract)
			_, ro := ac.Change.(MarkReadOnly)
			return ok && ro
		})
	}) {
		t.Error("RecognizeActingParty, which mints MemberID, is offered MarkReadOnly")
	}
	var changes []string
	for _, r := range fs[i].Remedies() {
		ac, ok := r.(AmendContract)
		if !ok {
			continue
		}
		if _, add := ac.Change.(AddReadOp); add {
			changes = append(changes, "AddReadOp")
		}
		if _, ro := ac.Change.(MarkReadOnly); ro {
			changes = append(changes, "MarkReadOnly")
		}
	}
	if !slices.Contains(changes, "AddReadOp") || !slices.Contains(changes, "MarkReadOnly") {
		t.Errorf("remedies %v, want AddReadOp and MarkReadOnly", changes)
	}
}

// literalOf is the witness's literal for step st's input param, as JSON.
func literalOf(t *testing.T, r TestPlanRecord, st StepForm, param string) string {
	t.Helper()
	for _, h := range st.Inputs {
		if lastSegment(h.ID) == param {
			if l, ok := r.Holes[h.ID].(Literal); ok {
				return string(l.JSON)
			}
		}
	}
	t.Fatalf("step %d has no literal %s", st.Seq, param)
	return ""
}

// setProbeReturns answers the expect of the probe step st's effect chose with value.
func setProbeReturns(t *testing.T, f PlanForm, r TestPlanRecord, st StepForm, value string) {
	t.Helper()
	o, ok := chosenProbe(r, st)
	if !ok {
		t.Fatalf("no probe at %s", st.Effect.ID)
	}
	eh, _ := optionExpect(o)
	ch := r.Holes[st.Effect.ID].(Choose)
	ch.Holes[eh.ID] = returnsOf(value)
	r.Holes[st.Effect.ID] = ch
	_ = f
}

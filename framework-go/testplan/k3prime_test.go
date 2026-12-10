package testplan

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// withTodosOps is the gate-1 kit with todosAccess's operations edited by edit; the kit is not mutated.
func withTodosOps(t *testing.T, edit func(ops map[string]*methodcheck.ContractOperation)) methodcheck.Project {
	t.Helper()
	p := loadKit(t, mintedKit)
	sc := p.ServiceContracts[todosKey]
	ops := slices.Clone(sc.Interface.Operations)
	byName := map[string]*methodcheck.ContractOperation{}
	for i := range ops {
		ops[i].Params = slices.Clone(ops[i].Params)
		byName[ops[i].Name] = &ops[i]
	}
	edit(byName)
	sc.Interface.Operations = ops
	contracts := maps.Clone(p.ServiceContracts)
	contracts[todosKey] = sc
	p.ServiceContracts = contracts
	return p
}

// keyedByID makes a read take a todoId (a TodoId, which RecordTodo mints) in place of its owner.
func keyedByID(op *methodcheck.ContractOperation) {
	for i, prm := range op.Params {
		if prm.Name == "owner" {
			op.Params[i] = methodcheck.ContractParam{Name: "todoId", Schema: json.RawMessage(`{"$ref":"#/$defs/TodoId"}`)}
		}
	}
}

// idKeyedKit is RUN-047's review repro: RecordTodo declares no error (its kill must come from its probe),
// and both reads are keyed by the TodoId it mints, so the probe after a RecordTodo step reads that step's
// own result.
func idKeyedKit(t *testing.T) methodcheck.Project {
	t.Helper()
	return withTodosOps(t, func(ops map[string]*methodcheck.ContractOperation) {
		ops["RecordTodo"].Error = false
		keyedByID(ops["RetrieveList"])
		keyedByID(ops["RetrieveItemsLeft"])
	})
}

// TestMinted_IDInputIsARef (ruling a): an input whose $def is an id a write of the surface mints takes a
// ref, never a literal; the form marks it, Check refuses a literal with VALUE/minted, and the witness
// refs a step's result there.
func TestMinted_IDInputIsARef(t *testing.T) {
	p := idKeyedKit(t)
	f := formOf(t, p, todosKey)
	r := witnessOf(t, p, todosKey)
	var ids []Hole
	for _, sf := range f.Scenarios {
		for _, h := range scenarioInputHoles(sf) {
			if lastSegment(h.ID) == "todoId" {
				ids = append(ids, h)
			}
		}
	}
	if len(ids) == 0 {
		t.Fatal("no todoId input: vacuous")
	}
	for _, h := range ids {
		if slices.Contains(h.Accepts, FillLiteral) || !slices.Contains(h.Accepts, FillRef) || !slices.Equal(h.Minted, []string{mintedValue}) {
			t.Errorf("%s accepts %v minted %v, want a ref and minted [%s]", h.ID, h.Accepts, h.Minted, mintedValue)
		}
	}
	steps := stepsOn(f, "RecordTodo")
	st := steps[0].st
	ch, ok := r.Holes[st.Effect.ID].(Choose)
	if !ok {
		t.Fatalf("the witness chooses no probe at %s", st.Effect.ID)
	}
	var in HoleID
	for id, fill := range ch.Holes {
		if lastSegment(id) == "todoId" {
			in = id
			if _, ok := fill.(Ref); !ok {
				t.Errorf("the witness answers %s with %+v, want a ref", id, fill)
			}
		}
	}
	if fs := checkRecord(t, p, todosKey, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("witness findings = %s, want none", renderFindings(fs))
	}
	ch.Holes[in] = lit(`"todo-1"`)
	r.Holes[st.Effect.ID] = ch
	f2 := onlyFinding(t, checkRecord(t, p, todosKey, r, CheckOptions{}), CodeValueMinted, in)
	if !strings.Contains(f2.Message(), "ref, never a literal") {
		t.Errorf("message %q does not say a minted id is a ref", f2.Message())
	}
}

// TestMinted_K3PrimeKillsThroughAnOwnResultProbe (ruling b): a probe keyed by the id its own step mints
// kills the minting op when its expectation states a value the step wrote (k3′); the design gate, the
// witness, Check and DISC agree, and a probe expectation that states nothing the step wrote kills nothing.
func TestMinted_K3PrimeKillsThroughAnOwnResultProbe(t *testing.T) {
	p := idKeyedKit(t)
	if fs := Unsatisfiable(p, ContractScope{Contract: todosKey}); len(fs) != 0 {
		t.Fatalf("Unsatisfiable = %s, want none (k3′ is honest here)", renderFindings(fs))
	}
	r := witnessOf(t, p, todosKey)
	if fs := checkRecord(t, p, todosKey, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("witness findings = %s, want none", renderFindings(fs))
	}
	f := formOf(t, p, todosKey)
	st := stepsOn(f, "RecordTodo")[0].st
	if _, ok := chosenProbe(r, st); !ok || !probeReadsOwnStep(r, st) {
		t.Fatalf("the witness's probe at %s does not read the step's own result", st.Effect.ID)
	}
	if !stepKillsOp(f, r, st) {
		t.Fatalf("step %s does not kill RecordTodo through its own-result probe (k3′)", st.Expect.ID)
	}
	verdicts, err := KillVerdicts(p, todosKey, r)
	if err != nil || !verdicts["RecordTodo"] {
		t.Fatalf("KillVerdicts = %v, %v; want RecordTodo killed", verdicts, err)
	}
	// The same probe asserting only what the null also answers states nothing the step wrote.
	ch := r.Holes[st.Effect.ID].(Choose)
	for id, fill := range ch.Holes {
		if _, ok := fill.(Returns); ok && strings.HasSuffix(string(id), "/expect") {
			ch.Holes[id] = returnsOf(`{"todos":[{"done":true}]}`)
		}
	}
	r.Holes[st.Effect.ID] = ch
	if stepKillsOp(f, r, st) {
		t.Errorf("a probe expectation that states no value the step wrote kills %s", st.Op)
	}
}

// TestMinted_NoHonestKillIsADesignFinding (ruling c): a wholly minting op whose only probe is keyed by its
// own id and answers nothing the step wrote has no honest kill: DISC-E/no-kill at design, with AddReadOp,
// and no witness.
func TestMinted_NoHonestKillIsADesignFinding(t *testing.T) {
	p := withTodosOps(t, func(ops map[string]*methodcheck.ContractOperation) {
		ops["RecordTodo"].Error = false
		keyedByID(ops["RetrieveList"])
		ops["RetrieveList"].Result = json.RawMessage(`{"$ref":"#/$defs/ItemsLeft"}`)
		keyedByID(ops["RetrieveItemsLeft"])
	})
	fs := Unsatisfiable(p, ContractScope{Contract: todosKey})
	i := slices.IndexFunc(fs, func(f Finding) bool { return f.Code == CodeDiscNoKill && strings.Contains(f.Message(), "RecordTodo") })
	if i < 0 {
		t.Fatalf("Unsatisfiable = %s, want DISC-E/no-kill on RecordTodo", renderFindings(fs))
	}
	if !slices.ContainsFunc(fs[i].Remedies(), func(r Remedy) bool {
		ac, ok := r.(AmendContract)
		if !ok {
			return false
		}
		_, add := ac.Change.(AddReadOp)
		return add
	}) {
		t.Errorf("remedies %+v name no AddReadOp", fs[i].Remedies())
	}
	if _, err := Witness(p, todosKey); err == nil {
		t.Error("a witness exists for a design with no honest kill")
	}
}

// TestMinted_NumberIDOffersSucceedsBesideReturns (I1): an op that mints a number id keeps returns (a
// version a design states by rule) and also offers succeeds (an integer id it cannot know); neither is
// refused.
func TestMinted_NumberIDOffersSucceedsBesideReturns(t *testing.T) {
	p := loadKit(t, mintedKit)
	sc := p.ServiceContracts[todosKey]
	defs := maps.Clone(sc.Defs)
	defs["TodoId"] = json.RawMessage(`{"type":"integer","minimum":1}`)
	sc.Defs = defs
	contracts := maps.Clone(p.ServiceContracts)
	contracts[todosKey] = sc
	p.ServiceContracts = contracts
	f := formOf(t, p, todosKey)
	steps := stepsOn(f, "RecordTodo")
	if len(steps) == 0 {
		t.Fatal("no RecordTodo step")
	}
	h := steps[0].st.Expect
	if want := []FillKind{FillReturns, FillFails, FillSucceeds}; !slices.Equal(h.Accepts, want) || len(h.Minted) != 0 {
		t.Fatalf("%s accepts %v minted %v, want %v and nothing minted", h.ID, h.Accepts, h.Minted, want)
	}
	r := witnessOf(t, p, todosKey)
	for _, fill := range []Fill{returnsOf(`1`), Succeeds{}} {
		r.Holes[h.ID] = fill
		for _, fd := range checkRecord(t, p, todosKey, r, CheckOptions{}) {
			if fd.At() == Locus(HoleLocus{Hole: h.ID}) {
				t.Errorf("%T at %s: %s", fill, h.ID, renderFindings([]Finding{fd}))
			}
		}
	}
}

// TestMinted_ProbeInputFixedByTheStepPrecondition: a probe keyed by the id its step's Precondition mints
// takes the same mint (no input hole, the option's Fixed names the step parameter): first_stimulus_minted's
// RenameList(listId) probed by GetList(listId).
func TestMinted_ProbeInputFixedByTheStepPrecondition(t *testing.T) {
	p := loadKit(t, "first_stimulus_minted.json")
	const key = "listManager"
	f := formOf(t, p, key)
	found := false
	for _, s := range stepsOn(f, "RenameList") {
		if s.st.Effect == nil || !slices.ContainsFunc(s.sf.Pre, func(h Hole) bool { return h.ID == PreHole(s.sf.ID, s.st.Seq, "listId") }) {
			continue // the listId an earlier step mints is a ref to that step's result instead
		}
		for _, o := range s.st.Effect.Options {
			if o.ID != probeOption("list-manager", "GetList") {
				continue
			}
			found = true
			if o.Fixed["listId"] != "listId" {
				t.Errorf("%s fixed %v, want listId fixed by the step's listId", o.ID, o.Fixed)
			}
			if slices.ContainsFunc(o.Holes, func(h Hole) bool { return lastSegment(h.ID) == "listId" }) {
				t.Errorf("%s still has a listId hole", o.ID)
			}
		}
	}
	if !found {
		t.Fatal("no GetList probe on a RenameList step: vacuous")
	}
	if fs := checkRecord(t, p, key, witnessOf(t, p, key), CheckOptions{}); len(fs) != 0 {
		t.Fatalf("witness findings = %s", renderFindings(fs))
	}
}

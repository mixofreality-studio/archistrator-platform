package testplan

import (
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// nodeCallTexts is the calls the views draw at the node, as "<from>-><to>: <label>".
func nodeCallTexts(t *testing.T, p methodcheck.Project, uc, node string) []string {
	t.Helper()
	sys, ok, err := p.System()
	if err != nil || !ok {
		t.Fatalf("System: ok=%v err=%v", ok, err)
	}
	var out []string
	for _, c := range viewCallsAt(sys, uc, node) {
		out = append(out, c.From+"->"+c.To+": "+c.Label)
	}
	return out
}

func indexOf(xs []string, x string) int {
	for i, y := range xs {
		if y == x {
			return i
		}
	}
	return -1
}

func applyOrFatal(t *testing.T, p methodcheck.Project, at Locus, r Remedy) methodcheck.Project {
	t.Helper()
	q, err := ApplyRemedy(p, at, r)
	if err != nil {
		t.Fatalf("ApplyRemedy(%T%+v): %v", r, r, err)
	}
	return q
}

// TestApplyRemedy_AddReadOpDrawsItsCall: AddReadOp declares the read and draws its call where the finding's
// op is drawn, so no view leaves it unreached (CONTRACT-OP-REACHED): after the write it observes into a
// leaf, before it into a Manager (drawn after, it would take the write's drawn chain as its own).
func TestApplyRemedy_AddReadOpDrawsItsCall(t *testing.T) {
	p := loadKit(t, "recorded/run011.json")
	leaf := ContractLocus{Contract: "todoListAccess", Op: "RecordTodo"}
	q := applyOrFatal(t, p, leaf, AmendContract{Contract: leaf.Contract, Op: leaf.Op, Change: AddReadOp{Over: "Todo"}})
	if _, ok := contractOp(q.ServiceContracts["todoListAccess"], "ReadTodo"); !ok {
		t.Fatal("ReadTodo is not declared")
	}
	calls := nodeCallTexts(t, q, "add-a-todo", "n5")
	w, r := indexOf(calls, "todo-keeping-manager->todo-list-access: RecordTodo(member, title) → todo"), indexOf(calls, "todo-keeping-manager->todo-list-access: ReadTodo")
	if w < 0 || r != w+1 {
		t.Fatalf("n5 draws %q: want ReadTodo right after RecordTodo", calls)
	}

	mgr := ContractLocus{Contract: "todoKeepingManager", Op: "AddTodo"}
	q = applyOrFatal(t, p, mgr, AmendContract{Contract: mgr.Contract, Op: mgr.Op, Change: AddReadOp{Over: "AddOutcome"}})
	calls = nodeCallTexts(t, q, "add-a-todo", "n2")
	w, r = indexOf(calls, "todo-web-app->todo-keeping-manager: AddTodo — submits a new todo"), indexOf(calls, "todo-web-app->todo-keeping-manager: ReadAddOutcome")
	if w < 0 || r != w-1 {
		t.Fatalf("n2 draws %q: want ReadAddOutcome right before the first AddTodo into the Manager", calls)
	}
	// applying it again changes nothing
	if again := applyOrFatal(t, q, mgr, AmendContract{Contract: mgr.Contract, Op: mgr.Op, Change: AddReadOp{Over: "AddOutcome"}}); !jsonEqual(again, q) {
		t.Fatal("AddReadOp applied twice changed the design again")
	}
}

// TestApplyRemedy_DrawReadIntoManagerDrawsItsChain: a read drawn into a Manager is classified by its
// drawn chain. Drawn right after the write's call it took the write's chain (RUN-010: list-manager's
// chain calls identityAccess.RecognizeActingParty, a declared write) and stayed a write, so the finding
// never cleared. It is drawn right before that call, with a call into the leaf holding the state, which
// is declared on the leaf's contract (CONTRACT-LABEL-OP).
func TestApplyRemedy_DrawReadIntoManagerDrawsItsChain(t *testing.T) {
	p := loadKit(t, "recorded/run010.json")
	at := ViewLocus{UseCase: "fix-a-todo-s-wording", Node: "a0"}
	q := applyOrFatal(t, p, at, AmendView{UseCase: at.UseCase, Node: at.Node, Change: DrawRead{Into: "list-manager", Over: "list-store"}})
	if a, src := AccessOf(q, "list-manager", "ReadListStore"); a != (Reads{}) || src != SourceDrawn {
		t.Fatalf("AccessOf(list-manager, ReadListStore) = %T%v, %v; want a drawn non-blocking read", a, a, src)
	}
	calls := nodeCallTexts(t, q, at.UseCase, at.Node)
	want := []string{"list-app->list-manager: ReadListStore", "list-manager->list-access: ReadListStore", "list-app->list-manager: rewordTodo"}
	i := indexOf(calls, want[0])
	if i < 0 || i+2 >= len(calls) || calls[i+1] != want[1] || calls[i+2] != want[2] {
		t.Fatalf("a0 draws %q: want %q in a row", calls, want)
	}
	if o, ok := contractOp(q.ServiceContracts["listAccess"], "ReadListStore"); !ok || !o.ReadOnly || o.Blocking {
		t.Fatalf("listAccess declares ReadListStore = %+v, %v: want a non-blocking read", o, ok)
	}
	for _, f := range designFindings(q) {
		if f.At() == Locus(at) {
			t.Fatalf("the finding at %+v remains: %s", at, renderFindings([]Finding{f}))
		}
	}
}

// TestUnsatisfiable_MintIsNoRead: an op that hands out an id is never offered MarkReadOnly (a read mints
// nothing, so the id would be left unminted and PRE-E would offer AddMintOp again: a loop). RUN-013's bus
// holds no state, so a write on it may be a read declared as one, but not a mint.
func TestUnsatisfiable_MintIsNoRead(t *testing.T) {
	p := loadKit(t, "recorded/run013.json")
	site, err := opSite(newDesign(p), "messageBus", "Publish")
	if err != nil {
		t.Fatal(err)
	}
	sc := cloneContract(p.ServiceContracts["messageBus"])
	if err := changeContract(&sc, AmendContract{Contract: "messageBus", Op: "Publish", Change: AddMintOp{Def: "ConsumerID"}}); err != nil {
		t.Fatal(err)
	}
	p.ServiceContracts["messageBus"] = sc
	q, err := drawBeside(p, site, drawSpec{name: "CreateConsumerID", shape: writeShape, over: "ConsumerID"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range Unsatisfiable(q, ContractScope{Contract: "messageBus"}) {
		if f.At() != Locus(ContractLocus{Contract: "messageBus", Op: "CreateConsumerID"}) {
			continue
		}
		found = true
		for _, r := range f.Remedies() {
			if ac, ok := r.(AmendContract); ok {
				if _, mark := ac.Change.(MarkReadOnly); mark {
					t.Fatalf("the mint CreateConsumerID is offered MarkReadOnly: %s", renderFindings([]Finding{f}))
				}
			}
		}
	}
	if !found {
		t.Fatal("no finding at CreateConsumerID: vacuous")
	}
}

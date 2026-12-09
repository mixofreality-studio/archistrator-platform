package testplan

import (
	"reflect"
	"slices"
	"strings"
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

// useCaseCallTexts is every call use case uc's views draw (useCaseSites order), as "<from>-><to>: <label>".
func useCaseCallTexts(t *testing.T, p methodcheck.Project, uc string) []string {
	t.Helper()
	sys, ok, err := p.System()
	if err != nil || !ok {
		t.Fatalf("System: ok=%v err=%v", ok, err)
	}
	var out []string
	for _, s := range useCaseSites(sys, uc) {
		out = append(out, s.call.From+"->"+s.call.To+": "+s.call.Label)
	}
	return out
}

// assertAfterChain: in q (p remedied), the read call is drawn after the write call's whole drawn chain
// into Manager mgr: every call from mgr between them, none after the read before the next call into mgr;
// and the write op's chain verdict is the one it had in p. The read's own chain calls are chain.
func assertAfterChain(t *testing.T, p, q methodcheck.Project, uc, mgr, writeOp, write, read string, chain ...string) {
	t.Helper()
	calls := useCaseCallTexts(t, q, uc)
	w, r := indexOf(calls, write), indexOf(calls, read)
	if w < 0 || r <= w {
		t.Fatalf("%s draws %q: want %q after %q", uc, calls, read, write)
	}
	for i, c := range calls[r+1:] {
		if i < len(chain) && c == chain[i] {
			continue
		}
		if strings.Contains(c, "->"+mgr+":") {
			break
		}
		if strings.HasPrefix(c, mgr+"->") {
			t.Fatalf("%s draws %q: the call %q of %s's chain follows %q, so the read took it", uc, calls, c, mgr, read)
		}
	}
	dp, dq := newDesign(p), newDesign(q)
	c, _ := systemComponent(dq, mgr)
	a0, s0 := dp.managerChains().access(c, writeOp)
	a1, s1 := dq.managerChains().access(c, writeOp)
	if a0 != a1 || s0 != s1 {
		t.Fatalf("%s's chain verdict changed from %T/%v to %T/%v", writeOp, a0, s0, a1, s1)
	}
}

// TestApplyRemedy_AddReadOpDrawsItsCall: AddReadOp declares the read and draws its call where the finding's
// op is drawn, so no view leaves it unreached (CONTRACT-OP-REACHED): right after the write it observes into
// a leaf; into a Manager after the write's whole drawn chain (drawn right after the write's call, it would
// take that chain as its own), where it opens a chain of its own.
func TestApplyRemedy_AddReadOpDrawsItsCall(t *testing.T) {
	p := loadKit(t, "recorded/run011.json")
	leaf := ContractLocus{Contract: "todoListAccess", Op: "RecordTodo"}
	q := applyOrFatal(t, p, leaf, AmendContract{Contract: leaf.Contract, Op: leaf.Op, Change: AddReadOp{Over: "Todo"}})
	if op, ok := contractOp(q.ServiceContracts["todoListAccess"], "ReadTodo"); !ok {
		t.Fatal("ReadTodo is not declared")
	} else if !op.Error {
		t.Error("ReadTodo declares no error, and every ResourceAccess op returns one (CONTRACT-OP-ERROR)")
	}
	calls := nodeCallTexts(t, q, "add-a-todo", "n5")
	w, r := indexOf(calls, "todo-keeping-manager->todo-list-access: RecordTodo(member, title) → todo"), indexOf(calls, "todo-keeping-manager->todo-list-access: ReadTodo")
	if w < 0 || r != w+1 {
		t.Fatalf("n5 draws %q: want ReadTodo right after RecordTodo", calls)
	}

	mgr := ContractLocus{Contract: "todoKeepingManager", Op: "AddTodo"}
	q = applyOrFatal(t, p, mgr, AmendContract{Contract: mgr.Contract, Op: mgr.Op, Change: AddReadOp{Over: "AddOutcome"}})
	assertAfterChain(t, p, q, "add-a-todo", "todo-keeping-manager", "AddTodo",
		"todo-web-app->todo-keeping-manager: AddTodo — submits a new todo", "todo-web-app->todo-keeping-manager: ReadAddOutcome")
	// applying it again changes nothing
	if again := applyOrFatal(t, q, mgr, AmendContract{Contract: mgr.Contract, Op: mgr.Op, Change: AddReadOp{Over: "AddOutcome"}}); !jsonEqual(again, q) {
		t.Fatal("AddReadOp applied twice changed the design again")
	}
}

// TestApplyRemedy_DrawReadIntoManagerDrawsItsChain: a read drawn into a Manager is classified by its
// drawn chain. Drawn right after the write's call it took the write's chain (RUN-010: list-manager's
// chain calls identityAccess.RecognizeActingParty, a declared write) and stayed a write, so the finding
// never cleared. It is drawn after the write's whole chain, with a call into the leaf holding the state
// (declared on the leaf's contract: CONTRACT-LABEL-OP), so it opens a chain of its own that reads.
func TestApplyRemedy_DrawReadIntoManagerDrawsItsChain(t *testing.T) {
	p := loadKit(t, "recorded/run010.json")
	at := ViewLocus{UseCase: "fix-a-todo-s-wording", Node: "a0"}
	q := applyOrFatal(t, p, at, AmendView{UseCase: at.UseCase, Node: at.Node, Change: DrawRead{Into: "list-manager", Over: "list-store"}})
	if a, src := AccessOf(q, "list-manager", "ReadListStore"); a != (Reads{}) || src != SourceDrawn {
		t.Fatalf("AccessOf(list-manager, ReadListStore) = %T%v, %v; want a drawn non-blocking read", a, a, src)
	}
	assertAfterChain(t, p, q, at.UseCase, "list-manager", "rewordTodo",
		"list-app->list-manager: rewordTodo", "list-app->list-manager: ReadListStore", "list-manager->list-access: ReadListStore")
	if o, ok := contractOp(q.ServiceContracts["listAccess"], "ReadListStore"); !ok || !o.ReadOnly || o.Blocking {
		t.Fatalf("listAccess declares ReadListStore = %+v, %v: want a non-blocking read", o, ok)
	}
	for _, f := range designFindings(q) {
		if f.At() == Locus(at) {
			t.Fatalf("the finding at %+v remains: %s", at, renderFindings([]Finding{f}))
		}
	}
}

// remedyOf is the first remedy of the finding of p's design findings at at with code.
func remedyOf(t *testing.T, p methodcheck.Project, code string, at Locus) Remedy {
	t.Helper()
	for _, f := range designFindings(p) {
		if f.Code == code && f.At() == at {
			return f.Remedies()[0]
		}
	}
	t.Fatalf("no %s at %+v", code, at)
	return nil
}

// TestApplyRemedy_WriteJoinsAWriteChain: a write drawn from a Manager into a leaf, inside the chain of a
// Manager op that already writes (RUN-013: CaptureTodo appends), is drawn in that chain, right before the
// call it precedes: no Client-facing Manager op of its own.
func TestApplyRemedy_WriteJoinsAWriteChain(t *testing.T) {
	p := loadKit(t, "recorded/run013.json")
	at := ContractLocus{Contract: "messageBus", Op: "Publish"}
	site, err := opSite(newDesign(p), at.Contract, at.Op)
	if err != nil {
		t.Fatal(err)
	}
	q := applyOrFatal(t, p, at, AmendContract{Contract: at.Contract, Op: at.Op, Change: AddMintOp{Def: "ConsumerID"}})
	calls := useCaseCallTexts(t, q, site.uc)
	// the mint, then the read observeWrite adds after it, then the publish that takes the id
	want := []string{"todo-list-manager->message-bus: CreateConsumerID", "todo-list-manager->message-bus: ReadConsumerID", site.call.From + "->" + site.call.To + ": " + site.call.Label}
	m := indexOf(calls, want[0])
	if m < 0 || m+2 >= len(calls) || calls[m+1] != want[1] || calls[m+2] != want[2] {
		t.Fatalf("%s draws %q: want %q in a row, in CaptureTodo's chain", site.uc, calls, want)
	}
	for _, c := range calls {
		if strings.HasSuffix(c, "->todo-list-manager: CreateConsumerID") {
			t.Fatalf("capture-a-todo draws %q: a Manager op of its own for a write in a write's chain", c)
		}
	}
}

// TestApplyRemedy_WriteSplitsAReadChain: a write drawn from a Manager into a leaf inside the chain of a
// Manager read (reads_without_writer: GetCatalog recalls the catalog) is drawn in a chain of its own, a
// Manager op of the same name right before GetCatalog, so GetCatalog stays a read. The Manager is reached
// through the machine Client catalog-api, so the Client is asked for the op too (requested), as the
// Manager op's mirror (CatalogWriteCatalog).
func TestApplyRemedy_WriteSplitsAReadChain(t *testing.T) {
	p := loadKit(t, "reads_without_writer.json")
	at := ContractLocus{Contract: "catalogAccess", Op: "RecallCatalog"}
	r := remedyOf(t, p, CodePreNoWriter, at)
	w, ok := r.(AmendContract).Change.(AddWriterOp)
	if !ok {
		t.Fatalf("remedy %T%+v, want AddWriterOp", r, r)
	}
	q := applyOrFatal(t, p, at, r)
	name := "Write" + exportName(w.Over)
	want := []string{"shopper->catalog-api: Catalog" + name, "catalog-api->catalog-manager: " + name, "catalog-manager->catalog-access: " + name, "catalog-api->catalog-manager: GetCatalog()"}
	calls := useCaseCallTexts(t, q, "browse-catalog")
	i := indexOf(calls, want[0])
	if i < 0 || i+len(want) > len(calls) || !slices.Equal(calls[i:i+len(want)], want) {
		t.Fatalf("browse-catalog draws %q: want %q in a row", calls, want)
	}
	// The Client's op mirrors the Manager's: same parameters, result, error and access.
	mgr, _ := contractOp(q.ServiceContracts["catalogManager"], name)
	client, ok := contractOp(q.ServiceContracts["catalogApi"], "Catalog"+name)
	mgr.Name = client.Name
	if !ok || !reflect.DeepEqual(client, mgr) {
		t.Fatalf("catalogApi declares %+v (ok=%v), want the mirror of catalogManager's %s %+v", client, ok, name, mgr)
	}
	if a, _ := AccessOf(q, "catalog-manager", "GetCatalog"); a != (Reads{}) {
		t.Fatalf("GetCatalog is %T%v after the remedy, want a non-blocking read", a, a)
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

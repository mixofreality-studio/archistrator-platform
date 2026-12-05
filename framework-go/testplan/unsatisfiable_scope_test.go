package testplan

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

const showListThenRecall = `{"from": "owner", "to": "list-manager", "mode": "sync", "label": "ShowList()", "alt": ""},
              {"from": "list-manager", "to": "todo-list-access", "mode": "sync", "label": "RecallList()", "alt": ""}`

const showListAlone = `{"from": "owner", "to": "list-manager", "mode": "sync", "label": "ShowList()", "alt": ""}`

// A drawn Manager op is classified by its drawn call chain, never by its name: ShowList has no read verb
// but only recalls; AddTodo records. A segment with no call, or an op on no path, decides nothing.
func TestAccessOf_ManagerByDrawnChain(t *testing.T) {
	p := loadKit(t, "ra_empty_list.json")
	delete(p.ServiceContracts, "listManager")
	for op, want := range map[string]Access{"AddTodo": Writes{}, "ShowList": Reads{}} {
		if a, src := AccessOf(p, "list-manager", op); a != want || src != SourceDrawn {
			t.Errorf("AccessOf(%s) = %v, %v; want %v, SourceDrawn", op, a, src, want)
		}
	}
	if a, src := AccessOf(p, "list-manager", "Nope"); a != (Writes{}) || src != SourceUndetermined {
		t.Errorf("AccessOf(Nope) = %v, %v; want Writes, SourceUndetermined (on no path)", a, src)
	}
	p = loadKitEdited(t, "ra_empty_list.json", showListThenRecall, showListAlone)
	delete(p.ServiceContracts, "listManager")
	if a, src := AccessOf(p, "list-manager", "ShowList"); a != (Writes{}) || src != SourceUndetermined {
		t.Errorf("AccessOf(ShowList) with no call = %v, %v; want Writes, SourceUndetermined", a, src)
	}
}

// run039 and run043 draw Manager reads with no read verb (ShowList). Their chains only read, so the
// architecture is clean; run044's message bus is still caught (TestUnsatisfiable_ObsE_ArchitectureDrawn).
func TestUnsatisfiable_ArchitectureManagerReadsByChain(t *testing.T) {
	for _, name := range []string{"run039.json", "run043.json"} {
		if fs := Unsatisfiable(loadHalt(t, name), ArchitectureScope{}); len(fs) != 0 {
			t.Errorf("%s ArchitectureScope = %s, want none", name, renderFindings(fs))
		}
	}
	// An undetermined op on the surface silences OBS-E: ShowList (no call) may be the read.
	p := loadKitEdited(t, "ra_empty_list.json", showListThenRecall, showListAlone)
	p.ServiceContracts = nil
	if fs := withCode(Unsatisfiable(p, ArchitectureScope{}), CodeObsNoReader); slices.ContainsFunc(fs, func(f Finding) bool {
		return strings.Contains(f.Message(), "list-manager")
	}) {
		t.Fatalf("undetermined ShowList: OBS-E = %s, want none on list-manager", renderFindings(fs))
	}
}

// An id that only another layer mints is the caller's key, not a Precondition: here the RA takes a TodoId
// that only the Manager mints. Once the RA's own layer mints it, it is one, and a satisfiable one.
func TestUnsatisfiable_PreE_IdOfAnotherLayerIsTheCallersKey(t *testing.T) {
	todoID := json.RawMessage(`{"$ref":"#/$defs/TodoId"}`)
	withTodoID := func(recordMints bool) methodcheck.Project {
		p := loadKit(t, "ra_empty_list.json")
		for _, k := range []string{"listManager", "todoListAccess"} {
			sc := p.ServiceContracts[k]
			sc.Defs = map[string]json.RawMessage{"TodoId": json.RawMessage(`{"type":"string"}`)}
			p.ServiceContracts[k] = sc
		}
		setOp(p, "listManager", "AddTodo", string(todoID), true)
		editOps(p, "todoListAccess", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
			for i := range ops {
				switch ops[i].Name {
				case "RecallList":
					ops[i].Params = []methodcheck.ContractParam{{Name: "todoId", Schema: todoID}}
				case "RecordTodo":
					if recordMints {
						ops[i].Result = todoID
					}
				}
			}
			return ops
		})
		return p
	}
	pres := func(p methodcheck.Project) int {
		n := 0
		for _, o := range obligationsOf(t, p, "todoListAccess") {
			if _, ok := o.(Precondition); ok {
				n++
			}
		}
		return n
	}
	noPreE := func(p methodcheck.Project) {
		t.Helper()
		if fs := Unsatisfiable(p, ContractScope{Contract: "todoListAccess"}); slices.ContainsFunc(fs, func(f Finding) bool { return f.Family == PREE }) {
			t.Fatalf("todoListAccess = %s, want no PRE-E", renderFindings(fs))
		}
	}
	p := withTodoID(false)
	if n := pres(p); n != 0 {
		t.Fatalf("TodoId minted only by the Manager: %d Preconditions on the RA, want 0", n)
	}
	noPreE(p)
	p = withTodoID(true)
	if n := pres(p); n == 0 {
		t.Fatal("TodoId minted by the RA's own RecordTodo: no Precondition")
	}
	noPreE(p)
}

// Every mint option of ApprovalId needs a ReportId that nothing on the surface mints, with no cycle. That
// is one no-mint finding on the innermost Def, and its remedy clears it.
func TestUnsatisfiable_PreE_InnermostUnminted(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	sc := p.ServiceContracts["approvalManager"]
	sc.Defs = maps.Clone(sc.Defs)
	sc.Defs["ApprovalId"] = json.RawMessage(`{"type":"string"}`)
	p.ServiceContracts["approvalManager"] = sc
	editOps(p, "approvalManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params = []methodcheck.ContractParam{
			{Name: "requestId", Schema: json.RawMessage(`{"$ref":"#/$defs/RequestId"}`)},
			{Name: "approvalId", Schema: json.RawMessage(`{"$ref":"#/$defs/ApprovalId"}`)},
		}
		return append(ops, methodcheck.ContractOperation{Name: "CreateApproval",
			Params: []methodcheck.ContractParam{{Name: "reportId", Schema: json.RawMessage(`{"$ref":"#/$defs/ReportId"}`)}},
			Result: json.RawMessage(`{"$ref":"#/$defs/ApprovalId"}`), Error: true})
	})
	got := Unsatisfiable(p, ContractScope{Contract: "approvalManager"})
	if len(got) != 1 {
		t.Fatalf("approvalManager = %s, want one PRE-E", renderFindings(got))
	}
	assertFinding(t, got[0], PREE, CodePreNoMint, ContractLocus{Contract: "approvalManager", Op: "ApproveRequest"}, DetailedDesign{Component: "approvalManager"},
		AmendContract{Contract: "approvalManager", Op: "ApproveRequest", Change: AddMintOp{Def: "ReportId"}})
	assertMessage(t, got[0], "ApprovalId", "ReportId", "ApproveRequest")
	if !strings.Contains(got[0].Message(), "ApprovalId") {
		t.Fatalf("message %q does not name the Def that needs it", got[0].Message())
	}
}

// At a contract record, a read still to come (drawn, uncontracted) satisfies OBS-E and skips the witness.
// The witness judges the plan as it stands now, so it refuses.
func TestUnsatisfiable_PredictedReadSkipsTheWitness(t *testing.T) {
	p := loadKit(t, "drawn_peer_read.json")
	editOps(p, "orderManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		return slices.DeleteFunc(ops, func(o methodcheck.ContractOperation) bool { return o.Name == "ListOrders" })
	})
	if fs := Unsatisfiable(p, ContractScope{Contract: "orderManager"}); len(fs) != 0 {
		t.Fatalf("orderManager = %s, want none (audit-manager's drawn GetOrderTrail is a read to come)", renderFindings(fs))
	}
	var unsat ErrUnsatisfiable
	if _, err := Witness(p, "orderManager"); !errors.As(err, &unsat) || len(withCode(unsat.Findings, CodeObsNoReader)) != 1 {
		t.Fatalf("Witness(orderManager) = %v, want ErrUnsatisfiable with OBS-E", err)
	}
}

// A prose label (no op name) into a non-Resource component belongs to the architecture, and the finding
// quotes its text. The contract record leaves it to the architecture; the witness refuses it.
func TestUnsatisfiable_ProseLabel(t *testing.T) {
	p := loadKitEdited(t, "ra_empty_list.json", `"label": "RecallList()"`, `"label": "reads the list back"`)
	got := withCode(Unsatisfiable(p, ArchitectureScope{}), CodeProseLabel)
	if len(got) != 1 {
		t.Fatalf("ArchitectureScope prose = %s, want one", renderFindings(Unsatisfiable(p, ArchitectureScope{})))
	}
	assertFinding(t, got[0], DISCE, CodeProseLabel, ViewLocus{UseCase: "add-todo", Node: "a"}, Architecture{},
		AmendView{UseCase: "add-todo", Node: "a", Change: Relabel{Call: "add-todo/a/2", Op: "RecallList"}},
		AmendView{UseCase: "add-todo", Node: "a", Change: Relabel{Call: "add-todo/a/2", Op: "RecordTodo"}})
	assertMessage(t, got[0], "reads the list back", "names no operation")
	if !strings.Contains(got[0].Message(), "reads the list back") {
		t.Fatalf("message %q does not quote the label", got[0].Message())
	}
	if fs := Unsatisfiable(p, ContractScope{Contract: "todoListAccess"}); len(fs) != 0 {
		t.Fatalf("todoListAccess = %s, want none (prose is the architecture's)", renderFindings(fs))
	}
	var unsat ErrUnsatisfiable
	if _, err := Witness(p, "todoListAccess"); !errors.As(err, &unsat) || len(withCode(unsat.Findings, CodeProseLabel)) != 1 {
		t.Fatalf("Witness(todoListAccess) = %v, want ErrUnsatisfiable with the prose label", err)
	}
}

// A read declared as a write is remedied by MarkReadOnly, not by adding a read. Two cases: a Manager op
// whose chain only reads, and a leaf that holds no state at all (no Resource, no read, no state Def).
func TestUnsatisfiable_ReadDeclaredAsWrite(t *testing.T) {
	p := loadKit(t, "ra_empty_list.json")
	editOps(p, "listManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		for i := range ops {
			if ops[i].Name == "ShowList" {
				ops[i].ReadOnly = false
			}
		}
		return ops
	})
	showList := ContractLocus{Contract: "listManager", Op: "ShowList"}
	got := slices.DeleteFunc(withCode(Unsatisfiable(p, ContractScope{Contract: "listManager"}), CodeObsNoReader), func(f Finding) bool {
		return f.At() != Locus(showList)
	})
	if len(got) != 1 {
		t.Fatalf("listManager ShowList OBS-E = %s, want one", renderFindings(got))
	}
	assertFinding(t, got[0], OBSE, CodeObsNoReader, showList, DetailedDesign{Component: "listManager"},
		AmendContract{Contract: "listManager", Op: "ShowList", Change: MarkReadOnly{Op: "ShowList"}})
	assertMessage(t, got[0], "ShowList", "declared a write")

	p = loadKit(t, "bus_longpoll_declared.json")
	editOps(p, "messageBus", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		return slices.DeleteFunc(ops, func(o methodcheck.ContractOperation) bool { return o.Name == "Subscribe" })
	})
	got = Unsatisfiable(p, ContractScope{Contract: "messageBus"})
	if len(got) != 2 {
		t.Fatalf("stateless messageBus = %s, want OBS-E and DISC-E", renderFindings(got))
	}
	// The leaf case is a structural guess: MarkReadOnly leads, and the reader remedy stays.
	at := ContractLocus{Contract: "messageBus", Op: "Publish"}
	assertFinding(t, got[0], OBSE, CodeObsNoReader, at, DetailedDesign{Component: "messageBus"},
		AmendContract{Contract: "messageBus", Op: "Publish", Change: MarkReadOnly{Op: "Publish"}},
		AmendContract{Contract: "messageBus", Op: "Publish", Change: AddReadOp{Over: "MessageBus"}})
	assertMessage(t, got[0], "Publish", "read declared as a write")
	assertFinding(t, got[1], DISCE, CodeDiscNoKill, at, DetailedDesign{Component: "messageBus"},
		AmendContract{Contract: "messageBus", Op: "Publish", Change: WidenResult{}},
		AmendContract{Contract: "messageBus", Op: "Publish", Change: MarkReadOnly{Op: "Publish"}},
		AmendContract{Contract: "messageBus", Op: "Publish", Change: AddReadOp{Over: "MessageBus"}})
	assertMessage(t, got[1], "Publish", "admits no kill")
}

// At a contract record an undetermined drawn peer op may be the read still to come: no OBS-E (and no
// DISC-E through it) when it is the only possible reader (fix round 2, the reviewer's repro).
func TestUnsatisfiable_UndeterminedPeerMayBeTheRead(t *testing.T) {
	p := loadKitEdited(t, "drawn_peer_read.json",
		`{"from": "audit-manager", "to": "order-access", "mode": "sync", "label": "RecallOrders(orderId)", "alt": ""}`,
		`{"from": "audit-manager", "to": "order-manager", "mode": "sync", "label": "PlaceOrder(item)", "alt": ""}`)
	editOps(p, "orderManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		return slices.DeleteFunc(ops, func(o methodcheck.ContractOperation) bool { return o.Name == "ListOrders" })
	})
	if a, src := AccessOf(p, "audit-manager", "GetOrderTrail"); a != (Writes{}) || src != SourceUndetermined {
		t.Fatalf("precondition: AccessOf(GetOrderTrail) = %v, %v; want undetermined (its one call is into a Manager)", a, src)
	}
	if fs := Unsatisfiable(p, ContractScope{Contract: "orderManager"}); len(fs) != 0 {
		t.Fatalf("orderManager = %s, want none (the undetermined GetOrderTrail may be the read)", renderFindings(fs))
	}
}

// A name drawn into a contracted component that resolves to a declared op (a machine client's fronted
// Manager op, or a case-folded spelling) is that op, not an undeclared phantom on the surface.
func TestSurface_DrawnNameResolvingToADeclaredOpIsThatOp(t *testing.T) {
	p := loadHalt(t, "run040.json")
	for _, so := range Surface(p, "mcpTools") {
		if !so.Declared && scenario.Normalize(so.Component) == scenario.Normalize("mcp-tools") {
			t.Errorf("mcpTools surface carries the undeclared %s.%s, which a declared op answers", so.Component, so.Op)
		}
	}
}

// At architecture, a stateful, uncontracted component whose drawn reads have no drawn writer is remedied
// by drawing a writer.
func TestUnsatisfiable_ArchitectureNoWriter(t *testing.T) {
	p := loadKit(t, "reads_without_writer.json")
	p.ServiceContracts = nil
	got := Unsatisfiable(p, ArchitectureScope{})
	at := ViewLocus{UseCase: "browse-catalog", Node: "a"}
	if len(got) != 1 {
		t.Fatalf("ArchitectureScope = %s, want one PRE-E (both ops sit at one node)", renderFindings(got))
	}
	// One finding, one remedy per component: each names the component it draws the writer into.
	assertFinding(t, got[0], PREE, CodePreNoWriter, at, Architecture{},
		AmendView{UseCase: at.UseCase, Node: at.Node, Change: DrawWriter{Into: "catalog-access", Over: "catalog-store"}},
		AmendView{UseCase: at.UseCase, Node: at.Node, Change: DrawWriter{Into: "catalog-manager", Over: "catalog-store"}})
	assertMessage(t, got[0], "RecallCatalog", "no write is drawn")
}

// RUNAS-E fires only where the callee authorizes its caller. An acceptEvent with no actor into a Manager
// raises it; the same chain into a ResourceAccess needs no principal.
func TestUnsatisfiable_RunAsE_OnlyAuthorizingCallees(t *testing.T) {
	p := loadKitEdited(t, "ra_empty_list.json",
		`{"id": "a", "kind": "action", "label": "Add a todo", "roleName": "List owner", "linkedActorId": "owner"}`,
		`{"id": "a", "kind": "acceptEvent", "label": "A todo arrives", "roleName": "List owner", "linkedActorId": null}`,
		`{"from": "owner", "to": "list-manager", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`,
		`{"from": "someone", "to": "list-manager", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`,
		`{"from": "list-manager", "to": "todo-list-access", "mode": "sync", "label": "RecordTodo(title)", "alt": ""}`,
		`{"from": "someone", "to": "todo-list-access", "mode": "sync", "label": "RecordTodo(title)", "alt": ""}`)
	if got := withCode(Unsatisfiable(p, ContractScope{Contract: "listManager"}), CodeRunAsNoActor); len(got) != 1 {
		t.Fatalf("listManager RUNAS-E = %s, want one (an acceptEvent with no actor)", renderFindings(got))
	}
	if got := withCode(Unsatisfiable(p, ContractScope{Contract: "todoListAccess"}), CodeRunAsNoActor); len(got) != 0 {
		t.Fatalf("todoListAccess RUNAS-E = %s, want none (a ResourceAccess authorizes no caller)", renderFindings(got))
	}
}

// A schema that cannot be read is reported as a finding, not swallowed: a malformed one is the contract's;
// a recursive $def, which a hole schema cannot inline, is the platform's.
func TestUnsatisfiable_SchemaInvalid(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	editOps(p, "policyEngine", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params = []methodcheck.ContractParam{{Name: "resource", Schema: json.RawMessage(`{"type":`)}}
		return ops
	})
	got := withCode(Unsatisfiable(p, ContractScope{Contract: "policyEngine"}), CodeValueSchemaInvalid)
	if len(got) != 1 {
		t.Fatalf("policyEngine = %s, want one schema-invalid finding", renderFindings(Unsatisfiable(p, ContractScope{Contract: "policyEngine"})))
	}
	assertFinding(t, got[0], VALUE, CodeValueSchemaInvalid, ContractLocus{Contract: "policyEngine", Op: "Evaluate"}, DetailedDesign{Component: "policyEngine"},
		AmendContract{Contract: "policyEngine", Op: "Evaluate", Change: WidenParam{Param: "resource"}})
	assertMessage(t, got[0], "Evaluate", "schema cannot be read")

	p = loadKit(t, "engine_zero_refusal.json")
	sc := p.ServiceContracts["policyEngine"]
	sc.Defs = map[string]json.RawMessage{"Node": json.RawMessage(`{"type":"object","properties":{"next":{"$ref":"#/$defs/Node"}}}`)}
	p.ServiceContracts["policyEngine"] = sc
	editOps(p, "policyEngine", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params = []methodcheck.ContractParam{{Name: "resource", Schema: json.RawMessage(`{"$ref":"#/$defs/Node"}`)}}
		return ops
	})
	got = withCode(Unsatisfiable(p, ContractScope{Contract: "policyEngine"}), CodeValuePlatform)
	if len(got) != 1 || got[0].Owner() != Owner(Platform{Capability: "recursive-schema"}) {
		t.Fatalf("recursive $def = %s, want one platform finding", renderFindings(Unsatisfiable(p, ContractScope{Contract: "policyEngine"})))
	}
}

package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// loadHalt is a halt fixture (testdata/halts), never edited to force a finding.
func loadHalt(t *testing.T, name string) methodcheck.Project {
	t.Helper()
	return loadKit(t, filepath.Join("halts", name))
}

// loadKitEdited is a kit whose raw JSON has every old replaced by its new (each must occur).
func loadKitEdited(t *testing.T, name string, oldNew ...string) methodcheck.Project {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for i := 0; i+1 < len(oldNew); i += 2 {
		if !strings.Contains(s, oldNew[i]) {
			t.Fatalf("%s: %q does not occur", name, oldNew[i])
		}
		s = strings.Replace(s, oldNew[i], oldNew[i+1], 1)
	}
	p, ok, err := methodcheck.DecodeProject([]byte(s))
	if err != nil || !ok {
		t.Fatalf("decode %s: ok=%v err=%v", name, ok, err)
	}
	return p
}

func renderFindings(fs []Finding) string {
	parts := make([]string, 0, len(fs))
	for _, f := range fs {
		parts = append(parts, fmt.Sprintf("%s %s at %+v owner %T%+v remedies %+v (%s)", f.Family, f.Code, f.At(), f.Owner(), f.Owner(), f.Remedies(), f.Message()))
	}
	return "[" + strings.Join(parts, "; ") + "]"
}

// withCode is the findings of code c.
func withCode(fs []Finding, c string) []Finding {
	return slices.DeleteFunc(slices.Clone(fs), func(f Finding) bool { return f.Code != c })
}

// assertFinding: f has family fam, code, locus, owner and exactly the remedies, and a message.
func assertFinding(t *testing.T, f Finding, fam Family, code string, at Locus, owner Owner, remedies ...Remedy) {
	t.Helper()
	if f.Family != fam || f.Code != code || !reflect.DeepEqual(f.At(), at) || !reflect.DeepEqual(f.Owner(), owner) ||
		!reflect.DeepEqual(f.Remedies(), remedies) || f.Message() == "" {
		t.Fatalf("finding = %s\nwant %s %s at %+v owner %+v remedies %+v", renderFindings([]Finding{f}), fam, code, at, owner, remedies)
	}
}

// assertMessage: f's message carries every part.
func assertMessage(t *testing.T, f Finding, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(f.Message(), p) {
			t.Fatalf("finding message %q does not name %q", f.Message(), p)
		}
	}
}

// TestUnsatisfiable_ObsE_BusLongPoll: the message bus's only read is the blocking long poll Subscribe, so
// nothing observes Publish. The detailed design of messageBus owns it: add a read, or make Subscribe
// non-blocking. (RUN-044 halted on this; its archive lacks the messageBus contract, so the contract-scope
// variant runs on the declared kit and the halt fixture is judged at ArchitectureScope below.)
func TestUnsatisfiable_ObsE_BusLongPoll(t *testing.T) { proveRun044Closes(t) }

// proveRun044Closes is RUN-044's closing reason (SPEC §13) on its shape, bus_longpoll_declared: without a
// non-blocking read of the bus, OBS-E refuses the messageBus contract at design (and the run044 fixture
// at architecture); with Subscribe non-blocking, the ObserveEffect on Publish is discharged by probing
// it, the contract is satisfiable and witnessed, and no Manager reply is attached to Publish (no A1: no
// ObserveReply is owed on the bus).
func proveRun044Closes(t *testing.T) {
	t.Helper()
	p := loadKit(t, "bus_longpoll_declared.json")
	got := withCode(Unsatisfiable(p, ContractScope{Contract: "messageBus"}), CodeObsNoReader)
	if len(got) != 1 {
		t.Fatalf("OBS-E = %s, want one", renderFindings(got))
	}
	assertFinding(t, got[0], OBSE, CodeObsNoReader, ContractLocus{Contract: "messageBus", Op: "Publish"}, DetailedDesign{Component: "messageBus"},
		AmendContract{Contract: "messageBus", Op: "Publish", Change: AddReadOp{Over: "MessageBus"}},
		AmendContract{Contract: "messageBus", Op: "Subscribe", Change: MarkNonBlocking{}})
	assertMessage(t, got[0], "Publish", "non-blocking read")
	if fs := Unsatisfiable(p, ContractScope{Contract: "orderManager"}); len(fs) != 0 {
		t.Fatalf("orderManager = %s, want none", renderFindings(fs))
	}

	// The halt fixture, at architecture: the drawn publish has only the drawn long poll subscribe.
	arch := Unsatisfiable(loadHalt(t, "run044.json"), ArchitectureScope{})
	if !slices.ContainsFunc(withCode(arch, CodeObsNoReader), func(f Finding) bool {
		return strings.Contains(f.Message(), "message-bus") && strings.Contains(f.Message(), "Publish")
	}) {
		t.Fatalf("run044 ArchitectureScope = %s, want OBS-E on message-bus Publish", renderFindings(arch))
	}

	// No A1: the bus owes no ObserveReply, and the blocking read discharges nothing.
	for _, o := range obligationsOf(t, p, "messageBus") {
		if _, reply := o.(ObserveReply); reply {
			t.Fatalf("messageBus owes %+v: a Manager reply is attached to the bus", o)
		}
	}
	effect := ObserveEffect{At: StepRef{Scenario: "place-order-P1", Seq: 1}}
	if !slices.Contains(only[ObserveEffect](obligationsOf(t, p, "messageBus")), effect) {
		t.Fatalf("messageBus owes no %+v", effect)
	}
	if ds := Discharges(p, "messageBus", effect, DefaultCapabilities(p)); len(ds) != 0 {
		t.Fatalf("the long poll discharges %+v, want nothing", ds)
	}
	// The bus's non-blocking read discharges it.
	editOps(p, "messageBus", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		for i := range ops {
			if ops[i].Name == "Subscribe" {
				ops[i].Blocking = false
			}
		}
		return ops
	})
	want := []Discharge{ProbeVia{Component: "message-bus", Op: "Subscribe"}}
	if ds := Discharges(p, "messageBus", effect, DefaultCapabilities(p)); !reflect.DeepEqual(ds, want) {
		t.Fatalf("with Subscribe non-blocking, Discharges = %+v, want %+v", ds, want)
	}
	if fs := Unsatisfiable(p, ContractScope{Contract: "messageBus"}); len(fs) != 0 {
		t.Fatalf("with Subscribe non-blocking, messageBus = %s, want none", renderFindings(fs))
	}
	if _, err := Witness(p, "messageBus"); err != nil {
		t.Fatalf("with Subscribe non-blocking, Witness(messageBus): %v", err)
	}
}

// TestUnsatisfiable_ObsE_ArchitectureDrawn: at architecture, a drawn write with no drawn non-blocking read
// in its layer is owned by the architecture, whose remedy is to draw a read.
func TestUnsatisfiable_ObsE_ArchitectureDrawn(t *testing.T) {
	got := withCode(Unsatisfiable(loadHalt(t, "run044.json"), ArchitectureScope{}), CodeObsNoReader)
	if len(got) == 0 {
		t.Fatal("run044 ArchitectureScope: no OBS-E")
	}
	for _, f := range got {
		at, ok := f.At().(ViewLocus)
		if !ok {
			t.Fatalf("finding at %T, want a ViewLocus: %s", f.At(), renderFindings([]Finding{f}))
		}
		assertFinding(t, f, OBSE, CodeObsNoReader, at, Architecture{},
			AmendView{UseCase: at.UseCase, Node: at.Node, Change: DrawRead{Into: "message-bus", Over: "message-bus"}})
		assertMessage(t, f, "Publish", "message-bus")
	}
	// One finding per drawn write, not per scenario.
	if len(got) != 1 {
		t.Fatalf("run044 OBS-E = %s, want exactly the one on message-bus Publish", renderFindings(got))
	}
}

// TestUnsatisfiable_ObsE_ReplyWithoutResult: a machine client's reply IS its response, so an op with a
// reply and neither a result nor an error cannot state it.
func TestUnsatisfiable_ObsE_ReplyWithoutResult(t *testing.T) {
	p := loadKit(t, "browser_surface.json")
	setOp(p, "webApi", "RequestCreateRequest", ``, false)
	got := withCode(Unsatisfiable(p, ContractScope{Contract: "webApi"}), CodeObsReplyUnstated)
	if len(got) != 1 {
		t.Fatalf("webApi = %s, want one OBS-E reply finding", renderFindings(Unsatisfiable(p, ContractScope{Contract: "webApi"})))
	}
	assertFinding(t, got[0], OBSE, CodeObsReplyUnstated, ContractLocus{Contract: "webApi", Op: "RequestCreateRequest"}, DetailedDesign{Component: "webApi"},
		AmendContract{Contract: "webApi", Op: "RequestCreateRequest", Change: WidenResult{}})
	assertMessage(t, got[0], "RequestCreateRequest", "neither an error nor a result")
}

// TestUnsatisfiable_PreE_NoMint: approvalManager takes a ReportId only report-manager, off its Surface,
// mints. (RUN-042 halted on a precondition its blind author could not set up; its archive carries no
// contract, and at architecture ids are not drawn, so the halt fixture yields no PRE-E: the S2 setup
// model (MintBySetup through the real constructor) is what removes that class.)
func TestUnsatisfiable_PreE_NoMint(t *testing.T) {
	got := Unsatisfiable(loadKit(t, "cross_manager_precondition.json"), ContractScope{Contract: "approvalManager"})
	if len(got) != 1 {
		t.Fatalf("approvalManager = %s, want one PRE-E", renderFindings(got))
	}
	assertFinding(t, got[0], PREE, CodePreNoMint, ContractLocus{Contract: "approvalManager", Op: "ApproveRequest"}, DetailedDesign{Component: "approvalManager"},
		AmendContract{Contract: "approvalManager", Op: "ApproveRequest", Change: AddMintOp{Def: "ReportId"}})
	assertMessage(t, got[0], "ReportId", "ApproveRequest")

	if pre := slices.DeleteFunc(Unsatisfiable(loadHalt(t, "run042.json"), ArchitectureScope{}), func(f Finding) bool { return f.Family != PREE }); len(pre) != 0 {
		t.Fatalf("run042 ArchitectureScope PRE-E = %s, want none (ids are not drawn)", renderFindings(pre))
	}
}

// TestUnsatisfiable_PreE_Cycle: with CopyTag gone, every mint of TagId is cyclic (TagId → GroupId → TagId).
// One finding per (contract, Def), however many steps and nested mints take it.
func TestUnsatisfiable_PreE_Cycle(t *testing.T) {
	p := dropOp(t, loadKit(t, "mint_cycle.json"), "tagManager", "CopyTag")
	editOps(p, "tagManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		return append(ops, methodcheck.ContractOperation{Name: "ListTags", Result: json.RawMessage(`{"type":"object","properties":{"total":{"type":"integer"}}}`), Error: true, ReadOnly: true})
	})
	got := Unsatisfiable(p, ContractScope{Contract: "tagManager"})
	if len(got) != 1 {
		t.Fatalf("tagManager = %s, want one PRE-E", renderFindings(got))
	}
	assertFinding(t, got[0], PREE, CodePreCycle, ContractLocus{Contract: "tagManager", Op: "ApplyTag"}, DetailedDesign{Component: "tagManager"},
		AmendContract{Contract: "tagManager", Op: "ApplyTag", Change: AddMintOp{Def: "TagId"}})
	assertMessage(t, got[0], "TagId", "cyclic")
	if !strings.Contains(got[0].Message(), "cyclic mint chain TagId → GroupId → TagId") {
		t.Fatalf("message %q does not name the cycle", got[0].Message())
	}
}

// TestUnsatisfiable_PreE_ReadsWithoutWriter: a stateful surface whose reads the scenarios assert, with no
// write anywhere on it, can only ever be observed empty.
func TestUnsatisfiable_PreE_ReadsWithoutWriter(t *testing.T) {
	p := loadKit(t, "reads_without_writer.json")
	for _, c := range []struct{ key, op string }{{"catalogManager", "GetCatalog"}, {"catalogAccess", "RecallCatalog"}} {
		got := Unsatisfiable(p, ContractScope{Contract: c.key})
		if len(got) != 1 {
			t.Fatalf("%s = %s, want one PRE-E", c.key, renderFindings(got))
		}
		assertFinding(t, got[0], PREE, CodePreNoWriter, ContractLocus{Contract: c.key, Op: c.op}, DetailedDesign{Component: c.key},
			AmendContract{Contract: c.key, Op: c.op, Change: AddWriterOp{Over: "Catalog"}})
		assertMessage(t, got[0], c.op, "writes the state it reads")
	}
}

// TestUnsatisfiable_RunAsE_EmptyActor: an actor's act that links no actor runs as nobody; the use case
// owns it and its remedy links the actor of the lane.
func TestUnsatisfiable_RunAsE_EmptyActor(t *testing.T) {
	p := loadKitEdited(t, "ra_empty_list.json",
		`{"id": "a", "kind": "action", "label": "Add a todo", "roleName": "List owner", "linkedActorId": "owner"}`,
		`{"id": "a", "kind": "action", "label": "Add a todo", "roleName": "List owner", "linkedActorId": null}`,
		`{"from": "owner", "to": "list-api", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`,
		`{"from": "someone", "to": "list-api", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`)
	want := func(t *testing.T, fs []Finding) {
		t.Helper()
		got := withCode(fs, CodeRunAsNoActor)
		if len(got) != 1 {
			t.Fatalf("RUNAS-E = %s, want one", renderFindings(fs))
		}
		assertFinding(t, got[0], RUNASE, CodeRunAsNoActor, UseCaseLocus{UseCase: "add-todo", Node: "a"}, UseCases{},
			AmendUseCase{UseCase: "add-todo", Node: "a", Change: LinkActor{Actor: "owner"}})
		assertMessage(t, got[0], "add-todo", "no actor")
	}
	want(t, Unsatisfiable(p, ContractScope{Contract: "listManager"}))
	want(t, Unsatisfiable(p, ArchitectureScope{}))
	if _, err := Witness(p, "listManager"); !errors.As(err, new(ErrUnsatisfiable)) {
		t.Fatalf("Witness(listManager) = %v, want ErrUnsatisfiable", err)
	}
}

// TestUnsatisfiable_DiscE_NoKill: a read with no result and no error answers nothing the null fails.
func TestUnsatisfiable_DiscE_NoKill(t *testing.T) {
	p := loadKit(t, "ra_empty_list.json")
	setOp(p, "todoListAccess", "RecallList", ``, false)
	got := withCode(Unsatisfiable(p, ContractScope{Contract: "todoListAccess"}), CodeDiscNoKill)
	if len(got) != 1 {
		t.Fatalf("todoListAccess = %s, want one DISC-E kill", renderFindings(Unsatisfiable(p, ContractScope{Contract: "todoListAccess"})))
	}
	assertFinding(t, got[0], DISCE, CodeDiscNoKill, ContractLocus{Contract: "todoListAccess", Op: "RecallList"}, DetailedDesign{Component: "todoListAccess"},
		AmendContract{Contract: "todoListAccess", Op: "RecallList", Change: WidenResult{}})
	assertMessage(t, got[0], "RecallList", "admits no kill")
}

// TestUnsatisfiable_DiscE_SeparateBoolean: a {permitted: boolean} result admits two values, so the
// refusal and the grant assert differently: no finding. RUN-039 halted on this class; its archive lacks
// the policy engine's contract, so the halt fixture is judged at the scopes it supports (no DISC-E) and the
// boolean case on the engine kit.
func TestUnsatisfiable_DiscE_SeparateBoolean(t *testing.T) {
	if fs := Unsatisfiable(loadKit(t, "engine_zero_refusal.json"), ContractScope{Contract: "policyEngine"}); len(fs) != 0 {
		t.Fatalf("policyEngine = %s, want none", renderFindings(fs))
	}
	p := loadHalt(t, "run039.json")
	for _, s := range []Scope{ArchitectureScope{}, ContractScope{Contract: "todosAccess"}} {
		if disc := slices.DeleteFunc(Unsatisfiable(p, s), func(f Finding) bool { return f.Family != DISCE }); len(disc) != 0 {
			t.Fatalf("run039 %T: DISC-E = %s, want none", s, renderFindings(disc))
		}
	}
}

// TestUnsatisfiable_DiscE_SeparateSingleton: pinned to one value (const), with no error and no probe, the
// two branches cannot assert differently: widen the result.
func TestUnsatisfiable_DiscE_SeparateSingleton(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	setOp(p, "policyEngine", "Evaluate", `{"type":"object","properties":{"permitted":{"const":true}}}`, false)
	got := Unsatisfiable(p, ContractScope{Contract: "policyEngine"})
	if len(got) != 1 {
		t.Fatalf("policyEngine = %s, want one DISC-E", renderFindings(got))
	}
	assertFinding(t, got[0], DISCE, CodeDiscSeparate, ContractLocus{Contract: "policyEngine", Op: "Evaluate"}, DetailedDesign{Component: "policyEngine"},
		AmendContract{Contract: "policyEngine", Op: "Evaluate", Change: WidenResult{}})
	assertMessage(t, got[0], "request-access-P1", "request-access-P2", "Evaluate")
}

// threeWayEngineKit is engine_zero_refusal with a third branch of policy-engine's decision (escalated), so
// its three request-access scenarios are three mutually Separate pairs the witness generates as variants
// 0, 1 and 2.
func threeWayEngineKit(t *testing.T) methodcheck.Project {
	t.Helper()
	return loadKitJSON(t, "engine_zero_refusal.json", func(doc map[string]any) {
		act := doc["slots"].(map[string]any)["4"].(map[string]any)["model"].(map[string]any)["decisions"].([]any)[0].(map[string]any)["useCase"].(map[string]any)["activity"].(map[string]any)
		act["nodes"] = append(act["nodes"].([]any), map[string]any{"id": "escalated", "kind": "sendSignal", "label": "Access escalated", "roleName": "Member", "linkedActorId": "member"})
		act["edges"] = append(act["edges"].([]any),
			map[string]any{"from": "d1", "to": "escalated", "kind": "guardedFlow", "guard": "[escalated]"},
			map[string]any{"from": "escalated", "to": "m", "kind": "controlFlow", "guard": ""})
	})
}

// TestUnsatisfiable_DiscE_SeparateIsThePlansConflict: DISC-E Separate-∃ holds only when the values the
// witness generates for the pair's two variants CONFLICT under the plan's own rule (valuesConflict), not
// when they merely differ: members of disjoint branches and a superset enum member differ, and one
// outcome satisfies both. A k-way decision needs k mutually conflicting variants: a boolean has two.
func TestUnsatisfiable_DiscE_SeparateIsThePlansConflict(t *testing.T) {
	engine := func(t *testing.T) methodcheck.Project { return loadKit(t, "engine_zero_refusal.json") }
	for name, c := range map[string]struct {
		kit      func(*testing.T) methodcheck.Project
		schema   string
		separate bool
	}{
		"member-disjoint oneOf":    {engine, `{"type":"object","properties":{"decision":{"oneOf":[{"type":"object","properties":{"granted":{"const":true}},"required":["granted"]},{"type":"object","properties":{"denied":{"const":true}},"required":["denied"]}]}}}`, true},
		"superset enum":            {engine, `{"type":"object","properties":{"d":{"enum":[{"permitted":true},{"permitted":true,"reason":"x"}]}}}`, true},
		"boolean, 2-way (control)": {engine, `{"type":"object","properties":{"permitted":{"type":"boolean"}}}`, false},
		"boolean, 3-way":           {threeWayEngineKit, `{"type":"object","properties":{"permitted":{"type":"boolean"}}}`, true},
		"integer, 3-way (control)": {threeWayEngineKit, `{"type":"object","properties":{"level":{"type":"integer"}}}`, false},
	} {
		p := c.kit(t)
		setOp(p, "policyEngine", "Evaluate", c.schema, false)
		fs := withCode(Unsatisfiable(p, ContractScope{Contract: "policyEngine"}), CodeDiscSeparate)
		if got := len(fs) > 0; got != c.separate {
			t.Errorf("%s: DISC-E/separate = %s, want reported %v", name, renderFindings(fs), c.separate)
		}
		if !c.separate {
			if _, err := Witness(p, "policyEngine"); err != nil {
				t.Errorf("%s: Witness: %v", name, err)
			}
		}
	}
}

// ---- carried from Task 4.6 review ----

// A derivation error is a platform finding naming it, never a silent empty result (carry 1).
func TestUnsatisfiable_DerivationErrorIsAPlatformFinding(t *testing.T) {
	p := loadKit(t, "ra_empty_list.json")
	s := p.Slots["5"]
	s.Model = json.RawMessage(`{"components": 1}`)
	p.Slots["5"] = s
	for _, scope := range []Scope{ArchitectureScope{}, ContractScope{Contract: "listManager"}, UIDesignScope{Surface: "listManager"}} {
		fs := Unsatisfiable(p, scope)
		if len(fs) != 1 {
			t.Fatalf("%T = %s, want one platform finding", scope, renderFindings(fs))
		}
		gap, ok := fs[0].Owner().(Platform)
		if !ok || fs[0].Code != CodeUnderivable || !strings.Contains(gap.Capability, "derive") || !strings.Contains(fs[0].Message(), "System") {
			t.Fatalf("%T = %s, want a platform finding naming the error", scope, renderFindings(fs))
		}
	}
	if fs := Unsatisfiable(loadKit(t, "ra_empty_list.json"), ContractScope{Contract: "nope"}); len(fs) != 1 || fs[0].Code != CodeUnderivable {
		t.Fatalf("unknown contract = %s, want one platform finding", renderFindings(fs))
	}
}

// A schema that admits no value is the contract's defect, owned by its detailed design; a value the
// generator cannot spell is the platform's (carry 2). A dead optional member surfaces too (carry 4).
func TestUnsatisfiable_ValueSplit(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	editOps(p, "policyEngine", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params = []methodcheck.ContractParam{{Name: "resource", Schema: json.RawMessage(`{"type":["null"],"enum":[1,2]}`)}}
		ops[0].Result = json.RawMessage(`{"type":"object","properties":{"permitted":{"type":"boolean"},"k":{"enum":[0,1],"type":["null"]}}}`)
		return ops
	})
	got := Unsatisfiable(p, ContractScope{Contract: "policyEngine"})
	if len(got) != 1 {
		t.Fatalf("policyEngine = %s, want one VALUE finding", renderFindings(got))
	}
	assertFinding(t, got[0], VALUE, CodeValueAdmitsNone, ContractLocus{Contract: "policyEngine", Op: "Evaluate"}, DetailedDesign{Component: "policyEngine"},
		AmendContract{Contract: "policyEngine", Op: "Evaluate", Change: WidenParam{Param: "resource"}},
		AmendContract{Contract: "policyEngine", Op: "Evaluate", Change: WidenResult{}})
	assertMessage(t, got[0], "Evaluate", "no value satisfies")

	p = loadKit(t, "engine_zero_refusal.json")
	editOps(p, "policyEngine", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params = []methodcheck.ContractParam{{Name: "resource", Schema: json.RawMessage(`{"type":"string","pattern":"^r"}`)}}
		return ops
	})
	got = Unsatisfiable(p, ContractScope{Contract: "policyEngine"})
	if len(got) != 1 || got[0].Code != CodeValuePlatform || got[0].Owner() != Owner(Platform{Capability: "witness-value"}) {
		t.Fatalf("pattern param = %s, want one platform finding", renderFindings(got))
	}
}

// An optional member the generator cannot spell (a pattern) is left out of the witness on purpose:
// omitting an optional member is a legal value, so the plan exists and nothing is reported (carry 4).
func TestUnsatisfiable_OptionalUnspellableMemberIsOmitted(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	setOp(p, "policyEngine", "Evaluate", `{"type":"object","properties":{"permitted":{"type":"boolean"},"note":{"type":"string","pattern":"^n"}}}`, false)
	if fs := Unsatisfiable(p, ContractScope{Contract: "policyEngine"}); len(fs) != 0 {
		t.Fatalf("policyEngine = %s, want none", renderFindings(fs))
	}
	r, err := Witness(p, "policyEngine")
	if err != nil {
		t.Fatal(err)
	}
	e, ok := r.Holes[ExpectHole("request-access-P1", 1)].(Returns)
	if !ok || strings.Contains(string(e.Value), "note") {
		t.Fatalf("expect = %#v, want a Returns without the optional note", r.Holes[ExpectHole("request-access-P1", 1)])
	}
}

// An unresolved step (a drawn label naming no declared op) is the architecture's, relabelled; it is not a
// DISC-E Kill, and the Separate pair it sits in is not reported again (carry 3).
func TestUnsatisfiable_UnresolvedStep(t *testing.T) {
	p := loadKit(t, "ra_empty_list.json")
	editOps(p, "listManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		for i := range ops {
			if ops[i].Name == "ShowList" {
				ops[i].Name = "ShowAll"
			}
		}
		return ops
	})
	got := Unsatisfiable(p, ContractScope{Contract: "listManager"})
	if len(got) != 1 {
		t.Fatalf("listManager = %s, want one unresolved-op finding", renderFindings(got))
	}
	assertFinding(t, got[0], DISCE, CodeUnresolvedOp, ViewLocus{UseCase: "show-list", Node: "a"}, Architecture{},
		AmendView{UseCase: "show-list", Node: "a", Change: Relabel{Call: "show-list/a/1", Op: "ShowAll"}},
		AmendView{UseCase: "show-list", Node: "a", Change: Relabel{Call: "show-list/a/1", Op: "AddTodo"}})
	assertMessage(t, got[0], "ShowList()", "listManager")
}

// A browser reply is judged at UI-design record: no UI design, no entry route to observe it from. At
// contract record it is predicted (the design comes later); the witness needs it now.
func TestUnsatisfiable_UIDesignScope(t *testing.T) {
	p := loadKit(t, "browser_surface.json")
	if fs := Unsatisfiable(p, UIDesignScope{Surface: "webApp"}); len(fs) != 0 {
		t.Fatalf("webApp with a UI design = %s, want none", renderFindings(fs))
	}
	p.PhaseArtifacts.UIDesign = nil
	got := Unsatisfiable(p, UIDesignScope{Surface: "webApp"})
	if len(got) == 0 {
		t.Fatal("webApp without a UI design: no finding")
	}
	for _, f := range got {
		at, _ := f.At().(ContractLocus)
		assertFinding(t, f, OBSE, CodeObsNoUIEntry, at, DetailedDesign{Component: "webApp"},
			AmendContract{Contract: "webApp", Op: at.Op, Change: AddEntryRoute{}})
		assertMessage(t, f, "webApp", "no UI-design entry route", at.Op)
	}
	if fs := Unsatisfiable(p, ContractScope{Contract: "webApp"}); len(fs) != 0 {
		t.Fatalf("webApp ContractScope = %s, want none (browser replies are the UI design's)", renderFindings(fs))
	}
	var unsat ErrUnsatisfiable
	if _, err := Witness(p, "webApp"); !errors.As(err, &unsat) || len(withCode(unsat.Findings, CodeObsNoUIEntry)) == 0 {
		t.Fatalf("Witness(webApp) = %v, want ErrUnsatisfiable with the UI-design finding", err)
	}
	if fs := Unsatisfiable(p, UIDesignScope{Surface: "webApi"}); len(fs) != 0 {
		t.Fatalf("webApi (a machine surface) = %s, want none", renderFindings(fs))
	}
}

package testplan

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// noMisownedRunAs: no finding of fs is the witness's underivable platform gap or a DISC-E kill, the two
// shapes an actorless chain took before RUNAS-E judged the calls behind a Client.
func noMisownedRunAs(t *testing.T, fs []Finding) {
	t.Helper()
	for _, f := range fs {
		if f.Code == CodeUnderivable || f.Code == CodeDiscNoKill {
			t.Fatalf("a mis-owned finding of an actorless chain: %s", renderFindings([]Finding{f}))
		}
	}
}

// runAsAt is the single RUNAS-E of fs.
func runAsAt(t *testing.T, fs []Finding) Finding {
	t.Helper()
	got := withCode(fs, CodeRunAsNoActor)
	if len(got) != 1 {
		t.Fatalf("RUNAS-E = %s, want one (all: %s)", renderFindings(got), renderFindings(fs))
	}
	return got[0]
}

// TestUnsatisfiable_RunAsE_BehindAClient: an actorless act drawn from a caller nobody is reaches the
// Manager behind the Clients through calls, which inherit its empty actor. The Manager's record reports it
// as RUNAS-E at the act's node, the use case's to cure, never as an underivable witness (a platform gap
// no agent can cure).
func TestUnsatisfiable_RunAsE_BehindAClient(t *testing.T) {
	p := runAsKit(t, runAsStray)
	fs := Unsatisfiable(p, ContractScope{Contract: "requestManager"})
	noMisownedRunAs(t, fs)
	assertFinding(t, runAsAt(t, fs), RUNASE, CodeRunAsNoActor, UseCaseLocus{UseCase: "request", Node: "a"}, UseCases{},
		AmendUseCase{UseCase: "request", Node: "a", Change: LinkActor{Actor: "user"}})
}

// TestUnsatisfiable_RunAsE_ClientRooted: an act the view does not draw (the Clients call the Manager with
// no actor's call into them) opens its chains at the Clients' calls: RUNAS-E at that node, LinkActor of
// its lane, which also draws the actor's act into the Client.
func TestUnsatisfiable_RunAsE_ClientRooted(t *testing.T) {
	p := runAsKit(t, runAsClientRooted)
	for _, scope := range []Scope{ContractScope{Contract: "requestManager"}, ArchitectureScope{}} {
		fs := Unsatisfiable(p, scope)
		noMisownedRunAs(t, fs)
		assertFinding(t, runAsAt(t, fs), RUNASE, CodeRunAsNoActor, UseCaseLocus{UseCase: "request", Node: "a"}, UseCases{},
			AmendUseCase{UseCase: "request", Node: "a", Change: LinkActor{Actor: "user"}})
	}
	q := applyOrFatal(t, p, UseCaseLocus{UseCase: "request", Node: "a"}, AmendUseCase{UseCase: "request", Node: "a", Change: LinkActor{Actor: "user"}})
	if calls := nodeCallTexts(t, q, "request", "a"); calls[0] != "user->web-app: AddRequest | CancelRequest — CreateRequest(owner)" {
		t.Fatalf("a draws %q: want the user's act into web-app first, naming its contract's ops", calls)
	}
	if fs := withCode(Unsatisfiable(q, ArchitectureScope{}), CodeRunAsNoActor); len(fs) != 0 {
		t.Fatalf("RUNAS-E after LinkActor = %s", renderFindings(fs))
	}
}

// TestUnsatisfiable_RunAsE_NoLaneIsTheArchitectures: an actorless act in a lane that names no actor of a
// use case with several is the drawing's: one DrawActorAct per actor of the use case.
func TestUnsatisfiable_RunAsE_NoLaneIsTheArchitectures(t *testing.T) {
	p := runAsKit(t, runAsNoLane)
	fs := Unsatisfiable(p, ContractScope{Contract: "requestManager"})
	noMisownedRunAs(t, fs)
	assertFinding(t, runAsAt(t, fs), RUNASE, CodeRunAsNoActor, ViewLocus{UseCase: "request", Node: "a"}, Architecture{},
		AmendView{UseCase: "request", Node: "a", Change: DrawActorAct{Actor: "user"}},
		AmendView{UseCase: "request", Node: "a", Change: DrawActorAct{Actor: "auditor"}})
}

// noPlatform: no finding of fs is the platform's.
func noPlatform(t *testing.T, fs []Finding) {
	t.Helper()
	for _, f := range fs {
		if _, ok := f.Owner().(Platform); ok {
			t.Fatalf("a platform finding: %s", renderFindings([]Finding{f}))
		}
	}
}

// TestUnsatisfiable_RunAsE_EventSender: a webhook (an acceptEvent in lane "Partner", drawn from "partner"
// into the machine Client web-api, linked to no actor) is RUNAS-E at the event, the use case's: declare the
// partner, an external party, as a system actor of the use case. Never a platform finding for the calls
// behind it, and never DrawActorAct over the use case's people. The remedy converges: no RUNAS-E is left,
// and the design gains no Error (UC-SYSTEM-ACTOR included: the partner is linked to nothing and calls no
// browser).
func TestUnsatisfiable_RunAsE_EventSender(t *testing.T) {
	p := runAsKit(t, runAsWebhook)
	want := AmendUseCase{UseCase: "request", Node: "a", Change: DeclareActor{Actor: "partner", Role: "Partner"}}
	for _, scope := range []Scope{ContractScope{Contract: "requestManager"}, ContractScope{Contract: "webApi"}, ArchitectureScope{}} {
		fs := Unsatisfiable(p, scope)
		noMisownedRunAs(t, fs)
		noPlatform(t, fs)
		assertFinding(t, runAsAt(t, fs), RUNASE, CodeRunAsNoActor, UseCaseLocus{UseCase: "request", Node: "a"}, UseCases{}, want)
	}
	q := applyOrFatal(t, p, UseCaseLocus{UseCase: "request", Node: "a"}, want)
	if fs := withCode(designFindings(q), CodeRunAsNoActor); len(fs) != 0 {
		t.Fatalf("RUNAS-E after DeclareActor = %s", renderFindings(fs))
	}
	assertNoNewErrors(t, p, q, "DeclareActor")
}

// TestUnsatisfiable_RunAsE_EventSenderOnABrowserIsAPerson: the same event drawn from "partner" into the
// browser surface web-app too (the reviewer's repro) has a sender only a person can be (UC-SYSTEM-ACTOR: a
// system calls no browser), so DeclareActor is unavailable and the drawing owns it: DrawActorAct over the
// use case's people.
func TestUnsatisfiable_RunAsE_EventSenderOnABrowserIsAPerson(t *testing.T) {
	p := runAsKit(t, runAsAcceptEvent)
	fs := Unsatisfiable(p, ContractScope{Contract: "requestManager"})
	noMisownedRunAs(t, fs)
	noPlatform(t, fs)
	assertFinding(t, runAsAt(t, fs), RUNASE, CodeRunAsNoActor, ViewLocus{UseCase: "request", Node: "a"}, Architecture{},
		AmendView{UseCase: "request", Node: "a", Change: DrawActorAct{Actor: "user"}},
		AmendView{UseCase: "request", Node: "a", Change: DrawActorAct{Actor: "auditor"}})
}

// TestUnsatisfiable_RunAsE_TimerIsThePlatforms: a chain a timer opens (a timeEvent drawn from "clock")
// runs as no actor by design, so no RUNAS-E names the use case; the calls behind it need a principal the
// harness gives, RUNAS-E/platform, never an underivable witness. The kit's review-requests is undrawn
// here: its user's act also reaches requestManager, and a form with any actor offers that actor to run the
// timer's calls as.
func TestUnsatisfiable_RunAsE_TimerIsThePlatforms(t *testing.T) {
	p, err := editSlot(runAsKit(t, runAsTimer), systemKind, func(model map[string]any) error {
		model["dynamicViews"] = slices.DeleteFunc(model["dynamicViews"].([]any), func(v any) bool {
			return v.(map[string]any)["useCaseId"] == "review-requests"
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fs := Unsatisfiable(p, ContractScope{Contract: "requestManager"})
	noMisownedRunAs(t, fs)
	if got := withCode(fs, CodeRunAsNoActor); len(got) != 0 {
		t.Fatalf("RUNAS-E/no-actor on a timer's chain: %s", renderFindings(got))
	}
	got := withCode(fs, CodeRunAsPlatform)
	if len(got) != 1 || got[0].Owner() != Owner(Platform{Capability: "principal"}) {
		t.Fatalf("requestManager = %s, want one RUNAS-E/platform (principal)", renderFindings(fs))
	}
}

// TestUnsatisfiable_RunAsE_KillWaitsOnlyWhenEveryStimulusIsActorless: with work-the-list's act actorless,
// todoMcpApp's RewordTodo is reached only through it, so its Kill waits for the actor; todoWebApp's AddTodo
// is also reached by add-a-todo's act, which has its actor, so its Kill is judged now.
func TestUnsatisfiable_RunAsE_KillWaitsOnlyWhenEveryStimulusIsActorless(t *testing.T) {
	p := newDesign(todomvcActorless(t, "work-the-list"))
	deferred := func(key, op string) bool {
		t.Helper()
		u, err := newUnsat(p, key, false)
		if err != nil {
			t.Fatal(err)
		}
		_, ops := u.runAsFindings()
		return ops[op]
	}
	if !deferred("todoMcpApp", "RewordTodo") {
		t.Error("todoMcpApp.RewordTodo, reached only actorless, must wait for RUNAS-E")
	}
	if deferred("todoWebApp", "AddTodo") {
		t.Error("todoWebApp.AddTodo has an actor-bearing stimulus (add-a-todo): its Kill is judged now")
	}
}

// todomvcActorless is todomvc with use case uc's act n1a unlinked and drawn from "someone".
func todomvcActorless(t *testing.T, uc string) methodcheck.Project {
	t.Helper()
	p := loadProjectFile(t, todomvcPath)
	for k, s := range p.Slots {
		if s.Kind != coreUseCasesKind && s.Kind != systemKind {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(s.Model, &m); err != nil {
			t.Fatal(err)
		}
		if s.Kind == coreUseCasesKind {
			unlinkNode(m, uc, "n1a")
		} else {
			for _, c := range nodeCalls(m, uc, "n1a") {
				if slices.Contains([]string{"team-member", "team-agent"}, stringOf(c["from"])) {
					c["from"] = "someone"
				}
			}
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		s.Model = raw
		p.Slots[k] = s
	}
	return p
}

// unlinkNode unlinks node of use case uc in a core-use-cases model.
func unlinkNode(model map[string]any, uc, node string) {
	for _, d := range objects(model["decisions"]) {
		u, _ := d["useCase"].(map[string]any)
		if u == nil || u["id"] != uc {
			continue
		}
		act, _ := u["activity"].(map[string]any)
		for _, n := range objects(act["nodes"]) {
			if n["id"] == node {
				n["linkedActorId"] = nil
			}
		}
	}
}

// TestUnsatisfiable_RunAsE_TodomvcActorless: todomvc's work-the-list act unlinked and drawn from a caller
// nobody is once raised DISC-E/no-kill on todoMcpApp.RewordTodo (its replies observed by no one, owned by
// the contract), a finding no contract change cures. It is RUNAS-E at n1a, and no kill finding.
func TestUnsatisfiable_RunAsE_TodomvcActorless(t *testing.T) {
	p := todomvcActorless(t, "work-the-list")
	fs := designFindings(p)
	noMisownedRunAs(t, fs)
	assertFinding(t, runAsAt(t, fs), RUNASE, CodeRunAsNoActor, UseCaseLocus{UseCase: "work-the-list", Node: "n1a"}, UseCases{},
		AmendUseCase{UseCase: "work-the-list", Node: "n1a", Change: LinkActor{Actor: "team-member"}})
}

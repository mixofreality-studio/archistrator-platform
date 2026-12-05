package testplan

import (
	"reflect"
	"slices"
	"testing"
)

func TestDischarges_ProbeExcludesBlockingReads(t *testing.T) {
	// bus_longpoll, declared: WatchOrder is a contracted blocking read and AwaitApproval a blocking write;
	// neither is offered. The non-blocking reads are, in declaration order.
	p := loadKit(t, "bus_longpoll.json")
	got := Discharges(p, "orderManager", ObserveEffect{At: StepRef{Scenario: "s", Seq: 1}}, DefaultCapabilities(p))
	want := []Discharge{
		ProbeVia{Component: "order-manager", Op: "GetOrder"},
		ProbeVia{Component: "order-manager", Op: "SubscribeOrders"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Discharges(ObserveEffect) = %v, want %v", got, want)
	}
	// failnext_branch: WatchList (Blocking) is never offered; GetList is.
	p = loadKit(t, "failnext_branch.json")
	got = Discharges(p, "listManager", ObserveEffect{At: StepRef{Scenario: "create-list-P1", Seq: 1}}, DefaultCapabilities(p))
	if want := []Discharge{ProbeVia{Component: "list-manager", Op: "GetList"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("listManager Discharges(ObserveEffect) = %v, want %v", got, want)
	}
}

func TestDischarges_ProbeOwnContractFirst(t *testing.T) {
	// approvalManager's own read leads; the peer requestManager's read follows, although the peer declares
	// it first in its own contract.
	p := loadKit(t, "cross_manager_precondition.json")
	got := Discharges(p, "approvalManager", ObserveEffect{At: StepRef{Scenario: "s", Seq: 1}}, DefaultCapabilities(p))
	want := []Discharge{
		ProbeVia{Component: "approval-manager", Op: "ListApprovals"},
		ProbeVia{Component: "request-manager", Op: "ListRequests"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Discharges(ObserveEffect) = %v, want %v", got, want)
	}
}

func TestDischarges_MintPathIsTyped(t *testing.T) {
	p := loadKit(t, "failnext_branch.json")
	pre := only[Precondition](obligationsOf(t, p, "listManager"))
	if len(pre) != 1 || pre[0].Param != "listId" || pre[0].Def != "ListId" {
		t.Fatalf("listManager Preconditions = %+v, want one on listId (ListId)", pre)
	}
	got := Discharges(p, "listManager", pre[0], DefaultCapabilities(p))
	// One discharge per mint option (Surface order), and per path within an option's result (DFS, members
	// by name): ImportLists carries ListId twice, under archive and under primary.
	want := []Discharge{
		MintBySetup{Component: "list-manager", Op: "CreateList", Path: []PathSeg{Member{Name: "listId"}}},
		MintBySetup{Component: "list-manager", Op: "ImportLists", Path: []PathSeg{Member{Name: "archive"}, Member{Name: "listId"}}},
		MintBySetup{Component: "list-manager", Op: "ImportLists", Path: []PathSeg{Member{Name: "primary"}, Member{Name: "listId"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Discharges(Precondition) = %+v, want %+v", got, want)
	}

	// An array result is indexed explicitly, never "[] means first".
	p = loadKit(t, "nullable_minted.json")
	got = Discharges(p, "listManager", Precondition{At: StepRef{Scenario: "s", Seq: 1}, Param: "listId", Def: "ListId"}, DefaultCapabilities(p))
	want = []Discharge{MintBySetup{Component: "list-manager", Op: "CreateList", Path: []PathSeg{Index{N: 0}, Member{Name: "listId"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nullable Discharges(Precondition) = %+v, want %+v", got, want)
	}

	// A result that IS the Def has the empty path.
	p = loadKit(t, "first_stimulus_minted.json")
	got = Discharges(p, "listManager", Precondition{At: StepRef{Scenario: "s", Seq: 1}, Param: "listId", Def: "ListId"}, DefaultCapabilities(p))
	want = []Discharge{MintBySetup{Component: "list-manager", Op: "CreateList", Path: []PathSeg{}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("first_stimulus Discharges(Precondition) = %+v, want %+v", got, want)
	}
}

func TestDischarges_PreconditionWithoutMintOptionIsEmpty(t *testing.T) {
	// cross_manager_precondition: no Surface op of approvalManager mints ReportId (PRE-E). No option is invented.
	p := loadKit(t, "cross_manager_precondition.json")
	got := Discharges(p, "approvalManager", Precondition{At: StepRef{Scenario: "s", Seq: 1}, Param: "reportId", Def: "ReportId"}, DefaultCapabilities(p))
	if len(got) != 0 {
		t.Fatalf("Discharges(Precondition ReportId) = %+v, want none", got)
	}
}

// TestDischarges_MintPathForEveryMintedDef holds the path walk to the one structural Def walk
// (methodcheck.DefsReached via mintedBy): every Def an operation mints has at least one path in its result,
// and every path ends at that Def.
func TestDischarges_MintPathForEveryMintedDef(t *testing.T) {
	for _, kit := range []string{"failnext_branch.json", "first_stimulus_minted.json", "nullable_minted.json", "cross_manager_precondition.json", "mint_cycle.json", "agent_actor.json"} {
		p := loadKit(t, kit)
		for key, sc := range p.ServiceContracts {
			for _, op := range sc.Interface.Operations {
				for _, d := range mintedBy(sc, op) {
					paths := mintPaths(sc, op.Result, d)
					if len(paths) == 0 {
						t.Errorf("%s %s.%s mints %s but no path reaches it", kit, key, op.Name, d)
					}
					if again := mintPaths(sc, op.Result, d); !reflect.DeepEqual(again, paths) {
						t.Errorf("%s %s.%s: path walk not deterministic: %v vs %v", kit, key, op.Name, paths, again)
					}
				}
			}
		}
	}
}

func TestDischarges_MachineReplyIsResponse(t *testing.T) {
	p := loadKit(t, "failnext_branch.json")
	replies := only[ObserveReply](obligationsOf(t, p, "listApi"))
	if len(replies) != 2 {
		t.Fatalf("listApi ObserveReplies = %+v, want the created and the failed reply", replies)
	}
	for _, r := range replies {
		if r.Surface != Machine {
			t.Fatalf("listApi reply surface = %v, want Machine", r.Surface)
		}
		got := Discharges(p, "listApi", r, DefaultCapabilities(p))
		if want := []Discharge{ResponseIsReply{}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Discharges(%+v) = %v, want %v", r, got, want)
		}
	}
}

func TestDischarges_BrowserReplyIsUIObserve(t *testing.T) {
	p := loadKit(t, "browser_surface.json")
	replies := only[ObserveReply](obligationsOf(t, p, "webApp"))
	if len(replies) == 0 {
		t.Fatal("webApp has no ObserveReply")
	}
	h := HarnessCapabilities{BrowserEntry: map[string]string{"web-app": "#/"}}
	for _, r := range replies {
		if got, want := Discharges(p, "webApp", r, h), []Discharge{UIObserve{}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Discharges(%+v) = %v, want %v", r, got, want)
		}
	}
}

func TestDischarges_RunAsIsPrincipal(t *testing.T) {
	p := loadKit(t, "agent_actor.json")
	runs := only[RunAs](obligationsOf(t, p, "teamManager"))
	if len(runs) == 0 {
		t.Fatal("teamManager has no RunAs")
	}
	for _, r := range runs {
		if got, want := Discharges(p, "teamManager", r, HarnessCapabilities{}), []Discharge{PrincipalFor{}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Discharges(%+v) = %v, want %v", r, got, want)
		}
	}
}

func TestDischarges_DiscHasNoChoice(t *testing.T) {
	p := loadKit(t, "failnext_branch.json")
	obs := obligationsOf(t, p, "listApi")
	kills, seps := only[Kill](obs), only[Separate](obs)
	if len(kills) == 0 || len(seps) == 0 {
		t.Fatalf("listApi Kill %v Separate %v: want both (create-list P1/P2 part at the list-manager decision)", kills, seps)
	}
	for _, o := range []Obligation{kills[0], seps[0]} {
		if got := Discharges(p, "listApi", o, DefaultCapabilities(p)); len(got) != 0 {
			t.Fatalf("Discharges(%+v) = %v, want none (DISC is discharged by evaluation, not a choice)", o, got)
		}
	}
}

func TestDefaultCapabilities(t *testing.T) {
	p := loadKit(t, "failnext_branch.json")
	h := DefaultCapabilities(p)
	// Every non-Engine component whose contract has an Error op; title-engine has one but is an Engine.
	if want := map[string]bool{"list-access": true, "list-api": true, "list-manager": true}; !reflect.DeepEqual(h.FaultSeam, want) {
		t.Fatalf("FaultSeam = %v, want %v", h.FaultSeam, want)
	}
	if !h.Clock {
		t.Fatal("Clock = false, want true")
	}
	// The browser surface's first route; a machine client has no entry.
	if want := map[string]string{"list-web": "#/"}; !reflect.DeepEqual(h.BrowserEntry, want) {
		t.Fatalf("BrowserEntry = %v, want %v", h.BrowserEntry, want)
	}
}

// TestDischarges_NoOfferWithoutCapability sweeps every obligation of every contract: with no capability
// at all, nothing that depends on one is offered. No discharge variant depends on a fault seam (FailNext
// is an environment step, gated where Env is offered), so an empty FaultSeam changes no offer; a browser
// reply is offered UIObserve only where the harness has an entry route for the surface.
func TestDischarges_NoOfferWithoutCapability(t *testing.T) {
	none := HarnessCapabilities{}
	for _, kit := range []string{"failnext_branch.json", "browser_surface.json"} {
		p := loadKit(t, kit)
		full := DefaultCapabilities(p)
		full.BrowserEntry = map[string]string{"web-app": "#/", "list-web": "#/"}
		noSeam := full
		noSeam.FaultSeam = map[string]bool{}
		keys := make([]string, 0, len(p.ServiceContracts))
		for k := range p.ServiceContracts {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, key := range keys {
			for _, o := range obligationsOf(t, p, key) {
				withAll := Discharges(p, key, o, full)
				if got := Discharges(p, key, o, noSeam); !reflect.DeepEqual(got, withAll) {
					t.Errorf("%s %s %+v: an empty FaultSeam changed the offer: %v vs %v", kit, key, o, got, withAll)
				}
				for _, d := range Discharges(p, key, o, none) {
					if c := needs(d); c != capNone {
						t.Errorf("%s %s %+v: offered %+v, which needs a capability the harness lacks", kit, key, o, d)
					}
				}
			}
		}
	}
	// The browser reply is withheld, not replaced, without an entry route.
	p := loadKit(t, "browser_surface.json")
	for _, r := range only[ObserveReply](obligationsOf(t, p, "webApp")) {
		if got := Discharges(p, "webApp", r, none); len(got) != 0 {
			t.Fatalf("Discharges(%+v) without BrowserEntry = %v, want none", r, got)
		}
	}
}

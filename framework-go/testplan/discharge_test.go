package testplan

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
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

func TestDischarges_ProbeExcludesDrawnUncontractedRead(t *testing.T) {
	// drawn_peer_read: audit-manager shares order-store with order-manager, so its drawn, uncontracted
	// GetOrderTrail (a Manager op its drawn chain classifies: its one call recalls from order-access) is
	// on the Surface as a non-blocking read. It has no contract, so no probe schema and no generated call:
	// it is not offered.
	p := loadKit(t, "drawn_peer_read.json")
	so, ok := find(Surface(p, "orderManager"), "audit-manager", "GetOrderTrail")
	if !ok || so.Declared || so.Access != (Reads{}) {
		t.Fatalf("precondition: Surface must carry audit-manager.GetOrderTrail as a drawn non-blocking read, got %+v ok=%v", so, ok)
	}
	got := Discharges(p, "orderManager", ObserveEffect{At: StepRef{Scenario: "s", Seq: 1}}, DefaultCapabilities(p))
	if want := []Discharge{ProbeVia{Component: "order-manager", Op: "ListOrders"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Discharges(ObserveEffect) = %v, want %v", got, want)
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
// (defsReached) both ways: every Def an operation mints has at least one path in its result,
// every path resolves in the result schema to a `$ref` to that Def, and a Def the result does not reach
// has no path. The walk is deterministic.
func TestDischarges_MintPathForEveryMintedDef(t *testing.T) {
	for _, kit := range []string{"failnext_branch.json", "first_stimulus_minted.json", "nullable_minted.json", "cross_manager_precondition.json", "mint_cycle.json", "agent_actor.json", "drawn_peer_read.json"} {
		p := loadKit(t, kit)
		for key, sc := range p.ServiceContracts {
			for _, op := range sc.Interface.Operations {
				for _, d := range mintedBy(sc, op) {
					paths := mintPaths(sc, op.Result, d)
					if len(paths) == 0 {
						t.Errorf("%s %s.%s mints %s but no path reaches it", kit, key, op.Name, d)
					}
					for _, path := range paths {
						if got, ok := resolveRef(sc.Defs, op.Result, path); !ok || got != string(d) {
							t.Errorf("%s %s.%s path %v resolves to %q (ok=%v), want $ref %s", kit, key, op.Name, path, got, ok, d)
						}
					}
					if again := mintPaths(sc, op.Result, d); !reflect.DeepEqual(again, paths) {
						t.Errorf("%s %s.%s: path walk not deterministic: %v vs %v", kit, key, op.Name, paths, again)
					}
				}
				reached := defsReached(op.Result, sc.Defs)
				for d := range sc.Defs {
					if !slices.Contains(reached, d) {
						if paths := mintPaths(sc, op.Result, Def(d)); len(paths) != 0 {
							t.Errorf("%s %s.%s: %s is not reached but has paths %v", kit, key, op.Name, d, paths)
						}
					}
				}
			}
		}
	}
}

// resolveRef follows path through a schema (a $ref to another Def is opened on the way) and answers the
// $def the node at the end references.
func resolveRef(defs map[string]json.RawMessage, node json.RawMessage, path []PathSeg) (string, bool) {
	open := func(n json.RawMessage) json.RawMessage {
		for range 16 {
			tail, ok := methodcheck.SchemaRefTail(n)
			if !ok {
				return n
			}
			n = defs[tail]
		}
		return nil
	}
	for _, seg := range path {
		var n struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Items      json.RawMessage            `json:"items"`
		}
		if json.Unmarshal(open(node), &n) != nil {
			return "", false
		}
		switch s := seg.(type) {
		case Member:
			node = n.Properties[s.Name]
		case Index:
			node = n.Items
		}
	}
	return methodcheck.SchemaRefTail(node)
}

func TestDischarges_MachineReplyIsResponse(t *testing.T) {
	p := loadKit(t, "failnext_branch.json")
	// Every reply of the machine Client is its response: create-list's created and failed replies, and
	// the replies of the use cases that rename and import lists.
	replies := only[ObserveReply](obligationsOf(t, p, "listApi"))
	var created []string
	for _, r := range replies {
		if r.At.Scenario == "create-list-P1" || r.At.Scenario == "create-list-P2" {
			created = append(created, r.Reply.Node)
		}
	}
	if len(replies) != 4 || !slices.Equal(created, []string{"created", "failed"}) {
		t.Fatalf("listApi ObserveReplies = %+v, want the created and the failed reply of create-list, and one each of rename-list and import-lists", replies)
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
	h := HarnessCapabilities{BrowserEntry: map[string]string{"webApp": "#/"}}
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
	// No browser surface: no entry (a machine client has none).
	if len(h.BrowserEntry) != 0 {
		t.Fatalf("BrowserEntry = %v, want none", h.BrowserEntry)
	}
}

// TestDefaultCapabilities_BrowserEntryPerFacet: BrowserEntry is keyed by the contract that owns the UI
// design. Two facets of shop-web each enter at their own design's first route (shopWebArchive's first
// screen has no route, so its first ROUTE is the second screen's); the facet shopWebHelp owns no design
// and never borrows its component's; kioskWeb's design under its key/id has no route, so the next
// candidate (the component's name) answers; the REST client has none.
func TestDefaultCapabilities_BrowserEntryPerFacet(t *testing.T) {
	p := loadKit(t, "browser_facets.json")
	h := DefaultCapabilities(p)
	want := map[string]string{"shopWeb": "#/", "shopWebArchive": "#/archive", "kioskWeb": "#/kiosk"}
	if !reflect.DeepEqual(h.BrowserEntry, want) {
		t.Fatalf("BrowserEntry = %v, want %v", h.BrowserEntry, want)
	}
	reply := ObserveReply{At: StepRef{Scenario: "s", Seq: 1}, Surface: Browser}
	for _, key := range []string{"shopWeb", "shopWebArchive", "kioskWeb"} {
		if got := Discharges(p, key, reply, h); !reflect.DeepEqual(got, []Discharge{UIObserve{}}) {
			t.Fatalf("Discharges(%s browser reply) = %v, want [UIObserve]", key, got)
		}
	}
	if got := Discharges(p, "shopWebHelp", reply, h); len(got) != 0 {
		t.Fatalf("Discharges(shopWebHelp browser reply) = %v, want none (no design of its own)", got)
	}
	// Each facet is gated on its own route: an entry for shopWeb alone does not admit shopWebArchive.
	shopOnly := HarnessCapabilities{BrowserEntry: map[string]string{"shopWeb": "#/"}}
	if got := Discharges(p, "shopWeb", reply, shopOnly); !reflect.DeepEqual(got, []Discharge{UIObserve{}}) {
		t.Fatalf("Discharges(shopWeb) = %v, want [UIObserve]", got)
	}
	if got := Discharges(p, "shopWebArchive", reply, shopOnly); len(got) != 0 {
		t.Fatalf("Discharges(shopWebArchive) with only shopWeb's entry = %v, want none", got)
	}
}

// TestDischarges_UIObserveNeedsBrowserEntry sweeps every obligation of every contract: with an empty
// capability table, nothing that needs a capability (needs != capNone) is offered, and a browser reply is
// withheld, not replaced. UIObserve is the one discharge that needs a capability; the FailNext and Clock
// gates are environment-step offers (Task 4.5) and are tested there.
func TestDischarges_UIObserveNeedsBrowserEntry(t *testing.T) {
	none := HarnessCapabilities{}
	for _, kit := range []string{"failnext_branch.json", "browser_surface.json"} {
		p := loadKit(t, kit)
		keys := make([]string, 0, len(p.ServiceContracts))
		for k := range p.ServiceContracts {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, key := range keys {
			for _, o := range obligationsOf(t, p, key) {
				for _, d := range Discharges(p, key, o, none) {
					if c := needs(d); c != capNone {
						t.Errorf("%s %s %+v: offered %+v, which needs a capability the harness lacks", kit, key, o, d)
					}
				}
			}
		}
	}
	p := loadKit(t, "browser_surface.json")
	replies := only[ObserveReply](obligationsOf(t, p, "webApp"))
	if len(replies) == 0 {
		t.Fatal("webApp has no ObserveReply")
	}
	for _, r := range replies {
		if got := Discharges(p, "webApp", r, none); len(got) != 0 {
			t.Fatalf("Discharges(%+v) without BrowserEntry = %v, want none", r, got)
		}
	}
}

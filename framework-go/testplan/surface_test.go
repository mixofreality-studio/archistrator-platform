package testplan

import (
	"reflect"
	"slices"
	"testing"
)

type opKey struct {
	Component, Op string
	Declared      bool
}

func keysOf(ops []SurfaceOp) []opKey {
	out := make([]opKey, 0, len(ops))
	for _, o := range ops {
		out = append(out, opKey{o.Component, o.Op, o.Declared})
	}
	return out
}

func find(ops []SurfaceOp, component, op string) (SurfaceOp, bool) {
	for _, o := range ops {
		if o.Component == component && o.Op == op {
			return o, true
		}
	}
	return SurfaceOp{}, false
}

func TestSurface_OwnOpsFirst(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	got := Surface(p, "approvalManager")
	want := []opKey{
		{"approval-manager", "ApproveRequest", true},
		{"approval-manager", "ListApprovals", true},
	}
	if len(got) < len(want) || !reflect.DeepEqual(keysOf(got[:len(want)]), want) {
		t.Fatalf("own ops must lead in declaration order, got %v", keysOf(got))
	}
	if o, _ := find(got, "approval-manager", "ApproveRequest"); o.Access != (Writes{}) {
		t.Fatalf("ApproveRequest access = %v, want Writes", o.Access)
	}
	if o, _ := find(got, "approval-manager", "ListApprovals"); o.Access != (Reads{}) {
		t.Fatalf("ListApprovals access = %v, want Reads", o.Access)
	}
}

func TestSurface_SameLayerPeerSharingResource(t *testing.T) {
	// The kit draws only declared ops (CONTRACT-LABEL-OP refuses a drawn op its contracted callee does not
	// declare), so the drawn, uncontracted PurgeRequest is this test's own drawing.
	p := withDrawnCall(t, "cross_manager_precondition.json", map[string]any{"from": "partner-api", "to": "request-manager", "mode": "sync", "label": "PurgeRequest(owner)"})
	got := Surface(p, "approvalManager")
	want := []opKey{
		{"approval-manager", "ApproveRequest", true},
		{"approval-manager", "ListApprovals", true},
		{"request-manager", "ListRequests", true},
		{"request-manager", "CreateRequest", true},
		{"request-manager", "PurgeRequest", false}, // drawn, uncontracted: after the declared ops
	}
	if !reflect.DeepEqual(keysOf(got), want) {
		t.Fatalf("Surface = %v, want %v", keysOf(got), want)
	}
	if o, _ := find(got, "request-manager", "PurgeRequest"); o.Access != (Writes{}) {
		t.Fatalf("drawn PurgeRequest access = %v, want Writes", o.Access)
	}
}

func TestSurface_ExcludesLowerLayer(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	for _, o := range Surface(p, "approvalManager") {
		switch o.Component {
		case "request-access", "report-access", "request-store", "report-store", "pricing-engine":
			t.Fatalf("a Manager's surface carries a lower-layer op: %v", o)
		}
	}
}

func TestSurface_ExcludesPeerNotSharingResource(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	if o, ok := find(Surface(p, "approvalManager"), "report-manager", "BuildReport"); ok {
		t.Fatalf("reportManager reaches a different resource, yet %v is on the surface", o)
	}
	// Sharing is symmetric: requestManager sees approvalManager, never reportManager.
	got := Surface(p, "requestManager")
	if _, ok := find(got, "approval-manager", "ApproveRequest"); !ok {
		t.Fatalf("requestManager must see its peer approvalManager: %v", keysOf(got))
	}
	if _, ok := find(got, "report-manager", "BuildReport"); ok {
		t.Fatal("requestManager must not see reportManager")
	}
}

func TestSurface_BrowserIncludesMachineSiblings(t *testing.T) {
	p := loadKit(t, "browser_surface.json")
	got := Surface(p, "webApp")
	want := []opKey{
		{"web-app", "AddRequest", true},
		{"web-app", "CancelRequest", true},
		{"mcp-server", "RequestCreateRequest", true}, // siblings by id: mcp-server before web-api
		{"web-api", "RequestCreateRequest", true},
		{"web-api", "RequestListRequests", true},
	}
	if !reflect.DeepEqual(keysOf(got), want) {
		t.Fatalf("Surface = %v, want %v", keysOf(got), want)
	}
	// A machine client over a different Manager is no sibling; the Manager itself is a lower layer.
	if _, ok := find(got, "audit-api", "AuditListAudits"); ok {
		t.Fatal("audit-api fronts another Manager")
	}
	if _, ok := find(got, "request-manager", "CreateRequest"); ok {
		t.Fatal("a Manager is another layer")
	}
	// The sibling rule belongs to a browser surface alone. In the kit web-api and mcp-server share the
	// request store (both reach it through request-manager), so each is the other's sharing peer; with no
	// state drawn or related (no call or relationship into request-access), only the sibling rule could put
	// mcp-server on web-api's surface, and it does not.
	stateless := loadKitJSON(t, "browser_surface.json", func(doc map[string]any) {
		intoAccess := func(c any) bool {
			m := c.(map[string]any)
			return m["to"] == "request-access" || m["from"] == "request-access"
		}
		sys := systemOf(doc)
		sys["relationships"] = slices.DeleteFunc(sys["relationships"].([]any), intoAccess)
		for _, v := range objects(sys["dynamicViews"]) {
			for _, st := range objects(v["steps"]) {
				st["calls"] = slices.DeleteFunc(st["calls"].([]any), intoAccess)
			}
		}
	})
	for _, o := range Surface(stateless, "webApi") {
		if o.Component == "mcp-server" {
			t.Fatalf("machine client got a sibling: %v", o)
		}
	}
}

func TestSurface_Authorizes(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	for _, o := range Surface(p, "approvalManager") {
		if !o.Authorizes {
			t.Fatalf("Manager op %v must authorize", o)
		}
	}
	for _, o := range Surface(loadKit(t, "browser_surface.json"), "webApp") {
		if !o.Authorizes {
			t.Fatalf("Client op %v must authorize", o)
		}
	}
	engine := Surface(p, "pricingEngine")
	if len(engine) != 1 || engine[0].Authorizes || engine[0].Op != "Price" {
		t.Fatalf("Engine surface = %v, want one non-authorizing Price", engine)
	}
}

func TestSurface_UnknownContract(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	if got := Surface(p, "noSuchContract"); got != nil {
		t.Fatalf("Surface = %v, want nil", got)
	}
}

// A facet's surface carries its component's other facets right after its own ops (SPEC 5.3: the
// component is in its own layer and shares its own state).
func TestSurface_SiblingFacetsFollowOwnOps(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	got := Surface(p, "ledgerManagerAudit")
	want := []opKey{{"ledger-manager", "ListEntries", true}, {"ledger-manager", "PostEntry", true}}
	if !reflect.DeepEqual(keysOf(got), want) {
		t.Fatalf("facet B surface = %v, want %v", keysOf(got), want)
	}
	got = Surface(p, "ledgerManager")
	want = []opKey{{"ledger-manager", "PostEntry", true}, {"ledger-manager", "ListEntries", true}}
	if !reflect.DeepEqual(keysOf(got), want) {
		t.Fatalf("facet A surface = %v, want %v", keysOf(got), want)
	}
}

// A machine client that is both a same-layer peer and a sibling of the browser surface (web-api fronts the
// Manager web-app fronts) is listed once.
func TestSurface_MachineSiblingListedOnce(t *testing.T) {
	p := loadKit(t, "browser_surface.json")
	n := 0
	for _, o := range Surface(p, "webApp") {
		if o.Component == "web-api" && o.Op == "RequestCreateRequest" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("web-api.RequestCreateRequest listed %d times, want 1", n)
	}
}

// With no committed System the fallback still says who authorizes, from the contract's own layer.
func TestSurface_FallbackAuthorizesFromContractLayer(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	delete(p.Slots, "5")
	for _, o := range Surface(p, "approvalManager") {
		if !o.Authorizes {
			t.Fatalf("Manager op %v must authorize without a System", o)
		}
	}
	if got := Surface(p, "pricingEngine"); len(got) != 1 || got[0].Authorizes {
		t.Fatalf("Engine fallback = %v", got)
	}
}

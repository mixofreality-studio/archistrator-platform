package testplan

import (
	"reflect"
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
	p := loadKit(t, "cross_manager_precondition.json")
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
		{"mcp-server", "CreateRequest", true}, // siblings by id: mcp-server before web-api
		{"web-api", "CreateRequest", true},
		{"web-api", "ListRequests", true},
	}
	if !reflect.DeepEqual(keysOf(got), want) {
		t.Fatalf("Surface = %v, want %v", keysOf(got), want)
	}
	// A machine client over a different Manager is no sibling; the Manager itself is a lower layer.
	if _, ok := find(got, "audit-api", "ListAudits"); ok {
		t.Fatal("audit-api fronts another Manager")
	}
	if _, ok := find(got, "request-manager", "CreateRequest"); ok {
		t.Fatal("a Manager is another layer")
	}
	// The sibling rule belongs to a browser surface alone.
	for _, o := range Surface(p, "webApi") {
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

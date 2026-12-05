package testplan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// OBS-E on a ResourceAccess: the write a stimulus drives into a ResourceAccess needs a non-blocking read
// over the same Resource (the RUN-032 halt, once SYS-RESOURCE-UNREAD's to catch).

// loadKitJSON is a kit with edit applied to its decoded JSON document.
func loadKitJSON(t *testing.T, name string, edit func(doc map[string]any)) methodcheck.Project {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	if raw, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok {
		t.Fatalf("decode %s: ok=%v err=%v", name, ok, err)
	}
	return p
}

// systemOf is the System model of a decoded kit document.
func systemOf(doc map[string]any) map[string]any {
	return doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)
}

// TestUnsatisfiable_ObsE_ResourceAccessUnread pins the RUN-032 shape at architecture: ListManager
// announces through a second ResourceAccess (view-notice-access) into a Resource (view-notice-channel)
// that nothing reads. The architecture owns it, and the remedy draws a read into that ResourceAccess.
func TestUnsatisfiable_ObsE_ResourceAccessUnread(t *testing.T) {
	p := loadKitJSON(t, "ra_empty_list.json", func(doc map[string]any) {
		sys := systemOf(doc)
		sys["components"] = append(sys["components"].([]any),
			map[string]any{"id": "view-notice-access", "name": "ViewNoticeAccess", "kind": "resourceAccess", "layer": "resourceAccess", "encapsulates": "view notices", "atomicBusinessVerbs": []any{"announce"}},
			map[string]any{"id": "view-notice-channel", "name": "ViewNoticeChannel", "kind": "resource", "layer": "resource", "encapsulates": "notice rows", "atomicBusinessVerbs": []any{}})
		sys["relationships"] = append(sys["relationships"].([]any),
			map[string]any{"from": "list-manager", "to": "view-notice-access", "mode": "sync", "label": "announces"},
			map[string]any{"from": "view-notice-access", "to": "view-notice-channel", "mode": "sync", "label": "persists"})
		step := sys["dynamicViews"].([]any)[0].(map[string]any)["steps"].([]any)[0].(map[string]any)
		step["calls"] = append(step["calls"].([]any),
			map[string]any{"from": "list-manager", "to": "view-notice-access", "mode": "sync", "label": "AnnounceListChanged(owner)", "alt": ""})
	})
	got := withCode(Unsatisfiable(p, ArchitectureScope{}), CodeObsNoReader)
	if len(got) != 1 {
		t.Fatalf("OBS-E = %s, want exactly the one on view-notice-access", renderFindings(got))
	}
	at := ViewLocus{UseCase: "add-todo", Node: "a"}
	assertFinding(t, got[0], OBSE, CodeObsNoReader, at, Architecture{},
		AmendView{UseCase: at.UseCase, Node: at.Node, Change: DrawRead{Into: "view-notice-access", Over: "view-notice-channel"}})
	assertMessage(t, got[0], "AnnounceListChanged", "view-notice-access", "non-blocking read")
}

// TestUnsatisfiable_ObsE_ResourceAccessContract: at its contract record, a ResourceAccess write with no
// read drawn or declared over its Resource is owed a read op.
func TestUnsatisfiable_ObsE_ResourceAccessContract(t *testing.T) {
	p := loadKitJSON(t, "ra_empty_list.json", func(doc map[string]any) {
		for _, v := range systemOf(doc)["dynamicViews"].([]any) {
			step := v.(map[string]any)["steps"].([]any)[0].(map[string]any)
			step["calls"] = slices.DeleteFunc(step["calls"].([]any), func(c any) bool { return c.(map[string]any)["label"] == "RecallList()" })
		}
		iface := doc["serviceContracts"].(map[string]any)["todoListAccess"].(map[string]any)["interface"].(map[string]any)
		iface["operations"] = slices.DeleteFunc(iface["operations"].([]any), func(o any) bool { return o.(map[string]any)["name"] == "RecallList" })
	})
	got := withCode(Unsatisfiable(p, ContractScope{Contract: "todoListAccess"}), CodeObsNoReader)
	if len(got) != 1 {
		t.Fatalf("OBS-E = %s, want one", renderFindings(got))
	}
	assertFinding(t, got[0], OBSE, CodeObsNoReader, ContractLocus{Contract: "todoListAccess", Op: "RecordTodo"}, DetailedDesign{Component: "todoListAccess"},
		AmendContract{Contract: "todoListAccess", Op: "RecordTodo", Change: AddReadOp{Over: "TodoListAccess"}})
	assertMessage(t, got[0], "RecordTodo", "non-blocking read")
}

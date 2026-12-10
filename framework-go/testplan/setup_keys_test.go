package testplan

import (
	"encoding/json"
	"strings"
	"testing"
)

// withSetupCall is r's wire form with scenario scn's setup list holding one call of op, its inputs keyed
// as given (raw JSON fills) and its expect succeeds: written as an engineer writes the fill file.
func withSetupCall(t *testing.T, r TestPlanRecord, scn string, op OptionID, inputs map[string]string) json.RawMessage {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(mustJSON(t, r), &doc); err != nil {
		t.Fatal(err)
	}
	in := map[string]any{}
	for k, raw := range inputs {
		in[k] = map[string]any{"kind": "literal", "model": map[string]any{"json": json.RawMessage(raw)}}
	}
	doc["holes"].(map[string]any)[string(SetupHole(scn))] = map[string]any{"kind": "setup", "model": map[string]any{"calls": []any{
		map[string]any{"op": op, "inputs": in, "expect": map[string]any{"kind": "succeeds", "model": map[string]any{}}},
	}}}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestSetup_InputsKeyedByTheirHoleID (RUN-047 F4): a setup call's inputs are keyed by the catalog option's
// own input hole ids, the setup/in/<param> the form shows, one spelling for the form and the fill; a
// bare parameter name is refused, and the finding names the key to write.
func TestSetup_InputsKeyedByTheirHoleID(t *testing.T) {
	p := loadKit(t, mintedKit)
	r := witnessOf(t, p, todosKey)
	f := formOf(t, p, todosKey)
	scn := f.Scenarios[0].ID
	op := setupOption("todos-access", "RecordTodo")
	for _, h := range f.Catalog[slicesIndex(f.Catalog, op)].Holes {
		if h.Kind == HoleKindInput && !strings.HasPrefix(string(h.ID), "setup/in/") {
			t.Fatalf("catalog input hole %s is not setup/in/<param>", h.ID)
		}
	}

	keyed := withSetupCall(t, r, scn, op, map[string]string{"setup/in/owner": `"u1"`, "setup/in/wording": `"milk"`})
	if fs := Check(p, todosKey, keyed, CheckOptions{}); len(fs) != 0 {
		t.Errorf("inputs keyed by their hole ids: %s, want none", renderFindings(fs))
	}

	bare := withSetupCall(t, r, scn, op, map[string]string{"owner": `"u1"`, "wording": `"milk"`})
	fs := Check(p, todosKey, bare, CheckOptions{})
	if len(fs) == 0 {
		t.Fatal("inputs keyed by bare parameter names pass, want them refused")
	}
	if text := renderFindings(fs); !strings.Contains(text, "setup/in/owner") {
		t.Errorf("findings %s do not name the key setup/in/owner", text)
	}
}

// slicesIndex is the index of the catalog option id, which must exist.
func slicesIndex(os []Option, id OptionID) int {
	for i, o := range os {
		if o.ID == id {
			return i
		}
	}
	panic("no option " + string(id))
}

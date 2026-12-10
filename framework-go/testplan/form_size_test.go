package testplan

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
)

// inlineFormBytes is what a tool result may carry inline: one over 50,000 characters is saved to a file
// the test engineer then reads in pages (final-review F2). No todomvc form fits it pretty-printed (the
// smallest is ~65 KB: the scenarios' paths, probe options and holes, not any one repeated list), so the
// stp reads every form by pages and the bound below is a ratchet on the best achieved, per form, after
// the ref targets were factored per scenario (form_reftargets.go): a form may shrink, never grow past it.
const inlineFormBytes = 50_000

// maxFormBytes is each todomvc form's ceiling, pretty-printed with two-space indents: the size achieved,
// rounded up to the next KB.
var maxFormBytes = map[string]int{
	AcceptanceKey:          423_000,
	"accessGrantingEngine": 79_000, // RUN-047 review round 4: the Fails teaching line (k1 needs a reachable failure)
	"listManager":          233_000,
	"listRulingEngine":     67_000, // RUN-047: the minted-id teaching lines
	"messageBus":           84_000,
	"todoApi":              115_000,
	"todoListAccess":       165_000, // RUN-047 review: the probe options' echoes
	"todoMcpApp":           98_000,
	"todoMcpServer":        168_000,
	"todoWebApp":           114_000,
}

// Every todomvc conformance form, each contract's and the acceptance form, stays within its ceiling
// pretty-printed; each over inlineFormBytes is logged, the size the stp pages through.
func TestForm_TodomvcFormsFitInline(t *testing.T) {
	p := todomvc(t)
	sizes := map[string]int{}
	for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		f, err := Form(p, key)
		if err != nil {
			t.Fatalf("Form(%s): %v", key, err)
		}
		sizes[key] = prettySize(t, f)
	}
	f, err := AcceptanceForm(p)
	if err != nil {
		t.Fatalf("AcceptanceForm: %v", err)
	}
	sizes[AcceptanceKey] = prettySize(t, f)
	for _, key := range slices.Sorted(maps.Keys(sizes)) {
		ceiling, ok := maxFormBytes[key]
		switch {
		case !ok:
			t.Errorf("%s form (%d bytes pretty-printed) has no ceiling: add it at its size", key, sizes[key])
		case sizes[key] > ceiling:
			t.Errorf("%s form is %d bytes pretty-printed, over its ceiling %d", key, sizes[key], ceiling)
		case sizes[key] > inlineFormBytes:
			t.Logf("%s: %d bytes, over the %d a tool result carries inline: read by pages", key, sizes[key], inlineFormBytes)
		}
	}
}

// The wire form factors each scenario's ref targets into per-schema lists (form_reftargets.go): expanding
// it, a hole's targets are the first refTargetCount ids of its scenario's refTargetLists[schema] then its
// own refTargets, and that is exactly its catalog in memory, for every hole of every form of every
// fixture (the acceptance forms' plan literals included).
func TestForm_RefTargetsWireIsLossless(t *testing.T) {
	checked := 0
	for name, p := range fixtures(t) {
		forms := map[string]PlanForm{}
		for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
			if f, err := Form(p, key); err == nil {
				forms[key] = f
			}
		}
		if f, err := AcceptanceForm(p); err == nil {
			forms[AcceptanceKey] = f
		}
		for key, f := range forms {
			raw, err := json.Marshal(f)
			if err != nil {
				t.Fatalf("%s/%s: marshal: %v", name, key, err)
			}
			var wire struct {
				Scenarios []struct {
					ID             string                      `json:"id"`
					RefTargetLists map[SchemaKey][]RefTargetID `json:"refTargetLists"`
					Rest           map[string]json.RawMessage  `json:"-"`
				} `json:"scenarios"`
			}
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatalf("%s/%s: unmarshal: %v", name, key, err)
			}
			var generic struct {
				Scenarios []json.RawMessage `json:"scenarios"`
			}
			if err := json.Unmarshal(raw, &generic); err != nil {
				t.Fatal(err)
			}
			for i, sf := range f.Scenarios {
				want := map[HoleID][]RefTargetID{}
				eachHole(sf, func(h Hole) {
					if len(h.RefTargets) > 0 {
						want[h.ID] = h.RefTargets
					}
				})
				got := map[HoleID][]RefTargetID{}
				expandWire(generic.Scenarios[i], wire.Scenarios[i].RefTargetLists, got)
				if !maps.EqualFunc(got, want, slices.Equal) {
					t.Errorf("%s/%s %s: expanded wire ref targets differ from the form's:\n got %v\nwant %v", name, key, sf.ID, got, want)
				}
				checked += len(want)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no hole with ref targets was checked")
	}
}

// expandWire walks a wire scenario's JSON and records, per hole id, its expanded ref targets.
func expandWire(raw json.RawMessage, lists map[SchemaKey][]RefTargetID, out map[HoleID][]RefTargetID) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	var walk func(any)
	walk = func(n any) {
		switch x := n.(type) {
		case map[string]any:
			if id, ok := x["id"].(string); ok {
				if ids := wireTargets(x, lists); len(ids) > 0 {
					out[HoleID(id)] = ids
				}
			}
			for k, c := range x {
				if k != "refTargetLists" && k != "targets" {
					walk(c)
				}
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	walk(v)
}

// wireTargets is one wire hole's expanded ref targets: the first refTargetCount ids of the scenario's
// list under its schema, then its own refTargets.
func wireTargets(x map[string]any, lists map[SchemaKey][]RefTargetID) []RefTargetID {
	var ids []RefTargetID
	if c, ok := x["refTargetCount"].(float64); ok {
		schema, _ := x["schema"].(string)
		ids = append(ids, lists[SchemaKey(schema)][:int(c)]...)
	}
	rest, _ := x["refTargets"].([]any)
	for _, r := range rest {
		ids = append(ids, RefTargetID(r.(string)))
	}
	return ids
}

func prettySize(t *testing.T, f PlanForm) int {
	t.Helper()
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return len(raw)
}

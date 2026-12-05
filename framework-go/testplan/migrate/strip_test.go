package migrate

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type tEdge struct{ from, to, kind, guard string }

// doc builds a one-use-case document around the given nodes and edges.
func doc(t *testing.T, nodes string, edges []tEdge) []byte {
	t.Helper()
	es := []map[string]string{}
	for _, e := range edges {
		es = append(es, map[string]string{"from": e.from, "to": e.to, "kind": e.kind, "guard": e.guard})
	}
	eb, err := json.Marshal(es)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(`{"useCase":{"id":"uc1","activity":{"nodes":` + nodes + `,"edges":` + string(eb) + `}}}`)
}

func edgesOf(t *testing.T, raw []byte) []tEdge {
	t.Helper()
	var d struct {
		UseCase struct {
			Activity struct {
				Edges []map[string]string `json:"edges"`
			} `json:"activity"`
		} `json:"useCase"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	var out []tEdge
	for _, e := range d.UseCase.Activity.Edges {
		out = append(out, tEdge{e["from"], e["to"], e["kind"], e["guard"]})
	}
	return out
}

func TestStrip_RewiresThroughObjectNode(t *testing.T) {
	in := doc(t, `[{"id":"a","kind":"action"},{"id":"obj","kind":"objectNode","inState":"[s]"},{"id":"b","kind":"action"}]`,
		[]tEdge{{"a", "obj", "guardedFlow", "[found]"}, {"obj", "b", "controlFlow", ""}})
	out, rep, err := StripObservations(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []tEdge{{"a", "b", "guardedFlow", "[found]"}}
	if got := edgesOf(t, out); !reflect.DeepEqual(got, want) {
		t.Fatalf("edges = %v, want %v", got, want)
	}
	if !reflect.DeepEqual(rep.ObjectNodes, []NodeRef{{"uc1", "obj"}}) {
		t.Fatalf("ObjectNodes = %v", rep.ObjectNodes)
	}
	if bytes.Contains(out, []byte("objectNode")) {
		t.Fatalf("objectNode survived: %s", out)
	}
}

func TestStrip_FanInFanOut(t *testing.T) {
	in := doc(t, `[{"id":"a","kind":"action"},{"id":"c","kind":"action"},{"id":"obj","kind":"objectNode"},{"id":"b","kind":"action"},{"id":"d","kind":"action"}]`,
		[]tEdge{
			{"a", "obj", "controlFlow", ""}, {"c", "obj", "controlFlow", ""},
			{"obj", "b", "controlFlow", ""}, {"obj", "d", "controlFlow", ""},
			{"a", "b", "controlFlow", ""}, // already present: no duplicate
		})
	out, _, err := StripObservations(in)
	if err != nil {
		t.Fatal(err)
	}
	got := edgesOf(t, out)
	want := map[tEdge]bool{
		{"a", "b", "controlFlow", ""}: true, {"a", "d", "controlFlow", ""}: true,
		{"c", "b", "controlFlow", ""}: true, {"c", "d", "controlFlow", ""}: true,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d edges %v, want 4", len(got), got)
	}
	seen := map[tEdge]bool{}
	for _, e := range got {
		if !want[e] || seen[e] {
			t.Fatalf("unexpected or duplicate edge %v in %v", e, got)
		}
		seen[e] = true
	}
}

func TestStrip_ChainOfObjectNodes(t *testing.T) {
	in := doc(t, `[{"id":"a","kind":"action"},{"id":"o1","kind":"objectNode"},{"id":"o2","kind":"objectNode"},{"id":"b","kind":"action"}]`,
		[]tEdge{{"a", "o1", "controlFlow", ""}, {"o1", "o2", "controlFlow", ""}, {"o2", "b", "controlFlow", ""}})
	out, rep, err := StripObservations(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := edgesOf(t, out), []tEdge{{"a", "b", "controlFlow", ""}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("edges = %v, want %v", got, want)
	}
	if len(rep.ObjectNodes) != 2 {
		t.Fatalf("ObjectNodes = %v", rep.ObjectNodes)
	}
}

func TestStrip_GuardedOutEdgeIsMalformed(t *testing.T) {
	in := doc(t, `[{"id":"a","kind":"action"},{"id":"obj","kind":"objectNode"},{"id":"b","kind":"action"}]`,
		[]tEdge{{"a", "obj", "controlFlow", ""}, {"obj", "b", "guardedFlow", "[x]"}})
	out, rep, err := StripObservations(in)
	if err == nil {
		t.Fatal("want an error")
	}
	if !reflect.DeepEqual(rep.MalformedGuards, []NodeRef{{"uc1", "obj"}}) {
		t.Fatalf("MalformedGuards = %v", rep.MalformedGuards)
	}
	if !bytes.Equal(out, in) {
		t.Fatalf("a refused document must come back unchanged, got %s", out)
	}
}

func TestStrip_DeletesInStateAndAnchorKeepsNotes(t *testing.T) {
	in := doc(t, `[{"id":"a","kind":"action","inState":"[s]"},{"id":"n","kind":"note","label":"keep","anchor":"a"}]`, nil)
	out, rep, err := StripObservations(in)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Fields != 2 {
		t.Fatalf("Fields = %d, want 2", rep.Fields)
	}
	if bytes.Contains(out, []byte("inState")) || bytes.Contains(out, []byte("anchor")) {
		t.Fatalf("fields survived: %s", out)
	}
	if !bytes.Contains(out, []byte(`"keep"`)) || !bytes.Contains(out, []byte(`"note"`)) {
		t.Fatalf("note was lost: %s", out)
	}
}

func TestStrip_Idempotent(t *testing.T) {
	in, err := os.ReadFile("testdata/strip_in.json")
	if err != nil {
		t.Fatal(err)
	}
	once, _, err := StripObservations(in)
	if err != nil {
		t.Fatal(err)
	}
	twice, rep, err := StripObservations(once)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(once, twice) {
		t.Fatalf("not idempotent:\n%s\n---\n%s", once, twice)
	}
	if len(rep.ObjectNodes) != 0 || rep.Fields != 0 {
		t.Fatalf("second pass changed things: %+v", rep)
	}
}

func TestStrip_Golden(t *testing.T) {
	in, err := os.ReadFile("testdata/strip_in.json")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/strip_out.json")
	if err != nil {
		t.Fatal(err)
	}
	got, rep, err := StripObservations(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("golden mismatch:\n%s", got)
	}
	if !bytes.Contains(got, []byte(`Find \u003cthing\u003e \u0026 show`)) {
		t.Fatalf("HTML escapes were not kept as the codec writes them:\n%s", got)
	}
	if !reflect.DeepEqual(rep.ObjectNodes, []NodeRef{{"find-thing", "found"}}) || rep.Fields != 4 {
		t.Fatalf("report = %+v", rep)
	}
}

func TestStrip_DanglingObjectNodeIsRefused(t *testing.T) {
	cases := map[string][]tEdge{
		"no-in":     {{"obj", "b", "controlFlow", ""}},
		"no-out":    {{"a", "obj", "controlFlow", ""}},
		"self-loop": {{"a", "obj", "controlFlow", ""}, {"obj", "obj", "controlFlow", ""}},
		"isolated":  {},
	}
	for name, edges := range cases {
		t.Run(name, func(t *testing.T) {
			in := doc(t, `[{"id":"a","kind":"action"},{"id":"obj","kind":"objectNode"},{"id":"b","kind":"action"}]`, edges)
			out, rep, err := StripObservations(in)
			if err == nil {
				t.Fatal("want an error")
			}
			if !reflect.DeepEqual(rep.Dangling, []NodeRef{{"uc1", "obj"}}) {
				t.Fatalf("Dangling = %v", rep.Dangling)
			}
			if !bytes.Equal(out, in) {
				t.Fatalf("a refused document must come back unchanged, got %s", out)
			}
		})
	}
}

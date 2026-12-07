package testplan

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A schema "type" is a string or a nullable array of one type; any other array leaves the node
// undetermined, so openSchemaNode refuses it and the zero model predicts nothing for it.
func TestSchemaType_Table(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    schemaType
		decodes bool
	}{
		{"plain string", `"array"`, "array", true},
		{"nullable", `["null","array"]`, "array", true},
		{"nullable object", `["object","null"]`, "object", true},
		{"union", `["string","integer"]`, "", false},
		{"null alone", `["null"]`, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ty schemaType
			err := json.Unmarshal([]byte(c.in), &ty)
			if (err == nil) != c.decodes || ty != c.want {
				t.Fatalf("decode %s = %q, err %v; want %q, decodes %v", c.in, ty, err, c.want, c.decodes)
			}
			node := json.RawMessage(`{"type":` + c.in + `,"items":{"type":"string"}}`)
			if n, ok := openSchemaNode(node, nil); ok != c.decodes || n.Type != c.want {
				t.Fatalf("openSchemaNode(%s) = %q, %v; want %q, %v", c.in, n.Type, ok, c.want, c.decodes)
			}
		})
	}
}

// A def's expansion must not depend on map order or on the path that reached it: Target is one hop from
// the root by "z" and eleven hops by "a", and every call returns the same set.
func TestDefsReached_Deterministic(t *testing.T) {
	defs := map[string]json.RawMessage{"Target": json.RawMessage(`{"type":"object","properties":{"deep":{"$ref":"#/$defs/Leaf"}}}`), "Leaf": json.RawMessage(`{"type":"string"}`)}
	for i := range 11 {
		next := "Target"
		if i < 10 {
			next = fmt.Sprintf("C%d", i+1)
		}
		defs[fmt.Sprintf("C%d", i)] = json.RawMessage(fmt.Sprintf(`{"type":["null","object"],"properties":{"p":{"$ref":"#/$defs/%s"}}}`, next))
	}
	root := json.RawMessage(`{"type":"object","properties":{"a":{"$ref":"#/$defs/C0"},"z":{"$ref":"#/$defs/Target"},"cyc":{"$ref":"#/$defs/Cyc"}}}`)
	defs["Cyc"] = json.RawMessage(`{"type":["null","array"],"items":{"$ref":"#/$defs/Cyc"}}`)
	first := defsReached(root, defs)
	for _, want := range []string{"C0", "C10", "Cyc", "Leaf", "Target"} {
		if !slices.Contains(first, want) {
			t.Fatalf("defsReached missing %s: %v", want, first)
		}
	}
	for range 100 {
		if got := defsReached(root, defs); !slices.Equal(got, first) {
			t.Fatalf("non-deterministic: %v vs %v", got, first)
		}
	}
	if strings.Contains(strings.Join(first, ","), "Nope") {
		t.Fatal("unexpected def")
	}
}

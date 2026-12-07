package testplan

import (
	"encoding/json"
	"slices"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// defsReached is every $def a schema reaches, in name order, through $ref, properties and items,
// following each $def's own schema. A type written as an array ({"type":["null","array"]}) is walked
// like its non-null type. It is the one structural Def walk: Mints, the discharge paths and the design
// gates share it.
func defsReached(schema json.RawMessage, defs map[string]json.RawMessage) []string {
	reached := map[string]bool{}
	walkDefs(schema, defs, reached)
	out := make([]string, 0, len(reached))
	for d := range reached {
		out = append(out, d)
	}
	slices.Sort(out)
	return out
}

// walkDefs is a reachability closure: a $def's expansion does not depend on the path that reached it, so
// the visited set alone bounds $ref cycles and the result is independent of map order. Inline nesting is
// finite (it is a decoded JSON document). The node's "type" is not read: the walk follows the
// structure, so a nullable or union type cannot cut it short.
func walkDefs(node json.RawMessage, defs map[string]json.RawMessage, into map[string]bool) {
	if len(node) == 0 {
		return
	}
	if tail, ok := methodcheck.SchemaRefTail(node); ok {
		if into[tail] {
			return
		}
		into[tail] = true
		walkDefs(defs[tail], defs, into)
		return
	}
	var n struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
	}
	if json.Unmarshal(node, &n) != nil {
		return
	}
	for _, sub := range n.Properties {
		walkDefs(sub, defs, into)
	}
	walkDefs(n.Items, defs, into)
}

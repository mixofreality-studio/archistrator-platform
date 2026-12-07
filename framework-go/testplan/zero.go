package testplan

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// ZeroResult is what the null of an op answers for result schema (SPEC §5.11): the JSON of the Go zero
// value modelgen emits for it, as the generated comparator sees it, or nil when that is undecidable (a
// schema that does not state its shape). The schema is self-contained: an inlined hole schema of the form,
// or a contract's result schema carrying the contract's $defs. It is the one zero function: DISC (killed),
// DISC-E and the witness (returnsKills), and testgen's comparator all read it. Its references resolve
// against the schema's own top-level $defs (a schema with none, such as a form's inlined hole schema,
// resolves nothing).
func ZeroResult(schema json.RawMessage) json.RawMessage {
	var top struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	_ = json.Unmarshal(schema, &top) // a schema that is no object has no $defs, and zeroResult refuses it
	zero, ok := zeroResult(schema, top.Defs, 0)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(zero)
	if err != nil {
		return nil
	}
	return raw
}

// Satisfies reports whether actual satisfies expected as a subset, with the generated assertion's
// semantics: every expected member present and matching, arrays element-wise and of equal length, scalars
// equal as JSON values. It is the one subset comparator: testgen emits a call to its generated twin.
// A document that does not decode satisfies nothing.
func Satisfies(actual, expected json.RawMessage) bool {
	var a, e any
	if json.Unmarshal(actual, &a) != nil || json.Unmarshal(expected, &e) != nil {
		return false
	}
	return zeroSatisfies(e, a)
}

// returnsKill is k2 for one Returns value against a self-contained result schema: the null's result is
// decidable (ZeroResult) and does not satisfy the non-empty val. It is THE "decidable non-zero" predicate:
// the plan's Kill (killed) and the design's Kill ∃ and witness (returnsKills) both judge through it.
func returnsKill(schema, val json.RawMessage) bool {
	if emptyValue(val) || !json.Valid(val) {
		return false // asserts nothing, or nothing decidable
	}
	zero := ZeroResult(schema)
	return zero != nil && !Satisfies(zero, val)
}

// withDefs is a contract's schema raw made self-contained: the contract's $defs added at its top, so its
// references resolve (ZeroResult). A schema that is no object, or a contract with no $defs, is raw itself.
func withDefs(raw json.RawMessage, defs map[string]json.RawMessage) json.RawMessage {
	if len(defs) == 0 {
		return raw
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return raw
	}
	if _, own := m["$defs"]; own {
		return raw
	}
	d, err := json.Marshal(defs)
	if err != nil {
		return raw
	}
	m["$defs"] = d
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

// emptyValue reports a Returns value that asserts nothing: absent, whitespace, null or {}. A value of
// [], 0, false or "" is a legal assertion.
func emptyValue(v json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(v))
	if trimmed == "" || trimmed == "null" {
		return true
	}
	var m map[string]any
	return json.Unmarshal([]byte(trimmed), &m) == nil && len(m) == 0
}

// zeroResult is the JSON form of what a null subject returns, as the generated comparator sees it: the
// json.Marshal of the Go zero value modelgen emits for schema (modelgen/emit_defs.go emitStructField),
// judged by the generated subset() (testgen/emit_go.go matchHelpers). The correspondence:
//   - a string, number or boolean is "", 0, false;
//   - an array or map is a nil slice or map, which marshals null (never []);
//   - an object is a struct: a required member keeps its zero (a required nested object is its zero
//     object), while a non-required member is a pointer with omitempty, so the zero OMITS it and an
//     expectation naming it ({"note":""} on an optional note) is not satisfied by the null.
//
// ok is false for a schema that does not state its shape.
func zeroResult(schema json.RawMessage, defs map[string]json.RawMessage, depth int) (any, bool) {
	if depth > 8 {
		return nil, false
	}
	n, ok := openSchemaNode(schema, defs)
	if !ok {
		return nil, false
	}
	switch n.Type {
	case "string":
		return "", true
	case "integer", "number":
		return float64(0), true
	case "boolean":
		return false, true
	case "array":
		return nil, true
	case "object", "":
		return zeroObject(n, defs, depth)
	}
	return nil, false
}

// zeroObject is the zero result of an object schema: a map of its required properties' zeros; a
// non-required property is omitted (see zeroResult). ok is false when the object states no properties.
func zeroObject(n schemaNode, defs map[string]json.RawMessage, depth int) (any, bool) {
	if len(n.Properties) == 0 {
		return nil, false
	}
	required := make(map[string]bool, len(n.Required))
	for _, r := range n.Required {
		required[r] = true
	}
	obj := make(map[string]any, len(n.Properties))
	for name, sub := range n.Properties {
		if !required[name] {
			continue
		}
		if z, ok := zeroResult(sub, defs, depth+1); ok {
			obj[name] = z
		}
	}
	return obj, true
}

// zeroSatisfies reports whether the zero result is a JSON superset of want, with the generated
// assertion's semantics: every expected member present and matching, arrays element-wise, scalars equal.
func zeroSatisfies(want, zero any) bool {
	switch w := want.(type) {
	case map[string]any:
		return zeroSatisfiesObject(w, zero)
	case []any:
		return zeroSatisfiesArray(w, zero)
	default:
		return reflect.DeepEqual(want, zero)
	}
}

// zeroSatisfiesObject is zeroSatisfies for an expected object: every expected member present and matching.
func zeroSatisfiesObject(w map[string]any, zero any) bool {
	z, ok := zero.(map[string]any)
	if !ok {
		return false
	}
	for k, wv := range w {
		zv, ok := z[k]
		if !ok || !zeroSatisfies(wv, zv) {
			return false
		}
	}
	return true
}

// zeroSatisfiesArray is zeroSatisfies for an expected array: same length, element-wise.
func zeroSatisfiesArray(w []any, zero any) bool {
	z, ok := zero.([]any)
	if !ok || len(z) != len(w) {
		return false // a null zero (nil) is not an array
	}
	for i := range w {
		if !zeroSatisfies(w[i], z[i]) {
			return false
		}
	}
	return true
}

// schemaType is a JSON Schema "type", which is a string or an array of strings. A nullable node
// ({"type":["null","array"]}) reads as its one non-null type; any other array (a real union, or null
// alone) is an error, so the node is undecodable and every reader treats it as undetermined.
type schemaType string

// UnmarshalJSON accepts the string and the array form.
func (t *schemaType) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*t = schemaType(one)
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	many = slices.DeleteFunc(many, func(s string) bool { return s == "null" })
	if len(many) != 1 {
		// A real union, or null alone: the node is undetermined, which is what an undecodable node means.
		return fmt.Errorf("testplan: schema type %s names %d non-null types, want exactly 1", b, len(many))
	}
	*t = schemaType(many[0])
	return nil
}

// schemaNode is the slice of a JSON Schema node the zero model reads.
type schemaNode struct {
	Type       schemaType                 `json:"type"`
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
	OneOf      []json.RawMessage          `json:"oneOf"`
	AnyOf      []json.RawMessage          `json:"anyOf"`
	AllOf      []json.RawMessage          `json:"allOf"`
}

// openSchemaNode decodes a node after following its $ref chain; ok is false when the shape cannot be
// determined (an unresolved or over-long $ref chain, a composition).
func openSchemaNode(node json.RawMessage, defs map[string]json.RawMessage) (schemaNode, bool) {
	for range 8 {
		tail, isRef := methodcheck.SchemaRefTail(node)
		if !isRef {
			break
		}
		def, ok := defs[tail]
		if !ok {
			return schemaNode{}, false
		}
		node = def
	}
	var n schemaNode
	if len(node) == 0 || json.Unmarshal(node, &n) != nil {
		return schemaNode{}, false
	}
	if _, isRef := methodcheck.SchemaRefTail(node); isRef {
		return schemaNode{}, false
	}
	if len(n.OneOf)+len(n.AnyOf)+len(n.AllOf) > 0 {
		return schemaNode{}, false
	}
	return n, true
}

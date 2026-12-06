package testplan

import (
	"encoding/json"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// ZeroResult is what the null of an op answers for result schema (SPEC §5.11): the JSON of the Go zero
// value modelgen emits for it, as the generated comparator sees it, or nil when that is undecidable (a
// schema that does not state its shape). The schema is self-contained: an inlined hole schema of the form,
// or a contract's result schema carrying the contract's $defs. It is the one zero function: DISC (killed),
// DISC-E and the witness (returnsKills), and testgen's comparator all read it. It delegates to
// methodcheck.ZeroResult until Task 6.7 moves the body here.
func ZeroResult(schema json.RawMessage) json.RawMessage { return methodcheck.ZeroResult(schema) }

// Satisfies reports whether actual satisfies expected as a subset, with the generated assertion's
// semantics: every expected member present and matching, arrays element-wise and of equal length, scalars
// equal as JSON values. It is the one subset comparator: testgen emits a call to its generated twin.
// A document that does not decode satisfies nothing.
func Satisfies(actual, expected json.RawMessage) bool {
	var a, e any
	if json.Unmarshal(actual, &a) != nil || json.Unmarshal(expected, &e) != nil {
		return false
	}
	return methodcheck.ZeroSatisfies(e, a)
}

// returnsKill is k2 for one Returns value against a self-contained result schema: the null's result is
// decidable (ZeroResult) and does not satisfy the non-empty val. It is THE "decidable non-zero" predicate:
// the plan's Kill (killed) and the design's Kill ∃ and witness (returnsKills) both judge through it.
func returnsKill(schema, val json.RawMessage) bool {
	if methodcheck.EmptyValue(val) || !json.Valid(val) {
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

package testplan

import (
	"encoding/json"
	"testing"
)

// ValueFault is the VALUE phase's schema judgment: a Literal against the closed schema, a Returns against
// it with required dropped (a subset) and never empty.
func TestValueFault_JudgesAsTheValuePhase(t *testing.T) {
	f := PlanForm{Schemas: map[SchemaKey]json.RawMessage{
		"Str":     json.RawMessage(`{"type":"string","minLength":1}`),
		"Outcome": json.RawMessage(`{"type":"object","properties":{"outcome":{"type":"string"},"left":{"type":"integer"}},"required":["outcome","left"]}`),
	}}
	cases := []struct {
		name    string
		key     SchemaKey
		value   string
		returns bool
		ok      bool
	}{
		{"a literal the schema admits", "Str", `"alice"`, false, true},
		{"a literal the schema refuses", "Str", `""`, false, false},
		{"a literal of another type", "Str", `7`, false, false},
		{"a literal missing a required member", "Outcome", `{"outcome":"added"}`, false, false},
		{"a returns subset need not carry every required member", "Outcome", `{"outcome":"added"}`, true, true},
		{"a member the schema does not have (closed)", "Outcome", `{"outcome":"added","extra":1}`, true, false},
		{"an empty returns asserts nothing", "Outcome", `{}`, true, false},
		{"a null returns asserts nothing", "Outcome", `null`, true, false},
		{"no schema admits any literal", "", `{"x":1}`, false, true},
	}
	for _, c := range cases {
		err := f.ValueFault(c.key, json.RawMessage(c.value), c.returns)
		if (err == nil) != c.ok {
			t.Errorf("%s: ValueFault(%s, %s, %v) = %v, want ok=%v", c.name, c.key, c.value, c.returns, err, c.ok)
		}
	}
}

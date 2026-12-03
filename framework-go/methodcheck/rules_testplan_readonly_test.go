package methodcheck

import (
	"encoding/json"
	"strings"
	"testing"
)

// rulesContract is the shape of RUN-035's listRulesEngine: every operation read-only, each result a
// required-member object of scalars, plus an optional member and a required array for the silent cases.
func rulesContract() ServiceContract {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	ref := func(n string) string { return `{"$ref":"#/$defs/` + n + `"}` }
	param := func(n, schema string) ContractParam { return ContractParam{Name: n, Schema: raw(schema)} }
	ro := func(name, result string, params ...ContractParam) ContractOperation {
		return ContractOperation{Name: name, ReadOnly: true, Error: true, Params: params, Result: raw(ref(result))}
	}
	return ServiceContract{
		Component: "todosAccess",
		Defs: map[string]json.RawMessage{
			"AccessDecision":     raw(`{"type":"object","properties":{"permitted":{"type":"boolean"}},"required":["permitted"]}`),
			"TitleJudgement":     raw(`{"type":"object","properties":{"usable":{"type":"boolean"},"title":{"type":"string"}},"required":["usable","title"]}`),
			"ToggleAllDecision":  raw(`{"type":"object","properties":{"markAllDone":{"type":"boolean"}},"required":["markAllDone"]}`),
			"ItemsLeft":          raw(`{"type":"object","properties":{"count":{"type":"integer"}},"required":["count"]}`),
			"Listing":            raw(`{"type":"object","properties":{"todos":{"type":"array","items":{"type":"string"}}},"required":["todos"]}`),
			"Noted":              raw(`{"type":"object","properties":{"note":{"type":"string"}}}`),
			"NestedRequired":     raw(`{"type":"object","properties":{"inner":` + ref("AccessDecision") + `},"required":["inner"]}`),
			"NestedOptionalOnly": raw(`{"type":"object","properties":{"inner":` + ref("AccessDecision") + `}}`),
		},
		Interface: ContractInterface{Operations: []ContractOperation{
			ro("PermitRead", "AccessDecision", param("owner", `{"type":"string"}`)),
			ro("PermitChange", "AccessDecision", param("owner", `{"type":"string"}`)),
			ro("JudgeTitle", "TitleJudgement", param("wording", `{"type":"string"}`)),
			ro("DecideToggleAll", "ToggleAllDecision", param("n", `{"type":"integer"}`)),
			ro("TallyItemsLeft", "ItemsLeft", param("n", `{"type":"integer"}`)),
			ro("ListTodos", "Listing"),
			ro("Annotate", "Noted"),
			ro("Wrap", "NestedRequired"),
			ro("WrapOptional", "NestedOptionalOnly"),
		}},
	}
}

func rulesStep(seq int, op, result string, inputs ...TestArg) StepBinding {
	return StepBinding{Seq: seq, Operation: op, Inputs: inputs, Expect: TestExpect{Result: result}}
}

// everyStepCalls reports whether every step of the binding calls op.
func everyStepCalls(steps []StepBinding, op string) bool {
	for _, st := range steps {
		if st.Operation != op {
			return false
		}
	}
	return true
}

func TestTP_NullSatisfied_ReadOnlyFires(t *testing.T) {
	sc := todosScope(rulesContract())
	bob := TestArg{Name: "owner", Value: lit(`"bob"`)}
	n := TestArg{Name: "n", Value: lit(`3`)}
	cases := map[string]struct {
		b    ScenarioBinding
		want []string // operations flagged, in order
	}{
		"agent-reviews-list-P2: one zero PermitRead": {ScenarioBinding{Steps: []StepBinding{
			rulesStep(1, "PermitRead", `{"permitted":false}`, bob),
		}}, []string{"PermitRead"}},
		"toggle-all-P1: only DecideToggleAll survives a null": {ScenarioBinding{Steps: []StepBinding{
			rulesStep(1, "PermitChange", `{"permitted":true}`, bob),
			rulesStep(2, "DecideToggleAll", `{"markAllDone":false}`, n),
			rulesStep(3, "TallyItemsLeft", `{"count":3}`, n),
		}}, []string{"DecideToggleAll"}},
		"JudgeTitle blank wording": {ScenarioBinding{Steps: []StepBinding{
			rulesStep(1, "JudgeTitle", `{"usable":false,"title":""}`, TestArg{Name: "wording", Value: lit(`""`)}),
		}}, []string{"JudgeTitle"}},
		"every call of the op is zero, and a zero arrange call does not exempt it": {ScenarioBinding{
			Arrange: []ArrangeCall{ContractCall{Component: "todosAccess", Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{Result: `{"permitted":false}`}}},
			Steps: []StepBinding{
				rulesStep(1, "PermitRead", `{"permitted":false}`, bob),
				rulesStep(2, "PermitRead", `{"permitted":false}`, TestArg{Name: "owner", Value: lit(`"eve"`)}),
			}}, []string{"PermitRead"}},
		"an arrange call with an empty expectation does not exempt it": {ScenarioBinding{
			Arrange: []ArrangeCall{ContractCall{Component: "todosAccess", Operation: "PermitRead", Inputs: []TestArg{bob}}},
			Steps:   []StepBinding{rulesStep(1, "PermitRead", `{"permitted":false}`, bob)},
		}, []string{"PermitRead"}},
		"a probe of another component's op of the same name does not exempt it": {ScenarioBinding{Steps: []StepBinding{
			{Seq: 1, Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{Result: `{"permitted":false}`}, Probes: []Probe{
				{For: "x", Component: "otherAccess", Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{Result: `{"permitted":true}`}}}},
		}}, []string{"PermitRead"}},
		"a required nested object is its zero object": {ScenarioBinding{Steps: []StepBinding{
			rulesStep(1, "Wrap", `{"inner":{"permitted":false}}`),
		}}, []string{"Wrap"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			fs := sc.nullSatisfiedFindings(c.b)
			if len(fs) != len(c.want) {
				t.Fatalf("want findings for %v, got %+v", c.want, fs)
			}
			for i, f := range fs {
				if f.RuleID != ruleTPNullSatisfied || f.Severity != SeverityError ||
					!strings.Contains(f.Message, c.want[i]+" (steps") || !strings.Contains(f.Message, "(c3)") ||
					!strings.Contains(f.Message, "s-P1") {
					t.Errorf("TP-NULL-SATISFIED c3 is an Error naming scenario, operation and criterion: %+v", f)
				}
				// Only in-plan remedies: steps are fixed to the projected stimuli, so never an extra step.
				defect := everyStepCalls(c.b.Steps, c.want[i])
				wants, bans := []string{"TP-STEP", "bind an existing step", "ref its answer", "a probe of it (on a mutating step)", "arrange call of", "for a different subject"}, []string{}
				if defect {
					// Every step is a successful call of the read: TP-FALSIFIABLE refuses a probe on it and no later
					// step is anything but the same read, so the message may name neither outlet.
					wants = []string{"TP-STEP", "bind a step of", "arrange call of", "for a different subject", "TP-FALSIFIABLE"}
					bans = []string{"ref its answer", "probe's input", "or a probe", "add a probe"}
				}
				for _, want := range wants {
					if !strings.Contains(f.Message, want) {
						t.Errorf("c3 message lacks the in-plan outlet %q: %s", want, f.Message)
					}
				}
				for _, ban := range bans {
					if strings.Contains(f.Message, ban) {
						t.Errorf("c3 message offers an outlet %q that another gate refuses here: %s", ban, f.Message)
					}
				}
				if strings.Contains(f.Message, "add a step") {
					t.Errorf("c3 must not tell the plan to add a step: %s", f.Message)
				}
				for _, want := range []string{"contract defect for detailedDesign", "TP-OP-DISTINGUISHABLE", "contract error code"} {
					if got := strings.Contains(f.Message, want); got != defect {
						t.Errorf("c3 message contains %q = %v, want %v (every step calls %s: %v): %s", want, got, defect, c.want[i], defect, f.Message)
					}
				}
			}
		})
	}
}

func TestTP_NullSatisfied_ReadOnlySilent(t *testing.T) {
	sc := todosScope(rulesContract())
	bob := TestArg{Name: "owner", Value: lit(`"bob"`)}
	cases := map[string]ScenarioBinding{
		"the op has another non-zero step": {Steps: []StepBinding{
			rulesStep(1, "PermitRead", `{"permitted":false}`, bob),
			rulesStep(2, "PermitRead", `{"permitted":true}`, TestArg{Name: "owner", Value: lit(`"alice"`)}),
		}},
		"a step expects an error": {Steps: []StepBinding{
			rulesStep(1, "PermitRead", `{"permitted":false}`, bob),
			{Seq: 2, Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{ErrorExpected: true, ErrorCode: "Denied"}},
		}},
		"a later step refs the read": {Steps: []StepBinding{
			rulesStep(1, "JudgeTitle", `{"usable":false,"title":""}`, TestArg{Name: "wording", Value: lit(`""`)}),
			rulesStep(2, "ListTodos", `{"todos":["x"]}`),
			rulesStep(3, "JudgeTitle", `{"usable":true,"title":"t"}`, TestArg{Name: "wording", Value: RefValue{Step: 1, Path: "title"}}),
		}},
		"a later probe input refs the read": {Steps: []StepBinding{
			rulesStep(1, "PermitRead", `{"permitted":false}`, bob),
			{Seq: 2, Operation: "ListTodos", Expect: TestExpect{Result: `{"todos":["x"]}`}, Probes: []Probe{
				{For: "n", Component: "todosAccess", Operation: "PermitChange", Inputs: []TestArg{{Name: "owner", Value: RefValue{Step: 1, Path: "x"}}}, Expect: TestExpect{Result: `{"permitted":true}`}}}},
		}},
		"an empty array on a required array is not the null's zero (null)": {Steps: []StepBinding{
			rulesStep(1, "ListTodos", `{"todos":[]}`),
		}},
		"a zero optional member is omitted by the null": {Steps: []StepBinding{
			rulesStep(1, "Annotate", `{"note":""}`),
		}},
		"an optional nested object is omitted by the null": {Steps: []StepBinding{
			rulesStep(1, "WrapOptional", `{"inner":{"permitted":false}}`),
		}},
		"an arrange call of the op expecting a non-zero result is killed by the null": {
			Arrange: []ArrangeCall{ContractCall{Component: "todosAccess", Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{Result: `{"permitted":true}`}}},
			Steps:   []StepBinding{rulesStep(1, "PermitRead", `{"permitted":false}`, bob)},
		},
		"an arrange call of the op expecting an error is killed by the null": {
			Arrange: []ArrangeCall{ContractCall{Component: "todosAccess", Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{ErrorExpected: true, ErrorCode: "Denied"}}},
			Steps:   []StepBinding{rulesStep(1, "PermitRead", `{"permitted":false}`, bob)},
		},
		"an own probe of the op expecting non-zero is killed by the null (zero before, non-zero after)": {Steps: []StepBinding{
			rulesStep(1, "TallyItemsLeft", `{"count":0}`, TestArg{Name: "n", Value: lit(`0`)}),
			{Seq: 2, Operation: "ListTodos", Expect: TestExpect{Result: `{"todos":["x"]}`}, Probes: []Probe{
				{For: "n", Component: "todosAccess", Operation: "TallyItemsLeft", Inputs: []TestArg{{Name: "n", Value: lit(`1`)}}, Expect: TestExpect{Result: `{"count":1}`}}}},
		}},
		"an own probe of the op expecting an error is killed by the null": {Steps: []StepBinding{
			rulesStep(1, "PermitRead", `{"permitted":false}`, bob),
			{Seq: 2, Operation: "ListTodos", Expect: TestExpect{Result: `{"todos":["x"]}`}, Probes: []Probe{
				{For: "x", Component: "todosAccess", Operation: "PermitRead", Inputs: []TestArg{bob}, Expect: TestExpect{ErrorExpected: true, ErrorCode: "Denied"}}}},
		}},
		"a non-zero result": {Steps: []StepBinding{
			rulesStep(1, "TallyItemsLeft", `{"count":3}`, TestArg{Name: "n", Value: lit(`3`)}),
		}},
	}
	for name, b := range cases {
		t.Run(name, func(t *testing.T) {
			if fs := sc.nullSatisfiedFindings(b); len(fs) != 0 {
				t.Errorf("must not fire: %+v", fs)
			}
		})
	}
}

// zeroResult is what json.Marshal of the generated Go zero gives: required scalars zero, an optional
// member omitted, an array null, a required nested object its zero object.
func TestZeroResultMatchesGeneratedZero(t *testing.T) {
	c := rulesContract()
	cases := map[string]string{
		"AccessDecision": `{"permitted":false}`,
		"TitleJudgement": `{"title":"","usable":false}`,
		"Listing":        `{"todos":null}`,
		"Noted":          `{}`,
		"Wrap":           ``,
	}
	for _, name := range []string{"AccessDecision", "TitleJudgement", "Listing", "Noted"} {
		z, ok := zeroResult(json.RawMessage(`{"$ref":"#/$defs/`+name+`"}`), c.Defs, 0)
		if !ok {
			t.Fatalf("%s: no zero", name)
		}
		got, _ := json.Marshal(z)
		if string(got) != cases[name] {
			t.Errorf("%s: zero %s, want %s", name, got, cases[name])
		}
	}
	z, _ := zeroResult(json.RawMessage(`{"$ref":"#/$defs/NestedRequired"}`), c.Defs, 0)
	if got, _ := json.Marshal(z); string(got) != `{"inner":{"permitted":false}}` {
		t.Errorf("required nested object is its zero object: %s", got)
	}
}

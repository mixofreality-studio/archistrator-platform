package methodcheck

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// TP-OP-DISTINGUISHABLE: a read-only op whose answer alone decides a scenario's branch must not
// have a zero result that is a valid answer, or the branch cannot be told from a null subject.

const (
	boolDecision = `{"type":"object","properties":{"permitted":{"type":"boolean"}},"required":["permitted"]}`
	enumDecision = `{"type":"object","properties":{"decision":{"type":"string","enum":["permitted","refused"]}},"required":["decision"]}`
)

// distinguishableProject makes orderManager.op readOnly with the given result.
func distinguishableProject(t *testing.T, op, result string) Project {
	t.Helper()
	p := loadProject(t, "tp_clean.json")
	sc := p.ServiceContracts["orderManager"]
	for i := range sc.Interface.Operations {
		if sc.Interface.Operations[i].Name == op {
			sc.Interface.Operations[i].ReadOnly = true
			sc.Interface.Operations[i].Result = json.RawMessage(result)
		}
	}
	p.ServiceContracts["orderManager"] = sc
	return p
}

func distinguishableFindings(fs []Finding) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.RuleID == ruleTPOpDistinguishable {
			out = append(out, f)
		}
	}
	return out
}

func TestTP_OpDistinguishable(t *testing.T) {
	t.Run("boolean decision before a guard fires once", func(t *testing.T) {
		fs := distinguishableFindings(runTP(t, distinguishableProject(t, "PlaceOrder", boolDecision)))
		if len(fs) != 1 {
			t.Fatalf("want 1 finding, got %d: %s", len(fs), dumpFindings(fs))
		}
		f := fs[0]
		if f.Severity != SeverityError {
			t.Errorf("severity = %v, want error", f.Severity)
		}
		for _, want := range []string{"orderManager.PlaceOrder", "read-only", "TP-NULL-SATISFIED", `"permitted":false`} {
			if !strings.Contains(f.Message, want) {
				t.Errorf("message lacks %q: %s", want, f.Message)
			}
		}
	})
	t.Run("boolean plus a required free string is silent", func(t *testing.T) {
		r := `{"type":"object","properties":{"permitted":{"type":"boolean"},"reason":{"type":"string"}},"required":["permitted","reason"]}`
		wantRules(t, runTP(t, distinguishableProject(t, "PlaceOrder", r)), ruleTPOpDistinguishable, 0)
	})
	t.Run("boolean plus a required reason enum with 3 non-zero values is silent", func(t *testing.T) {
		r := `{"type":"object","properties":{"permitted":{"type":"boolean"},"reason":{"type":"string","enum":["","notOwner"]}},"required":["permitted","reason"]}`
		wantRules(t, runTP(t, distinguishableProject(t, "PlaceOrder", r)), ruleTPOpDistinguishable, 0)
	})
	t.Run("enum decision is silent", func(t *testing.T) {
		wantRules(t, runTP(t, distinguishableProject(t, "PlaceOrder", enumDecision)), ruleTPOpDistinguishable, 0)
	})
	t.Run("no guard after the read is silent (refusal as an error code)", func(t *testing.T) {
		wantRules(t, runTP(t, distinguishableProject(t, "GetOrder", boolDecision)), ruleTPOpDistinguishable, 0)
	})
	t.Run("a scenario calling a second op is silent", func(t *testing.T) {
		p := distinguishableProject(t, "PlaceOrder", boolDecision)
		setSlotModel(t, p, kindSystem, func(m map[string]any) {
			for _, v := range m["dynamicViews"].([]any) {
				view := v.(map[string]any)
				if view["key"] != "uc1" {
					continue
				}
				step := view["steps"].([]any)[0].(map[string]any)
				step["calls"] = append(step["calls"].([]any), map[string]any{"from": "customer", "to": "order-manager", "mode": modeSync, "label": "GetOrder", "alt": nil})
			}
		})
		wantRules(t, runTP(t, p), ruleTPOpDistinguishable, 0)
	})
	t.Run("silent before the architecture is committed", func(t *testing.T) {
		p := distinguishableProject(t, "PlaceOrder", boolDecision)
		uncommit(t, p, kindSystem)
		wantRules(t, runTP(t, p), ruleTPOpDistinguishable, 0)
	})
}

func TestZeroAdmitted(t *testing.T) {
	cases := []struct {
		name   string
		schema string
		want   bool
	}{
		{"string", `{"type":"string"}`, true},
		{"enum with empty", `{"type":"string","enum":["","a"]}`, true},
		{"enum without empty", `{"type":"string","enum":["a","b"]}`, false},
		{"const string", `{"type":"string","const":""}`, false},
		{"minLength 1", `{"type":"string","minLength":1}`, false},
		{"minLength 0", `{"type":"string","minLength":0}`, true},
		{"pattern", `{"type":"string","pattern":"^a"}`, false},
		{"format", `{"type":"string","format":"uuid"}`, false},
		{"number", `{"type":"number"}`, true},
		{"integer minimum 1", `{"type":"integer","minimum":1}`, false},
		{"integer minimum 0", `{"type":"integer","minimum":0}`, true},
		{"exclusiveMinimum 0", `{"type":"integer","exclusiveMinimum":0}`, false},
		{"exclusiveMinimum -1", `{"type":"integer","exclusiveMinimum":-1}`, true},
		{"number enum with 0", `{"type":"integer","enum":[0,1]}`, true},
		{"number enum without 0", `{"type":"integer","enum":[1,2]}`, false},
		{"number const", `{"type":"integer","const":0}`, false},
		{"boolean", `{"type":"boolean"}`, true},
		{"boolean enum true only", `{"type":"boolean","enum":[true]}`, false},
		{"boolean enum with false", `{"type":"boolean","enum":[true,false]}`, true},
		{"boolean const", `{"type":"boolean","const":false}`, false},
		{"array", `{"type":"array","items":{"type":"string"}}`, false},
		{"object of booleans", boolDecision, true},
		{"object with enum member", enumDecision, false},
		{"nested required object", `{"type":"object","properties":{"a":` + enumDecision + `},"required":["a"]}`, false},
		{"optional member ignored", `{"type":"object","properties":{"ok":{"type":"boolean"},"d":{"type":"string","enum":["x"]}},"required":["ok"]}`, true},
		{"oneOf", `{"oneOf":[{"type":"string"}]}`, false},
		{"unknown type", `{"type":"null"}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := zeroAdmitted(json.RawMessage(tc.schema), nil, 0); got != tc.want {
				t.Errorf("zeroAdmitted(%s) = %v, want %v", tc.schema, got, tc.want)
			}
		})
	}
	t.Run("ref", func(t *testing.T) {
		defs := map[string]json.RawMessage{"D": json.RawMessage(`{"type":"string","minLength":1}`)}
		if zeroAdmitted(json.RawMessage(`{"$ref":"#/$defs/D"}`), defs, 0) {
			t.Error("a ref to a minLength-1 string must not admit zero")
		}
	})
}

// decisionScenarios is a use case whose decision node "d" is taken with n distinct guards, each
// scenario's only stimulus being op.
func decisionScenarios(op string, n int) []scenario.Scenario {
	var out []scenario.Scenario
	for i := range n {
		out = append(out, scenario.Scenario{
			ID: "S" + string(rune('A'+i)), UseCase: "uc",
			Path:    []string{"call", "d"},
			Guards:  []scenario.Guard{{At: "d", Guard: "g" + string(rune('a'+i))}},
			Stimuli: []scenario.Stimulus{{Node: "call", Input: scenario.InputEv{Op: op}}},
		})
	}
	return out
}

func TestDistinguishableBranches(t *testing.T) {
	op := func(result string) ContractOperation {
		return ContractOperation{Name: "Decide", ReadOnly: true, Result: json.RawMessage(result)}
	}
	enum3 := `{"type":"object","properties":{"d":{"type":"string","enum":["","a","b"]}},"required":["d"]}`
	enum4 := `{"type":"object","properties":{"d":{"type":"string","enum":["","a","b","c"]}},"required":["d"]}`
	for _, tc := range []struct {
		name     string
		result   string
		branches int
		want     bool
	}{
		{"three branches on 2 non-zero values", enum3, 3, true},
		{"two branches on 2 non-zero values", enum3, 2, false},
		{"three branches on 3 non-zero values", enum4, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			all := decisionScenarios("Decide", tc.branches)
			_, got := distinguishableFinding("k", ServiceContract{}, op(tc.result), all[:1], all)
			if got != tc.want {
				t.Errorf("fires = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValueCount(t *testing.T) {
	cases := []struct {
		name   string
		schema string
		n      int
		finite bool
	}{
		{"boolean", `{"type":"boolean"}`, 2, true},
		{"boolean enum", `{"type":"boolean","enum":[true]}`, 1, true},
		{"string enum", `{"type":"string","enum":["","a","b"]}`, 3, true},
		{"integer enum", `{"type":"integer","enum":[0,1]}`, 2, true},
		{"const", `{"type":"string","const":"x"}`, 1, true},
		{"free string", `{"type":"string"}`, 0, false},
		{"free integer", `{"type":"integer"}`, 0, false},
		{"array", `{"type":"array","items":{"type":"boolean"}}`, 0, false},
		{"required members multiply", `{"type":"object","properties":{"a":{"type":"boolean"},"b":{"type":"string","enum":["x","y","z"]}},"required":["a","b"]}`, 6, true},
		{"optional member adds absent", `{"type":"object","properties":{"a":{"type":"boolean"},"b":{"type":"boolean"}},"required":["a"]}`, 6, true},
		{"free member is infinite", boolDecision[:len(boolDecision)-len(`,"required":["permitted"]}`)] + `,"x":{"type":"string"}},"required":["permitted"]}`, 0, false},
		{"oneOf", `{"oneOf":[{"type":"boolean"}]}`, 0, false},
		{"empty object", `{"type":"object"}`, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, finite := valueCount(json.RawMessage(tc.schema), nil, 0)
			if finite != tc.finite || (finite && n != tc.n) {
				t.Errorf("valueCount(%s) = %d, %v; want %d, %v", tc.schema, n, finite, tc.n, tc.finite)
			}
		})
	}
	t.Run("nested ref", func(t *testing.T) {
		defs := map[string]json.RawMessage{
			"Inner": json.RawMessage(`{"type":"string","enum":["a","b"]}`),
			"Outer": json.RawMessage(`{"type":"object","properties":{"i":{"$ref":"#/$defs/Inner"}},"required":["i"]}`),
		}
		n, finite := valueCount(json.RawMessage(`{"$ref":"#/$defs/Outer"}`), defs, 0)
		if !finite || n != 2 {
			t.Errorf("got %d, %v; want 2, true", n, finite)
		}
	})
}

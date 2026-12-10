package testgen

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// fill_helpers_test.go: the test plans of the fixtures are fills of their contracts' forms. A test edits a
// fill as JSON (holes by HoleID, each the {"kind","model"} envelope) or replaces a fixture's plans with
// the witness (testplan.Witness) of each contract.

// envelope is a fill's wire form.
func envelope(kind string, model any) map[string]any {
	return map[string]any{"kind": kind, "model": model}
}

func litFill(v any) map[string]any         { return envelope("literal", map[string]any{"json": v}) }
func refFill(target string) map[string]any { return envelope("ref", map[string]any{"target": target}) }
func returnsFill(v any) map[string]any     { return envelope("returns", map[string]any{"value": v}) }
func failsFill(code string) map[string]any {
	return envelope("fails", map[string]any{"code": code})
}
func succeedsFill() map[string]any { return envelope("succeeds", map[string]any{}) }

// chooseFill picks option with its own holes filled.
func chooseFill(option string, holes map[string]any) map[string]any {
	return envelope("choose", map[string]any{"option": option, "holes": holes})
}

// asFill is the "as" hole's answer: run as principal key.
func asFill(key string) map[string]any { return chooseFill("principal:"+key, map[string]any{}) }

// setupFill is a free setup list of calls (setupCallFill).
func setupFill(calls ...map[string]any) map[string]any {
	return envelope("setup", map[string]any{"calls": append([]any{}, anys(calls)...)})
}

// setupCallFill is one free setup call: "setup:<component>.<Op>", as, inputs, expect. An input given by
// its bare parameter name is keyed by its catalog hole id, setup/in/<param> (testplan.SetupInputHole), as
// the fill spells it.
func setupCallFill(op, as string, inputs map[string]any, expect map[string]any) map[string]any {
	keyed := map[string]any{}
	for k, v := range inputs {
		if !strings.Contains(k, "/") {
			k = string(testplan.SetupInputHole(k))
		}
		keyed[k] = v
	}
	c := map[string]any{"op": op, "inputs": keyed, "expect": expect}
	if as != "" {
		c["as"] = as
	}
	return c
}

// envFill is an environment list.
func envFill(steps ...map[string]any) map[string]any {
	return envelope("env", map[string]any{"steps": append([]any{}, anys(steps)...)})
}

func failNextStep(component, op, code string) map[string]any {
	return envelope("failNext", map[string]any{"component": component, "op": op, "code": code})
}

// failEveryStep is failNextStep made sticky (every: true).
func failEveryStep(component, op, code string) map[string]any {
	return envelope("failNext", map[string]any{"component": component, "op": op, "code": code, "every": true})
}

func advanceClockStep(d string) map[string]any {
	return envelope("advanceClock", map[string]any{"duration": d})
}

func anys(ms []map[string]any) []any {
	out := make([]any, len(ms))
	for i, m := range ms {
		out[i] = m
	}
	return out
}

// planOfDoc is the fill of contract key in doc, as JSON.
func planOfDoc(t *testing.T, doc map[string]any, key string) map[string]any {
	t.Helper()
	plan, ok := doc["phaseArtifacts"].(map[string]any)["testPlan"].(map[string]any)[key].(map[string]any)
	if !ok {
		t.Fatalf("no test plan for %s", key)
	}
	return plan
}

// holesOf is the holes of contract key's fill in doc.
func holesOf(t *testing.T, doc map[string]any, key string) map[string]any {
	t.Helper()
	return planOfDoc(t, doc, key)["holes"].(map[string]any)
}

// setHole answers hole id of contract key's fill in doc.
func setHole(t *testing.T, doc map[string]any, key, id string, fill any) {
	t.Helper()
	holesOf(t, doc, key)[id] = fill
}

// effectHoles is the holes of the probe chosen at hole id (an effect) of contract key's fill.
func effectHoles(t *testing.T, doc map[string]any, key, id string) map[string]any {
	t.Helper()
	ch, ok := holesOf(t, doc, key)[id].(map[string]any)
	if !ok {
		t.Fatalf("%s: no answer at %s", key, id)
	}
	return ch["model"].(map[string]any)["holes"].(map[string]any)
}

// designOfDoc decodes doc's design (methodcheck carries the recorded plans raw).
func designOfDoc(t *testing.T, raw []byte) methodcheck.Project {
	t.Helper()
	p, _, err := methodcheck.DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// witnessPlans is raw with its test plans replaced by the witness of each contract keys names (every
// contract with a witness, when none is named).
func witnessPlans(t *testing.T, raw []byte, keys ...string) []byte {
	t.Helper()
	p := designOfDoc(t, raw)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	plans := map[string]any{}
	for key := range p.ServiceContracts {
		if len(keys) > 0 && !slices.Contains(keys, key) {
			continue
		}
		w, err := testplan.Witness(p, key)
		if err != nil {
			if len(keys) > 0 {
				t.Fatalf("%s: Witness: %v", key, err)
			}
			continue
		}
		b, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		plans[key] = json.RawMessage(b)
	}
	pa := doc["phaseArtifacts"].(map[string]any)
	pa["testPlan"] = plans
	// A recorded acceptance plan is the binding model's until Task 6.10 converts the fixtures: it is the
	// witness of the acceptance form too.
	if _, ok := pa["acceptancePlan"]; ok {
		w, err := testplan.Witness(p, testplan.AcceptanceKey)
		if err != nil {
			t.Fatalf("%s: Witness: %v", testplan.AcceptanceKey, err)
		}
		pa["acceptancePlan"] = w
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// integrateAll records every building activity of doc's activity list as completed, except those named:
// no scenario is skipped waiting on a component that is not held back.
func integrateAll(doc map[string]any, except ...string) {
	rows := map[string]any{}
	for _, slot := range doc["slots"].(map[string]any) {
		model, _ := slot.(map[string]any)["model"].(map[string]any)
		acts, _ := model["activities"].([]any)
		for _, a := range acts {
			name, _ := a.(map[string]any)["name"].(string)
			if name != "" && !slices.Contains(except, name) {
				rows[name] = map[string]any{"completedAt": "2026-10-02T10:00:00Z"}
			}
		}
	}
	doc["activityExecution"] = rows
}

// witnessOf is contract key's witness fill over raw's design.
func witnessOf(t *testing.T, raw []byte, key string) testplan.TestPlanRecord {
	t.Helper()
	w, err := testplan.Witness(designOfDoc(t, raw), key)
	if err != nil {
		t.Fatalf("%s: Witness: %v", key, err)
	}
	return w
}

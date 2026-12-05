package testplan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

const greenfieldPath = "../../framework-go-conformance/testdata/greenfield/project.json"

// gapKits are the kits that exist to produce a gap, each with the reason; their contracts with a gap are
// left out of the satisfiable fixtures (their other contracts are still witnessed), and each must show
// at least one gap. (bus_longpoll.json, the AccessOf kit, draws no scenario: it has no obligation and no
// gap; its declared, scenario-bearing twin is bus_longpoll_declared.json.)
var gapKits = map[string]string{
	"bus_longpoll_declared.json":      "messageBus.Publish has only a blocking long poll to observe it (OBS-E) and no result or error (DISC-E)",
	"mint_cycle.json":                 "minting a TagId needs a GroupId and minting a GroupId needs a TagId (PRE-E cycle); ApplyTag has no read (OBS-E)",
	"cross_manager_precondition.json": "approvalManager's ReportId is minted only off its Surface (PRE-E: a Precondition with no mint option)",
}

// witnessFixtures is todomvc, greenfield and every kit, by name.
func witnessFixtures(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := fixtures(t)
	out["greenfield"] = loadProjectFile(t, greenfieldPath)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestWitness_ExistsForSatisfiableFixtures(t *testing.T) {
	fx := witnessFixtures(t)
	for name := range gapKits {
		if _, ok := fx[name]; !ok {
			t.Errorf("gap kit %s does not exist", name)
		}
	}
	witnessed := 0
	for _, name := range sortedKeys(fx) {
		p := fx[name]
		_, isGapKit := gapKits[name]
		kitGaps := 0
		for _, key := range sortedKeys(p.ServiceContracts) {
			gaps := Unsatisfiable(p, key)
			kitGaps += len(gaps)
			if len(gaps) > 0 {
				if !isGapKit {
					t.Errorf("%s/%s: Unsatisfiable = %s; want none (a satisfiable fixture)", name, key, renderGaps(gaps))
				}
				continue
			}
			t.Run(name+"/"+key, func(t *testing.T) {
				checkWitness(t, p, key)
			})
			witnessed++
		}
		if isGapKit && kitGaps == 0 {
			t.Errorf("gap kit %s has no gap: %s", name, gapKits[name])
		}
	}
	if witnessed < 20 {
		t.Fatalf("only %d contracts witnessed: vacuous", witnessed)
	}
}

// checkWitness asserts Witness succeeds, fills every hole of the form and nothing else, and validates
// against FormSchema.
func checkWitness(t *testing.T, p methodcheck.Project, key string) {
	t.Helper()
	r, err := Witness(p, key)
	if err != nil {
		t.Fatalf("Witness: %v", err)
	}
	f := formOf(t, p, key)
	if r.Contract != key || r.FormDigest != f.Digest {
		t.Fatalf("record names %s/%s, want %s/%s", r.Contract, r.FormDigest, key, f.Digest)
	}
	var actors []string
	for _, h := range f.Principals {
		a, _ := principalActor(h.ID)
		actors = append(actors, a)
	}
	if got := sortedKeys(r.Principals); !slices.Equal(got, sortedStrings(actors)) {
		t.Fatalf("principals %v, want the form's RunAs actors %v", got, actors)
	}
	var top []Hole
	for _, sf := range f.Scenarios {
		top = append(top, scenarioHoles(sf)...)
	}
	if len(r.Holes) != len(top) {
		t.Errorf("record has %d holes, form has %d top-level holes", len(r.Holes), len(top))
	}
	for _, h := range top {
		fill, ok := r.Holes[h.ID]
		if !ok {
			t.Errorf("hole %s is not filled", h.ID)
			continue
		}
		checkFilled(t, f, h, fill)
	}
	raw := wireRecord(t, r)
	if errs := validateSchema(FormSchema(f), raw); len(errs) > 0 {
		t.Fatalf("witness does not validate against FormSchema (%d errors), first: %s", len(errs), strings.Join(errs[:min(5, len(errs))], "; "))
	}
}

func sortedStrings(s []string) []string { return slices.Sorted(slices.Values(s)) }

// checkFilled: the fill is of a kind the hole accepts and, for a choice, names one of its options and
// fills exactly that option's holes, recursively.
func checkFilled(t *testing.T, f PlanForm, h Hole, fill Fill) {
	t.Helper()
	if !slices.Contains(h.Accepts, fillKindOf(fill)) {
		t.Errorf("hole %s: fill %s, accepts %v", h.ID, fillKindOf(fill), h.Accepts)
		return
	}
	c, ok := fill.(Choose)
	if !ok {
		return
	}
	var holes []Hole
	switch {
	case slices.ContainsFunc(h.Options, func(o Option) bool { return o.ID == c.Option }):
		holes = h.Options[slices.IndexFunc(h.Options, func(o Option) bool { return o.ID == c.Option })].Holes
	case slices.Contains(h.Catalog, c.Option):
		holes = f.Catalog[slices.IndexFunc(f.Catalog, func(o Option) bool { return o.ID == c.Option })].Holes
	default:
		t.Errorf("hole %s chose %s, not one of its options", h.ID, c.Option)
		return
	}
	if len(c.Holes) != len(holes) {
		t.Errorf("hole %s option %s: %d holes filled, option has %d", h.ID, c.Option, len(c.Holes), len(holes))
	}
	for _, oh := range holes {
		of, ok := c.Holes[oh.ID]
		if !ok {
			t.Errorf("hole %s option %s: hole %s not filled", h.ID, c.Option, oh.ID)
			continue
		}
		checkFilled(t, f, oh, of)
	}
}

func TestWitness_SeparatePairsGetDistinctValues(t *testing.T) {
	fx := witnessFixtures(t)
	pairs, nonString := 0, 0
	for _, name := range sortedKeys(fx) {
		p := fx[name]
		for _, key := range sortedKeys(p.ServiceContracts) {
			if len(Unsatisfiable(p, key)) > 0 {
				continue
			}
			var seps []Separate
			for _, o := range obligationsOf(t, p, key) {
				if sp, ok := o.(Separate); ok {
					seps = append(seps, sp)
				}
			}
			if len(seps) == 0 {
				continue
			}
			r, err := Witness(p, key)
			if err != nil {
				t.Fatalf("%s/%s: Witness: %v", name, key, err)
			}
			f := formOf(t, p, key)
			for _, sp := range seps {
				pairs++
				a, b := assertionsFrom(t, f, r, sp.A, sp.From), assertionsFrom(t, f, r, sp.B, sp.From)
				if bytes.Equal(a, b) {
					t.Errorf("%s/%s: Separate %s/%s from s%d: the witness asserts the same at and after it: %s", name, key, sp.A, sp.B, sp.From, a)
				}
				if bytes.Equal(blankStrings(t, a), blankStrings(t, b)) {
					continue
				}
				nonString++
			}
		}
	}
	if pairs == 0 {
		t.Fatal("no fixture has a satisfiable Separate pair: vacuous")
	}
	// Generated strings embed the hole id, which names the scenario, so they differ by construction.
	// At least one pair must differ in something else (a boolean, a number, an enum): the variants.
	if nonString == 0 {
		t.Fatalf("all %d Separate pairs differ only in hole-named strings: the variant rule is untested", pairs)
	}
}

// assertionsFrom is the JSON of scenario scn's assertions at and after step from, in step order: each
// step's expect, its effect choice and its replies, with option hole ids made relative to the scenario
// (the hole ids differ between scenarios; the values must).
func assertionsFrom(t *testing.T, f PlanForm, r TestPlanRecord, scn string, from int) []byte {
	t.Helper()
	sf := scenarioOf(t, f, scn)
	var out []any
	for _, st := range sf.Steps {
		if st.Seq < from {
			continue
		}
		ids := []HoleID{st.Expect.ID}
		if st.Effect != nil {
			ids = append(ids, st.Effect.ID)
		}
		ids = append(ids, holeIDs(st.Replies)...)
		for _, id := range ids {
			out = append(out, relativeFill(r.Holes[id], scn))
		}
	}
	return mustJSON(t, out)
}

// relativeFill is the fill's wire value with every hole id key stripped of the scenario prefix.
func relativeFill(fill Fill, scn string) any {
	c, ok := fill.(Choose)
	if !ok {
		return wireFill(fill)
	}
	holes := map[string]any{}
	for id, x := range c.Holes {
		holes[strings.TrimPrefix(string(id), scn+"/")] = relativeFill(x, scn)
	}
	return map[string]any{"kind": "choose", "model": map[string]any{"option": c.Option, "holes": holes}}
}

// blankStrings is the JSON with every string value replaced by "".
func blankStrings(t *testing.T, raw []byte) []byte {
	t.Helper()
	v, err := decodeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	var blank func(any) any
	blank = func(x any) any {
		switch y := x.(type) {
		case string:
			return ""
		case []any:
			for i := range y {
				y[i] = blank(y[i])
			}
		case map[string]any:
			for k := range y {
				y[k] = blank(y[k])
			}
		}
		return x
	}
	return mustJSON(t, blank(v))
}

func TestUnsatisfiable_BusLongPollOnly(t *testing.T) {
	// bus_longpoll, declared: order-manager publishes on the message bus, whose only read is the blocking
	// long poll Subscribe. Publish is a Writes op of a stateful Utility that no non-blocking read observes
	// (OBS-E), and with no result and no error nothing can kill it (DISC-E).
	p := loadKit(t, "bus_longpoll_declared.json")
	got := Unsatisfiable(p, "messageBus")
	at := StepRef{Scenario: "place-order-P1", Seq: 1}
	want := []Gap{
		{Family: OBSE, Obligation: ObserveEffect{At: at}},
		{Family: DISCE, Obligation: Kill{Op: "Publish"}},
	}
	if len(got) != len(want) {
		t.Fatalf("Unsatisfiable = %s, want %v", renderGaps(got), want)
	}
	for i := range want {
		if got[i].Family != want[i].Family || !reflect.DeepEqual(got[i].Obligation, want[i].Obligation) || got[i].Why == "" {
			t.Fatalf("gap %d = %+v, want %+v with a reason", i, got[i], want[i])
		}
	}
	if _, err := Witness(p, "messageBus"); err == nil {
		t.Fatal("Witness(messageBus) succeeded on an unsatisfiable contract")
	}
	// The manager that publishes is satisfiable: its own read observes its write.
	if gaps := Unsatisfiable(p, "orderManager"); len(gaps) != 0 {
		t.Fatalf("Unsatisfiable(orderManager) = %s, want none", renderGaps(gaps))
	}
}

func TestUnsatisfiable_MintCycleAndNoMint(t *testing.T) {
	cyc := Unsatisfiable(loadKit(t, "mint_cycle.json"), "tagManager")
	if !slices.ContainsFunc(cyc, func(g Gap) bool { return g.Family == PREE && strings.Contains(g.Why, "cyclic") }) {
		t.Fatalf("mint_cycle: Unsatisfiable = %s, want a PRE-E cycle", renderGaps(cyc))
	}
	// cross_manager_precondition: approvalManager takes a ReportId that only report-manager, off its
	// Surface, mints. The Precondition has no mint option.
	none := Unsatisfiable(loadKit(t, "cross_manager_precondition.json"), "approvalManager")
	want := Precondition{At: StepRef{Scenario: "approve-P1", Seq: 1}, Param: "reportId", Def: "ReportId"}
	if len(none) != 1 || none[0].Family != PREE || !reflect.DeepEqual(none[0].Obligation, want) {
		t.Fatalf("cross_manager_precondition: Unsatisfiable = %s, want one PRE-E on %+v", renderGaps(none), want)
	}
}

// TestUnsatisfiable_SeparateNeedsAVaryingAssertion: engine_zero_refusal's policyEngine separates its two
// branches on {permitted: boolean}. Pinned to one value (const), with no error and no probe (an Engine owes
// none), nothing can assert differently: DISC-E on the pair, and no witness. The Kill still holds: the
// result is there to assert.
func TestUnsatisfiable_SeparateNeedsAVaryingAssertion(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	if gaps := Unsatisfiable(p, "policyEngine"); len(gaps) != 0 {
		t.Fatalf("boolean result: Unsatisfiable = %s, want none", renderGaps(gaps))
	}
	sc := p.ServiceContracts["policyEngine"]
	ops := slices.Clone(sc.Interface.Operations)
	ops[0].Result = json.RawMessage(`{"type":"object","properties":{"permitted":{"const":true}}}`)
	sc.Interface.Operations = ops
	p.ServiceContracts["policyEngine"] = sc
	got := Unsatisfiable(p, "policyEngine")
	want := Separate{A: "request-access-P1", B: "request-access-P2", Decision: "d1", From: 1}
	if len(got) != 1 || got[0].Family != DISCE || got[0].Obligation != Obligation(want) {
		t.Fatalf("const result: Unsatisfiable = %s, want one DISC-E on %+v", renderGaps(got), want)
	}
}

func TestAdmitsTwo(t *testing.T) {
	for _, c := range []struct {
		schema string
		want   bool
	}{
		{`{"type":"boolean"}`, true},
		{`{"type":"string"}`, true},
		{`{"type":"null"}`, false},
		{`{"const":1}`, false},
		{`{"enum":["a"]}`, false},
		{`{"enum":["a","b"]}`, true},
		{`{"type":"object"}`, false},
		{`{"type":"object","properties":{"a":{"const":1},"b":{"enum":["x"]}}}`, false},
		{`{"type":"object","properties":{"a":{"const":1},"b":{"type":"integer"}}}`, true},
		{`{"type":"object","additionalProperties":{"type":"string"}}`, true},
		{`{"type":"array","items":{"const":1}}`, false},
		{`{"type":"array"}`, true},
		{`{"oneOf":[{"const":1},{"type":"string"}]}`, false},
		{`{"type":["null","integer"]}`, true},
	} {
		v, err := decodeJSON(json.RawMessage(c.schema))
		if err != nil {
			t.Fatal(err)
		}
		if got := admitsTwo(v); got != c.want {
			t.Errorf("admitsTwo(%s) = %v, want %v", c.schema, got, c.want)
		}
		// The generator agrees: variants 0 and 1 differ exactly when the schema admits two.
		a, errA := witnessValue(v, "w", 0)
		b, errB := witnessValue(v, "w", 1)
		if errA != nil || errB != nil {
			t.Fatalf("witnessValue(%s): %v %v", c.schema, errA, errB)
		}
		if differ := !jsonEqual(a, b); differ != c.want {
			t.Errorf("witnessValue(%s) variants differ = %v (%v vs %v), want %v", c.schema, differ, a, b, c.want)
		}
	}
}

func renderGaps(gs []Gap) string {
	parts := make([]string, 0, len(gs))
	for _, g := range gs {
		parts = append(parts, fmt.Sprintf("%s %T%+v (%s)", g.Family, g.Obligation, g.Obligation, g.Why))
	}
	return "[" + strings.Join(parts, "; ") + "]"
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// ---- the wire form of a record (test-only; the codec is Task 6.1's fillwire.go) ----

func fillKindOf(f Fill) FillKind {
	switch f.(type) {
	case Literal:
		return FillLiteral
	case Ref:
		return FillRef
	case Omit:
		return FillOmit
	case Returns:
		return FillReturns
	case Fails:
		return FillFails
	case Succeeds:
		return FillSucceeds
	case Choose:
		return FillChoose
	case Principal:
		return FillPrincipal
	case UIActions:
		return FillUIActions
	case UIObservations:
		return FillUIObservations
	case Setup:
		return FillSetup
	case Env:
		return FillEnv
	case Subjects:
		return FillSubjects
	}
	return ""
}

// wireFill is a fill in its {"kind","model"} envelope, nested fills enveloped too.
func wireFill(f Fill) any {
	var model any = f
	switch x := f.(type) {
	case Choose:
		holes := map[string]any{}
		for id, h := range x.Holes {
			holes[string(id)] = wireFill(h)
		}
		model = map[string]any{"option": x.Option, "holes": holes}
	case Setup:
		calls := []any{}
		for _, c := range x.Calls {
			inputs := map[string]any{}
			for k, in := range c.Inputs {
				inputs[k] = wireFill(in)
			}
			call := map[string]any{"op": c.Op, "inputs": inputs, "expect": wireFill(c.Expect)}
			if c.As != "" {
				call["as"] = c.As
			}
			calls = append(calls, call)
		}
		model = map[string]any{"calls": calls}
	case Env:
		steps := []any{}
		for _, s := range x.Steps {
			switch e := s.(type) {
			case AdvanceClock:
				steps = append(steps, map[string]any{"kind": "advanceClock", "model": e})
			case FailNext:
				steps = append(steps, map[string]any{"kind": "failNext", "model": e})
			}
		}
		model = map[string]any{"steps": steps}
	case Literal, Ref, Omit, Returns, Fails, Succeeds, Principal, UIActions, UIObservations, Subjects:
	}
	return map[string]any{"kind": string(fillKindOf(f)), "model": model}
}

func wireRecord(t *testing.T, r TestPlanRecord) []byte {
	t.Helper()
	holes := map[string]any{}
	for id, f := range r.Holes {
		holes[string(id)] = wireFill(f)
	}
	return mustJSON(t, map[string]any{
		"contract": r.Contract, "formDigest": r.FormDigest, "principals": r.Principals,
		"subjects": r.Subjects, "holes": holes,
	})
}

// ---- a JSON Schema (2020-12) validator for the keywords FormSchema and the fixtures' contracts use ----

// validateSchema is every violation of schema by instance. Keywords outside the supported set fail the
// validation loudly, so the validator never passes a value it did not judge.
func validateSchema(schema, instance json.RawMessage) []string {
	s, err := decodeJSON(schema)
	if err != nil {
		return []string{err.Error()}
	}
	v, err := decodeJSON(instance)
	if err != nil {
		return []string{err.Error()}
	}
	root, _ := s.(map[string]any)
	var errs []string
	validateNode(root, s, v, "", &errs)
	return errs
}

var ignoredKeywords = map[string]bool{"$schema": true, "title": true, "description": true, "$defs": true, "x-enum-varnames": true, "x-go-base": true, "x-go-type": true}

func validateNode(root map[string]any, s, v any, at string, errs *[]string) {
	fail := func(format string, args ...any) { *errs = append(*errs, at+": "+fmt.Sprintf(format, args...)) }
	switch b := s.(type) {
	case bool:
		if !b {
			fail("false schema")
		}
		return
	case map[string]any:
	default:
		fail("schema %v is not an object", s)
		return
	}
	m := s.(map[string]any)
	validateMembers(root, m, v, at, errs)
	for k, kv := range m {
		switch k {
		case "$ref":
			ref, _ := kv.(string)
			name, ok := strings.CutPrefix(ref, "#/$defs/")
			if !ok {
				fail("unsupported $ref %s", ref)
				continue
			}
			name = strings.NewReplacer("~1", "/", "~0", "~").Replace(name)
			def, ok := root["$defs"].(map[string]any)[name]
			if !ok {
				fail("no $def %s", name)
				continue
			}
			validateNode(root, def, v, at, errs)
		case "type":
			if !typeMatches(kv, v) {
				fail("type %v, got %T %v", kv, v, v)
			}
		case "const":
			if !jsonEqual(kv, v) {
				fail("const %v, got %v", kv, v)
			}
		case "enum":
			if !slices.ContainsFunc(kv.([]any), func(e any) bool { return jsonEqual(e, v) }) {
				fail("enum %v, got %v", kv, v)
			}
		case "oneOf", "anyOf":
			n := 0
			for _, br := range kv.([]any) {
				var sub []string
				validateNode(root, br, v, at, &sub)
				if len(sub) == 0 {
					n++
				}
			}
			if (k == "oneOf" && n != 1) || (k == "anyOf" && n == 0) {
				fail("%s: %d branches match", k, n)
			}
		case "not":
			var sub []string
			validateNode(root, kv, v, at, &sub)
			if len(sub) == 0 {
				fail("not: matched")
			}
		case "required":
			validateRequired(m, v, at, errs)
		case "properties", "patternProperties", "additionalProperties":
			// judged together, once, by validateMembers
		case "items", "minItems":
			validateArray(root, m, v, at, errs, k)
		case "minLength", "maxLength", "minimum", "maximum":
			validateBound(k, kv, v, fail)
		default:
			if !ignoredKeywords[k] {
				fail("unsupported keyword %s", k)
			}
		}
	}
}

func typeMatches(ty, v any) bool {
	var types []any
	if l, ok := ty.([]any); ok {
		types = l
	} else {
		types = []any{ty}
	}
	return slices.ContainsFunc(types, func(t any) bool {
		switch t {
		case "string":
			_, ok := v.(string)
			return ok
		case "boolean":
			_, ok := v.(bool)
			return ok
		case "null":
			return v == nil
		case "object":
			_, ok := v.(map[string]any)
			return ok
		case "array":
			_, ok := v.([]any)
			return ok
		case "number":
			_, ok := v.(json.Number)
			return ok
		case "integer":
			n, ok := number(v)
			return ok && n == math.Trunc(n)
		}
		return false
	})
}

func validateRequired(m map[string]any, v any, at string, errs *[]string) {
	obj, ok := v.(map[string]any)
	if !ok {
		return
	}
	for _, r := range m["required"].([]any) {
		if _, ok := obj[r.(string)]; !ok {
			*errs = append(*errs, fmt.Sprintf("%s: missing required %s", at, r))
		}
	}
}

// validateMembers judges an object's members against properties, patternProperties and
// additionalProperties together.
func validateMembers(root, m map[string]any, v any, at string, errs *[]string) {
	obj, ok := v.(map[string]any)
	if !ok {
		return
	}
	props, _ := m["properties"].(map[string]any)
	pps, _ := m["patternProperties"].(map[string]any)
	for name, x := range obj {
		matched := false
		if ps, ok := props[name]; ok {
			matched = true
			validateNode(root, ps, x, at+"/"+name, errs)
		}
		for pat, ps := range pps {
			if regexp.MustCompile(pat).MatchString(name) {
				matched = true
				validateNode(root, ps, x, at+"/"+name, errs)
			}
		}
		if ap, has := m["additionalProperties"]; has && !matched {
			validateNode(root, ap, x, at+"/"+name, errs)
		}
	}
}

func validateArray(root, m map[string]any, v any, at string, errs *[]string, k string) {
	arr, ok := v.([]any)
	if !ok {
		return
	}
	switch k {
	case "items":
		for i, x := range arr {
			validateNode(root, m["items"], x, fmt.Sprintf("%s[%d]", at, i), errs)
		}
	case "minItems":
		if n, _ := number(m["minItems"]); float64(len(arr)) < n {
			*errs = append(*errs, fmt.Sprintf("%s: %d items, minItems %v", at, len(arr), n))
		}
	}
}

func validateBound(k string, bound, v any, fail func(string, ...any)) {
	b, _ := number(bound)
	switch k {
	case "minLength", "maxLength":
		s, ok := v.(string)
		if !ok {
			return
		}
		n := float64(len([]rune(s)))
		if (k == "minLength" && n < b) || (k == "maxLength" && n > b) {
			fail("%s %v, length %v", k, b, n)
		}
	case "minimum", "maximum":
		n, ok := number(v)
		if !ok {
			return
		}
		if (k == "minimum" && n < b) || (k == "maximum" && n > b) {
			fail("%s %v, got %v", k, b, n)
		}
	}
}

func TestValidateSchema_Rejects(t *testing.T) {
	// The test validator must refuse what it is shown: a wrong type, a missing required member, an
	// extra member of a closed object, a oneOf with two matches, an unknown $def.
	schema := json.RawMessage(`{"$defs":{"s":{"type":"string","minLength":2}},"type":"object","additionalProperties":false,"required":["a"],"properties":{"a":{"$ref":"#/$defs/s"},"b":{"oneOf":[{"type":"integer"},{"type":"number"}]},"m":{"type":"object","additionalProperties":false,"patternProperties":{"^x":{"type":"boolean"}}}}}`)
	for _, bad := range []string{`{"a":1}`, `{}`, `{"a":"ok","z":1}`, `{"a":"ok","b":1}`, `{"a":"o"}`, `{"a":"ok","m":{"y":true}}`, `{"a":"ok","m":{"x":1}}`} {
		if errs := validateSchema(schema, json.RawMessage(bad)); len(errs) == 0 {
			t.Errorf("%s validated", bad)
		}
	}
	for _, good := range []string{`{"a":"ok"}`, `{"a":"ok","b":1.5,"m":{"x":true}}`} {
		if errs := validateSchema(schema, json.RawMessage(good)); len(errs) != 0 {
			t.Errorf("%s: %v", good, errs)
		}
	}
}

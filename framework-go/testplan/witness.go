package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// Witness is a deterministic plan of contract contractKey: a TestPlanRecord that fills every hole of its
// form (Form) by the SPEC §12 gate 1 rules, valid against FormSchema. It proves the design admits a legal
// plan before any agent is dispatched.
//   - Every choice takes its first option (an effect's first probe, a Precondition's first mint, the
//     first principal a call runs as), and the free setup and environment lists stay empty.
//   - Every input is a Literal generated from its schema (witnessValue): the first enum member, "w-<hole>"
//     strings, 1 (or the minimum), true, one item per array, every member of an object.
//   - A step's expect is Returns (a non-zero value of the result) when the op has a result; else Succeeds
//     when the step is observed otherwise (an effect probe or a browser reply); else Fails when the op has
//     an error; else Succeeds. A probe's expect prefers Succeeds to Fails.
//   - For every Separate pair (A, B), B's values at and after the separating step are generated as a
//     later variant than A's (separateVariants), so their assertions differ.
//   - Principals are synthetic: subject "w-<actor>", the actor as its one role, and for an agent a
//     delegator (the first human principal, else "w-delegator").
//   - A browser step acts on (and observes) the first element of the surface's UI design.
//
// The error is Form's, or a hole no fill can answer (it accepts nothing, or a choice has no option): the
// form admits no plan, and Unsatisfiable names the gap.
func Witness(p methodcheck.Project, contractKey string) (TestPlanRecord, error) {
	f, err := Form(p, contractKey)
	if err != nil {
		return TestPlanRecord{}, err
	}
	obs, err := Obligations(p, contractKey)
	if err != nil {
		return TestPlanRecord{}, err
	}
	w := witness{schemas: f.Schemas, variants: separateVariants(obs)}
	w.uiDesigns, w.entry = surfaceDesigns(p, contractKey), DefaultCapabilities(p).BrowserEntry[contractKey]
	r := TestPlanRecord{
		Contract: contractKey, FormDigest: f.Digest,
		Principals: map[string]Principal{}, Subjects: map[string]ExtraSubject{}, Holes: map[HoleID]Fill{},
	}
	for actor, pr := range witnessPrincipals(obs) {
		r.Principals[actor] = pr
	}
	for _, sf := range f.Scenarios {
		if err := w.scenario(sf, r.Holes); err != nil {
			return TestPlanRecord{}, fmt.Errorf("testplan: witness %s: %w", contractKey, err)
		}
	}
	return r, nil
}

// witness fills one form.
type witness struct {
	schemas   map[SchemaKey]json.RawMessage
	variants  map[string][]variantFrom // per scenario
	uiDesigns []methodcheck.UIDesignRecord
	entry     string
}

// variantFrom: from step seq From on, a scenario's values are generated as variant V.
type variantFrom struct{ From, V int }

// separateVariants gives the later scenario of every Separate pair a variant greater than every variant
// the earlier one has at or after the separating step. Pairs come in Obligations order (the earlier
// scenario first, by projection order), so a scenario's own variants are settled before it is the
// earlier one of a pair.
func separateVariants(obs []Obligation) map[string][]variantFrom {
	out := map[string][]variantFrom{}
	for _, o := range obs {
		sp, ok := o.(Separate)
		if !ok {
			continue
		}
		v := 0
		for _, a := range out[sp.A] {
			v = max(v, a.V)
		}
		out[sp.B] = append(out[sp.B], variantFrom{From: sp.From, V: v + 1})
	}
	return out
}

// variant is the variant of scenario scn's values at step seq (0 before any separating step).
func (w witness) variant(scn string, seq int) int {
	v := 0
	for _, x := range w.variants[scn] {
		if seq >= x.From {
			v = max(v, x.V)
		}
	}
	return v
}

// witnessPrincipals is a synthetic principal per RunAs actor; an agent's delegator is the first human
// actor's principal, else a synthetic delegator.
func witnessPrincipals(obs []Obligation) map[string]Principal {
	var runs []RunAs
	for _, o := range obs {
		if r, ok := o.(RunAs); ok {
			runs = append(runs, r)
		}
	}
	delegator := "w-delegator"
	if i := slices.IndexFunc(runs, func(r RunAs) bool { return !r.Agent }); i >= 0 {
		delegator = "w-" + runs[i].Actor
	}
	out := map[string]Principal{}
	for _, r := range runs {
		pr := Principal{Subject: "w-" + r.Actor, Roles: []string{r.Actor}}
		if r.Agent {
			pr.OnBehalfOf = delegator
		}
		out[r.Actor] = pr
	}
	return out
}

// scenario fills every top-level hole of one scenario into holes.
func (w witness) scenario(sf ScenarioForm, holes map[HoleID]Fill) error {
	if err := w.fillAll(holes, append([]Hole{sf.Setup, sf.Env}, sf.Pre...), 0, true); err != nil {
		return err
	}
	for _, st := range sf.Steps {
		if err := w.step(sf.ID, st, holes); err != nil {
			return err
		}
	}
	return nil
}

// step fills one step's holes with the scenario's variant there. Its expect prefers Succeeds to Fails
// when an effect probe or a browser reply observes the step.
func (w witness) step(scn string, st StepForm, holes map[HoleID]Fill) error {
	v := w.variant(scn, st.Seq)
	if err := w.fillAll(holes, st.Inputs, v, true); err != nil {
		return err
	}
	observed := slices.ContainsFunc(st.Replies, func(h Hole) bool { return len(h.Accepts) > 0 })
	if st.Effect != nil {
		observed = observed || len(st.Effect.Options) > 0
		if err := w.fillAll(holes, []Hole{*st.Effect}, v, true); err != nil {
			return err
		}
	}
	if err := w.fillAll(holes, []Hole{st.Expect}, v, observed); err != nil {
		return err
	}
	return w.fillAll(holes, st.Replies, v, true)
}

// fillAll fills every hole of hs into holes.
func (w witness) fillAll(holes map[HoleID]Fill, hs []Hole, v int, preferSucceeds bool) error {
	for _, h := range hs {
		f, err := w.fill(h, v, preferSucceeds)
		if err != nil {
			return err
		}
		holes[h.ID] = f
	}
	return nil
}

// fill answers hole h with variant v. preferSucceeds is whether an expect without a result takes
// Succeeds over Fails (the call is observed otherwise, or it is a probe).
func (w witness) fill(h Hole, v int, preferSucceeds bool) (Fill, error) {
	if len(h.Accepts) == 0 {
		return nil, fmt.Errorf("hole %s accepts no fill", h.ID)
	}
	switch h.Kind {
	case HoleKindInput:
		return w.literal(h, v)
	case HoleKindExpect:
		return w.expect(h, v, preferSucceeds)
	case HoleKindEffect, HoleKindPre:
		return w.choose(h, v)
	case HoleKindPrincipal:
		return runAs(h)
	case HoleKindReply:
		return w.observations(h, v)
	case HoleKindAct:
		return w.actions()
	case HoleKindSetup, HoleKindEnv, HoleKindSubjects:
		return emptyList(h)
	}
	return nil, fmt.Errorf("hole %s: unknown kind %q", h.ID, h.Kind)
}

// runAs is the first principal of the hole's catalog.
func runAs(h Hole) (Fill, error) {
	if len(h.Catalog) == 0 {
		return nil, fmt.Errorf("hole %s: no principal to run as", h.ID)
	}
	return Choose{Option: h.Catalog[0], Holes: map[HoleID]Fill{}}, nil
}

// emptyList is the empty free setup list, environment list or extra-subjects map.
func emptyList(h Hole) (Fill, error) {
	switch h.Kind {
	case HoleKindSetup:
		return Setup{Calls: []SetupCall{}}, nil
	case HoleKindEnv:
		return Env{Steps: []EnvStep{}}, nil
	case HoleKindSubjects:
		return Subjects{Extra: map[string]ExtraSubject{}}, nil
	}
	return nil, fmt.Errorf("hole %s: %q is not a list", h.ID, h.Kind)
}

// choose takes the hole's first option and fills every one of its holes.
func (w witness) choose(h Hole, v int) (Fill, error) {
	if len(h.Options) == 0 {
		return nil, fmt.Errorf("hole %s has no option", h.ID)
	}
	o := h.Options[0]
	holes := map[HoleID]Fill{}
	for _, oh := range o.Holes {
		f, err := w.fill(oh, v, true)
		if err != nil {
			return nil, err
		}
		holes[oh.ID] = f
	}
	return Choose{Option: o.ID, Holes: holes}, nil
}

// literal is a value generated from the input's schema.
func (w witness) literal(h Hole, v int) (Fill, error) {
	val, err := w.valueOf(h, v)
	if err != nil {
		return nil, err
	}
	return Literal{JSON: val}, nil
}

// expect is Returns when the call has a result, else Succeeds or Fails (preferSucceeds orders them).
func (w witness) expect(h Hole, v int, preferSucceeds bool) (Fill, error) {
	order := []FillKind{FillReturns, FillFails, FillSucceeds}
	if preferSucceeds {
		order = []FillKind{FillReturns, FillSucceeds, FillFails}
	}
	for _, k := range order {
		if !slices.Contains(h.Accepts, k) {
			continue
		}
		switch k {
		case FillReturns:
			val, err := w.valueOf(h, v)
			if err != nil {
				return nil, err
			}
			return Returns{Value: val}, nil
		case FillFails:
			return Fails{Code: variantString("w-fail", v)}, nil
		case FillSucceeds:
			return Succeeds{}, nil
		case FillLiteral, FillRef, FillOmit, FillChoose, FillPrincipal, FillUIActions, FillUIObservations, FillSetup, FillEnv, FillSubjects:
		}
	}
	return nil, fmt.Errorf("hole %s accepts no outcome", h.ID)
}

// valueOf is a value of the hole's schema, encoded.
func (w witness) valueOf(h Hole, v int) (json.RawMessage, error) {
	var schema any = map[string]any{}
	if raw := w.schemas[h.Schema]; len(raw) > 0 {
		var err error
		if schema, err = decodeJSON(raw); err != nil {
			return nil, err
		}
	}
	val, err := witnessValue(schema, "w-"+string(h.ID), v)
	if err != nil {
		return nil, fmt.Errorf("hole %s: %w", h.ID, err)
	}
	return json.Marshal(val)
}

// actions is one action on the surface's first design element: a click, or the entry route when the
// design has no element.
func (w witness) actions() (Fill, error) {
	if el, ok := w.firstElement(); ok {
		return UIActions{Items: []methodcheck.UIAction{methodcheck.UIClick{Target: methodcheck.UITarget{Element: el}}}}, nil
	}
	if w.entry == "" {
		return nil, fmt.Errorf("the surface has no UI-design element or entry route to act on")
	}
	return UIActions{Items: []methodcheck.UIAction{methodcheck.UINavigate{Route: w.entry}}}, nil
}

// observations is the text of the surface's first design element (variant v), or the entry route when
// the design has no element.
func (w witness) observations(h Hole, v int) (Fill, error) {
	if el, ok := w.firstElement(); ok {
		return UIObservations{Items: []methodcheck.UIObservable{
			methodcheck.UIText{Target: methodcheck.UITarget{Element: el}, Text: variantString("w-"+string(h.ID), v)},
		}}, nil
	}
	if w.entry == "" {
		return nil, fmt.Errorf("hole %s: the surface has no UI-design element or entry route to observe", h.ID)
	}
	return UIObservations{Items: []methodcheck.UIObservable{methodcheck.UIURL{Route: w.entry}}}, nil
}

// firstElement is the id of the first element of the surface's first design that has one.
func (w witness) firstElement() (string, bool) {
	for _, d := range w.uiDesigns {
		for _, s := range d.Screens {
			for _, e := range s.Elements {
				if e.ID != "" {
					return e.ID, true
				}
			}
		}
	}
	return "", false
}

// variantString is s, suffixed "-<v>" for a later variant.
func variantString(s string, v int) string {
	if v == 0 {
		return s
	}
	return s + "-" + strconv.Itoa(v)
}

// witnessValue is the canonical value of schema (a decoded, inlined hole schema) for variant v: the
// first type that is not null; the v-th enum member (wrapping) or the const; seed (suffixed per variant)
// for a string; 1 + v, raised to the minimum, for a number; true for variant 0 and false for 1 (wrapping)
// for a boolean; every property of an object (one "w" entry of a map); one item of an array (minItems
// when larger); the first branch of a oneOf or anyOf. Variants differ whenever the schema admits two
// values (admitsTwo), so a Separate pair's assertions differ. A pattern, or a constraint no candidate
// meets, is an error.
func witnessValue(schema any, seed string, v int) (any, error) {
	m, ok := schema.(map[string]any)
	if !ok {
		if schema == true {
			return variantString(seed, v), nil
		}
		return nil, fmt.Errorf("the schema admits no value")
	}
	if c, ok := m["const"]; ok {
		return c, nil
	}
	if e, ok := m["enum"].([]any); ok && len(e) > 0 {
		return e[v%len(e)], nil
	}
	if b, ok := firstBranch(m); ok {
		return witnessValue(b, seed, v)
	}
	return typedValue(m, seed, v)
}

// firstBranch is the first branch of a oneOf, else of an anyOf.
func firstBranch(m map[string]any) (any, bool) {
	for _, k := range []string{"oneOf", "anyOf"} {
		if bs, ok := m[k].([]any); ok && len(bs) > 0 {
			return bs[0], true
		}
	}
	return nil, false
}

// typedValue is the canonical value of the schema's type (witnessType).
func typedValue(m map[string]any, seed string, v int) (any, error) {
	switch witnessType(m) {
	case "null":
		return nil, nil
	case "boolean":
		return v%2 == 0, nil
	case "integer", "number":
		return witnessNumber(m, v)
	case "string":
		return witnessString(m, seed, v)
	case "array":
		return witnessArray(m, seed, v)
	case "object":
		return witnessObject(m, seed, v)
	}
	return variantString(seed, v), nil
}

// witnessType is the schema's first type that is not null ("null" when it is the only one); an untyped
// schema with properties is an object, else "".
func witnessType(m map[string]any) string {
	types := schemaTypes(m)
	for _, t := range types {
		if t != "null" {
			return t
		}
	}
	if len(types) > 0 {
		return "null"
	}
	if isObjectSchema(m) {
		return "object"
	}
	return ""
}

func witnessNumber(m map[string]any, v int) (any, error) {
	n := 1.0
	if lo, ok := number(m["minimum"]); ok && lo > n {
		n = lo
	}
	if lo, ok := number(m["exclusiveMinimum"]); ok && lo >= n {
		n = lo + 1
	}
	n += float64(v)
	if hi, ok := number(m["maximum"]); ok && n > hi {
		return nil, fmt.Errorf("no number in [%v, %v] for variant %d", n-float64(v), hi, v)
	}
	if _, ok := m["multipleOf"]; ok {
		return nil, fmt.Errorf("multipleOf is not generated")
	}
	return json.Number(strconv.FormatFloat(n, 'f', -1, 64)), nil
}

func witnessString(m map[string]any, seed string, v int) (any, error) {
	if _, ok := m["pattern"]; ok {
		return nil, fmt.Errorf("a pattern is not generated")
	}
	if f, ok := m["format"]; ok {
		return nil, fmt.Errorf("format %v is not generated", f)
	}
	s := variantString(seed, v)
	if lo, ok := number(m["minLength"]); ok && float64(len(s)) < lo {
		s += strings.Repeat("x", int(lo)-len(s))
	}
	if hi, ok := number(m["maxLength"]); ok && float64(len(s)) > hi {
		return nil, fmt.Errorf("maxLength %v is shorter than the generated %q", hi, s)
	}
	return s, nil
}

func witnessArray(m map[string]any, seed string, v int) (any, error) {
	n := 1
	if lo, ok := number(m["minItems"]); ok && int(lo) > n {
		n = int(lo)
	}
	items, ok := m["items"]
	if !ok {
		items = true
	}
	out := make([]any, 0, n)
	for range n {
		x, err := witnessValue(items, seed, v)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func witnessObject(m map[string]any, seed string, v int) (any, error) {
	out := map[string]any{}
	props, _ := m["properties"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(props)) {
		x, err := witnessValue(props[name], seed, v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = x
	}
	if ap, isMap := m["additionalProperties"].(map[string]any); isMap && len(props) == 0 {
		x, err := witnessValue(ap, seed, v)
		if err != nil {
			return nil, err
		}
		out["w"] = x
	}
	return out, nil
}

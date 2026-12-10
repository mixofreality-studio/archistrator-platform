package testplan

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// FormSchema is the closed JSON Schema (2020-12) of a fill of form f: a TestPlanRecord with the form's
// contract and digest, a principal per RunAs actor, and every top-level hole of the form answered by a
// fill of a kind the hole accepts, each in the {"kind","model"} envelope. It is closed everywhere: every
// object node has additionalProperties false (a map, such as the extra subjects or a contract's map
// type, keeps its open keys through patternProperties), so a fill can be checked structurally by any
// validator before it is written.
//
// The form's catalog options are defined once, under $defs keyed by OptionID, and every hole that offers
// them references them: a Choose over catalog options names its option from an enum generated from the
// hole's catalog ids; a setup call or an environment step is one of the hole's catalog $defs.
func FormSchema(f PlanForm) json.RawMessage {
	g := schemaGen{catalog: map[OptionID]Option{}, schemas: f.Schemas, defs: map[string]any{}}
	for _, o := range f.Catalog {
		g.catalog[o.ID] = o
	}
	principals := map[string]any{}
	var actors []string
	for _, h := range f.Principals {
		actor, ok := principalActor(h.ID)
		if !ok {
			panic("testplan: principal hole " + string(h.ID) + " is outside the HoleID grammar")
		}
		principals[actor] = g.valueRef(h.Schema, false)
		actors = append(actors, actor)
	}
	holes, ids := g.scenarioHolesSchema(f)
	root := object(map[string]any{
		"contract":   map[string]any{"const": f.Contract},
		"formDigest": map[string]any{"const": f.Digest},
		"principals": object(principals, actors),
		"subjects":   subjectsMap(),
		"holes":      object(holes, ids),
		"authoredAt": map[string]any{"type": "string"},
	}, []string{"contract", "formDigest", "principals", "subjects", "holes"})
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	root["title"] = "testPlan[" + f.Contract + "]"
	maps.Copy(g.defs, g.catalogDefs(f.Catalog))
	if len(g.defs) > 0 {
		root["$defs"] = g.defs
	}
	raw, err := json.Marshal(root)
	if err != nil {
		// Every node is a map, slice, string, number or bool decoded from JSON; it always marshals.
		panic("testplan: marshal form schema: " + err.Error())
	}
	return raw
}

// ScenarioHoles is every top-level hole of one scenario, in form order: what a fill answers (those that
// accept something) and what testgen.Lower names when it skips a scenario as Incomplete.
func ScenarioHoles(sf ScenarioForm) []Hole {
	out := []Hole{sf.Setup, sf.Env}
	if sf.Browser != nil {
		out = append(out, *sf.Browser)
	}
	out = append(out, sf.Pre...)
	for _, st := range sf.Steps {
		out = append(append(out, st.Inputs...), st.Expect)
		if st.Effect != nil {
			out = append(out, *st.Effect)
		}
		out = append(out, st.Replies...)
	}
	return out
}

// object is a closed object schema.
func object(props map[string]any, required []string) map[string]any {
	o := map[string]any{"type": "object", "additionalProperties": false, "properties": props}
	if len(required) > 0 {
		o["required"] = slices.Sorted(slices.Values(required))
	}
	return o
}

// subjectsMap is the extra subjects, by key (subjectKeyFrag), closed by patternProperties.
func subjectsMap() map[string]any {
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"patternProperties": map[string]any{"^" + subjectKeyFrag + "$": extraSubjectSchema()},
	}
}

// envelope is the {"kind","model"} envelope of one variant.
func envelope(kind string, model any) map[string]any {
	return object(map[string]any{"kind": map[string]any{"const": kind}, "model": model}, []string{"kind", "model"})
}

// nothing is a schema no value satisfies: a hole with nothing to accept, or a choice with no option.
func nothing() map[string]any { return map[string]any{"not": map[string]any{}} }

func oneOf(vs []any) any {
	switch len(vs) {
	case 0:
		return nothing()
	case 1:
		return vs[0]
	}
	return map[string]any{"oneOf": vs}
}

// schemaGen renders fill schemas against one form's catalog.
type schemaGen struct {
	catalog map[OptionID]Option
	schemas map[SchemaKey]json.RawMessage // the form's schema table
	defs    map[string]any                // the $defs rendered so far
}

// valueRef is a reference to the closed $def of form schema key, its required keywords dropped when
// subset (a Returns asserts a subset of the result). Each table schema is rendered once per form schema.
// No key is the empty schema.
func (g schemaGen) valueRef(key SchemaKey, subset bool) any {
	if key == "" {
		return map[string]any{}
	}
	name := "schema:" + string(key)
	if subset {
		name = "subset:" + string(key)
	}
	if _, done := g.defs[name]; !done {
		v := decodeOrEmpty(g.schemas[key])
		if subset {
			v = stripRequired(v)
		}
		g.defs[name] = closeSchema(v)
	}
	return map[string]any{"$ref": "#/$defs/" + pointerToken(name)}
}

// pointerToken escapes a JSON-pointer reference token.
func pointerToken(s string) string { return strings.NewReplacer("~", "~0", "/", "~1").Replace(s) }

// catalogDefs is the $defs of the form's catalog: a SetupCall per setup option and an EnvStep per
// environment option, keyed by OptionID. A principal option has no holes; a Choose names it by enum.
func (g schemaGen) catalogDefs(catalog []Option) map[string]any {
	defs := map[string]any{}
	for _, o := range catalog {
		switch {
		case strings.HasPrefix(string(o.ID), "setup:"):
			defs[string(o.ID)] = g.setupCallSchema(o)
		case o.ID == advanceClockOption || strings.HasPrefix(string(o.ID), "failNext:"):
			defs[string(o.ID)] = envStepSchema(o.ID)
		}
	}
	return defs
}

// catalogRef is a reference to catalog option id's $def.
func catalogRef(id OptionID) map[string]any {
	return map[string]any{"$ref": "#/$defs/" + pointerToken(string(id))}
}

// catalogRefs is one of the hole's catalog options' $defs.
func catalogRefs(ids []OptionID) any {
	vs := make([]any, 0, len(ids))
	for _, id := range ids {
		vs = append(vs, catalogRef(id))
	}
	return oneOf(vs)
}

// scenarioHolesSchema is every top-level hole of the form's scenarios, by id, and the ids a fill must
// answer: a hole that accepts nothing takes no answer, so it is absent and never required.
func (g schemaGen) scenarioHolesSchema(f PlanForm) (map[string]any, []string) {
	holes := map[string]any{}
	var ids []string
	for _, sf := range f.Scenarios {
		for _, h := range ScenarioHoles(sf) {
			holes[string(h.ID)] = g.fillSchema(h)
			if len(h.Accepts) > 0 {
				ids = append(ids, string(h.ID))
			}
		}
	}
	return holes, ids
}

// fillSchema is the schema of a fill of hole h: one envelope per accepted kind.
func (g schemaGen) fillSchema(h Hole) any {
	vs := make([]any, 0, len(h.Accepts))
	for _, k := range h.Accepts {
		vs = append(vs, envelope(string(k), g.modelSchema(k, h)))
	}
	return oneOf(vs)
}

// modelSchema is the model of a fill of kind k answering hole h. One exhaustive switch over FillKind.
func (g schemaGen) modelSchema(k FillKind, h Hole) any {
	switch k {
	case FillLiteral, FillRef, FillOmit, FillReturns, FillFails, FillSucceeds:
		return g.valueModelSchema(k, h)
	case FillChoose, FillPrincipal, FillSubjects:
		return g.choiceModelSchema(k, h)
	case FillUIActions, FillUIObservations, FillSetup, FillEnv:
		return listModelSchema(k, h)
	}
	panic(unknownFillKind(k))
}

func unknownFillKind(k FillKind) string { return fmt.Sprintf("testplan: unknown FillKind %q", k) }

// valueModelSchema is the model of a value or an outcome.
func (g schemaGen) valueModelSchema(k FillKind, h Hole) any {
	switch k {
	case FillLiteral:
		return object(map[string]any{"json": g.valueRef(h.Schema, false)}, []string{"json"})
	case FillRef:
		return object(map[string]any{"target": refTargetSchema(h.RefTargets)}, []string{"target"})
	case FillReturns:
		return object(map[string]any{"value": g.valueRef(h.Schema, true)}, []string{"value"})
	case FillFails:
		return object(map[string]any{"code": map[string]any{"type": "string"}}, []string{"code"})
	case FillOmit, FillSucceeds:
		return object(map[string]any{}, nil)
	case FillChoose, FillPrincipal, FillSubjects, FillUIActions, FillUIObservations, FillSetup, FillEnv:
	}
	panic(unknownFillKind(k))
}

// choiceModelSchema is the model of an option choice, a principal or the extra subjects.
func (g schemaGen) choiceModelSchema(k FillKind, h Hole) any {
	switch k {
	case FillChoose:
		if h.Kind == HoleKindPrincipal { // the identity a call runs as
			return g.chosen(asSchema(h.Catalog, true), nil)
		}
		vs := make([]any, 0, len(h.Options)+1)
		for _, o := range h.Options {
			vs = append(vs, g.chosen(map[string]any{"const": string(o.ID)}, o.Holes))
		}
		return oneOf(append(vs, g.catalogChoices(h.Catalog)...))
	case FillPrincipal:
		return g.valueRef(h.Schema, false)
	case FillSubjects:
		return object(map[string]any{"extra": subjectsMap()}, []string{"extra"})
	case FillLiteral, FillRef, FillOmit, FillReturns, FillFails, FillSucceeds, FillUIActions, FillUIObservations, FillSetup, FillEnv:
	}
	panic(unknownFillKind(k))
}

// asSchema is THE rule for the identity a call runs as, wherever a call names it (a SetupCall's "as",
// and the Choose answering a probe's or mint's "as" hole): one of the form's principals, from an enum
// generated from the hole's catalog (principal:<actor>), OR an extra subject's key (subject:<key> in a
// Choose, the bare key in a SetupCall), by pattern. The key is the fill's own, so Check (Task 6.2)
// verifies it is declared in the fill's subjects.
func asSchema(principals []OptionID, choose bool) map[string]any {
	keys := make([]any, 0, len(principals))
	prefix := ""
	if choose {
		prefix = "subject:"
	}
	for _, id := range principals {
		if choose {
			keys = append(keys, string(id))
		} else {
			keys = append(keys, principalKey(id))
		}
	}
	subject := map[string]any{"type": "string", "pattern": "^" + prefix + subjectKeyFrag + "$"}
	if len(keys) == 0 {
		return subject
	}
	return map[string]any{"anyOf": []any{map[string]any{"enum": keys}, subject}}
}

// catalogChoices is the Choose branches over catalog options ids: the options with no holes of their
// own (a principal) are named from one enum generated from the ids; an option with holes is its own
// branch.
func (g schemaGen) catalogChoices(ids []OptionID) []any {
	var vs, plain []any
	for _, id := range ids {
		if o := g.catalog[id]; len(o.Holes) > 0 {
			vs = append(vs, g.chosen(map[string]any{"const": string(id)}, o.Holes))
		} else {
			plain = append(plain, string(id))
		}
	}
	if len(plain) > 0 {
		vs = append(vs, g.chosen(map[string]any{"enum": plain}, nil))
	}
	return vs
}

// chosen is a Choose model naming an option by the option schema, with the option's holes all filled.
func (g schemaGen) chosen(option map[string]any, holes []Hole) map[string]any {
	return object(map[string]any{"option": option, "holes": g.holesObject(holes)}, []string{"option", "holes"})
}

// listModelSchema is the model of a list: UI actions or observations, setup calls or environment steps.
func listModelSchema(k FillKind, h Hole) any {
	switch k {
	case FillUIActions:
		return itemsObject(uiActionSchema())
	case FillUIObservations:
		return itemsObject(uiObservableSchema())
	case FillSetup:
		return object(map[string]any{"calls": map[string]any{"type": "array", "items": catalogRefs(h.Catalog)}}, []string{"calls"})
	case FillEnv:
		return object(map[string]any{"steps": map[string]any{"type": "array", "items": catalogRefs(h.Catalog)}}, []string{"steps"})
	case FillLiteral, FillRef, FillOmit, FillReturns, FillFails, FillSucceeds, FillChoose, FillPrincipal, FillSubjects:
	}
	panic(unknownFillKind(k))
}

// holesObject is an option's own holes, every one required.
func (g schemaGen) holesObject(hs []Hole) map[string]any {
	props := map[string]any{}
	ids := make([]string, 0, len(hs))
	for _, h := range hs {
		props[string(h.ID)] = g.fillSchema(h)
		ids = append(ids, string(h.ID))
	}
	return object(props, ids)
}

// itemsObject is a non-empty list of items.
func itemsObject(item any) map[string]any {
	return object(map[string]any{"items": map[string]any{"type": "array", "minItems": 1, "items": item}}, []string{"items"})
}

// refTargetSchema admits one of the listed targets or a free setup call's result.
func refTargetSchema(targets []RefTargetID) any {
	setup := map[string]any{"type": "string", "pattern": setupRefPattern}
	if len(targets) == 0 {
		return setup
	}
	ids := make([]any, 0, len(targets))
	for _, t := range targets {
		ids = append(ids, string(t))
	}
	return map[string]any{"anyOf": []any{map[string]any{"enum": ids}, setup}}
}

// setupCallSchema is one SetupCall through catalog option o: its op, an input per input hole keyed by the
// hole's id, its expect, and the principal key it runs as when the callee authorizes.
func (g schemaGen) setupCallSchema(o Option) map[string]any {
	inputs := map[string]any{}
	var keys []string
	props := map[string]any{"op": map[string]any{"const": string(o.ID)}}
	required := []string{"op", "inputs", "expect"}
	for _, h := range o.Holes {
		switch h.Kind {
		case HoleKindInput:
			inputs[string(h.ID)] = g.fillSchema(h)
			keys = append(keys, string(h.ID))
		case HoleKindExpect:
			props["expect"] = g.fillSchema(h)
		case HoleKindPrincipal:
			props["as"] = asSchema(h.Catalog, false)
			required = append(required, "as")
		case HoleKindEffect, HoleKindReply, HoleKindAct, HoleKindPre, HoleKindSetup, HoleKindEnv, HoleKindSubjects:
			panic(fmt.Sprintf("testplan: a setup call has no %s hole (%s)", h.Kind, h.ID))
		default:
			panic(fmt.Sprintf("testplan: unknown HoleKind %q", h.Kind))
		}
	}
	props["inputs"] = object(inputs, keys)
	return object(props, required)
}

// envStepSchema is the EnvStep an env option admits.
func envStepSchema(id OptionID) any {
	if id == advanceClockOption {
		return envelope("advanceClock", object(map[string]any{"duration": map[string]any{"type": "string", "minLength": 1}}, []string{"duration"}))
	}
	component, op, ok := failNextTarget(id)
	if !ok {
		return nothing()
	}
	return envelope("failNext", object(map[string]any{
		"component": map[string]any{"const": component},
		"op":        map[string]any{"const": op},
		"code":      map[string]any{"type": "string"},
		"every":     map[string]any{"type": "boolean"},
	}, []string{"component", "op", "code"}))
}

func extraSubjectSchema() map[string]any {
	str := map[string]any{"type": "string", "minLength": 1}
	return object(map[string]any{
		"actor":   str,
		"subject": str,
		"roles":   map[string]any{"type": "array", "items": str},
	}, []string{"actor", "subject", "roles"})
}

// uiTargetSchema is a UI-design element and, for a repeating element, which instance.
func uiTargetSchema() map[string]any {
	return object(map[string]any{
		"element": map[string]any{"type": "string", "minLength": 1},
		"nth":     map[string]any{"type": "integer", "minimum": 0},
	}, []string{"element"})
}

// uiModel is a UI dialect variant's model: a target or a route, plus its own string or integer fields.
func uiModel(fields map[string]string) map[string]any {
	props := map[string]any{}
	var required []string
	for name, ty := range fields {
		switch ty {
		case "target":
			props[name] = uiTargetSchema()
		case "integer":
			props[name] = map[string]any{"type": "integer", "minimum": 0}
		default:
			props[name] = map[string]any{"type": "string"}
		}
		required = append(required, name)
	}
	return object(props, required)
}

var target = map[string]string{"target": "target"}

// uiActionModels and uiObservableModels are the UI dialect's variants by wire kind (methodcheck
// uidialect.go); TestFormSchema_UIDialectComplete holds them to the dialect's kind lists.
var uiActionModels = map[methodcheck.UIActionKind]map[string]string{
	methodcheck.UIActionNavigate: {"route": "string"},
	methodcheck.UIActionClick:    target,
	methodcheck.UIActionDblclick: target,
	methodcheck.UIActionFill:     {"target": "target", "value": "string"},
	methodcheck.UIActionPress:    {"target": "target", "key": "string"},
	methodcheck.UIActionCheck:    target,
	methodcheck.UIActionUncheck:  target,
	methodcheck.UIActionHover:    target,
	methodcheck.UIActionSelect:   {"target": "target", "option": "string"},
}

var uiObservableModels = map[methodcheck.UIObservableKind]map[string]string{
	methodcheck.UIObservableVisible:   target,
	methodcheck.UIObservableHidden:    target,
	methodcheck.UIObservableAbsent:    target,
	methodcheck.UIObservableText:      {"target": "target", "text": "string"},
	methodcheck.UIObservableValue:     {"target": "target", "value": "string"},
	methodcheck.UIObservableChecked:   target,
	methodcheck.UIObservableUnchecked: target,
	methodcheck.UIObservableEnabled:   target,
	methodcheck.UIObservableDisabled:  target,
	methodcheck.UIObservableFocused:   target,
	methodcheck.UIObservableCount:     {"target": "target", "n": "integer"},
	methodcheck.UIObservableURL:       {"route": "string"},
}

func uiActionSchema() any {
	var vs []any
	for _, k := range methodcheck.UIActionKinds() {
		vs = append(vs, envelope(k, uiModel(uiActionModels[methodcheck.UIActionKind(k)])))
	}
	return oneOf(vs)
}

func uiObservableSchema() any {
	var vs []any
	for _, k := range methodcheck.UIObservableKinds() {
		vs = append(vs, envelope(k, uiModel(uiObservableModels[methodcheck.UIObservableKind(k)])))
	}
	return oneOf(vs)
}

// decodeOrEmpty is a decoded schema, or the empty schema when there is none.
func decodeOrEmpty(raw json.RawMessage) any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	v, err := decodeJSON(raw)
	if err != nil {
		return nothing()
	}
	return v
}

// isObjectSchema: the node describes an object (it has properties, or its type is or includes object).
func isObjectSchema(m map[string]any) bool {
	if _, ok := m["properties"]; ok {
		return true
	}
	return slices.Contains(schemaTypes(m), "object")
}

// closeSchema is v with every object node closed: absent or true additionalProperties becomes false,
// and a map's additionalProperties schema moves to patternProperties (any key) so the node is closed and
// its keys stay open. (A map node that also declares patternProperties then requires a key matching both
// to satisfy both schemas; no contract the platform has seen combines the two.)
func closeSchema(v any) any {
	n, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out, _ := mapChildren(n, pure(closeSchema))
	if !isObjectSchema(n) {
		return out
	}
	if ap, isMap := out["additionalProperties"].(map[string]any); isMap {
		merged := map[string]any{"^.*$": ap}
		if pp, ok := out["patternProperties"].(map[string]any); ok {
			for k, x := range pp {
				merged[k] = x
			}
		}
		out["patternProperties"] = merged
	}
	out["additionalProperties"] = false
	return out
}

// stripRequired is schema v with every "required" removed, at every schema node: Returns asserts a
// subset of the result.
func stripRequired(v any) any {
	n, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out, _ := mapChildren(n, pure(stripRequired))
	delete(out, "required")
	return out
}

// ---- the schema table ----

// schemaTable interns every schema of a form once per identity: a schema that is a pure "$ref" to a
// $def is that $def, and an inline schema is no $def, however equal their bodies (RUN-047: an inline
// owner string is not the TodoId it looks like). While the form is built, a schema is keyed by the full
// sha256 of its canonical bytes and, for a $def, "#" and the $def's name; finalKeys then names each entry:
// a $def by its name, unless another body already holds that name, else (and an inline schema always)
// "sha256:" and its first 12 hex digits. The result depends only on the set of entries, never on the order
// they were met.
type schemaTable struct {
	bodies map[string]json.RawMessage // provisional key → canonical body
	names  map[string]map[string]bool // provisional key → the $def name it is, for a $def's entry
}

func newSchemaTable() *schemaTable {
	return &schemaTable{bodies: map[string]json.RawMessage{}, names: map[string]map[string]bool{}}
}

// intern records body (canonical bytes) under its identity: the $def source is a pure reference to, if
// any. It returns the entry's provisional key. An empty body has no key.
func (t *schemaTable) intern(source, body json.RawMessage) SchemaKey {
	if len(body) == 0 {
		return ""
	}
	sum := sha256.Sum256(body)
	h := hex.EncodeToString(sum[:])
	name, isDef := pureDefRef(source)
	if isDef {
		h += "#" + name
		t.names[h] = map[string]bool{name: true}
	}
	t.bodies[h] = body
	return SchemaKey(h)
}

// defRef is the pure reference to $def name, nil for "" (no $def).
func defRef(name string) json.RawMessage {
	if name == "" {
		return nil
	}
	raw, err := json.Marshal(map[string]string{"$ref": "#/$defs/" + name})
	if err != nil {
		return nil
	}
	return raw
}

// defsAt is, by rendered path (renderPath), the $def each part of a schema is: a part written as a pure
// "$ref" to a $def is that $def; the walk follows the reference into the $def (once per path: a $def
// already on the path closes a cycle), properties by name and items at Index 0, as subSchemas does over
// the inlined schema. A part that is no $def has no entry.
func defsAt(raw json.RawMessage, defs map[string]json.RawMessage) map[string]string {
	out := map[string]string{}
	walkDefsAt(raw, defs, []PathSeg{}, map[string]bool{}, out)
	return out
}

func walkDefsAt(raw json.RawMessage, defs map[string]json.RawMessage, path []PathSeg, onPath map[string]bool, out map[string]string) {
	if len(raw) == 0 {
		return
	}
	if name, ok := pureDefRef(raw); ok {
		walkDefRefAt(name, defs, path, onPath, out)
		return
	}
	var n struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
	}
	if json.Unmarshal(raw, &n) != nil {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(n.Properties)) {
		walkDefsAt(n.Properties[name], defs, append(slices.Clone(path), Member{Name: name}), onPath, out)
	}
	walkDefsAt(n.Items, defs, append(slices.Clone(path), Index{N: 0}), onPath, out)
}

// walkDefRefAt records that the part at path is $def name (the outermost reference wins) and walks into
// the $def, unless it is already on the path (a cycle).
func walkDefRefAt(name string, defs map[string]json.RawMessage, path []PathSeg, onPath map[string]bool, out map[string]string) {
	if _, seen := out[renderPath(path)]; !seen {
		out[renderPath(path)] = name
	}
	if onPath[name] {
		return
	}
	onPath[name] = true
	walkDefsAt(defs[name], defs, path, onPath, out)
	delete(onPath, name)
}

// pureDefRef: source, without its annotations, is exactly {"$ref": "#/$defs/<name>"}.
func pureDefRef(source json.RawMessage) (string, bool) {
	if len(source) == 0 {
		return "", false
	}
	v, err := decodeJSON(source)
	if err != nil {
		return "", false
	}
	m, ok := stripAnnotations(v).(map[string]any)
	if !ok || len(m) != 1 {
		return "", false
	}
	ref, _ := m["$ref"].(string)
	return strings.CutPrefix(ref, "#/$defs/")
}

// finalKeys is the content-derived key of every provisional key, and the final table.
func (t *schemaTable) finalKeys() (map[SchemaKey]SchemaKey, map[SchemaKey]json.RawMessage) {
	hashes := slices.Sorted(maps.Keys(t.bodies))
	rename := t.nameKeys(hashes)
	table := map[SchemaKey]json.RawMessage{}
	for _, h := range hashes {
		if rename[SchemaKey(h)] == "" {
			key := SchemaKey("sha256:" + h[:12])
			if _, clash := table[key]; clash { // a 48-bit prefix collision: the full hash names it
				key = SchemaKey("sha256:" + h)
			}
			rename[SchemaKey(h)] = key
		}
		table[rename[SchemaKey(h)]] = t.bodies[h]
	}
	return rename, table
}

// nameKeys gives each body a $def name a pure reference to it carried. Names go in name order (then
// hash order), so a name two bodies carry goes to one body whatever the build order, and a body takes its
// smallest free name.
func (t *schemaTable) nameKeys(hashes []string) map[SchemaKey]SchemaKey {
	type claim struct{ name, hash string }
	var claims []claim
	for _, h := range hashes {
		for name := range t.names[h] {
			claims = append(claims, claim{name, h})
		}
	}
	slices.SortFunc(claims, func(a, b claim) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.hash, b.hash))
	})
	rename := map[SchemaKey]SchemaKey{}
	taken := map[string]bool{}
	for _, c := range claims {
		if !taken[c.name] && rename[SchemaKey(c.hash)] == "" {
			taken[c.name] = true
			rename[SchemaKey(c.hash)] = SchemaKey(c.name)
		}
	}
	return rename
}

// ---- hole schemas: inlining, sub-schemas and fit ----

// ErrRecursiveSchema is a $def that reaches itself: its schema cannot be inlined into a hole.
type ErrRecursiveSchema struct{ Def string }

func (e ErrRecursiveSchema) Error() string {
	return "testplan: $def " + strconv.Quote(e.Def) + " is recursive and cannot be inlined into a hole schema"
}

// inlineSchema is raw with every "#/$defs/<name>" reference of contract defs replaced by the def's own
// (inlined) schema, a reference's sibling keywords overriding the def's, and its annotations removed
// (inlineDecoded). nil stays nil.
func inlineSchema(defs map[string]json.RawMessage, raw json.RawMessage) (json.RawMessage, error) {
	if isAbsent(raw) {
		return nil, nil
	}
	v, err := inlineDecoded(defs, raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// isAbsent: no schema, written either as nothing or as JSON null.
func isAbsent(raw json.RawMessage) bool {
	return len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null"
}

// hasResult: the operation answers with a result (a result schema that is neither absent nor null).
func hasResult(op methodcheck.ContractOperation) bool { return !isAbsent(op.Result) }

// inlineDecoded is the decoded schema with its $defs inlined and its annotations removed: a hole's schema
// constrains values and nothing else. The prose stays in the form's Context (the contract), so a
// description edit never moves the Digest.
func inlineDecoded(defs map[string]json.RawMessage, raw json.RawMessage) (any, error) {
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	inlined, err := inlineNode(defs, v, nil)
	if err != nil {
		return nil, err
	}
	return stripAnnotations(inlined), nil
}

func decodeJSON(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("testplan: schema: %w", err)
	}
	return v, nil
}

// The JSON Schema keywords whose values are schemas: one schema, a list of schemas, or a map of name to
// schema. Every other keyword holds a value (const, enum, required, a property's name, …) and is copied,
// never walked, so a property named "title" or "required" is never taken for the keyword.
var (
	schemaKeywords = map[string]bool{
		"items": true, "additionalProperties": true, "additionalItems": true, "not": true, "if": true,
		"then": true, "else": true, "contains": true, "propertyNames": true, "unevaluatedProperties": true,
		"unevaluatedItems": true,
	}
	schemaListKeywords = map[string]bool{"allOf": true, "anyOf": true, "oneOf": true, "prefixItems": true}
	schemaMapKeywords  = map[string]bool{"properties": true, "patternProperties": true, "$defs": true, "definitions": true, "dependentSchemas": true}
)

// mapChildren is a copy of schema node m whose sub-schemas are replaced by f's answer.
func mapChildren(m map[string]any, f func(any) (any, error)) (map[string]any, error) {
	out := make(map[string]any, len(m))
	for k, x := range m {
		y, err := mapChild(k, x, f)
		if err != nil {
			return nil, err
		}
		out[k] = y
	}
	return out, nil
}

// mapChild is keyword k's value x with its sub-schemas replaced by f's answer.
func mapChild(k string, x any, f func(any) (any, error)) (any, error) {
	list, isList := x.([]any)
	switch {
	case schemaKeywords[k] && !isList:
		return f(x)
	case schemaKeywords[k], schemaListKeywords[k]: // a list of schemas (items has an array form too)
		return mapList(list, f)
	case schemaMapKeywords[k]:
		named, _ := x.(map[string]any)
		out := make(map[string]any, len(named))
		for name, s := range named {
			y, err := f(s)
			if err != nil {
				return nil, err
			}
			out[name] = y
		}
		return out, nil
	}
	return x, nil
}

func mapList(list []any, f func(any) (any, error)) ([]any, error) {
	out := make([]any, 0, len(list))
	for _, x := range list {
		y, err := f(x)
		if err != nil {
			return nil, err
		}
		out = append(out, y)
	}
	return out, nil
}

// pure lifts a schema transform that cannot fail into mapChildren's shape.
func pure(f func(any) any) func(any) (any, error) {
	return func(v any) (any, error) { return f(v), nil }
}

func inlineNode(defs map[string]json.RawMessage, v any, stack []string) (any, error) {
	n, ok := v.(map[string]any)
	if !ok {
		return v, nil
	}
	if ref, ok := n["$ref"].(string); ok {
		if name, isDef := strings.CutPrefix(ref, "#/$defs/"); isDef {
			return inlineRef(defs, n, name, stack)
		}
	}
	return mapChildren(n, func(x any) (any, error) { return inlineNode(defs, x, stack) })
}

// inlineRef replaces a reference to def name by the def's inlined schema, overlaid with the
// reference's (inlined) sibling keywords. A reference to a missing def is kept as written.
func inlineRef(defs map[string]json.RawMessage, n map[string]any, name string, stack []string) (any, error) {
	raw, ok := defs[name]
	if !ok {
		return n, nil
	}
	if slices.Contains(stack, name) {
		return nil, ErrRecursiveSchema{Def: name}
	}
	d, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	inlined, err := inlineNode(defs, d, append(slices.Clone(stack), name))
	if err != nil {
		return nil, err
	}
	m, isObj := inlined.(map[string]any)
	if !isObj {
		return inlined, nil
	}
	return overlaySiblings(defs, m, n, stack)
}

// overlaySiblings is the inlined def m with the reference n's other keywords (inlined) laid over it.
func overlaySiblings(defs map[string]json.RawMessage, m, n map[string]any, stack []string) (any, error) {
	siblings := make(map[string]any, len(n))
	for k, x := range n {
		if k != "$ref" {
			siblings[k] = x
		}
	}
	siblings, err := mapChildren(siblings, func(x any) (any, error) { return inlineNode(defs, x, stack) })
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(m)+len(siblings))
	for k, x := range m {
		out[k] = x
	}
	for k, x := range siblings {
		out[k] = x
	}
	return out, nil
}

// annotations are schema keywords that describe and never constrain.
var annotations = map[string]bool{
	"description": true, "title": true, "examples": true, "$comment": true, "default": true,
	"deprecated": true, "readOnly": true, "writeOnly": true,
}

// stripAnnotations is schema v with every annotation keyword removed, at every schema node.
func stripAnnotations(v any) any {
	n, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out, _ := mapChildren(n, pure(stripAnnotations))
	for k := range annotations {
		delete(out, k)
	}
	return out
}

type subSchema struct {
	path   []PathSeg
	schema any
}

// subSchemas is the schema and every schema nested in it by properties (Member, by name) or items
// (Index{0}), depth first. The schema is inlined, so it has no $ref and the walk is finite.
func subSchemas(schema any) []subSchema {
	var out []subSchema
	collectSubSchemas(schema, []PathSeg{}, &out)
	return out
}

func collectSubSchemas(n any, path []PathSeg, out *[]subSchema) {
	m, ok := n.(map[string]any)
	if !ok {
		return
	}
	*out = append(*out, subSchema{path: slices.Clone(path), schema: m})
	props, _ := m["properties"].(map[string]any)
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		collectSubSchemas(props[name], append(slices.Clone(path), Member{Name: name}), out)
	}
	collectSubSchemas(m["items"], append(slices.Clone(path), Index{N: 0}), out)
}

// schemaFits: a value of the target schema is always a valid value of the parameter schema, judged
// structurally and conservatively over inlined schemas (an unsure case does not fit). Equal schemas (up
// to annotations) fit. Otherwise both must be scalar: each target type a parameter type (an integer fits
// a number); a parameter enum must contain every value the target allows (its enum, or its const); and
// every other constraint of the parameter must be on the target, equal or tighter (constraintsFit).
// Nothing else fits: an object or array parameter takes only an equal schema. It is the one fit function
// of the form's ref targets, and Check's VALUE phase reuses it.
func schemaFits(param, target json.RawMessage) bool {
	pv, perr := decodeJSON(param)
	tv, terr := decodeJSON(target)
	if perr != nil || terr != nil {
		return false
	}
	p, t := stripAnnotations(pv), stripAnnotations(tv)
	if jsonEqual(p, t) {
		return true
	}
	pm, ok1 := p.(map[string]any)
	tm, ok2 := t.(map[string]any)
	return ok1 && ok2 && scalarTypesFit(schemaTypes(pm), schemaTypes(tm)) && enumFits(pm, tm) && constraintsFit(pm, tm)
}

// Constraint keywords by how a tighter target compares: a larger lower bound, a smaller upper bound.
var (
	lowerBounds = map[string]bool{"minLength": true, "minimum": true, "exclusiveMinimum": true, "minItems": true, "minProperties": true, "minContains": true}
	upperBounds = map[string]bool{"maxLength": true, "maximum": true, "exclusiveMaximum": true, "maxItems": true, "maxProperties": true, "maxContains": true}
)

// constraintsFit: every constraint keyword of the parameter (beyond type and enum) is on the target with
// an equal or tighter value: a bound at least as tight, a multipleOf that is a multiple of the
// parameter's, and any other keyword (pattern, format, const, …) equal.
func constraintsFit(pm, tm map[string]any) bool {
	for k, pv := range pm {
		if k == "type" || k == "enum" {
			continue
		}
		tv, ok := tm[k]
		if !ok || !constraintFits(k, pv, tv) {
			return false
		}
	}
	return true
}

func constraintFits(k string, pv, tv any) bool {
	switch {
	case lowerBounds[k] || upperBounds[k] || k == "multipleOf":
		p, okP := number(pv)
		t, okT := number(tv)
		if !okP || !okT {
			return false
		}
		switch {
		case lowerBounds[k]:
			return t >= p
		case upperBounds[k]:
			return t <= p
		}
		ratio := t / p
		return p != 0 && ratio == math.Trunc(ratio)
	}
	return jsonEqual(pv, tv)
}

// number is a decoded JSON number.
func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

// scalarTypesFit: both are scalar types and each target type is a parameter type (an integer fits a
// number).
func scalarTypesFit(ptypes, ttypes []string) bool {
	if len(ptypes) == 0 || len(ttypes) == 0 || !allScalar(ptypes) || !allScalar(ttypes) {
		return false
	}
	return !slices.ContainsFunc(ttypes, func(ty string) bool {
		return !slices.Contains(ptypes, ty) && (ty != "integer" || !slices.Contains(ptypes, "number"))
	})
}

// enumFits: the parameter has no enum, or every value the target allows (its enum, else its const) is in
// it.
func enumFits(pm, tm map[string]any) bool {
	penum, hasPEnum := pm["enum"].([]any)
	if !hasPEnum {
		return true
	}
	tenum, hasTEnum := tm["enum"].([]any)
	if c, hasConst := tm["const"]; !hasTEnum && hasConst {
		tenum, hasTEnum = []any{c}, true
	}
	if !hasTEnum {
		return false
	}
	return !slices.ContainsFunc(tenum, func(x any) bool {
		return !slices.ContainsFunc(penum, func(y any) bool { return jsonEqual(x, y) })
	})
}

func jsonEqual(a, b any) bool {
	aj, errA := json.Marshal(a)
	bj, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(aj, bj)
}

// schemaTypes is a schema node's "type", as a list.
func schemaTypes(m map[string]any) []string {
	switch ty := m["type"].(type) {
	case string:
		return []string{ty}
	case []any:
		var out []string
		for _, x := range ty {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func allScalar(types []string) bool {
	return !slices.ContainsFunc(types, func(ty string) bool {
		return ty != "string" && ty != "integer" && ty != "number" && ty != "boolean" && ty != "null"
	})
}

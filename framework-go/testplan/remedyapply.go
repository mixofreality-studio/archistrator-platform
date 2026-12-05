package testplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// ApplyRemedy applies one non-plan remedy to the design, mechanically. Test-and-tooling support for gates 2 and 3.
// AddReadOp{Over} adds op "Read<Over>" (ReadOnly, result = the state's $def); MarkNonBlocking clears Blocking;
// AddMintOp{Def} adds "Create<Def>" returning {<def>: Def}; AddWriterOp{Over} adds "Write<Over>"; WidenResult
// replaces the result with an object carrying the old result plus a string field "outcome"; AmendView DrawRead/DrawWriter
// add the call to the dynamic view; AmendUseCase LinkActor sets linkedActorId.
//
// In full, per remedy (at names the finding in errors only; every remedy carries its own target):
//   - AmendContract changes contract Contract (an unknown key is an error):
//   - AddReadOp{Over}: op "Read<Over>" (Over exported: "message-bus" gives "ReadMessageBus"), no
//     parameter, ReadOnly, not Blocking, no error; its result is {"$ref": "#/$defs/<Over>"} when Over is a
//     $def of the contract, else {"type": "string"}: Over is the interface or component name and the state
//     has no $def, so the read answers an opaque snapshot of it. That opaque result is an existence proof
//     (some read can observe the effect), not a design: tooling must not auto-apply it as one.
//   - MarkNonBlocking: op Op's Blocking is cleared.
//   - AddMintOp{Def}: op "Create<Def>", no parameter, a write, no error, whose result is
//     {"type": "object", "properties": {"<def>": {"$ref": "#/$defs/<Def>"}}, "required": ["<def>"]}
//     (<def> is Def with its first rune lower-cased). Def must be a $def of the contract.
//   - AddWriterOp{Over}: op "Write<Over>", a write with no result and no error, taking one parameter
//     "value" whose schema is the state's (as AddReadOp's result).
//   - WidenResult: op Op's result becomes {"type": "object", "properties": {"outcome": {"type":
//     "string"}, "result": <the old result, widened>}, "required": ["outcome", "result"]} ("result" only
//     when the op had one). The old result keeps its $refs (so what the op mints is unchanged) and is
//     widened as WidenParam widens, so a result that admits no value (VALUE) stops being dead.
//   - WidenParam{Param}: op Op's parameter Param is widened: every part of its schema that admits no
//     value (admitsNoValue, the parts VALUE reports, optional members included) is made to admit one,
//     depth first, a $def it references widened in place (monotone, so every other user of the $def only
//     gains values). A dead part: a $ref with sibling keywords becomes anyOf[siblings, the $ref] (the
//     nullable-$ref encoding becomes the union it means); an enum none of whose members has the schema's
//     type loses its type; crossed bounds lose the upper bound; false becomes true.
//   - AddEntryRoute: the UI design of browser surface Contract (a contract of a web or mcpApp component
//     of the System; anything else is an error) (created, owned by the contract key, when
//     it has none) gets a route: its first screen without one is routed "/<slug of Contract>", else a
//     screen "entry" at that route is added.
//   - MarkReadOnly{Op}: op Op is flagged ReadOnly, and not Blocking.
//   - AmendView changes the committed System's dynamic view of UseCase at node Node:
//   - DrawRead{Into, Over}: a call "Read<Over>" into Into is drawn right after the node's first call into
//     Into, from the same caller in the same mode (its read follows the write it observes).
//   - DrawWriter{Into, Over}: a call "Write<Over>" into Into is drawn right before the node's first call
//     into Into (the state is written before it is read).
//   - Relabel{Call, Op}: the drawn call the provenance "<useCase>/<node>/<index>" names is relabelled
//     "<Op> — <old label>", Op verbatim (the finding chose and ranked it; nothing is invented here), so the
//     label leads with an operation name and keeps its prose.
//   - AmendUseCase LinkActor{Actor}: the use case's activity node Node gets linkedActorId Actor. An empty
//     Actor (the use case has no actor to link) is an error.
//
// Adding an op or a call that is already there, exactly, changes nothing; one of the same name that
// differs is an error. A plan remedy (FillHole, PickOption) or a PlatformGap is not a design change and is
// an error. The input is never mutated: every map, slice and model the change touches is copied.
func ApplyRemedy(p methodcheck.Project, at Locus, r Remedy) (methodcheck.Project, error) {
	var (
		out methodcheck.Project
		err error
	)
	switch r := r.(type) {
	case AmendContract:
		out, err = applyContractChange(p, r)
	case AmendView:
		out, err = applyViewChange(p, r)
	case AmendUseCase:
		out, err = applyUseCaseChange(p, r)
	case FillHole, PickOption:
		err = errors.New("a plan remedy is not a design change")
	case PlatformGap:
		err = errors.New("a platform gap is not a design change: the harness lacks " + r.Capability)
	}
	if err != nil {
		return methodcheck.Project{}, fmt.Errorf("testplan: remedy %T at %+v: %w", r, at, err)
	}
	return out, nil
}

// ---- contract changes ----

// applyContractChange is r applied to a copy of its contract, or (AddEntryRoute) to the UI designs.
func applyContractChange(p methodcheck.Project, r AmendContract) (methodcheck.Project, error) {
	sc, ok := p.ServiceContracts[r.Contract]
	if !ok {
		return p, fmt.Errorf("no contract %q", r.Contract)
	}
	if _, ok := r.Change.(AddEntryRoute); ok {
		if !browserContract(p, r.Contract) {
			return p, fmt.Errorf("%s is not a browser surface (a contract of a web or mcpApp component)", r.Contract)
		}
		return addEntryRoute(p, r.Contract), nil
	}
	sc = cloneContract(sc)
	if err := changeContract(&sc, r); err != nil {
		return p, err
	}
	p.ServiceContracts = maps.Clone(p.ServiceContracts)
	p.ServiceContracts[r.Contract] = sc
	return p, nil
}

// changeContract applies r's change to sc (a copy). AddEntryRoute changes the UI design, not the contract.
func changeContract(sc *methodcheck.ServiceContract, r AmendContract) error {
	switch c := r.Change.(type) {
	case AddReadOp:
		return addOp(sc, methodcheck.ContractOperation{Name: "Read" + exportName(c.Over), ReadOnly: true, Result: stateSchema(*sc, c.Over)})
	case MarkNonBlocking:
		return editOp(sc, r.Op, func(o *methodcheck.ContractOperation) error { o.Blocking = false; return nil })
	case AddMintOp:
		return addMintOp(sc, c.Def)
	case AddWriterOp:
		return addOp(sc, methodcheck.ContractOperation{Name: "Write" + exportName(c.Over), Params: []methodcheck.ContractParam{{Name: "value", Schema: stateSchema(*sc, c.Over)}}})
	case WidenResult:
		return editOp(sc, r.Op, func(o *methodcheck.ContractOperation) error { return widenResult(sc, o) })
	case WidenParam:
		return editOp(sc, r.Op, func(o *methodcheck.ContractOperation) error { return widenParam(sc, o, c.Param) })
	case MarkReadOnly:
		return editOp(sc, c.Op, func(o *methodcheck.ContractOperation) error { o.ReadOnly, o.Blocking = true, false; return nil })
	case AddEntryRoute:
		return errors.New("an entry route is the UI design's, not the contract's")
	}
	return fmt.Errorf("unknown contract change %T", r.Change)
}

// cloneContract is sc with every part a change may write (its $defs, ops and their params) copied.
func cloneContract(sc methodcheck.ServiceContract) methodcheck.ServiceContract {
	sc.Defs = maps.Clone(sc.Defs)
	sc.Interface.Operations = slices.Clone(sc.Interface.Operations)
	for i := range sc.Interface.Operations {
		sc.Interface.Operations[i].Params = slices.Clone(sc.Interface.Operations[i].Params)
	}
	return sc
}

// addOp declares op on sc. The same op already declared is no change; another op of its name is an error.
func addOp(sc *methodcheck.ServiceContract, op methodcheck.ContractOperation) error {
	if !token.IsExported(op.Name) || !token.IsIdentifier(op.Name) {
		return fmt.Errorf("%q is not an exported operation name", op.Name)
	}
	if existing, ok := contractOp(*sc, op.Name); ok {
		if reflect.DeepEqual(existing, op) {
			return nil
		}
		return fmt.Errorf("the contract already declares another %s", op.Name)
	}
	sc.Interface.Operations = append(sc.Interface.Operations, op)
	return nil
}

// editOp applies edit to the declared op named name.
func editOp(sc *methodcheck.ServiceContract, name string, edit func(*methodcheck.ContractOperation) error) error {
	i := slices.IndexFunc(sc.Interface.Operations, func(o methodcheck.ContractOperation) bool { return o.Name == name })
	if i < 0 {
		return fmt.Errorf("the contract declares no %q", name)
	}
	return edit(&sc.Interface.Operations[i])
}

// addMintOp declares "Create<def>" returning {<def>: def}.
func addMintOp(sc *methodcheck.ServiceContract, def string) error {
	if _, ok := sc.Defs[def]; !ok {
		return fmt.Errorf("the contract has no $def %q to mint", def)
	}
	member := lowerFirstRune(def)
	result, err := json.Marshal(map[string]any{
		"type":       "object",
		"properties": map[string]any{member: map[string]any{"$ref": "#/$defs/" + def}},
		"required":   []string{member},
	})
	if err != nil {
		return err
	}
	return addOp(sc, methodcheck.ContractOperation{Name: "Create" + exportName(def), Result: result})
}

// stateSchema is the schema of state over: its $def's reference, else an opaque string.
func stateSchema(sc methodcheck.ServiceContract, over string) json.RawMessage {
	if _, ok := sc.Defs[over]; ok {
		return json.RawMessage(`{"$ref":"#/$defs/` + over + `"}`)
	}
	return json.RawMessage(`{"type":"string"}`)
}

// widenResult replaces o's result with {outcome, result: the old result widened}.
func widenResult(sc *methodcheck.ServiceContract, o *methodcheck.ContractOperation) error {
	props := map[string]any{"outcome": map[string]any{"type": "string"}}
	required := []string{"outcome"}
	if hasResult(*o) {
		old, err := widenRaw(sc, o.Result)
		if err != nil {
			return err
		}
		props["result"] = json.RawMessage(old)
		required = append(required, "result")
	}
	raw, err := json.Marshal(map[string]any{"type": "object", "properties": props, "required": required})
	if err != nil {
		return err
	}
	o.Result = raw
	return nil
}

// widenParam widens o's parameter name.
func widenParam(sc *methodcheck.ServiceContract, o *methodcheck.ContractOperation, name string) error {
	i := slices.IndexFunc(o.Params, func(p methodcheck.ContractParam) bool { return p.Name == name })
	if i < 0 {
		return fmt.Errorf("%s has no parameter %q", o.Name, name)
	}
	raw, err := widenRaw(sc, o.Params[i].Schema)
	if err != nil {
		return err
	}
	o.Params[i].Schema = raw
	return nil
}

// widenRaw is a schema of sc widened (widener), the $defs it reaches widened in sc.Defs.
func widenRaw(sc *methodcheck.ServiceContract, raw json.RawMessage) (json.RawMessage, error) {
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	w := widener{defs: sc.Defs, seen: map[string]bool{}}
	widened, err := w.widen(v)
	if err != nil {
		return nil, err
	}
	if reflect.DeepEqual(v, widened) {
		return raw, nil
	}
	return json.Marshal(widened)
}

// widener makes every part of a schema that admits no value admit one, depth first; defs is the contract's
// $defs (a copy), widened in place, each at most once (seen).
type widener struct {
	defs map[string]json.RawMessage
	seen map[string]bool
}

// widen is v with its referenced $def and its sub-schemas widened, then itself when still dead.
func (w widener) widen(v any) (any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		if v == false {
			return true, nil
		}
		return v, nil
	}
	if name, isDef := strings.CutPrefix(stringOf(m["$ref"]), "#/$defs/"); isDef {
		if err := w.widenDef(name); err != nil {
			return nil, err
		}
	}
	out, err := w.children(m)
	if err != nil {
		return nil, err
	}
	return w.widenSelf(out)
}

// children is m with every sub-schema widened, keywords and named members in sorted order: widening a
// $def is a side effect (seen), so the walk order is fixed to keep a cyclic $def's result deterministic.
func (w widener) children(m map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		y, err := w.child(k, m[k])
		if err != nil {
			return nil, err
		}
		out[k] = y
	}
	return out, nil
}

// child is keyword k's value x with its sub-schemas widened (mapChild, a named map in sorted order).
func (w widener) child(k string, x any) (any, error) {
	named, isMap := x.(map[string]any)
	if !isMap || !schemaMapKeywords[k] {
		return mapChild(k, x, w.widen)
	}
	out := make(map[string]any, len(named))
	for _, name := range slices.Sorted(maps.Keys(named)) {
		y, err := w.widen(named[name])
		if err != nil {
			return nil, err
		}
		out[name] = y
	}
	return out, nil
}

// widenSelf applies each local fix to m (its parts already widened) while it is still dead.
func (w widener) widenSelf(m map[string]any) (any, error) {
	for _, fix := range []func(map[string]any) map[string]any{splitRefSiblings, dropEnumType, dropCrossedUpper} {
		dead, err := w.dead(m)
		if err != nil || !dead {
			return m, err
		}
		m = fix(m)
	}
	return m, nil
}

// widenDef widens $def name in place, once.
func (w widener) widenDef(name string) error {
	raw, ok := w.defs[name]
	if !ok || w.seen[name] {
		return nil
	}
	w.seen[name] = true
	d, err := decodeJSON(raw)
	if err != nil {
		return err
	}
	widened, err := w.widen(d)
	if err != nil || reflect.DeepEqual(d, widened) {
		return err
	}
	out, err := json.Marshal(widened)
	if err == nil {
		w.defs[name] = out
	}
	return err
}

// dead: schema node m (inlined over the $defs) admits no value.
func (w widener) dead(m map[string]any) (bool, error) {
	v, err := inlineNode(w.defs, m, nil)
	if err != nil {
		return false, err
	}
	return admitsNoValue(stripAnnotations(v)), nil
}

// splitRefSiblings is a $ref with sibling keywords as the union of the siblings and the reference.
func splitRefSiblings(m map[string]any) map[string]any {
	ref, ok := m["$ref"]
	if !ok || len(m) == 1 {
		return m
	}
	siblings := maps.Clone(m)
	delete(siblings, "$ref")
	return map[string]any{"anyOf": []any{siblings, map[string]any{"$ref": ref}}}
}

// dropEnumType is an enum none of whose members has the schema's type, without the type.
func dropEnumType(m map[string]any) map[string]any {
	if e, ok := enumMembers(m); !ok || len(e) > 0 {
		return m
	}
	out := maps.Clone(m)
	delete(out, "type")
	return out
}

// dropCrossedUpper is m without each upper bound its lower bound exceeds.
func dropCrossedUpper(m map[string]any) map[string]any {
	out := maps.Clone(m)
	for lo, hi := range map[string]string{"minimum": "maximum", "minLength": "maxLength", "minItems": "maxItems"} {
		if crossed(m, lo, hi) {
			delete(out, hi)
		}
	}
	return out
}

func stringOf(v any) string {
	s, _ := v.(string)
	return s
}

// browserContract: contract key is a contract of a browser component (web, mcpApp) of the committed System.
func browserContract(p methodcheck.Project, key string) bool {
	sys, committed, err := p.System()
	if err != nil || !committed {
		return false
	}
	c, found := findComponent(sys, subjectComponentID(newDesign(p), key))
	return found && isBrowserSurface(c)
}

// addEntryRoute gives the UI design of browser surface key a route (see ApplyRemedy).
func addEntryRoute(p methodcheck.Project, key string) methodcheck.Project {
	pa := methodcheck.PhaseArtifacts{}
	if p.PhaseArtifacts != nil {
		pa = *p.PhaseArtifacts
	}
	pa.UIDesign = maps.Clone(pa.UIDesign)
	if pa.UIDesign == nil {
		pa.UIDesign = map[string]methodcheck.UIDesignRecord{}
	}
	designKey := key
	for _, k := range slices.Sorted(maps.Keys(pa.UIDesign)) {
		if want := scenario.Normalize(key); scenario.Normalize(k) == want || scenario.Normalize(pa.UIDesign[k].Surface) == want {
			designKey = k
			break
		}
	}
	d := pa.UIDesign[designKey]
	if d.Surface == "" {
		d.Surface = key
	}
	d.Screens = slices.Clone(d.Screens)
	route := "/" + methodcheck.Slug(key)
	if i := slices.IndexFunc(d.Screens, func(s methodcheck.UIScreen) bool { return s.Route == "" }); i >= 0 {
		d.Screens[i].Route = route
	} else {
		d.Screens = append(d.Screens, methodcheck.UIScreen{ID: "entry", Route: route})
	}
	pa.UIDesign[designKey] = d
	p.PhaseArtifacts = &pa
	return p
}

// ---- view and use-case changes ----

// systemKind and coreUseCasesKind are the slot ordinals of the System and the core use cases.
const (
	coreUseCasesKind = 4
	systemKind       = 5
)

// applyViewChange is r applied to a copy of the committed System's dynamic view of r.UseCase.
func applyViewChange(p methodcheck.Project, r AmendView) (methodcheck.Project, error) {
	return editSlot(p, systemKind, func(model map[string]any) error {
		switch c := r.Change.(type) {
		case DrawRead:
			return drawCall(model, r.UseCase, r.Node, c.Into, "Read"+exportName(c.Over), false)
		case DrawWriter:
			return drawCall(model, r.UseCase, r.Node, c.Into, "Write"+exportName(c.Over), true)
		case Relabel:
			return relabel(model, c.Call, c.Op)
		}
		return fmt.Errorf("unknown view change %T", r.Change)
	})
}

// applyUseCaseChange is r applied to a copy of the committed core use cases.
func applyUseCaseChange(p methodcheck.Project, r AmendUseCase) (methodcheck.Project, error) {
	return editSlot(p, coreUseCasesKind, func(model map[string]any) error {
		switch c := r.Change.(type) {
		case LinkActor:
			return linkActor(model, r.UseCase, r.Node, c.Actor)
		}
		return fmt.Errorf("unknown use-case change %T", r.Change)
	})
}

// editSlot is p with the model of its committed slot of kind (decoded generically, so every field the
// structural mirrors leave out is kept) edited by edit, in a copy of the slot map.
func editSlot(p methodcheck.Project, kind int, edit func(map[string]any) error) (methodcheck.Project, error) {
	for _, k := range slices.Sorted(maps.Keys(p.Slots)) {
		s := p.Slots[k]
		if s.Kind != kind || s.Status != 2 || len(s.Model) == 0 {
			continue
		}
		raw, err := editModel(s.Model, edit)
		if err != nil {
			return p, fmt.Errorf("slot %s: %w", k, err)
		}
		s.Model = raw
		p.Slots = maps.Clone(p.Slots)
		p.Slots[k] = s
		return p, nil
	}
	return p, fmt.Errorf("no committed slot of kind %d", kind)
}

// editModel is the model raw, decoded generically, edited by edit and encoded afresh.
func editModel(raw json.RawMessage, edit func(map[string]any) error) (json.RawMessage, error) {
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	model, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("the model is not an object")
	}
	if err := edit(model); err != nil {
		return nil, err
	}
	return marshalNoEscape(model)
}

func marshalNoEscape(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// objects is the elements of a JSON array that are objects.
func objects(v any) []map[string]any {
	xs, _ := v.([]any)
	var out []map[string]any
	for _, x := range xs {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// nodeSteps is the steps of use case uc's dynamic views that realize node, in view then step order.
func nodeSteps(model map[string]any, uc, node string) []map[string]any {
	var out []map[string]any
	for _, v := range objects(model["dynamicViews"]) {
		if v["useCaseId"] != uc {
			continue
		}
		for _, st := range objects(v["steps"]) {
			if st["activityNodeId"] == node {
				out = append(out, st)
			}
		}
	}
	return out
}

// drawCall draws a call labelled label into component into at node of uc's view, right before (or after)
// the node's first call into it, from the same caller in the same mode. The same call already drawn
// there is no change.
func drawCall(model map[string]any, uc, node, into, label string, before bool) error {
	for _, st := range nodeSteps(model, uc, node) {
		calls, _ := st["calls"].([]any)
		i := slices.IndexFunc(calls, func(x any) bool { return callInto(x, into) })
		if i < 0 {
			continue
		}
		drawn := maps.Clone(calls[i].(map[string]any))
		drawn["label"] = label
		delete(drawn, "alt")
		if slices.ContainsFunc(calls, func(x any) bool { return callInto(x, into) && x.(map[string]any)["label"] == label }) {
			return nil
		}
		if !before {
			i++
		}
		st["calls"] = slices.Insert(calls, i, any(drawn))
		return nil
	}
	return fmt.Errorf("node %s of %s draws no call into %s", node, uc, into)
}

// callInto: x is a drawn call into component id (by Normalize).
func callInto(x any, id string) bool {
	m, ok := x.(map[string]any)
	return ok && scenario.Normalize(stringOf(m["to"])) == scenario.Normalize(id)
}

// relabel relabels the drawn call provenance names (see ApplyRemedy).
func relabel(model map[string]any, provenance, op string) error {
	if !token.IsIdentifier(op) || !token.IsExported(op) {
		return fmt.Errorf("%q is not an exported operation name", op)
	}
	parts := strings.Split(provenance, "/")
	if len(parts) < 3 {
		return fmt.Errorf("%q is no call provenance", provenance)
	}
	idx, _, _ := strings.Cut(parts[len(parts)-1], ".")
	i, err := strconv.Atoi(idx)
	if err != nil {
		return fmt.Errorf("%q is no call provenance: %w", provenance, err)
	}
	var calls []map[string]any
	for _, st := range nodeSteps(model, strings.Join(parts[:len(parts)-2], "/"), parts[len(parts)-2]) {
		calls = append(calls, objects(st["calls"])...)
	}
	if i < 0 || i >= len(calls) {
		return fmt.Errorf("no call %s is drawn", provenance)
	}
	calls[i]["label"] = op + " — " + stringOf(calls[i]["label"])
	return nil
}

// linkActor sets linkedActorId on node of use case uc's activity diagram.
func linkActor(model map[string]any, uc, node, actor string) error {
	if actor == "" {
		return fmt.Errorf("use case %s has no actor to link to node %s", uc, node)
	}
	for _, d := range objects(model["decisions"]) {
		u, _ := d["useCase"].(map[string]any)
		if u == nil || u["id"] != uc {
			continue
		}
		act, _ := u["activity"].(map[string]any)
		for _, n := range objects(act["nodes"]) {
			if n["id"] == node {
				n["linkedActorId"] = actor
				return nil
			}
		}
	}
	return fmt.Errorf("use case %s has no node %s", uc, node)
}

// ---- names ----

// exportName is s's letter-and-digit words, each with its first rune upper-cased, joined: "message-bus"
// gives "MessageBus", and an exported name is itself.
func exportName(s string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		r, size := utf8.DecodeRuneInString(w)
		b.WriteRune(unicode.ToUpper(r))
		b.WriteString(w[size:])
	}
	return b.String()
}

// lowerFirstRune is s with its first rune lower-cased.
func lowerFirstRune(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToLower(r)) + s[size:]
}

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
// Each remedy is one coherent design change: it clears its finding and leaves the whole-document gate
// (validate.Run, methodcheck included) no Error it did not raise before (gate 3). So an op a remedy
// declares is also drawn (CONTRACT-OP-REACHED), an op it draws into a contracted component is also
// declared there (CONTRACT-LABEL-OP), a call it draws never changes what a Manager's drawn chain
// classifies another op as, and an actor it links is shown performing the act (remedydraw.go).
//
// In full, per remedy (at names the finding in errors only; every remedy carries its own target):
//   - AmendContract changes contract Contract (an unknown key is an error). An op it declares declares
//     error:true on a Manager, Engine or ResourceAccess contract, whose every op returns an error
//     (CONTRACT-OP-ERROR), and no error on any other; "no error" below means that:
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
//   - AddReadOp, AddMintOp and AddWriterOp also draw the op's call where op Op is first drawn (the first
//     stimulus, in derivation order, the contract's scenarios resolve to Op), from the same caller in the
//     same mode: a read right after Op's call (it observes the write), a mint or a write right before it
//     (the id is minted, the state written, before it is taken or read). Into a Manager a read is drawn
//     after Op's whole drawn chain (right before the next call into the Manager naming other ops, or the
//     next act, else after the use case's last call), so it opens a chain of its own instead of taking
//     Op's. A write drawn from a Manager into a leaf, inside the chain of a Manager op that is not a write
//     already, is drawn in a chain of its own (the Manager op of the same name, declared on the Manager's
//     contract when it has one), right before the call into the Manager that opens the chain it would
//     otherwise join. A mint or a write nothing on the surface observes (OBS-E/no-reader at it) also gets
//     AddReadOp{Over: Def or Over} at it.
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
//     screen "entry" at that route is added; and, when the design has no element, the routed screen gets a
//     status element "<slug of Contract>-status" the page shows.
//   - MarkReadOnly{Op}: op Op is flagged ReadOnly, and not Blocking.
//   - AmendView changes the committed System's dynamic view of UseCase at node Node:
//   - DrawRead{Into, Over}: a call "Read<Over>" into Into is drawn right after the node's first call into
//     Into, from the same caller in the same mode (its read follows the write it observes).
//   - DrawWriter{Into, Over}: a call "Write<Over>" into Into is drawn right before the node's first call
//     into Into (the state is written before it is read).
//   - Into a Manager, either is followed by the Manager's call of the same name into the leaf holding
//     Over (stateLeaf: the ResourceAccess, else Utility, it calls whose chains reach Resource Over), so
//     the drawn chain decides the op's access; the read is drawn after that call's whole drawn chain, as
//     AddReadOp's. A write into a leaf drawn from a Manager is placed as AddWriterOp's. Every op either draws into a contracted
//     component is declared on its contract (the first by key) unless one of its contracts declares the
//     name: a read as AddReadOp declares it, a write as AddWriterOp.
//   - Any remedy's call drawn from a built machine Client (rest, mcpTools) into a Manager is drawn with
//     its request (remedydraw.go requested): right before it, the Client's nearest caller in the use case
//     calls the Client by the op as the Client exposes it (scenario.ClientOpName; the bare op when the
//     Manager has no contract), in that caller's mode, declared on the Client's contract when it has one.
//     A generated facade calls its Manager only when asked, and the app derives its contract from the
//     Manager ops the views reach through it, each of which a call into it must reach (CONTRACT-OP-REACHED).
//   - Relabel{Call, Op}: the drawn call the provenance "<useCase>/<node>/<index>" names is relabelled
//     "<Op> — <old label>", Op verbatim (the finding chose and ranked it; nothing is invented here), so the
//     label leads with an operation name and keeps its prose.
//   - AmendUseCase LinkActor{Actor}: the use case's activity node Node gets linkedActorId Actor. An empty
//     Actor (the use case has no actor to link) is an error. When no call drawn at the node touches the
//     actor (CC-ACTOR-LANE), each call drawn there from a caller that is neither a component nor an actor
//     is redrawn from the actor; with none, the actor's call is drawn into the Client whose call the node
//     draws first (actorDrawsAct). AmendView DrawActorAct{Actor} draws the act the same way, linking
//     nothing (an error when there is nothing to draw).
//   - AmendUseCase DeclareActor{Actor, Role}: Actor is added to the use case's actors (kind "system", an
//     external party: a lane by its role, never linked), and the node's act drawn from it as LinkActor's.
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
	if d, adds := addedOp(r.Change); adds {
		return declareAndDraw(p, r, sc, d)
	}
	p.ServiceContracts = maps.Clone(p.ServiceContracts)
	p.ServiceContracts[r.Contract] = sc
	return p, nil
}

// declareAndDraw is p with contract r.Contract replaced by sc (which declares d) and d's call drawn where
// r.Op is drawn (found before the change: the added op is drawn nowhere yet), the write left observable.
func declareAndDraw(p methodcheck.Project, r AmendContract, sc methodcheck.ServiceContract, d drawSpec) (methodcheck.Project, error) {
	site, err := opSite(newDesign(p), r.Contract, r.Op)
	if err != nil {
		return p, err
	}
	p.ServiceContracts = maps.Clone(p.ServiceContracts)
	p.ServiceContracts[r.Contract] = sc
	q, err := drawBeside(p, site, d)
	if err != nil || d.shape != writeShape {
		return q, err
	}
	return observeWrite(q, r.Contract, d)
}

// observeWrite leaves the write op d a remedy declared on contract key observable: when nothing on the
// surface can observe its effect (the contract record raises OBS-E/no-reader at it), the remedy also
// declares and draws a read over what it writes (AddReadOp, at the write). A write whose effect nothing can
// observe owes the reader that OBS-E asks for, so declaring one without it would trade the finding it
// clears for that one.
func observeWrite(p methodcheck.Project, key string, d drawSpec) (methodcheck.Project, error) {
	at := ContractLocus{Contract: key, Op: d.name}
	for _, f := range Unsatisfiable(p, ContractScope{Contract: key}) {
		if f.Code == CodeObsNoReader && reflect.DeepEqual(f.At(), Locus(at)) {
			return applyContractChange(p, AmendContract{Contract: key, Op: d.name, Change: AddReadOp{Over: d.over}})
		}
	}
	return p, nil
}

// addedOp is the op a contract change declares, as drawBeside draws it: an op a contract declares must be
// called by some use case's dynamic view (CONTRACT-OP-REACHED), so the change also draws its call where
// the finding's op is drawn. A read follows the write it observes; a mint or a write precedes the call
// that takes the id or reads the state. False for a change that declares no op.
func addedOp(c ContractChange) (drawSpec, bool) {
	switch c := c.(type) {
	case AddReadOp:
		return drawSpec{name: "Read" + exportName(c.Over), shape: readShape, over: c.Over, after: true}, true
	case AddWriterOp:
		return drawSpec{name: "Write" + exportName(c.Over), shape: writeShape, over: c.Over}, true
	case AddMintOp:
		return drawSpec{name: "Create" + exportName(c.Def), shape: writeShape, over: c.Def}, true
	case MarkNonBlocking, WidenResult, WidenParam, AddEntryRoute, MarkReadOnly:
	}
	return drawSpec{}, false
}

// changeContract applies r's change to sc (a copy). AddEntryRoute changes the UI design, not the contract.
func changeContract(sc *methodcheck.ServiceContract, r AmendContract) error {
	switch c := r.Change.(type) {
	case AddReadOp:
		return addOp(sc, declaredShape(*sc, "Read"+exportName(c.Over), readShape, c.Over))
	case MarkNonBlocking:
		return editOp(sc, r.Op, func(o *methodcheck.ContractOperation) error { o.Blocking = false; return nil })
	case AddMintOp:
		return addMintOp(sc, c.Def)
	case AddWriterOp:
		return addOp(sc, declaredShape(*sc, "Write"+exportName(c.Over), writeShape, c.Over))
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
	return addOp(sc, methodcheck.ContractOperation{Name: "Create" + exportName(def), Result: result, Error: declaresError(*sc)})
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
// outcomeStatusName and outcomeStatusMeaning are the accessible name and the stated meaning of the status
// element AddEntryRoute gives a design with none: the frontend binds it to the server's answer to the
// user's last operation, which is what a test observes past the gesture.
const (
	outcomeStatusName    = "Outcome of the last operation"
	outcomeStatusMeaning = "shows the outcome of the last operation the user made: the server's answer, once it has answered"
)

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
	i := slices.IndexFunc(d.Screens, func(s methodcheck.UIScreen) bool { return s.Route == "" })
	if i >= 0 {
		d.Screens[i].Route = route
	} else {
		d.Screens = append(d.Screens, methodcheck.UIScreen{ID: "entry", Route: route})
		i = len(d.Screens) - 1
	}
	if !slices.ContainsFunc(d.Screens, func(s methodcheck.UIScreen) bool { return len(s.Elements) > 0 }) {
		el := methodcheck.UIElement{ID: methodcheck.Slug(key) + "-status", Role: methodcheck.UIRoleStatus, Name: outcomeStatusName}
		d.Screens[i].Elements = []methodcheck.UIElement{el}
		d.Content = strings.TrimSpace(d.Content + "\n\n" + el.ID + " (" + string(el.Role) + " \"" + el.Name + "\"): " + outcomeStatusMeaning)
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

// applyViewChange is r applied to a copy of the committed System's dynamic view of r.UseCase (and, for a
// call drawn into a contracted component, of that component's contract).
func applyViewChange(p methodcheck.Project, r AmendView) (methodcheck.Project, error) {
	switch c := r.Change.(type) {
	case DrawRead:
		return drawState(p, r.UseCase, r.Node, c.Into, drawSpec{name: "Read" + exportName(c.Over), shape: readShape, over: c.Over, after: true})
	case DrawWriter:
		return drawState(p, r.UseCase, r.Node, c.Into, drawSpec{name: "Write" + exportName(c.Over), shape: writeShape, over: c.Over})
	case Relabel:
		return editSlot(p, systemKind, func(model map[string]any) error { return relabel(model, c.Call, c.Op) })
	case DrawActorAct:
		return applyDrawActorAct(p, r.UseCase, r.Node, c.Actor)
	}
	return p, fmt.Errorf("unknown view change %T", r.Change)
}

// drawState draws d into component into beside the node's first call into it (drawBeside). Into a
// Manager, its drawn chain goes through the leaf that holds the state (stateLeaf), so the chain decides
// the op's access; a Manager that reaches no leaf holding it draws the op alone.
func drawState(p methodcheck.Project, uc, node, into string, d drawSpec) (methodcheck.Project, error) {
	dp := newDesign(p)
	sys, committed, err := dp.System()
	if err != nil || !committed {
		return p, errors.Join(errors.New("no committed System to draw into"), err)
	}
	site, err := nodeSite(sys, uc, node, into)
	if err != nil {
		return p, err
	}
	if c, ok := findComponent(sys, into); ok && isKind(c, "manager") {
		d.chainTo = stateLeaf(dp, c.ID, d.over)
	}
	return drawBeside(p, site, d)
}

// applyUseCaseChange is r applied to a copy of the committed core use cases.
func applyUseCaseChange(p methodcheck.Project, r AmendUseCase) (methodcheck.Project, error) {
	var (
		actor string
		edit  func(map[string]any) error
	)
	switch c := r.Change.(type) {
	case LinkActor:
		actor = c.Actor
		edit = func(model map[string]any) error { return linkActor(model, r.UseCase, r.Node, c.Actor) }
	case DeclareActor:
		actor = c.Actor
		// a system actor is a lane by its role, never linked (CC-ACTOR-LANE, UC-ACTOR-UNSERVED): the event's
		// calls drawn from it make it the chain's actor
		edit = func(model map[string]any) error { return declareActor(model, r.UseCase, c.Actor, c.Role) }
	}
	if edit == nil {
		return p, fmt.Errorf("unknown use-case change %T", r.Change)
	}
	q, err := editSlot(p, coreUseCasesKind, edit)
	if err != nil {
		return p, err
	}
	q, _, err = actorDrawsAct(q, r.UseCase, r.Node, actor)
	return q, err
}

// declareActor adds actor (role, kind "system") to use case uc's actors; one already declared is no change.
func declareActor(model map[string]any, uc, actor, role string) error {
	if actor == "" {
		return fmt.Errorf("use case %s: no actor to declare", uc)
	}
	for _, d := range objects(model["decisions"]) {
		u, _ := d["useCase"].(map[string]any)
		if u == nil || u["id"] != uc {
			continue
		}
		actors, _ := u["actors"].([]any)
		if slices.ContainsFunc(objects(actors), func(a map[string]any) bool { return a["id"] == actor }) {
			return nil
		}
		u["actors"] = append(actors, map[string]any{"id": actor, "role": role, "kind": "system"})
		return nil
	}
	return fmt.Errorf("no use case %s", uc)
}

// applyDrawActorAct draws the node's act from the actor (actorDrawsAct); a node whose act it cannot draw
// (its calls already touch the actor, or no stray caller or Client call is drawn there) is an error.
func applyDrawActorAct(p methodcheck.Project, uc, node, actor string) (methodcheck.Project, error) {
	q, changed, err := actorDrawsAct(p, uc, node, actor)
	if err == nil && !changed {
		err = fmt.Errorf("node %s of %s draws no act %s could perform", node, uc, actor)
	}
	return q, err
}

// actorDrawsAct makes the node's act the actor's in the views: a node laned to an actor whose step touches
// that actor in no call claims a performer the realization never shows (CC-ACTOR-LANE), and a chain no
// actor opens runs as nobody. When the node's calls touch the actor nowhere, each call drawn from a caller
// that is neither a System component nor an actor (a caller nobody is: the act's performer, left unnamed)
// is redrawn from the actor; with no such call, the actor's call is drawn into the Client whose call the
// node draws first, right before it, labelled as that call (the act the Client carries out).
func actorDrawsAct(p methodcheck.Project, uc, node, actor string) (methodcheck.Project, bool, error) {
	d := newDesign(p)
	sys, committed, err := d.System()
	if err != nil || !committed || actor == "" {
		return p, false, err
	}
	calls := viewCallsAt(sys, uc, node)
	if slices.ContainsFunc(calls, func(c methodcheck.TraceCall) bool { return c.From == actor || c.To == actor }) {
		return p, false, nil
	}
	stray := strayCaller(d, sys)
	if slices.ContainsFunc(calls, func(c methodcheck.TraceCall) bool { return stray(c.From) }) {
		q, err := redrawStrays(p, uc, node, actor, stray)
		return q, err == nil, err
	}
	return drawActIntoClient(p, d, sys, calls, uc, node, actor)
}

// redrawStrays redraws from actor each call at the node drawn from a stray caller.
func redrawStrays(p methodcheck.Project, uc, node, actor string, stray func(string) bool) (methodcheck.Project, error) {
	return editSlot(p, systemKind, func(model map[string]any) error {
		for _, c := range nodeCalls(model, uc, node) {
			if stray(stringOf(c["from"])) {
				c["from"] = actor
			}
		}
		return nil
	})
}

// drawActIntoClient draws actor's act into the Client whose call the node (its calls) draws first, right
// before that call; no change when the node draws no call from a Client. A system actor enters through a
// machine Client only (UC-SYSTEM-ACTOR), so for one only a machine Client's call counts.
func drawActIntoClient(p methodcheck.Project, d design, sys methodcheck.System, calls []methodcheck.TraceCall, uc, node, actor string) (methodcheck.Project, bool, error) {
	system := slices.ContainsFunc(useCaseActors(d)[uc], func(a methodcheck.Actor) bool { return a.ID == actor && a.Kind == "system" })
	i := slices.IndexFunc(calls, func(c methodcheck.TraceCall) bool {
		from, ok := findComponent(sys, c.From)
		return ok && isKind(from, "client") && (!system || !isBrowserSurface(from))
	})
	if i < 0 {
		return p, false, nil
	}
	client, _ := findComponent(sys, calls[i].From)
	site := callSite{uc: uc, node: node, index: i, call: calls[i]}
	label := actLabel(d, client, calls[i].Label)
	q, err := editSlot(p, systemKind, func(model map[string]any) error {
		return insertCalls(model, site, true, drawnCallSpec{from: actor, to: client.ID, label: label})
	})
	return q, err == nil, err
}

// actLabel labels an actor's act drawn into client, whose call carried out labelled carried: a machine
// client's label names the fronted Manager's op, so it is carried's; a browser surface's contract is
// derived from the labels of the acts into it (CONTRACT-CLIENT-OPS), so the act names every op its contract
// family declares, as alternatives, with carried after the "—".
func actLabel(d design, client methodcheck.Component, carried string) string {
	if !isBrowserSurface(client) {
		return carried
	}
	var ops []string
	for _, sc := range contractsOf(d, client.ID) {
		for _, o := range sc.Interface.Operations {
			if !slices.Contains(ops, o.Name) {
				ops = append(ops, o.Name)
			}
		}
	}
	if len(ops) == 0 {
		return carried
	}
	return strings.Join(ops, " | ") + " — " + carried
}

// nodeCalls is the calls of use case uc's views drawn at node (nodeSteps), in order.
func nodeCalls(model map[string]any, uc, node string) []map[string]any {
	var out []map[string]any
	for _, st := range nodeSteps(model, uc, node) {
		out = append(out, objects(st["calls"])...)
	}
	return out
}

// strayCaller: a name is neither a component of sys nor an actor of any use case of the design.
func strayCaller(d design, sys methodcheck.System) func(string) bool {
	actors := map[string]bool{}
	for _, as := range useCaseActors(d) {
		for _, a := range as {
			actors[a.ID] = true
		}
	}
	return func(name string) bool {
		_, isComponent := findComponent(sys, name)
		return !isComponent && !actors[name]
	}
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
	calls := nodeCalls(model, strings.Join(parts[:len(parts)-2], "/"), parts[len(parts)-2])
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

package testplan

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// ---- what a call mints, and what of its result a plan can state ----
//
// A create op that hands out an id (todosAccess.RecordTodo → TodoId, RUN-047) answers with a value no
// design can spell before the call. No literal states it: an input that takes it refs the call that
// minted it, a Returns leaves it out, and a call that mints its result whole is expected as Succeeds,
// killed by its effect probe (k3, or k3′ for a probe keyed by the id itself). The form (Hole.Minted, the
// holes' Accepts), Check (VALUE/minted), the witness, DISC and the design gate (canonicalResult,
// probeKills) all read it through mintedParts, mintedInput and withoutParts.
//
// The ids are the obligation engine's: an id-shaped Def (isIDSchema) that an operation mints (mintedBy,
// mintedIDs). A string id is unknowable before the call. A number id may be a value the design states by
// rule (a new project's version is 1), so it is never refused; a call that mints one may also be expected
// as Succeeds.

// mintedParts is every part of op's result that is a string id its contract mints (mintedIDs, stringID):
// each path at which the result carries one (mintPaths), the empty path being the whole result. A read
// that echoes a stored id carries a minted part too: no design can spell it either. A minted object Def
// (the Todo a create answers with) is walked into, its members judged by their own Defs. Paths are in
// rendered order, without repeats.
func mintedParts(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) [][]PathSeg {
	var out [][]PathSeg
	for _, d := range mintedIDs(sc) {
		if stringID(sc, d) {
			out = append(out, mintPaths(sc, op.Result, d)...)
		}
	}
	slices.SortFunc(out, func(a, b []PathSeg) int { return cmp.Compare(renderPath(a), renderPath(b)) })
	return slices.CompactFunc(out, func(a, b []PathSeg) bool { return renderPath(a) == renderPath(b) })
}

// stringID: Def d of sc is an id (isIDSchema) whose value is a string the design does not pin (no const).
func stringID(sc methodcheck.ServiceContract, d Def) bool {
	raw := sc.Defs[string(d)]
	var n struct {
		Const json.RawMessage `json:"const"`
	}
	return isIDSchema(raw) && idType(raw) == "string" && json.Unmarshal(raw, &n) == nil && n.Const == nil
}

// idType is an id-shaped Def's type ("string" or "integer"; isIDSchema).
func idType(schema json.RawMessage) string {
	var n struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(schema, &n) != nil {
		return ""
	}
	return n.Type
}

// mintsNumberID: op mints a number id (an integer isIDSchema Def of mintedBy): its plan may state it by
// rule (Returns) or not at all (Succeeds).
func mintsNumberID(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) bool {
	return slices.ContainsFunc(mintedBy(sc, op), func(d Def) bool {
		return isIDSchema(sc.Defs[string(d)]) && idType(sc.Defs[string(d)]) == "integer"
	})
}

// mintedInput is the Def a parameter of sc takes when it is a string id a write mints, in sc's own
// contract (mintedIDs) or in the subject's layer (ids, the Preconditions' idParam set): its value is an
// earlier call's result, so it is a ref, never a literal.
func mintedInput(ids map[Def]bool, sc methodcheck.ServiceContract, prm methodcheck.ContractParam) (Def, bool) {
	name, ok := methodcheck.SchemaRefTail(prm.Schema)
	if !ok || !stringID(sc, Def(name)) {
		return "", false
	}
	return Def(name), ids[Def(name)] || slices.Contains(mintedIDs(sc), Def(name))
}

// mintsWholeResult: op's result has minted parts and, those left out, admits nothing to state
// (returnsStatable): it is wholly an id (or ids and nothing else).
func mintsWholeResult(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) bool {
	return hasResult(op) && len(mintedParts(sc, op)) > 0 && !returnsStatable(sc, op)
}

// statableResult is op's result schema (decoded, inlined) with its minted parts left out (withoutParts):
// what a Returns may state. ok is false when the op has no result or nothing of it remains.
func statableResult(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) (any, bool, error) {
	if !hasResult(op) {
		return nil, false, nil
	}
	schema, err := inlineDecoded(sc.Defs, op.Result)
	if err != nil {
		return nil, false, err
	}
	out, ok := withoutParts(schema, mintedParts(sc, op))
	return out, ok, nil
}

// withoutParts is an inlined schema with the parts at paths left out: a member is dropped from its
// object's properties and required, and an index stands for every item. A part none of whose content
// remains (the empty path, an array whose items are all left out) leaves nothing, and its parent drops it
// in turn; ok is false when nothing of the schema remains.
func withoutParts(schema any, paths [][]PathSeg) (any, bool) {
	if len(paths) == 0 {
		return schema, true
	}
	members, items, whole := splitParts(paths)
	if whole {
		return nil, false
	}
	m, ok := schema.(map[string]any)
	if !ok {
		return schema, true
	}
	out := maps.Clone(m)
	if len(items) > 0 {
		sub, keep := withoutParts(m["items"], items)
		if !keep {
			return nil, false
		}
		out["items"] = sub
	}
	if len(members) > 0 {
		withoutMembers(out, members)
	}
	return out, true
}

// splitParts groups paths by their first segment: the rest of each path under a member, by name, and
// under an index; whole is true when a path is empty (the part is the schema itself).
func splitParts(paths [][]PathSeg) (members map[string][][]PathSeg, items [][]PathSeg, whole bool) {
	members = map[string][][]PathSeg{}
	for _, p := range paths {
		if len(p) == 0 {
			return nil, nil, true
		}
		switch s := p[0].(type) {
		case Member:
			members[s.Name] = append(members[s.Name], p[1:])
		case Index:
			items = append(items, p[1:])
		}
	}
	return members, items, false
}

// withoutMembers leaves the parts under each member out of object schema out (withoutParts): a member
// nothing of which remains is dropped from properties and required.
func withoutMembers(out map[string]any, members map[string][][]PathSeg) {
	props, _ := out["properties"].(map[string]any)
	kept := maps.Clone(props)
	for _, name := range slices.Sorted(maps.Keys(members)) {
		if sub, keep := withoutParts(props[name], members[name]); keep {
			kept[name] = sub
			continue
		}
		delete(kept, name)
		if req, ok := out["required"].([]any); ok {
			out["required"] = slices.DeleteFunc(slices.Clone(req), func(x any) bool { return x == name })
		}
	}
	out["properties"] = kept
}

// probeFixed is, for a probe op called after a step, its parameters that take the id the step's own
// Precondition mints (pres, the step's Preconditions): a parameter that is a $ref to the Def exactly one
// of them mints takes that mint's result, by the step parameter it fixes. The probe then reads with the
// same id the step used, and the parameter has no hole.
func probeFixed(pres []Precondition, op methodcheck.ContractOperation) map[string]string {
	out := map[string]string{}
	for _, prm := range op.Params {
		if name, ok := methodcheck.SchemaRefTail(prm.Schema); ok {
			if by, one := onePreOf(pres, name); one {
				out[prm.Name] = by
			}
		}
	}
	return out
}

// onePreOf is the step parameter of the one step Precondition of pres that mints Def def; one is false
// when none or several do.
func onePreOf(pres []Precondition, def string) (string, bool) {
	var by []string
	for _, pr := range pres {
		if pr.Nested == nil && pr.Def == def {
			by = append(by, pr.Param)
		}
	}
	if len(by) != 1 {
		return "", false
	}
	return by[0], true
}

// mintedValue is Hole.Minted of an input hole whose parameter is an id a write of the surface mints: its
// whole value is minted, so it is a ref, never a literal.
const mintedValue = "value"

// mintedText renders a minted part for Hole.Minted: "result" and the path, as a RefTargetID renders it.
func mintedText(path []PathSeg) string { return "result" + renderPath(path) }

// mintedTexts renders every minted part of op's result (mintedParts).
func mintedTexts(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) []string {
	var out []string
	for _, p := range mintedParts(sc, op) {
		out = append(out, mintedText(p))
	}
	return out
}

// mintedPath is a Minted part read back (the RefTargetID grammar's path); ok is false for one that does
// not parse.
func mintedPath(text string) ([]PathSeg, bool) {
	_, path, err := ParseRefTargetID(RefTargetID("s1." + text))
	return path, err == nil
}

// mintedPathsOf is a hole's Minted parts read back (mintedPath); a part that does not parse is no part.
func mintedPathsOf(h Hole) [][]PathSeg {
	var out [][]PathSeg
	for _, m := range h.Minted {
		if path, ok := mintedPath(m); ok {
			out = append(out, path)
		}
	}
	return out
}

// statesPart: the JSON value (a Returns subset of a result) carries something at path: a member it has,
// some element of an array for an index.
func statesPart(v any, path []PathSeg) bool {
	if len(path) == 0 {
		return true
	}
	switch s := path[0].(type) {
	case Member:
		m, ok := v.(map[string]any)
		if !ok {
			return false
		}
		x, has := m[s.Name]
		return has && statesPart(x, path[1:])
	case Index:
		a, ok := v.([]any)
		return ok && slices.ContainsFunc(a, func(x any) bool { return statesPart(x, path[1:]) })
	}
	return false
}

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
// design can spell before the call. A Returns cannot state it, so the plan states the rest of the result,
// and a call that mints its result whole is expected as Succeeds: the effect probe its write owes proves
// the write (k3), and a later call refs the id. The form (Hole.Minted, the expect's Accepts), Check
// (VALUE/minted), the witness and the design gate (canonicalResult) all read it through mintedParts and
// withoutParts.

// mintedParts is every part of op's result the call mints and no design can spell: each path (mintPaths)
// at which the result carries an identity Def the op hands out (mintedBy). An identity is a Def whose
// value is a bare string with no enum and no const (an id, a ref, a token). A minted object Def (the Todo
// a create answers with) is not one: its members are judged by their own Defs. Nor is an enum or a const,
// whose values the design spells, or a number, which a design states by rule (a new project's version is
// 1). The empty path is the whole result. Paths are in rendered order, without repeats.
func mintedParts(sc methodcheck.ServiceContract, op methodcheck.ContractOperation) [][]PathSeg {
	var out [][]PathSeg
	for _, d := range mintedBy(sc, op) {
		if identityDef(sc.Defs, d) {
			out = append(out, mintPaths(sc, op.Result, d)...)
		}
	}
	slices.SortFunc(out, func(a, b []PathSeg) int { return cmp.Compare(renderPath(a), renderPath(b)) })
	return slices.CompactFunc(out, func(a, b []PathSeg) bool { return renderPath(a) == renderPath(b) })
}

// identityDef: the Def's value, its $defs inlined, is a bare (possibly nullable) string: no enum, no
// const, no members, no items and no branches.
func identityDef(defs map[string]json.RawMessage, d Def) bool {
	ref, err := json.Marshal(map[string]string{"$ref": "#/$defs/" + string(d)})
	if err != nil {
		return false
	}
	v, err := inlineDecoded(defs, ref)
	if err != nil {
		return false
	}
	m, ok := v.(map[string]any)
	if !ok || len(branches(m)) > 0 {
		return false
	}
	for _, k := range []string{"enum", "const", "properties", "items", "additionalProperties", "patternProperties"} {
		if _, has := m[k]; has {
			return false
		}
	}
	str := false
	for _, ty := range schemaTypes(m) {
		switch ty {
		case "string":
			str = true
		case "null":
		default:
			return false
		}
	}
	return str
}

// mintsWholeResult: op mints parts of its result and, those left out, the result admits nothing to state
// (returnsStatable): its result is wholly an id it hands out (or ids and nothing else).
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

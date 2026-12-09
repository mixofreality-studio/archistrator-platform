package testplan

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// codeSpellings is every text a Fails{code} is matched by: the code, and its wire code when it names a
// known error kind (errorcode, the one table the generated REST handler and errorHasCode read).
func codeSpellings(code string) []string {
	out := []string{code}
	if wire, ok := errorcode.Wire(code); ok {
		out = append(out, wire)
	}
	return out
}

// normalizeCode folds a spelling of a code to the letters and digits it is written with, lowercased:
// "NotFound", "not found" and "not_found" are one code.
func normalizeCode(code string) string {
	var b strings.Builder
	for _, r := range code {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// codesConflict: no one error satisfies Fails{a} and Fails{b} under the generated errorHasCode (the error
// text contains the code, or a known kind's wire code; the MCP dialect only the code). One error of one
// code satisfies both when a spelling of one contains a spelling of the other ("invalid" and
// "invalid title"), so only codes with no such containment conflict. Spellings are compared normalized
// (normalizeCode), so "NotFound" and "not found" are one code.
func codesConflict(a, b string) bool {
	for _, x := range codeSpellings(a) {
		for _, y := range codeSpellings(b) {
			nx, ny := normalizeCode(x), normalizeCode(y)
			if strings.Contains(nx, ny) || strings.Contains(ny, nx) {
				return false
			}
		}
	}
	return true
}

// failCode is the witness's error code at variant v: "w<v>-fail". Two variants' codes never contain one
// another (the only "w" leads, and the digits end at the "-"), so they conflict (codesConflict).
func failCode(v int) string { return "w" + strconv.Itoa(v) + "-fail" }

// probeOutcomeVaries: a probe's outcome at variants a and b can conflict (outcomeConflicts): its op is not
// declared yet (a read to come can be designed to), or its declared outcome conflicts. DISC-E
// (probesCanDiffer) and the witness (effect) choose by it.
func probeOutcomeVaries(p design, pv ProbeVia, a, b int) bool {
	sc, op, declared := declaredContractOp(p, pv.Component, pv.Op)
	return !declared || outcomeConflicts(sc, op, a, b)
}

// outcomeConflicts: op's outcomes at the witness's variants a and b can conflict under the plan's own
// rules: it fails with each variant's code (failCode, codesConflict), or its result's canonical values at
// a and b conflict (resultConflicts).
func outcomeConflicts(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, a, b int) bool {
	return (op.Error && codesConflict(failCode(a), failCode(b))) || resultConflicts(sc, op, a, b)
}

// resultConflicts: op's result's canonical values at variants a and b conflict (variantsConflict).
func resultConflicts(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, a, b int) bool {
	if !hasResult(op) {
		return false
	}
	v, err := inlineDecoded(sc.Defs, op.Result)
	return err == nil && variantsConflict(v, a, b)
}

// conflictSeed is the seed variantsConflict generates both variants with, for DISC-E and the witness alike.
// A seed only prefixes a generated string, which every variant suffixes with its own number, so whether two
// variants conflict never depends on it; one seed keeps the two callers on one judgement anyway.
const conflictSeed = "w"

// variantsConflict is the one Separate-∃ value predicate (SPEC §5.11): the witness generator's canonical
// values of schema (decoded, inlined) at variants a and b conflict under the plan's own rule
// (valuesConflict), so a Separate pair whose sides take those variants can assert differently. DISC-E
// (canDiffer, probeOutcomeVaries) and the witness's choices judge through it. Values that only differ
// (a superset, members of disjoint branches, an enum member that wraps back to another variant's) do not
// separate. A value the generator cannot spell (a platform gap the witness reports) is judged by the
// schema alone (admitsTwo).
func variantsConflict(schema any, a, b int) bool {
	if a == b || !admitsTwo(schema) {
		return false
	}
	x, errA := witnessValue(schema, conflictSeed, a)
	y, errB := witnessValue(schema, conflictSeed, b)
	var noValue ErrNoCanonicalValue
	if errors.As(errA, &noValue) || errors.As(errB, &noValue) {
		return true
	}
	if errA != nil || errB != nil {
		return false
	}
	rx, errX := json.Marshal(x)
	ry, errY := json.Marshal(y)
	return errX == nil && errY == nil && valuesConflict(rx, ry)
}

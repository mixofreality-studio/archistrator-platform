package testplan

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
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

// declaredCodes is the codes a call into component (whose contract is sc) declares it fails with, as the
// form offers them (Hole.Codes), the witness writes them and DISC judges them: the codes of its error
// model (methodcheck.ErrorCodes) when it declares one; for a machine Client that declares none, those
// of the Managers it fronts (its REST message and MCP text carry their codes); else its layer's error
// kinds (methodcheck.LayerErrorKinds). Never a kind beside a model's codes: a modelled code reaches the
// caller as its mapped kind, so one error satisfies both and they separate nothing. Every one is a code
// Check admits on a Fails into it (failsCodes).
func declaredCodes(d design, component string, sc methodcheck.ServiceContract) []string {
	if codes := methodcheck.ErrorCodes(sc); len(codes) > 0 {
		return codes
	}
	if codes := frontedCodes(d, component); len(codes) > 0 {
		return codes
	}
	kinds, _ := methodcheck.LayerErrorKinds(methodcheck.ContractLayer(sc))
	return kinds
}

// frontedCodes is the error-model codes of every Manager a machine Client component fronts
// (scenario.ManagerOpsThrough), sorted and without repeats; nil for any other component.
func frontedCodes(d design, component string) []string {
	c, ok := systemComponent(d, component)
	if !ok || !isMachineSurface(c) {
		return nil
	}
	in, err := d.scenarioInput()
	if err != nil {
		return nil
	}
	var codes []string
	for key := range scenario.ManagerOpsThrough(in, c.ID) {
		codes = append(codes, methodcheck.ErrorCodes(d.ServiceContracts[key])...)
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// failCode is the witness's error code at variant v of a call into a callee that fails with codes: the
// v-th declared code, wrapping. Two variants separate by their codes only where those codes conflict
// (failCodesConflict); a callee with one code separates no pair by its error. "" when it declares none.
func failCode(codes []string, v int) string {
	if len(codes) == 0 {
		return ""
	}
	return codes[v%len(codes)]
}

// failCodesConflict: the witness's codes at variants a and b of a callee failing with codes conflict
// (codesConflict): separation by Fails is judged only between declared codes.
func failCodesConflict(codes []string, a, b int) bool {
	ca, cb := failCode(codes, a), failCode(codes, b)
	return ca != "" && cb != "" && codesConflict(ca, cb)
}

// probeOutcomeVaries: a probe's outcome at variants a and b can conflict (outcomeConflicts): its op is not
// declared yet (a read to come can be designed to), or its declared outcome conflicts. DISC-E
// (probesCanDiffer) and the witness (effect) choose by it.
func probeOutcomeVaries(p design, pv ProbeVia, a, b int) bool {
	sc, op, declared := declaredContractOp(p, pv.Component, pv.Op)
	return !declared || outcomeConflicts(declaredCodes(p, pv.Component, sc), sc, op, a, b)
}

// outcomeConflicts: op's outcomes at the witness's variants a and b can conflict under the plan's own
// rules: it fails with each variant's declared code (codes, declaredCodes) and those conflict
// (failCodesConflict), or its result's canonical values at a and b conflict (resultConflicts).
func outcomeConflicts(codes []string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation, a, b int) bool {
	return (op.Error && failCodesConflict(codes, a, b)) || resultConflicts(sc, op, a, b)
}

// resultConflicts: the canonical values at variants a and b of what a Returns may state of op's result
// (statableResult: its minted parts left out) conflict (variantsConflict).
func resultConflicts(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, a, b int) bool {
	v, ok, err := statableResult(sc, op)
	return err == nil && ok && variantsConflict(v, a, b)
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

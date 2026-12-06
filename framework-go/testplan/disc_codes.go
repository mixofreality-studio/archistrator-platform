package testplan

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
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

// probeOutcomeVaries: a probe's outcome can differ between two scenarios: its op is not declared yet (a
// read to come can be designed to), or it has an error, or its result admits two values. DISC-E
// (probesCanDiffer) and the witness (effect) choose by it.
func probeOutcomeVaries(p design, pv ProbeVia) bool {
	sc, op, declared := declaredContractOp(p, pv.Component, pv.Op)
	return !declared || op.Error || resultVaries(sc, op)
}

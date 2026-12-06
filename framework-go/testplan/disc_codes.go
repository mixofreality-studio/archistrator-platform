package testplan

import (
	"strconv"
	"strings"
)

// errorCodeAliases is the wire code a generated REST handler answers each Manager error kind with. A
// Fails{code} matches an error whose text contains the code or, for a known kind, its wire code. It
// mirrors testgen's restWireCodes (app-generator testgen/emit_rest.go, itself httpgen's codeForKind):
// framework-go cannot import the generator, so a change there must change this table too.
var errorCodeAliases = map[string]string{
	"ContractMisuse":     "contract_misuse",
	"NotFound":           "not_found",
	"Unauthorized":       "forbidden",
	"FailedPrecondition": "failed_precondition",
	"Infrastructure":     "infrastructure",
}

// codeSpellings is every text a Fails{code} is matched by: the code, and its wire code when it names a
// known error kind.
func codeSpellings(code string) []string {
	out := []string{code}
	if wire, ok := errorCodeAliases[code]; ok {
		out = append(out, wire)
	}
	return out
}

// codesConflict: no one error satisfies Fails{a} and Fails{b} under the generated errorHasCode (the error
// text contains the code, or a known kind's wire code; the MCP dialect only the code). One error of one
// code satisfies both when a spelling of one contains a spelling of the other ("invalid" and
// "invalid title"), so only codes with no such containment conflict.
func codesConflict(a, b string) bool {
	for _, x := range codeSpellings(a) {
		for _, y := range codeSpellings(b) {
			if strings.Contains(x, y) || strings.Contains(y, x) {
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

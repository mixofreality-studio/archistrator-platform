package methodcheck

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
)

// ruleContractErrorKind holds a contract's error model to the platform's error kinds: every code of an
// error $def that is not itself a platform kind (errorcode) maps, in the contract's errorKinds, to one.
// The wire carries only the platform's kinds, so a code with no mapping reaches a caller as an
// infrastructure failure: the generated fault seam could not arrange it as the component answers it,
// and no client can tell it from an outage.
const ruleContractErrorKind RuleID = "CONTRACT-ERROR-KIND"

// errorKindFindings is CONTRACT-ERROR-KIND (Error), contracts in key order.
func errorKindFindings(p Project) []Finding {
	var out []Finding
	for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		out = append(out, contractErrorKindFindings(key, p.ServiceContracts[key])...)
	}
	return out
}

func contractErrorKindFindings(key string, sc ServiceContract) []Finding {
	at := loc(0, "serviceContracts."+key)
	codes := ErrorCodes(sc)
	var out []Finding
	for _, code := range codes {
		if isPlatformKind(code) {
			continue
		}
		kind, ok := sc.ErrorKinds[code]
		switch {
		case !ok:
			out = append(out, errorFinding(ruleContractErrorKind, at,
				"%s's error code %s is no platform error kind (%s): map it in errorKinds to the kind it reaches a caller as", key, code, platformKinds()))
		case !isPlatformKind(kind):
			out = append(out, errorFinding(ruleContractErrorKind, at,
				"%s's errorKinds maps %s to %q, which is no platform error kind (%s)", key, code, kind, platformKinds()))
		}
	}
	for _, code := range slices.Sorted(maps.Keys(sc.ErrorKinds)) {
		if !slices.Contains(codes, code) {
			out = append(out, errorFinding(ruleContractErrorKind, at,
				"%s's errorKinds maps %s, which no error $def of the contract declares (its codes: %s)", key, code, strings.Join(codes, ", ")))
		}
	}
	return out
}

// ErrorCodes is every code a contract's error model declares, sorted and without repeats: the kind
// enum of each error $def (a $def named <X>Error whose `kind` property is a string enum).
func ErrorCodes(sc ServiceContract) []string {
	var out []string
	for name, raw := range sc.Defs {
		if !strings.HasSuffix(name, "Error") {
			continue
		}
		var def struct {
			Properties struct {
				Kind struct {
					Enum []string `json:"enum"`
				} `json:"kind"`
			} `json:"properties"`
		}
		if json.Unmarshal(raw, &def) != nil {
			continue
		}
		for _, v := range def.Properties.Kind.Enum {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	slices.Sort(out)
	return out
}

// PlatformKind is the platform error kind code reaches the wire as in contract sc: code itself when it
// is a platform kind, else the contract's errorKinds mapping of it; false when neither.
func PlatformKind(sc ServiceContract, code string) (string, bool) {
	if isPlatformKind(code) {
		return code, true
	}
	k, ok := sc.ErrorKinds[code]
	return k, ok && isPlatformKind(k)
}

func isPlatformKind(name string) bool {
	_, ok := errorcode.Wire(name)
	return ok
}

func platformKinds() string {
	var names []string
	for _, k := range errorcode.Kinds() {
		names = append(names, k.Name)
	}
	return strings.Join(names, ", ")
}

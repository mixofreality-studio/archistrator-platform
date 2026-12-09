package methodcheck

import (
	"maps"
	"slices"
	"strings"
	"unicode"
)

// ruleContractBlockingDeclared: a read-only operation named for a long poll declares blocking. The gates
// read a contracted operation's blocking flag and never its name (the name list classifies drawn,
// uncontracted operations only), so a long poll whose contract leaves blocking out is taken for a read
// that answers at once: the test plan is offered it as a probe, and the probe hangs.
const ruleContractBlockingDeclared RuleID = "CONTRACT-BLOCKING-DECLARED"

// pollingVerbs are the long-poll verbs: an operation named with one of them as its leading word waits for
// something to happen.
var pollingVerbs = []string{"Subscribe", "Await", "Wait"}

// PollingOperation reports an operation name whose leading word is a long-poll verb: the verb itself, or
// the verb followed by a capitalised word (SubscribeInvoice, WaitForInvoice). It classifies a drawn,
// uncontracted operation; a contracted one blocks only if its contract says so, and must say either way
// when its name is one of these (CONTRACT-BLOCKING-DECLARED).
func PollingOperation(name string) bool {
	for _, v := range pollingVerbs {
		rest, ok := strings.CutPrefix(name, v)
		if !ok {
			continue
		}
		if rest == "" || unicode.IsUpper([]rune(rest)[0]) {
			return true
		}
	}
	return false
}

// contractBlockingFindings is CONTRACT-BLOCKING-DECLARED (Error), contracts in key order, operations in
// declaration order.
func contractBlockingFindings(p Project) []Finding {
	var out []Finding
	for _, key := range slices.Sorted(maps.Keys(p.ServiceContracts)) {
		for _, op := range p.ServiceContracts[key].Interface.Operations {
			// Declared: the document carried the key, or the op was set blocking in Go (a remedy).
			if !op.ReadOnly || op.BlockingDeclared || op.Blocking || !PollingOperation(op.Name) {
				continue
			}
			out = append(out, errorFinding(ruleContractBlockingDeclared, loc(0, "serviceContracts."+key),
				`%s.%s is read-only and named for a long poll, but its contract does not say whether it blocks: declare "blocking": true if it waits for something to happen, or "blocking": false if it answers at once`,
				key, op.Name))
		}
	}
	return out
}

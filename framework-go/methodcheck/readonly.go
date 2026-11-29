package methodcheck

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// readVerbs are the Method operation-name prefixes that mark a side-effect-free read in any layer
// (Describe returns a description of something, a schedule's say, and changes nothing).
var readVerbs = []string{"Get", "Read", "List", "Query", "Observe", "Retrieve", "Fetch", "Describe"}

// layerReadVerbs are the prefixes that mark a read in ONE layer only: a ResourceAccess recalls, a
// Utility's subscription only listens and publishes nothing, a Manager's Open shows a list or a
// view of it. The same prefix elsewhere is not a read (a ResourceAccess's OpenActivity and
// OpenBranch write), so none of these is a verb for every layer.
var layerReadVerbs = map[string][]string{
	"resourceaccess": {"Recall"},
	"utility":        {"Subscribe"},
	"manager":        {"Open"},
	// A surface's Open shows a list or a view of it: what an acceptance probe reads to see what the
	// member's browser shows (FPC plan 4).
	"client": {"Open"},
}

// OperationReadOnly classifies a contract operation by its name and layer: every Engine operation
// (Engines are pure computation), and any other operation whose name begins with a read verb. It is
// the classifier of the leaves (Engine, ResourceAccess, Utility operations) and of the internal tool
// catalog's readOnlyHint. It is NOT how a Manager's or a surface's operation is classified: those
// are read-only only by their designed call chain (ManagerOpsReadOnly, browserReadOnly), never by
// their name.
func OperationReadOnly(layer, operation string) bool {
	if strings.EqualFold(layer, "engine") {
		return true
	}
	verbs := append(slices.Clone(readVerbs), layerReadVerbs[strings.ToLower(layer)]...)
	return slices.ContainsFunc(verbs, func(v string) bool { return strings.HasPrefix(operation, v) })
}

// labelOpNames is the exported operation names a call label's op clause leads with, one per "|"
// alternative. A view may draw an op in lower case ("recallList(owner)"); such an alternative is
// re-read with its first rune upper-cased, which is the exported name the contract carries.
func labelOpNames(label string) []string {
	ops, invalid := scenario.LeadingOpNames(label)
	for _, alt := range invalid {
		r, size := utf8.DecodeRuneInString(alt)
		if size == 0 || !unicode.IsLower(r) {
			continue
		}
		recased, bad := scenario.LeadingOpNames(string(unicode.ToUpper(r)) + alt[size:])
		if len(recased) == 1 && len(bad) == 0 {
			ops = append(ops, recased[0])
		}
	}
	return ops
}

// lowerFirst lower-cases the first rune, the spelling a dynamic view draws an op in.
func lowerFirst(name string) string {
	r, size := utf8.DecodeRuneInString(name)
	if size == 0 {
		return name
	}
	return string(unicode.ToLower(r)) + name[size:]
}

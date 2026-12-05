package scenario

import (
	"strings"
	"testing"
	"unicode"
)

// normalizeRunes is Normalize rune by rune, as it was before its ASCII fast path.
func normalizeRunes(id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(id) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// TestNormalize_ASCIIFastPathIsTheRuneFold: the byte fast path folds every ASCII id exactly as the rune
// fold does, and a non-ASCII id still folds rune by rune.
func TestNormalize_ASCIIFastPathIsTheRuneFold(t *testing.T) {
	var all strings.Builder
	for c := range 0x80 {
		all.WriteByte(byte(c))
	}
	for _, id := range []string{"", "listmanager", "listManager", "list-manager", "LIST_Manager 2", "a.b/c·d", all.String(),
		"Ünïcode-Manager", "ДокументAccess", "ﬁle", "İstanbul"} {
		if got, want := Normalize(id), normalizeRunes(id); got != want {
			t.Errorf("Normalize(%q) = %q; want %q", id, got, want)
		}
	}
}

// TestContractIndex_IsTheFold: family and contractKey read through the index exactly as the fold over
// every key did: the lowest key folding to the component first, then its facets in key order, never a
// facet whose own key folds to the component. An Input no entry point indexed reads the same.
func TestContractIndex_IsTheFold(t *testing.T) {
	in := Input{Contracts: map[string]Contract{
		"list-manager":     {},
		"listManager":      {},
		"listManagerAudit": {FacetOf: "ListManager"},
		"listManagerAdmin": {FacetOf: "list-manager"},
		"ListManager":      {FacetOf: "list-manager"}, // folds to the component itself: not its facet
		"other":            {FacetOf: "elsewhere"},
	}}
	for _, src := range []Input{in, indexed(in)} {
		if k, ok := contractKey(src, "LIST_MANAGER"); !ok || k != "ListManager" {
			t.Errorf("contractKey = %q, %v; want ListManager (the lowest key)", k, ok)
		}
		var got []string
		for _, kc := range family(src, "list-manager") {
			got = append(got, kc.key)
		}
		if want := "ListManager,listManagerAdmin,listManagerAudit"; strings.Join(got, ",") != want {
			t.Errorf("family = %v; want %s", got, want)
		}
		if fam := family(src, "nothing"); len(fam) != 0 {
			t.Errorf("family(nothing) = %v; want none", fam)
		}
	}
}

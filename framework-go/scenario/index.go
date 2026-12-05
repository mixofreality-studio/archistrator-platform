package scenario

import "sort"

// contractIndex is an Input's Contracts under Normalize, so resolving a component is a lookup, not a
// fold of every contract key (family, contractKey), and the label resolver of each callee is built
// once (resolverFor). It is valid while the Input it indexes is unchanged: an entry point builds it on
// its own copy of the Input (indexed), and it never escapes the call.
type contractIndex struct {
	// key is, by Normalize of a key, the lowest key that folds to it (contractKey).
	key map[string]string
	// facets is, by Normalize of a FacetOf, the keys of its facets in key order, without a contract
	// whose own key folds to the same component (family).
	facets map[string][]string
	// resolvers is resolverFor's result by Normalize of the callee.
	resolvers map[string]labelResolver
}

func newContractIndex(contracts map[string]Contract) *contractIndex {
	ix := &contractIndex{key: map[string]string{}, facets: map[string][]string{}, resolvers: map[string]labelResolver{}}
	for k, c := range contracts {
		nk := Normalize(k)
		if best, ok := ix.key[nk]; !ok || k < best {
			ix.key[nk] = k
		}
		if c.FacetOf == "" {
			continue
		}
		if nf := Normalize(c.FacetOf); nk != nf {
			ix.facets[nf] = append(ix.facets[nf], k)
		}
	}
	for _, ks := range ix.facets {
		sort.Strings(ks)
	}
	return ix
}

// indexed is in with its contract index built, for an entry point to pass down.
func indexed(in Input) Input {
	if in.index == nil {
		in.index = newContractIndex(in.Contracts)
	}
	return in
}

// contracts is in's contract index: the entry point's, else one built now.
func (in Input) contracts() *contractIndex {
	if in.index != nil {
		return in.index
	}
	return newContractIndex(in.Contracts)
}

package testplan

import (
	"encoding/json"
	"slices"
)

// The wire form of a scenario's ref targets (final-review F2). In memory every input hole carries its
// whole closed catalog of earlier results (Hole.RefTargets). Each step adds results, so step k's holes
// repeat every earlier step's list and the lists grow quadratically with the chain. On the wire the
// scenario carries, per hole schema, the source-ordered list its holes draw from (refTargetLists), and
// each hole says how many of that list's first ids it takes (refTargetCount); only ids beyond that
// prefix stay in the hole's own refTargets (an acceptance step's plan literal). The hole's targets are
// the first refTargetCount ids of refTargetLists[<the hole's schema>], then its own refTargets, in
// that order. Nothing is lost: expanding the wire form gives back every hole's list exactly
// (TestForm_RefTargetsWireIsLossless), and the digest is computed from the lists in memory.

// scenarioFormWire is ScenarioForm without its MarshalJSON.
type scenarioFormWire ScenarioForm

// MarshalJSON writes the scenario with its ref-target lists factored out (refTargetLists,
// Hole.RefTargetCount).
func (sf ScenarioForm) MarshalJSON() ([]byte, error) {
	lists := map[SchemaKey][]RefTargetID{}
	eachHole(sf, func(h Hole) { growList(lists, h) })
	w := scenarioFormWire(mapScenarioHoles(sf, func(h Hole) Hole { return compactRefTargets(lists, h) }))
	if len(lists) > 0 {
		w.RefTargetLists = lists
	}
	return json.Marshal(w)
}

// growList extends the scenario's list for h's schema by h's targets when the list so far is a prefix
// of them: the longest list of a schema is the one every shorter one is a prefix of.
func growList(lists map[SchemaKey][]RefTargetID, h Hole) {
	if len(h.RefTargets) == 0 {
		return
	}
	cur := lists[h.Schema]
	if len(h.RefTargets) > len(cur) && slices.Equal(cur, h.RefTargets[:len(cur)]) {
		lists[h.Schema] = slices.Clone(h.RefTargets)
	}
}

// compactRefTargets is h with its targets split into the count of the scenario list's prefix they
// share and the ids beyond it.
func compactRefTargets(lists map[SchemaKey][]RefTargetID, h Hole) Hole {
	list := lists[h.Schema]
	n := 0
	for n < len(h.RefTargets) && n < len(list) && h.RefTargets[n] == list[n] {
		n++
	}
	h.RefTargetCount = n
	if rest := h.RefTargets[n:]; len(rest) > 0 {
		h.RefTargets = slices.Clone(rest)
	} else {
		h.RefTargets = nil
	}
	return h
}

// eachHole calls fn on every hole of the scenario, the options' own holes too, in form order.
func eachHole(sf ScenarioForm, fn func(Hole)) {
	var walk func(Hole)
	walk = func(h Hole) {
		fn(h)
		for _, o := range h.Options {
			for _, oh := range o.Holes {
				walk(oh)
			}
		}
	}
	for _, h := range ScenarioHoles(sf) {
		walk(h)
	}
}

// mapScenarioHoles is sf with fn applied to every hole of it (mapHole), copied: sf is never mutated.
func mapScenarioHoles(sf ScenarioForm, fn func(Hole) Hole) ScenarioForm {
	sf.Setup, sf.Env = mapHole(sf.Setup, fn), mapHole(sf.Env, fn)
	if sf.Browser != nil {
		b := mapHole(*sf.Browser, fn)
		sf.Browser = &b
	}
	sf.Pre = mapHoles(sf.Pre, fn)
	if sf.Steps != nil {
		steps := make([]StepForm, len(sf.Steps))
		for i, st := range sf.Steps {
			st.Inputs, st.Expect, st.Replies = mapHoles(st.Inputs, fn), mapHole(st.Expect, fn), mapHoles(st.Replies, fn)
			if st.Effect != nil {
				e := mapHole(*st.Effect, fn)
				st.Effect = &e
			}
			steps[i] = st
		}
		sf.Steps = steps
	}
	return sf
}

// mapHole is fn of h and of every hole of its options, copied: h itself is never mutated.
func mapHole(h Hole, fn func(Hole) Hole) Hole {
	h = fn(h)
	if len(h.Options) > 0 {
		opts := make([]Option, len(h.Options))
		for i, o := range h.Options {
			o.Holes = mapHoles(o.Holes, fn)
			opts[i] = o
		}
		h.Options = opts
	}
	return h
}

func mapHoles(hs []Hole, fn func(Hole) Hole) []Hole {
	if hs == nil {
		return nil
	}
	out := make([]Hole, len(hs))
	for i, h := range hs {
		out[i] = mapHole(h, fn)
	}
	return out
}

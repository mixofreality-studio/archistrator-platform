package testplan

import (
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// ownState reports observable o as the gesture's own state, which the web null leaves true (it nulls the
// server op, never the page), so it kills nothing (k4, ruled at the 6.3 review):
//   - an observation of an element the gesture acts on, of any kind: its control state, its focus, its
//     text;
//   - the URL a navigate of the gesture went to.
//
// Anything else kills, a static observation of an untouched element (UIVisible, UIEnabled) included, as
// SPEC §5.11 reads today. ESCALATED to the founder (6.3 review): such an observation may hold under the
// null too. The plan's killed, DISC-E's killable and the witness (killGesture) read this one rule.
func ownState(acts []methodcheck.UIAction, o methodcheck.UIObservable) bool {
	if u, ok := o.(methodcheck.UIURL); ok {
		return slices.ContainsFunc(acts, func(a methodcheck.UIAction) bool {
			n, isNav := a.(methodcheck.UINavigate)
			return isNav && n.Route == u.Route
		})
	}
	t, ok := methodcheck.ObservableTarget(o)
	return ok && slices.ContainsFunc(acts, func(a methodcheck.UIAction) bool {
		at, acts := methodcheck.ActionTarget(a)
		return acts && at.Element == t.Element
	})
}

// killGesture is a gesture and an element of the surface's UI design whose observation kills a browser
// step (k4, ownState): a click on one element and the text of another; with a single element, a navigate
// to a route (the entry route, else the first screen route) and that element's text. ok is false when the
// design admits no killing reply. DISC-E (killable) and the witness both read it, so they agree.
func killGesture(designs []methodcheck.UIDesignRecord, entry string) (act methodcheck.UIAction, observe string, ok bool) {
	els, routes := designParts(designs)
	if entry != "" {
		routes = append([]string{entry}, routes...)
	}
	switch {
	case len(els) >= 2:
		return methodcheck.UIClick{Target: methodcheck.UITarget{Element: els[0]}}, els[1], true
	case len(els) == 1 && len(routes) > 0:
		return methodcheck.UINavigate{Route: routes[0]}, els[0], true
	}
	return nil, "", false
}

// designParts is every distinct element id and screen route of the designs, in order. One design can be
// found under several names of its surface (surfaceDesigns), so its parts are counted once: two elements
// are two distinct elements.
func designParts(designs []methodcheck.UIDesignRecord) (els, routes []string) {
	for _, d := range designs {
		for _, s := range d.Screens {
			if s.Route != "" {
				routes = append(routes, s.Route)
			}
			els = append(els, elementIDs(s)...)
		}
	}
	return distinct(els), distinct(routes)
}

// distinct is xs without repeats, in first-seen order.
func distinct(xs []string) []string {
	var out []string
	for _, x := range xs {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// elementIDs is the ids of a screen's elements that have one.
func elementIDs(s methodcheck.UIScreen) []string {
	var out []string
	for _, e := range s.Elements {
		if e.ID != "" {
			out = append(out, e.ID)
		}
	}
	return out
}

// uiFacet is one thing about the page an observation pins: a family of states of one element (or of the
// page, for focus and the URL).
type uiFacet struct{ family, element string }

// toggleFamilies is the facet family of each observable that pins an element to one of a few states, its
// kind being the state.
var toggleFamilies = map[methodcheck.UIObservableKind]string{
	methodcheck.UIObservableVisible: "shown", methodcheck.UIObservableHidden: "shown", methodcheck.UIObservableAbsent: "shown",
	methodcheck.UIObservableChecked: "checked", methodcheck.UIObservableUnchecked: "checked",
	methodcheck.UIObservableEnabled: "enabled", methodcheck.UIObservableDisabled: "enabled",
}

// uiState is the facet observable o pins and the state it pins it to, as the generated Playwright
// matcher compares it: text whitespace-normalized (toHaveText), a URL as its route (urlCompatible).
func uiState(o methodcheck.UIObservable) (uiFacet, string) {
	switch v := o.(type) {
	case methodcheck.UIText:
		return uiFacet{"text", targetKey(v.Target)}, strings.Join(strings.Fields(v.Text), " ")
	case methodcheck.UIValue:
		return uiFacet{"value", targetKey(v.Target)}, v.Value
	case methodcheck.UICount:
		return uiFacet{"count", targetKey(v.Target)}, strconv.Itoa(v.N)
	case methodcheck.UIFocused:
		return uiFacet{"focus", ""}, targetKey(v.Target) // one element holds focus
	case methodcheck.UIURL:
		return uiFacet{"url", ""}, v.Route
	case methodcheck.UIVisible, methodcheck.UIHidden, methodcheck.UIAbsent, methodcheck.UIChecked, methodcheck.UIUnchecked,
		methodcheck.UIEnabled, methodcheck.UIDisabled:
		t, _ := methodcheck.ObservableTarget(o)
		return uiFacet{toggleFamilies[o.Kind()], targetKey(t)}, string(o.Kind())
	}
	return uiFacet{}, ""
}

// targetKey names an element target: its element, and its index when it names one.
func targetKey(t methodcheck.UITarget) string {
	if t.Nth != nil {
		return t.Element + "#" + strconv.Itoa(*t.Nth)
	}
	return t.Element
}

// observationsConflict: no one page satisfies both lists: some observation of each pins one facet to
// incompatible states, or one observes an element absent that the other observes present (absentConflict).
// Other observations of different facets never conflict (conservative: a pair this misses is reported,
// never admitted).
func observationsConflict(as, bs []methodcheck.UIObservable) bool {
	return slices.ContainsFunc(as, func(a methodcheck.UIObservable) bool {
		fa, sa := uiState(a)
		return slices.ContainsFunc(bs, func(b methodcheck.UIObservable) bool {
			fb, sb := uiState(b)
			return (fa == fb && !compatibleStates(fa, sa, sb)) || absentConflict(a, b) || absentConflict(b, a)
		})
	})
}

// compatibleStates: two states of one facet that one page can show at once: equal ones, hidden and
// absent (an absent element is not shown either), or two URLs one page URL matches (urlCompatible).
func compatibleStates(f uiFacet, a, b string) bool {
	notShown := func(s string) bool {
		return s == string(methodcheck.UIObservableHidden) || s == string(methodcheck.UIObservableAbsent)
	}
	switch f.family {
	case "shown":
		return a == b || (notShown(a) && notShown(b))
	case "url":
		return urlCompatible(a, b)
	}
	return a == b
}

// absentConflict: a observes an element absent, and b observes something only a present element shows on
// it: its text, value, check or enabled state, focus, visibility, or a count above zero. An absent target
// with no index covers every instance of its element.
func absentConflict(a, b methodcheck.UIObservable) bool {
	abs, ok := a.(methodcheck.UIAbsent)
	if !ok {
		return false
	}
	same := func(t methodcheck.UITarget) bool {
		return t.Element == abs.Target.Element && (abs.Target.Nth == nil || targetKey(t) == targetKey(abs.Target))
	}
	switch v := b.(type) {
	case methodcheck.UICount:
		return v.N > 0 && same(v.Target)
	case methodcheck.UIHidden, methodcheck.UIAbsent, methodcheck.UIURL:
		return false
	case methodcheck.UIVisible, methodcheck.UIText, methodcheck.UIValue, methodcheck.UIChecked, methodcheck.UIUnchecked,
		methodcheck.UIEnabled, methodcheck.UIDisabled, methodcheck.UIFocused:
		t, _ := methodcheck.ObservableTarget(b)
		return same(t)
	}
	return false
}

// urlCompatible: one page URL satisfies both url observables, as the generated toHaveURL matches them
// (testgen urlMatcher): a bare root-relative path matches that path with any query or fragment; any other
// route (one with a query or fragment, or absolute) is matched whole. Origins are the page's own.
func urlCompatible(a, b string) bool {
	pa, bareA := urlRoute(a)
	pb, bareB := urlRoute(b)
	switch {
	case bareA && bareB:
		return pa == pb
	case bareA:
		return pa == urlPath(pb)
	case bareB:
		return pb == urlPath(pa)
	}
	return pa == pb
}

// urlRoute is a url observable's route without its origin, and whether it is a bare path (matched with
// any query or fragment). A relative route is resolved against "/", the root the page is served from, so
// "#/" and "/#/" are one route.
func urlRoute(r string) (string, bool) {
	if i := strings.Index(r, "://"); i >= 0 {
		rest := r[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			return rest[j:], false
		}
		return "/", false
	}
	if !strings.HasPrefix(r, "/") {
		r = "/" + r
	}
	return r, !strings.ContainsAny(r, "?#")
}

// urlPath is a route's path: the part before its query or fragment.
func urlPath(r string) string {
	if i := strings.IndexAny(r, "?#"); i >= 0 {
		return r[:i]
	}
	return r
}

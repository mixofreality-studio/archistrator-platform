package methodcheck

import (
	"sort"
	"strings"
)

// rules_uidesign.go is the UID-* family over a surface's typed UI design (FPC plan 2, Task 2.5). A plan
// step's targets resolve through the design in testplan (VALUE/ui-target), which also names the routes a
// navigate or url may take. Every finding is an Error (errorFinding); the app downgrades a rule to a
// Warning only under a dated ruleWaiver.

// Rule ids of the UID family.
const (
	// ruleUIDRole: an element's role is in the closed role set.
	ruleUIDRole RuleID = "UID-ROLE"
	// ruleUIDName: an element is located by an accessible name, except the structural roles.
	ruleUIDName RuleID = "UID-NAME"
	// ruleUIDIDUnique: an element id names exactly one element of the design.
	ruleUIDIDUnique RuleID = "UID-ID-UNIQUE"
	// ruleUIDWithin: an element's container is an element of the same screen.
	ruleUIDWithin RuleID = "UID-WITHIN"
)

// uiDesignRuleIDs is this family's entry in the emitted-rule registry (emitters.go).
var uiDesignRuleIDs = []RuleID{
	ruleUIDRole, ruleUIDName, ruleUIDIDUnique, ruleUIDWithin,
}

// uiDesignFindings runs the UID rules over one recorded design (key is its uiDesign key).
func uiDesignFindings(key string, d UIDesignRecord) []Finding {
	l := loc(0, "phaseArtifacts.uiDesign."+key)
	var out []Finding
	seen := map[string]bool{}
	for _, s := range d.Screens {
		onScreen := map[string]bool{}
		for _, e := range s.Elements {
			onScreen[e.ID] = true
		}
		for _, e := range s.Elements {
			out = append(out, uiElementFindings(key, s, e, onScreen, seen, l)...)
		}
	}
	return out
}

// uiElementFindings is the per-element UID rules; seen carries the ids met so far.
func uiElementFindings(key string, s UIScreen, e UIElement, onScreen, seen map[string]bool, l *Location) []Finding {
	var out []Finding
	if !isKnownRole(e.Role) {
		out = append(out, errorFinding(ruleUIDRole, l, "%s screen %s element %q: role %q is not one of %s", key, s.ID, e.ID, e.Role, roleList()))
	} else if e.Name == "" && !nameOptional(e.Role) {
		out = append(out, errorFinding(ruleUIDName, l, "%s screen %s element %q: a %s is located by its accessible name; give it one", key, s.ID, e.ID, e.Role))
	}
	if seen[e.ID] {
		out = append(out, errorFinding(ruleUIDIDUnique, l, "%s screen %s: element id %q is used more than once in the design", key, s.ID, e.ID))
	}
	seen[e.ID] = true
	if e.Within != "" && (e.Within == e.ID || !onScreen[e.Within]) {
		out = append(out, errorFinding(ruleUIDWithin, l, "%s screen %s element %q: within %q is not another element of this screen", key, s.ID, e.ID, e.Within))
	}
	return out
}

func isKnownRole(r UIRole) bool {
	for _, k := range UIRoles() {
		if k == r {
			return true
		}
	}
	return false
}

func roleList() string {
	roles := UIRoles()
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = string(r)
	}
	return strings.Join(names, ", ")
}

// uiDesignRecordFindings runs the UID rules over every recorded design, in key order.
func uiDesignRecordFindings(p Project) []Finding {
	if p.PhaseArtifacts == nil {
		return nil
	}
	keys := make([]string, 0, len(p.PhaseArtifacts.UIDesign))
	for k := range p.PhaseArtifacts.UIDesign {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Finding
	for _, k := range keys {
		out = append(out, uiDesignFindings(k, p.PhaseArtifacts.UIDesign[k])...)
	}
	return out
}

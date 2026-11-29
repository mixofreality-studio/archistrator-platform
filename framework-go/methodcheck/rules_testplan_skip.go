package methodcheck

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// slotKindNetwork is the network slot's kind ordinal (projectstate's KindNetwork): the
// activity dependency graph, model.dependencies = [{activity, dependsOn[]}].
const slotKindNetwork = 10

// skipRemedy ends every TP-SKIP cycle message.
const skipRemedy = "the integration gate refuses every skip, so a skip in the in-flight component's own plan cannot pass integration: bind the scenario, or amend the %s contract so it can be observed (TP-OP-OBSERVABLE, ISS-035-1)"

// activityEntry is one row of the activity-list slot the cycle read needs.
type activityEntry struct {
	Name        string `json:"name"`
	ComponentID string `json:"componentId"`
}

// skipCycle returns the message of a skip whose activity `until` cannot integrate before the
// plan component's covering activity, or "" when the skip is sound or cannot be judged: the
// component has no covering activity, or `until` names no listed activity.
func skipCycle(p Project, comp, until string) string {
	slot, ok := p.slotByKind(slotKindActivityList)
	if !ok {
		return ""
	}
	var list struct {
		Activities []activityEntry `json:"activities"`
	}
	if json.Unmarshal(slot.Model, &list) != nil {
		return ""
	}
	untilAct, covering := skipActivities(list.Activities, comp, until)
	if untilAct == nil || len(covering) == 0 {
		return ""
	}
	cov := covering[0]
	if slices.Contains(covering, until) {
		return fmt.Sprintf("skip waits on %s, which is the activity that builds %s itself; "+skipRemedy, until, comp, comp)
	}
	if net, ok := p.slotByKind(slotKindNetwork); ok {
		return networkSkipCycle(net, comp, until, cov)
	}
	return systemSkipCycle(p, comp, until, cov, *untilAct)
}

// skipActivities finds the activity named until and, sorted, the activities covering comp.
func skipActivities(acts []activityEntry, comp, until string) (*activityEntry, []string) {
	var untilAct *activityEntry
	var covering []string
	want := scenario.Normalize(comp)
	for i, a := range acts {
		if a.Name == until {
			untilAct = &acts[i]
		}
		if a.ComponentID != "" && scenario.Normalize(a.ComponentID) == want {
			covering = append(covering, a.Name)
		}
	}
	slices.Sort(covering)
	return untilAct, covering
}

// networkSkipCycle judges `until` against the network slot's dependency graph.
func networkSkipCycle(net Slot, comp, until, cov string) string {
	var m struct {
		Dependencies []struct {
			Activity  string   `json:"activity"`
			DependsOn []string `json:"dependsOn"`
		} `json:"dependencies"`
	}
	if json.Unmarshal(net.Model, &m) != nil {
		return ""
	}
	g := map[string][]string{}
	for _, d := range m.Dependencies {
		g[d.Activity] = append(g[d.Activity], d.DependsOn...)
	}
	return skipVerdict(g, comp, skipNodes{until, cov, until, cov}, " depends on ", func(s string) string { return s })
}

// systemSkipCycle is the fallback with no network slot: callers depend on callees, so the
// activity of a component the plan's component reaches is a predecessor.
func systemSkipCycle(p Project, comp, until, cov string, untilAct activityEntry) string {
	sys, ok, err := p.system()
	if !ok || err != nil || untilAct.ComponentID == "" {
		return ""
	}
	// Graph over normalized component ids; edges point from a dependent to its dependency.
	g := map[string][]string{}
	for _, r := range sys.Relationships {
		from, to := scenario.Normalize(r.From), scenario.Normalize(r.To)
		g[from] = append(g[from], to)
	}
	own := scenario.Normalize(comp)
	name := map[string]string{}
	for _, c := range sys.Components {
		name[scenario.Normalize(c.ID)] = c.ID
	}
	show := func(s string) string {
		if n, ok := name[s]; ok {
			return n
		}
		return s
	}
	return skipVerdict(g, comp, skipNodes{scenario.Normalize(untilAct.ComponentID), own, until, cov}, " calls ", show)
}

// skipNodes names the two ends of a skip in the graph (until, cov) and in the message
// (untilName, covName): the same strings for the network graph, component ids for the System.
type skipNodes struct{ until, cov, untilName, covName string }

// skipVerdict decides one skip over a dependent -> dependency graph: `until` is sound when
// the covering node transitively depends on it.
func skipVerdict(g map[string][]string, comp string, n skipNodes, verb string, show func(string) string) string {
	until, cov, untilName, covName := n.until, n.cov, n.untilName, n.covName
	if reach(g, cov, until) != nil {
		return ""
	}
	if path := reach(g, until, cov); path != nil {
		parts := make([]string, len(path))
		for i, n := range path {
			parts[i] = show(n)
		}
		return fmt.Sprintf("skip waits on %s, which cannot integrate before %s (%s); "+skipRemedy,
			untilName, covName, strings.Join(parts, verb), comp)
	}
	return fmt.Sprintf("skip waits on %s, which is not a predecessor of %s; "+skipRemedy, untilName, covName, comp)
}

// reach returns the shortest path from -> to over g (neighbours in sorted order, so the path is
// deterministic), or nil when to is not reachable. from == to is not a path.
func reach(g map[string][]string, from, to string) []string {
	prev := map[string]string{}
	queue := []string{from}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		next := slices.Clone(g[n])
		slices.Sort(next)
		for _, m := range next {
			if _, seen := prev[m]; seen || m == from {
				continue
			}
			prev[m] = n
			queue = append(queue, m)
		}
		if _, found := prev[to]; found {
			return pathBack(prev, from, to)
		}
	}
	return nil
}

// pathBack walks the predecessor links of a search from `from` back from `to`.
func pathBack(prev map[string]string, from, to string) []string {
	path := []string{to}
	for c := to; c != from; {
		c = prev[c]
		path = append([]string{c}, path...)
	}
	return path
}

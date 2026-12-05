package methodcheck

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// rules_statevalidation.go holds the AUTHORITATIVE platform twins of the app-side
// state-validation rules the architect ratified 2026-07-05 (app commit a19a25b):
// the systemdesign read-back finding generators (statevalidationfindings.go) plus
// the projectstate.RequireModelFields presence/consistency gates. The app enforces
// these two ways — presence rules hard-block on the write+read-back codec, and
// cross-artifact/semantic rules surface as display findings that must never hard-fail
// a READ of committed state — because the app's ordinal enums collapse an absent field
// onto its zero value, so presence is only observable on the raw JSON before decode.
//
// methodcheck's structural mirror (project.go) decodes every enum as its WIRE STRING,
// so an absent enum decodes to "" here and is directly observable on the typed model —
// no raw-JSON pass is needed. These twins therefore run as ordinary typed predicates,
// wired into the same verb orchestrators as the ported Method rules, and fire at BOTH
// the aiarch-state MCP putDraftModel write gate and the CI methodcheck gate. Rule IDs
// and severities match the app-side originals; see each function's doc comment for the
// one deliberate reconciliation (SYS-ENCAPSULATES client severity, documented below).

// ---- rule IDs (state-validation twins) ----

const (
	// System twins (rules over the committed System model).
	ruleSysRAOrphan     RuleID = "SYS-RA-ORPHAN"
	ruleSysEncapsulates RuleID = "SYS-ENCAPSULATES"
	ruleSysRelDup       RuleID = "SYS-REL-DUP"
	// ruleSysResourceUnread requires every written Resource to have a drawn reader.
	ruleSysResourceUnread RuleID = "SYS-RESOURCE-UNREAD"
	// ruleSysLeafUnobserved is the architecture-time twin of TP-OP-OBSERVABLE for a Utility: an op
	// a use case drives and expects an effect from needs a drawn read into it or downstream.
	ruleSysLeafUnobserved RuleID = "SYS-LEAF-UNOBSERVED"
	// ruleSysClientSurface is not a twin: it requires every built Client to state its surface
	// (web, rest, mcpTools or mcpApp), because that one field picks its lifecycle and what the
	// generators emit for it.
	ruleSysClientSurface RuleID = "SYS-CLIENT-SURFACE"
	// ruleSysClientOpLabel requires each actor call into a browser surface to lead with the
	// exported operation names the surface's contract is derived from.
	ruleSysClientOpLabel RuleID = "SYS-CLIENT-OP-LABEL"
	// ruleSysClientMachineCall requires an actor's prose call into a built machine client to
	// draw, in the same step, the client's call into a Manager: its contract is derived from that.
	ruleSysClientMachineCall RuleID = "SYS-CLIENT-MACHINE-CALL"

	// CoreUseCases twins.
	ruleUCActPresent   RuleID = "UC-ACT-PRESENT"
	ruleUCGuardLabel   RuleID = "UC-GUARD-LABEL"
	ruleUCVariationRef RuleID = "UC-VARIATION-REF"

	// Single-artifact presence/coverage twins.
	ruleVolAxisExplicit   RuleID = "VOL-AXIS-EXPLICIT"
	ruleStdStatusExplicit RuleID = "STD-STATUS-EXPLICIT"
	ruleStdFailOpen       RuleID = "STD-FAIL-OPEN"
	ruleGlossFourQ        RuleID = "GLOSS-FOURQ"
	ruleSRIDUnique        RuleID = "SR-ID-UNIQUE"
	ruleOPCTopicCoverage  RuleID = "OPC-TOPIC-COVERAGE"
)

// ===================== System twins =====================

// raOrphan — SYS-RA-ORPHAN (error). Twin of systemdesign.raOrphanFindings. Every
// ResourceAccess component must have at least one outbound sync/queued relationship to
// a Resource (or to a documented external system — an edge target that is not itself a
// modeled component). A ResourceAccess that reaches no resource encapsulates nothing.
func raOrphan(s System) []Finding {
	idx := componentIndex(s)
	var out []Finding
	for i, c := range s.Components {
		if c.Kind != kindResourceAccess {
			continue
		}
		if resourceAccessReaches(c, s, idx) {
			continue
		}
		label := componentName(c, i)
		out = append(out, Finding{
			RuleID:   ruleSysRAOrphan,
			Severity: SeverityError,
			Message:  fmt.Sprintf("ResourceAccess %q has no outbound sync/queued relationship to a resource (or documented external system); every ResourceAccess must encapsulate at least one resource", label),
			Location: loc(i+1, "component "+label),
		})
	}
	return out
}

// resourceAccessesOf is the ResourceAccess components related to the Resource id by any
// relationship, in either direction, in component order.
func resourceAccessesOf(s System, idx map[string]Component, id string) []Component {
	seen := map[string]bool{}
	var out []Component
	for _, r := range s.Relationships {
		other := ""
		switch id {
		case r.To:
			other = r.From
		case r.From:
			other = r.To
		default:
			continue
		}
		if c, ok := idx[other]; ok && c.Kind == kindResourceAccess && !seen[c.ID] {
			seen[c.ID] = true
			out = append(out, c)
		}
	}
	return out
}

// labelReadsResult reports whether a call label names what the call returns: a "→" at
// bracket depth zero followed by non-empty text ("recallList(owner) → todos"). A bare
// trailing "→" does not count.
func labelReadsResult(label string) bool {
	depth := 0
	for i, r := range label {
		switch r {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case '→':
			if depth == 0 {
				return strings.TrimSpace(label[i+len("→"):]) != ""
			}
		}
	}
	return false
}

// callReadsByName reports whether a dynamic-view call into a ResourceAccess is a read: its label
// draws a result ("op(args) → result") AND some op its clause names is a read by name
// (OperationReadOnly), because contracts record readOnly by name and only a readOnly op observes
// a write (TP-OP-OBSERVABLE).
func callReadsByName(label string) bool {
	return labelReadsResult(label) && slices.ContainsFunc(labelOpNames(label), func(op string) bool {
		return OperationReadOnly("resourceaccess", op)
	})
}

// resourceRead reports whether the Resource id is read somewhere in the System: some
// dynamic-view call into a ResourceAccess related to it labels a result ("op(args) → result")
// through an op that is a read by name (getX, listX, recallX...). A result arrow on findX,
// pickUpX or loadX does not count: those are writes by name, so their contract op is not
// readOnly. A relationship drawn out of a Resource, or from a Client into it, is not a read:
// the architecture gate refuses both (SYS-NOUP, SYS-DONT-CLIENT-SKIP, SYS-NOSKIP), so counting
// them would teach a fix the gate itself rejects.
func resourceRead(s System, idx map[string]Component, id string) bool {
	ras := map[string]bool{}
	for _, ra := range resourceAccessesOf(s, idx, id) {
		ras[ra.ID] = true
	}
	return slices.ContainsFunc(allCalls(s), func(c TraceCall) bool { return ras[c.To] && callReadsByName(c.Label) })
}

// nonReadOps are the ops, in exported form, of a call label that draws a result through an op
// that is not a read by name.
func nonReadOps(label string) []string {
	if !labelReadsResult(label) {
		return nil
	}
	return slices.DeleteFunc(labelOpNames(label), func(op string) bool { return OperationReadOnly("resourceaccess", op) })
}

// notReadByName lists the ops of result-arrow calls into the Resource's ResourceAccesses that
// are not reads by name.
func notReadByName(s System, idx map[string]Component, id string) []string {
	ras := map[string]bool{}
	for _, ra := range resourceAccessesOf(s, idx, id) {
		ras[ra.ID] = true
	}
	var out []string
	for _, c := range allCalls(s) {
		if !ras[c.To] {
			continue
		}
		for _, op := range nonReadOps(c.Label) {
			if !slices.Contains(out, op) {
				out = append(out, op)
			}
		}
	}
	return out
}

// resourceUnread — SYS-RESOURCE-UNREAD (error). A Resource that is written but never read
// holds state nothing can observe, so no test can prove what a write changed. Silent when
// the System has no dynamic views (USECASE-DYNAMIC-MISSING owns that). An encapsulates note
// that defers the read does not discharge it: encapsulates is never read.
func resourceUnread(s System) []Finding {
	if len(s.DynamicViews) == 0 {
		return nil
	}
	idx := componentIndex(s)
	var out []Finding
	for i, c := range s.Components {
		if c.Kind != kindResource || !hasInbound(s, c.ID) || resourceRead(s, idx, c.ID) {
			continue
		}
		label := componentName(c, i)
		var writers []string
		for _, ra := range resourceAccessesOf(s, idx, c.ID) {
			writers = append(writers, ra.Name)
		}
		msg := fmt.Sprintf("Resource %q is written (by %s) but nothing reads it: draw the read as a dynamic-view call \"op(args) → result\" into its ResourceAccess (a relationship drawn into or out of a Resource is refused by the layer rules and does not count). Name the read with a read verb (getX, listX, readX, recallX...) so its contract op is readOnly: findX, pickUpX and loadX are writes by name and do not count. The dynamic view fixes the op name (TP-OP-REACHED), so rename it in the view",
			label, strings.Join(writers, ", "))
		for _, op := range notReadByName(s, idx, c.ID) {
			msg += fmt.Sprintf("; %s is not a read by name", lowerFirst(op))
		}
		out = append(out, Finding{
			RuleID:   ruleSysResourceUnread,
			Severity: SeverityError,
			Message:  msg,
			Location: loc(i+1, "component "+label),
		})
	}
	return out
}

// isUtility is the subject predicate of SYS-LEAF-UNOBSERVED: only a Utility is judged, because
// an Engine's every op is readOnly and the other layers have their own observers.
func isUtility(c Component) bool { return c.Kind == kindUtility }

// leafUnobserved — SYS-LEAF-UNOBSERVED (error), the architecture-time twin of TP-OP-OBSERVABLE
// for a Utility. TP-OP-OBSERVABLE runs only once a contract exists and its only cure is a readOnly
// op a dynamic view calls, which only the architecture can draw. A Utility whose op a use case
// drives (the same scenario predicate) is refused unless some dynamic-view
// call into it names a read by name that a probe may call (probeableOp: no long poll), or a component
// reachable from it has such a drawn read (any call into an Engine that is no long poll). Silent when
// the System has no dynamic views.
func leafUnobserved(s System, c CoreUseCases) []Finding {
	if len(s.DynamicViews) == 0 {
		return nil
	}
	drawn := drawnOps(s)
	drawsRead := func(x Component) bool {
		return slices.ContainsFunc(drawn[x.ID], func(op string) bool { return probeableOp(OperationReadOnly(x.Kind, op), op) })
	}
	in := pathScenarioInput(c, s)
	for _, comp := range s.Components {
		ct := in.Contracts[comp.ID]
		for _, op := range drawn[comp.ID] {
			ct.Ops = append(ct.Ops, scenario.Op{Name: op})
		}
		in.Contracts[comp.ID] = ct
	}
	all, err := scenario.Derive(in)
	if err != nil {
		return nil
	}
	var out []Finding
	for i, x := range s.Components {
		if !isUtility(x) || drawsRead(x) || reachableObserves(s, x, drawsRead) {
			continue
		}
		out = append(out, leafUnobservedAt(i, x, scenario.ForComponentAs(all, x.ID, false))...)
	}
	return out
}

// drawnOps maps each component id to the exported ops the dynamic-view calls into it name,
// deduped, in call order.
func drawnOps(s System) map[string][]string {
	drawn := map[string][]string{}
	for _, call := range allCalls(s) {
		for _, op := range labelOpNames(call.Label) {
			if !slices.Contains(drawn[call.To], op) {
				drawn[call.To] = append(drawn[call.To], op)
			}
		}
	}
	return drawn
}

// leafUnobservedAt is one Error per op of the unobserved Utility x that a projected scenario
// drives.
func leafUnobservedAt(i int, x Component, projected []scenario.Scenario) []Finding {
	owed := owedOps(projected, func(op string) (string, bool) {
		// a long poll (Subscribe/Await/Wait...) only waits: it changes nothing, so it owes no
		// observer, though no probe may call it either (TP-PROBE-POLLING)
		return op, op != "" && !OperationReadOnly(x.Kind, op) && !pollingOperation(op)
	})
	label := componentName(x, i)
	var out []Finding
	for _, op := range slices.Sorted(maps.Keys(owed)) {
		out = append(out, Finding{
			RuleID:   ruleSysLeafUnobserved,
			Severity: SeverityError,
			Message: fmt.Sprintf("Utility %q: %s is not a read by name, and no call into it nor any call into a component downstream of it leads with a non-blocking read, so scenario(s) %s drive an effect nothing can observe: draw a NON-BLOCKING read in a dynamic view, on %s (getX, readX, listX; for a bus a delivered or sequence read such as getSequence or readDelivered) or on a component downstream of it. A long poll (subscribe/await/wait...) is not an observer, because a probe may not call it (TP-PROBE-POLLING). Otherwise TP-OP-OBSERVABLE refuses its contract in detailed design, and only the architecture can add the op (TP-OP-REACHED)",
				label, lowerFirst(op), strings.Join(owed[op], ", "), label),
			Location: loc(i+1, "component "+label),
		})
	}
	return out
}

func hasInbound(s System, id string) bool {
	for _, r := range s.Relationships {
		if r.To == id {
			return true
		}
	}
	return false
}

// clientSurfaceStated — SYS-CLIENT-SURFACE (error). A Client's surface decides what gets built:
// web and mcpApp are hand-built on the frontend lifecycle, rest is the shared generated REST
// transport, mcpTools gets generated tool tables. Left absent a browser app would be planned as a
// Go service with nothing to compile. A planned or external Client has nothing generated yet, so it
// may omit it; a stated surface must parse; only a Client states one; an app has one shared
// generated REST server, so at most one Client is `rest`.
func clientSurfaceStated(s System) []Finding {
	var out []Finding
	rest := 0
	for i, c := range s.Components {
		label := componentName(c, i)
		msg := clientSurfaceDefect(c, label)
		if c.isRESTClient() {
			if rest++; rest > 1 {
				msg = fmt.Sprintf("%q is a second REST client; an app has one shared generated REST server, so one REST client states it", label)
			}
		}
		if msg != "" {
			out = append(out, Finding{RuleID: ruleSysClientSurface, Severity: SeverityError, Message: msg, Location: loc(i+1, "component "+label)})
		}
	}
	return out
}

// clientSurfaceDefect is what is wrong with one component's surface, or "".
func clientSurfaceDefect(c Component, label string) string {
	switch {
	case c.Surface != "" && c.Kind != kindClient:
		return fmt.Sprintf("%q sets surface, which only a Client may state", label)
	case c.Surface != "":
		if _, err := ParseSurface(string(c.Surface)); err != nil {
			return fmt.Sprintf("Client %q has surface %q; it must be one of web, rest, mcpTools, mcpApp", label, c.Surface)
		}
	case c.Kind == kindClient && c.isBuilt():
		return fmt.Sprintf("Client %q does not state surface; set web (a page people use in a browser), mcpApp (a UI people use inside an MCP host), rest (the shared generated HTTP API, at most one) or mcpTools (generated MCP tool tables), because each is built differently", label)
	}
	return ""
}

// clientOpLabels — SYS-CLIENT-OP-LABEL (error). A browser surface's contract is derived from
// the labels of the actor calls into it (scenario.ClientOps), so design owns those names and a
// prose label would leave an operation the plan cannot bind. Prose belongs after the "—".
func clientOpLabels(s System, actors map[string]bool) []Finding {
	labels := map[string][]string{}
	var out []Finding
	for i, dv := range s.DynamicViews {
		for _, call := range browserActorCalls(s, dv, actors) {
			labels[call.To] = append(labels[call.To], call.Label)
			if _, invalid := scenario.LeadingOpNames(call.Label); len(invalid) > 0 {
				out = append(out, Finding{
					RuleID: ruleSysClientOpLabel, Severity: SeverityError, Location: loc(i+1, "dynamicView "+viewLabel(dv)),
					Message: fmt.Sprintf("the call %s→%s is labelled %q; a call into a browser surface must lead with the exported operations it performs, such as \"AddTodo | RewordTodo — performs one list action\", because the surface's contract is derived from these names", call.From, call.To, call.Label),
				})
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(labels)) {
		if _, err := scenario.ClientOps(validLabels(labels[id])); err != nil {
			out = append(out, Finding{RuleID: ruleSysClientOpLabel, Severity: SeverityError, Location: loc(0, "component "+id),
				Message: fmt.Sprintf("browser surface %q: %v", id, err)})
		}
	}
	return out
}

// clientMachineCalls — SYS-CLIENT-MACHINE-CALL (error). A machine client's operations and scenarios
// are derived from what it calls in the step someone calls it in (scenario.ClientManagerOps), so a
// prose request with no call beside it derives nothing, and the client would reach construction
// with no contract to test. A label that itself leads with exported operations resolves on its own.
func clientMachineCalls(s System) []Finding {
	idx := componentIndex(s)
	var out []Finding
	for i, dv := range s.DynamicViews {
		for _, step := range dv.Steps {
			for _, c := range underivableMachineCalls(step.Calls, idx) {
				out = append(out, Finding{
					RuleID: ruleSysClientMachineCall, Severity: SeverityError, Location: loc(i+1, "dynamicView "+viewLabel(dv)),
					Message: fmt.Sprintf("the call %s→%s is labelled %q, and %s calls no Manager in that step; draw its call into the Manager in the same step, naming the operation, because a machine client's contract and scenarios are derived from exactly that", c.From, c.To, c.Label, c.To),
				})
			}
		}
	}
	return out
}

// underivableMachineCalls is a step's calls into a built machine client that nothing derives an
// operation from.
func underivableMachineCalls(calls []TraceCall, idx map[string]Component) []Relationship {
	var out []Relationship
	for _, call := range calls {
		c := call.relationship()
		to, ok := idx[c.To]
		if !ok || !to.isMachineClient() || !to.isBuilt() || stepCallsManager(calls, c.To, idx) {
			continue
		}
		if ops, invalid := scenario.LeadingOpNames(c.Label); len(ops) == 0 || len(invalid) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// stepCallsManager reports whether a step has client's call into a Manager.
func stepCallsManager(calls []TraceCall, client string, idx map[string]Component) bool {
	return slices.ContainsFunc(calls, func(call TraceCall) bool {
		c := call.relationship()
		to, ok := idx[c.To]
		return c.From == client && ok && to.Kind == kindManager
	})
}

// browserActorCalls is a view's calls from an actor into a browser surface.
func browserActorCalls(s System, dv DynamicView, actors map[string]bool) []Relationship {
	idx := componentIndex(s)
	return slices.DeleteFunc(slices.Clone(stepCalls(dv)), func(call Relationship) bool {
		to, ok := idx[call.To]
		return !ok || !to.isBrowserSurface() || !actors[call.From]
	})
}

// validLabels drops the labels already reported, so a bad label is reported once.
func validLabels(labels []string) []string {
	return slices.DeleteFunc(slices.Clone(labels), func(l string) bool {
		_, invalid := scenario.LeadingOpNames(l)
		return len(invalid) > 0
	})
}

func resourceAccessReaches(c Component, s System, idx map[string]Component) bool {
	for _, r := range s.Relationships {
		if r.From != c.ID {
			continue
		}
		if r.Mode != modeSync && r.Mode != modeQueued {
			continue
		}
		to, known := idx[r.To]
		// A Resource target, or an external target (not a modeled component), satisfies.
		if !known || to.Kind == kindResource {
			return true
		}
	}
	return false
}

// encapsulates — SYS-ENCAPSULATES. Twin of systemdesign.encapsulatesFindings. Every
// component should name the volatility (or, for a resource/utility, the responsibility)
// it owns.
//
// SEVERITY RECONCILIATION (documented deviation, agreed with the app-side note): the
// app hard-blocks empty encapsulates on Manager/Engine/ResourceAccess in
// RequireModelFields (a WRITE block AND a read-back block), so committed state can never
// carry an empty-encapsulates M/E/RA — those may safely be ERROR here (methodcheck's
// ERROR fails the verdict / blocks the write, and no committed state trips it). The app
// treats CLIENT empty as an ERROR *display* finding that does NOT hard-fail a read,
// because committed state (gtdapp) legitimately carries empty-encapsulates clients (a
// transport entry point owns no volatility) and reads must never break. methodcheck's
// ERROR has no non-blocking mode — an ERROR here WOULD block a gtdapp write/CI run — so
// to preserve the SAME EFFECT (client empty never blocks committed state) the client
// case is downgraded to WARNING, alongside resource/utility (which the app already
// warns). Net: methodcheck FAILS exactly where the app hard-blocks (M/E/RA), and is
// advisory exactly where the app is advisory-on-read (client/resource/utility).
func encapsulates(s System) []Finding {
	var out []Finding
	for i, c := range s.Components {
		if strings.TrimSpace(c.Encapsulates) != "" {
			continue
		}
		sev, ok := encapsulatesSeverity(c.Kind)
		if !ok {
			continue
		}
		label := componentName(c, i)
		out = append(out, Finding{
			RuleID:   ruleSysEncapsulates,
			Severity: sev,
			Message:  fmt.Sprintf("component %q has an empty encapsulates; state the volatility (or, for a client/resource/utility, the responsibility) it owns", label),
			Location: loc(i+1, "component "+label),
		})
	}
	return out
}

// encapsulatesSeverity returns the SYS-ENCAPSULATES severity for a component kind, and
// false for an unrecognized kind (no finding). See encapsulates for the client downgrade.
func encapsulatesSeverity(kind string) (Severity, bool) {
	switch kind {
	case kindManager, kindEngine, kindResourceAccess:
		return SeverityError, true
	case kindClient, kindResource, kindUtility:
		return SeverityWarning, true
	}
	return SeverityInfo, false
}

// relDup — SYS-REL-DUP. Twin of systemdesign.relDupFindings. An EXACT duplicate
// relationship (same from, to AND mode) is an ERROR (a redundant edge). Two edges on the
// SAME (from,to) pair that differ only by label (a label-split) are a WARNING suggesting
// the labels be aggregated with " | " onto one edge.
func relDup(s System) []Finding {
	type pair struct{ from, to string }
	exact := map[string]int{}           // from|to|mode → count
	byPair := map[pair]map[string]int{} // (from,to) → distinct label → count
	var order []pair
	for _, r := range s.Relationships {
		exact[r.From+"|"+r.To+"|"+r.Mode]++
		p := pair{r.From, r.To}
		if byPair[p] == nil {
			byPair[p] = map[string]int{}
			order = append(order, p)
		}
		byPair[p][r.Label]++
	}
	var out []Finding
	for _, p := range order {
		labels := byPair[p]
		if pairEdgeCount(labels) < 2 {
			continue
		}
		section := fmt.Sprintf("relationship %s → %s", p.from, p.to)
		switch {
		case pairHasExactDup(p.from, p.to, s, exact):
			out = append(out, Finding{
				RuleID:   ruleSysRelDup,
				Severity: SeverityError,
				Message:  fmt.Sprintf("relationship %s → %s is declared more than once with the same mode; remove the exact duplicate edge", p.from, p.to),
				Location: &Location{Section: section},
			})
		case len(labels) > 1:
			out = append(out, Finding{
				RuleID:   ruleSysRelDup,
				Severity: SeverityWarning,
				Message:  fmt.Sprintf("relationship %s → %s is split across %d edges with different labels; aggregate them onto one edge with a \" | \"-joined label", p.from, p.to, len(labels)),
				Location: &Location{Section: section},
			})
		}
	}
	return out
}

func pairEdgeCount(labels map[string]int) int {
	total := 0
	for _, n := range labels {
		total += n
	}
	return total
}

func pairHasExactDup(from, to string, s System, exact map[string]int) bool {
	for _, r := range s.Relationships {
		if r.From == from && r.To == to && exact[r.From+"|"+r.To+"|"+r.Mode] > 1 {
			return true
		}
	}
	return false
}

// DV-CHAIN-CONNECTED (dvChainConnected + clientRoots + unreachedParticipants) was
// RETIRED 2026-07-30 (callchain-realization Task 5). CC-PATH-CONNECTED
// (rules_callchain.go) subsumes it and strictly strengthens it: where this rule
// flattened a whole view's calls into one "is every participant reachable from SOME
// Client" question, CC-PATH-CONNECTED walks each activity-diagram PATH in declared
// order and requires every call fragment to be legally ROOTED (actor→Client, or the
// path entry's own root shape) or to continue from a component already reached ON THAT
// PATH — so a fragment reachable only on a different branch no longer excuses a
// disconnect, and an actor-rooted chain is recognized as rooted rather than flagged as
// having "no Client root".

// ===================== CoreUseCases twins =====================

// ucActPresent — UC-ACT-PRESENT (error). Twin of the PROMOTED app-side rule (a19a25b
// promoted the advisory USECASE-ACTIVITY-MISSING finding to a write-path block). Every
// use case — core AND nonCore variation — must carry a non-null activity diagram with an
// ENTRY (see activityHasEntryAndAction) and at least one action step.
func ucActPresent(c CoreUseCases) []Finding {
	var out []Finding
	for i, d := range c.Decisions {
		uc := d.UseCase
		section := fmt.Sprintf("use case %d (%s)", i+1, uc.Name)
		if uc.Activity == nil {
			out = append(out, Finding{
				RuleID:   ruleUCActPresent,
				Severity: SeverityError,
				Message:  fmt.Sprintf("%s is missing its required activity diagram; every use case must carry a non-empty activity diagram with an entry (a start node, or a timeEvent/acceptEvent entry) and at least one action step", section),
				Location: loc(i+1, section),
			})
			continue
		}
		if !activityHasEntryAndAction(uc.Activity) {
			out = append(out, Finding{
				RuleID:   ruleUCActPresent,
				Severity: SeverityError,
				Message:  fmt.Sprintf("%s activity diagram is structurally empty; it must contain an entry (a start node, or a timeEvent/acceptEvent node with no incoming edge) and at least one action step", section),
				Location: loc(i+1, section),
			})
		}
	}
	return out
}

// activityHasEntryAndAction reports whether a diagram has an ENTRY and at least one
// action. An entry is a literal `start` node OR a UML event node (timeEvent /
// acceptEvent) with no incoming edge — the standard alternative ingress for a
// scheduled or message-driven use case (2026-07-30 callchain-realization). Requiring a
// literal start node would have made every event-triggered use case fail this gate
// before the CC-* correspondence family could ever evaluate its diagram.
func activityHasEntryAndAction(a *ActivityDiagram) bool {
	incoming := make(map[string]int, len(a.Nodes))
	for _, e := range a.Edges {
		incoming[e.To]++
	}
	hasEntry, hasAction := false, false
	for _, n := range a.Nodes {
		switch n.Kind {
		case nodeStart:
			hasEntry = true
		case kindTimeEvent, kindAcceptEvent:
			if incoming[n.ID] == 0 {
				hasEntry = true
			}
		case nodeAction:
			hasAction = true
		}
	}
	return hasEntry && hasAction
}

// ucGuardLabel — UC-GUARD-LABEL (error). Twin of the app-side write-path block: a
// guardedFlow edge (the outgoing edge of a decision) must carry non-empty guard text — an
// unlabeled guard makes the branch condition unreadable. Plain controlFlow edges carry no
// guard and are unaffected.
func ucGuardLabel(c CoreUseCases) []Finding {
	var out []Finding
	for i, d := range c.Decisions {
		uc := d.UseCase
		if uc.Activity == nil {
			continue
		}
		section := fmt.Sprintf("use case %d (%s)", i+1, uc.Name)
		for _, e := range uc.Activity.Edges {
			if e.Kind == edgeGuardedFlow && strings.TrimSpace(e.Guard) == "" {
				out = append(out, Finding{
					RuleID:   ruleUCGuardLabel,
					Severity: SeverityError,
					Message:  fmt.Sprintf("%s has a guardedFlow edge %s→%s with empty guard text; a guarded branch must carry a non-empty guard label", section, e.From, e.To),
					Location: loc(i+1, section),
				})
			}
		}
	}
	return out
}

// variationRef — UC-VARIATION-REF (error). Twin of systemdesign.variationRefFindings.
// variationOf, when set, must resolve to an existing use-case id whose target is CORE. A
// nonCore use case must carry a variationOf AND a non-empty rejectionReason. A core use
// case must NOT carry a variationOf (it is the base, not a permutation).
func variationRef(c CoreUseCases) []Finding {
	coreIDs := coreUseCaseIDs(c)
	var out []Finding
	for i, d := range c.Decisions {
		out = append(out, variationRefForDecision(d, i, coreIDs)...)
	}
	return out
}

func coreUseCaseIDs(c CoreUseCases) map[string]bool {
	ids := map[string]bool{}
	for _, d := range c.Decisions {
		if d.UseCase.Classification == classCore {
			ids[d.UseCase.ID] = true
		}
	}
	return ids
}

func variationRefForDecision(d UseCaseDecision, i int, coreIDs map[string]bool) []Finding {
	uc := d.UseCase
	label := uc.Name
	if label == "" {
		label = fmt.Sprintf("use case %d", i+1)
	}
	location := loc(i+1, "use case "+label)
	if uc.Classification == classCore {
		if uc.VariationOf != nil && strings.TrimSpace(*uc.VariationOf) != "" {
			return []Finding{{
				RuleID:   ruleUCVariationRef,
				Severity: SeverityError,
				Message:  fmt.Sprintf("core use case %q declares a variationOf (%q); a core use case is a base, not a variation — clear variationOf or reclassify it nonCore", label, *uc.VariationOf),
				Location: location,
			}}
		}
		return nil
	}
	return nonCoreVariationFindings(uc, label, location, d.RejectionReason, coreIDs)
}

func nonCoreVariationFindings(uc UseCase, label string, location *Location, rejectionReason string, coreIDs map[string]bool) []Finding {
	var out []Finding
	switch {
	case uc.VariationOf == nil || strings.TrimSpace(*uc.VariationOf) == "":
		out = append(out, Finding{
			RuleID:   ruleUCVariationRef,
			Severity: SeverityError,
			Message:  fmt.Sprintf("nonCore use case %q has no variationOf; a nonCore use case must link to the core use case it permutes", label),
			Location: location,
		})
	case !coreIDs[*uc.VariationOf]:
		out = append(out, Finding{
			RuleID:   ruleUCVariationRef,
			Severity: SeverityError,
			Message:  fmt.Sprintf("nonCore use case %q has variationOf %q, which does not resolve to an existing CORE use case", label, *uc.VariationOf),
			Location: location,
		})
	}
	if strings.TrimSpace(rejectionReason) == "" {
		out = append(out, Finding{
			RuleID:   ruleUCVariationRef,
			Severity: SeverityError,
			Message:  fmt.Sprintf("nonCore use case %q has an empty rejectionReason; state why it is not core", label),
			Location: location,
		})
	}
	return out
}

// ===================== single-artifact twins =====================

// volAxisExplicit — VOL-AXIS-EXPLICIT (error). Twin of the app-side RequireModelFields
// axis-presence block: every volatility must explicitly declare its axis. An absent axis
// decodes to "" on the structural model (the app's ordinal enum would silently default it
// to AxisSameCustomerOverTime). Distinct from VOL-AXIS, which checks that the SET of
// volatilities spans BOTH axes.
func volAxisExplicit(v Volatilities) []Finding {
	var out []Finding
	for i, vol := range v.Items {
		section := fmt.Sprintf("volatility %d (%s)", i+1, vol.Name)
		switch vol.Axis {
		case "":
			out = append(out, Finding{
				RuleID:   ruleVolAxisExplicit,
				Severity: SeverityError,
				Message:  fmt.Sprintf("%s has no axis; every volatility must explicitly declare its axis (sameCustomerOverTime|allCustomersAtOneTime)", section),
				Location: loc(i+1, section),
			})
		case axisSameCustomerOverTime, axisAllCustomersAtOneTime:
		default:
			out = append(out, Finding{
				RuleID:   ruleVolAxisExplicit,
				Severity: SeverityError,
				Message:  fmt.Sprintf("%s has an unrecognized axis %q; use one of sameCustomerOverTime|allCustomersAtOneTime", section, vol.Axis),
				Location: loc(i+1, section),
			})
		}
	}
	return out
}

// stdStatusExplicit — STD-STATUS-EXPLICIT (error). Twin of the app-side
// RequireModelFields status-presence block: every standard-check item must explicitly
// emit its status. An absent status decodes to "" here (the app's ordinal enum would
// silently default it to CheckPass — a failing/waived guideline masquerading as passed).
func stdStatusExplicit(sc StandardCheck) []Finding {
	var out []Finding
	for i, item := range sc.Items {
		section := fmt.Sprintf("checklist item %d (%s %s)", i+1, item.Section, item.Guideline)
		switch item.Status {
		case "":
			out = append(out, Finding{
				RuleID:   ruleStdStatusExplicit,
				Severity: SeverityError,
				Message:  fmt.Sprintf("%s has no status; every standard-check item must explicitly emit its status (pass|waived|fail)", section),
				Location: loc(i+1, section),
			})
		case checkPass, checkWaived, checkFail:
		default:
			out = append(out, Finding{
				RuleID:   ruleStdStatusExplicit,
				Severity: SeverityError,
				Message:  fmt.Sprintf("%s has an unrecognized status %q; use one of pass|waived|fail", section, item.Status),
				Location: loc(i+1, section),
			})
		}
	}
	return out
}

// stdFailOpen — STD-FAIL-OPEN (error). Twin of the app-side AdvancePhase gate: a
// committed standard check must not carry a failing item. Where the app refuses to SEAL
// the phase over an open failure (ignoring acknowledgeStale), methodcheck fails the
// verdict whenever a committed StandardCheck carries a fail item — the design cannot be
// sealed over an open failure; fix the guideline or waive it with justification.
func stdFailOpen(sc StandardCheck) []Finding {
	var out []Finding
	for i, item := range sc.Items {
		if item.Status != checkFail {
			continue
		}
		section := fmt.Sprintf("checklist item %d (%s %s)", i+1, item.Section, item.Guideline)
		out = append(out, Finding{
			RuleID:   ruleStdFailOpen,
			Severity: SeverityError,
			Message:  fmt.Sprintf("%s is marked fail; a committed standard check must not carry a failing item — the design phase cannot be sealed over an open failure (fix the guideline or waive it with a justification)", section),
			Location: loc(i+1, section),
		})
	}
	return out
}

// glossFourQCategories is the closed Four-Questions category set (ch. 4).
var glossFourQCategories = map[string]bool{"Who": true, "What": true, "How": true, "Where": true}

// glossFourQ — GLOSS-FOURQ. Twin of systemdesign.glossaryFourQFindings. ERROR: a term
// whose category is not one of the four canonical values. WARNING: no term covers one of
// Who / What / How / Where (the Four Questions each want at least one term).
func glossFourQ(g Glossary) []Finding {
	var out []Finding
	counts := map[string]int{}
	for i, it := range g.Items {
		cat := strings.TrimSpace(it.Category)
		if !glossFourQCategories[cat] {
			out = append(out, Finding{
				RuleID:   ruleGlossFourQ,
				Severity: SeverityError,
				Message:  fmt.Sprintf("glossary term %q has non-canonical category %q; use one of Who|What|How|Where", it.Term, it.Category),
				Location: loc(i+1, "glossary term "+it.Term),
			})
			continue
		}
		counts[cat]++
	}
	for _, cat := range []string{"Who", "What", "How", "Where"} {
		if counts[cat] == 0 {
			out = append(out, Finding{
				RuleID:   ruleGlossFourQ,
				Severity: SeverityWarning,
				Message:  fmt.Sprintf("no glossary term covers the %q question; the Four Questions each want at least one term", cat),
				Location: loc(0, "glossary"),
			})
		}
	}
	return out
}

// srIDUnique — SR-ID-UNIQUE (error). Twin of systemdesign.scrubbedIDFindings. Every
// scrubbed requirement must carry a non-empty, unique id and a non-empty statement.
func srIDUnique(sr ScrubbedRequirements) []Finding {
	var out []Finding
	seen := map[string]bool{}
	for i, it := range sr.Items {
		out = append(out, srIDUniqueForItem(it, i, seen)...)
	}
	return out
}

func srIDUniqueForItem(it Requirement, i int, seen map[string]bool) []Finding {
	var out []Finding
	section := fmt.Sprintf("requirement %d", i+1)
	id := strings.TrimSpace(it.ID)
	switch {
	case id == "":
		out = append(out, Finding{
			RuleID:   ruleSRIDUnique,
			Severity: SeverityError,
			Message:  fmt.Sprintf("scrubbed requirement %d has an empty id; every requirement needs a stable non-empty id", i+1),
			Location: loc(i+1, section),
		})
	case seen[id]:
		out = append(out, Finding{
			RuleID:   ruleSRIDUnique,
			Severity: SeverityError,
			Message:  fmt.Sprintf("scrubbed requirement id %q is duplicated; requirement ids must be unique", id),
			Location: loc(i+1, section),
		})
	default:
		seen[id] = true
	}
	if strings.TrimSpace(it.Statement) == "" {
		out = append(out, Finding{
			RuleID:   ruleSRIDUnique,
			Severity: SeverityError,
			Message:  fmt.Sprintf("scrubbed requirement %q has an empty statement", it.ID),
			Location: loc(i+1, section),
		})
	}
	return out
}

// opcCanonicalTopics maps a canonical ch.5 operational-concept topic to the substrings
// that evidence it appears among decisions[].topic.
var opcCanonicalTopics = []struct {
	name  string
	needs []string
}{
	{"topology", []string{"topology"}},
	{"sync/queued", []string{"sync", "queued"}},
	{"layering style", []string{"layering"}},
	{"state handling", []string{"state"}},
}

// opcTopicCoverage — OPC-TOPIC-COVERAGE (info). Twin of systemdesign.opcTopicFindings.
// Nudge when a canonical ch.5 topic (topology, sync/queued, layering style, state
// handling) is absent from decisions[].topic.
func opcTopicCoverage(o OperationalConcepts) []Finding {
	var lowered []string
	for _, d := range o.Decisions {
		lowered = append(lowered, strings.ToLower(d.Topic))
	}
	joined := strings.Join(lowered, " | ")
	var out []Finding
	for _, t := range opcCanonicalTopics {
		if topicCovered(joined, t.needs) {
			continue
		}
		out = append(out, Finding{
			RuleID:   ruleOPCTopicCoverage,
			Severity: SeverityInfo,
			Message:  fmt.Sprintf("no operational-concept decision addresses %q; ch.5 expects topology, sync/queued, layering style, and state handling to be decided", t.name),
			Location: loc(0, "operational concepts"),
		})
	}
	return out
}

func topicCovered(joined string, needs []string) bool {
	for _, n := range needs {
		if strings.Contains(joined, n) {
			return true
		}
	}
	return false
}

// ===================== shared helpers =====================

// componentName picks a human-readable label for a component in finding messages,
// preferring the name, then the id, then a positional fallback.
func componentName(c Component, i int) string {
	if strings.TrimSpace(c.Name) != "" {
		return c.Name
	}
	if strings.TrimSpace(c.ID) != "" {
		return c.ID
	}
	return fmt.Sprintf("component %d", i+1)
}

// viewLabel picks a human-readable name for a dynamic view in finding messages: its
// title, else its key, else its use-case id.
func viewLabel(dv DynamicView) string {
	switch {
	case strings.TrimSpace(dv.Title) != "":
		return dv.Title
	case strings.TrimSpace(dv.Key) != "":
		return dv.Key
	default:
		return dv.UseCaseID
	}
}

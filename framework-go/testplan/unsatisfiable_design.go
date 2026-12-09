package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// ---- ArchitectureScope: the drawn ops of the System ----

// architectureFindings is Unsatisfiable at ArchitectureScope, over the drawn scenarios (drawnInput:
// every uncontracted component but a Resource stands as a component with no op, so every drawn call is a
// stimulus). An op is classified by AccessOf: a declared op by its contract, a drawn Manager op by its
// drawn call chain, any other drawn op by its name and layer. A declared op is judged at its contract
// record, so here only drawn ops raise OBS-E, and only an uncontracted component raises PRE-E.
func architectureFindings(p design) []Finding {
	sys, committed, err := p.System()
	if err != nil {
		return []Finding{underivable("the architecture", err)}
	}
	if !committed {
		return nil
	}
	mc := p.managerChains()
	if !mc.derive() {
		return []Finding{underivable("the architecture", mc.err)}
	}
	g := p.chains()
	var fs []Finding
	for _, c := range byID(slices.Clone(sys.Components)) {
		if strings.EqualFold(c.Kind, "resource") {
			continue
		}
		scns := scenario.ForComponentAs(mc.scns, c.ID, strings.EqualFold(c.Kind, "client"))
		fs = append(fs, runAsFindings(p, sys, mc.in, mc.scns, c.ID, authorizes(c.Kind))...)
		if strings.EqualFold(c.Kind, "client") {
			continue // a Client's duty is its replies, which no drawing states; its labels are SYS-CLIENT-OP-LABEL's
		}
		fs = append(fs, proseFindings(mc, scns)...)
		if strings.EqualFold(c.Kind, "engine") {
			continue // an Engine holds no state
		}
		fs = append(fs, drawnFindings(p, mc, sys, g, c, scns)...)
	}
	return Merge(fs)
}

// proseFindings is one finding per projected stimulus that resolves no op and whose drawn call's label
// leads with no operation name (prose): the stimulus carries no op, so nothing about it can be asserted.
// The labels partition: a label leading with op names is CONTRACT-LABEL-OP's (a name no contract declares) and,
// at a contract record, CodeUnresolvedOp's; a prose label, which CONTRACT-LABEL-OP leaves alone, is this gate's.
func proseFindings(mc *managerChains, scns []scenario.Scenario) []Finding {
	var fs []Finding
	for _, sn := range scns {
		for _, st := range sn.Stimuli {
			if len(mc.callOps(st)) > 0 {
				continue
			}
			call, _ := drawnCall(mc.sys, st.Input.Call)
			at := ViewLocus{UseCase: sn.UseCase, Node: st.Node}
			relabel, more, placeholder := relabelRemedies(mc.p, mc, at, st.Input.Call, call)
			fs = append(fs, viewFinding(DISCE, CodeProseLabel, at, fmt.Sprintf(
				"the call %s→%s is %s, which names no operation: its stimulus carries no op, so nothing about it can be asserted%s", call.From, call.To, labelled(call), relabelAdvice(placeholder)),
				relabel, more...))
		}
	}
	return fs
}

// labelled renders a drawn call's label for a finding's message ("labelled \"reads the list back\""): it
// shows the label to the reader and judges nothing (gate 7).
func labelled(call methodcheck.TraceCall) string { return fmt.Sprintf("labelled %q", call.Label) }

// relabelRemedies is one Relabel of the drawn call (provenance) per op its callee's contracts declare,
// ranked (Relabel): first the ops whose name matches a name the label leads with (OpNames), then the ops
// whose access matches the drawn classification of the first such name (accessOf: a Manager's by its
// drawn chain, any other by its name and layer), then the ops the use case draws into the callee at no
// call (a call into a component already drawn naming an op is not the one this call names), then the
// rest, each tier in declaration order. The label is never read as prose (gate 7): a label that leads
// with no op name ranks by the drawing alone. A callee that declares no op is offered the name the label
// leads with, else the ops other calls draw into it (those its use case draws at no call first), else the
// placeholder "Operation", and then placeholder is true. mc may be nil.
func relabelRemedies(p design, mc *managerChains, at ViewLocus, provenance string, call methodcheck.TraceCall) (first AmendView, more []AmendView, placeholder bool) {
	names, placeholder := relabelNames(p, mc, at.UseCase, call)
	rs := make([]AmendView, 0, len(names))
	for _, n := range names {
		rs = append(rs, AmendView{UseCase: at.UseCase, Node: at.Node, Change: Relabel{Call: provenance, Op: n}})
	}
	return rs[0], rs[1:], placeholder
}

// relabelAdvice is what a relabel finding adds when its Relabel's op is the placeholder: nothing names the
// op, so the design must. The flag is the ranking's (relabelNames), never a reading of the label.
func relabelAdvice(placeholder bool) string {
	if !placeholder {
		return ""
	}
	return "; neither the callee's contract nor any drawn call names an op it could be, so name the op this call invokes (the remedy's \"Operation\" is a placeholder)"
}

// relabelNames is the op names relabelRemedies offers for call, drawn in use case uc, in rank order, and
// whether the one name is the placeholder "Operation" (nothing declares or draws an op into the callee).
// Never empty.
func relabelNames(p design, mc *managerChains, uc string, call methodcheck.TraceCall) ([]string, bool) {
	wants := call.OpNames()
	var ops []methodcheck.ContractOperation
	for _, sc := range contractsOf(p, call.To) {
		for _, o := range sc.Interface.Operations {
			if !slices.ContainsFunc(ops, func(x methodcheck.ContractOperation) bool { return x.Name == o.Name }) {
				ops = append(ops, o)
			}
		}
	}
	drawnHere := useCaseOpsInto(p, uc, call.To)
	switch {
	case len(ops) > 0:
		var a *Access
		if len(wants) > 0 {
			a = drawnAccess(p, mc, call.To, wants[0])
		}
		return rankOps(ops, wants, a, drawnHere), false
	case len(wants) > 0:
		return wants[:1], false
	}
	all := p.chains().drawnOpsInto(call.To)
	names := slices.DeleteFunc(slices.Clone(all), func(n string) bool { return slices.Contains(drawnHere, n) })
	names = append(names, slices.DeleteFunc(all, func(n string) bool { return !slices.Contains(drawnHere, n) })...)
	if len(names) == 0 {
		return []string{"Operation"}, true
	}
	return names, false
}

// useCaseOpsInto is the op names use case uc's views draw into component, in first-seen order.
func useCaseOpsInto(p design, uc, component string) []string {
	sys, _, err := p.System()
	if err != nil {
		return nil
	}
	var out []string
	for _, s := range useCaseSites(sys, uc) {
		if scenario.Normalize(s.call.To) != scenario.Normalize(component) {
			continue
		}
		for _, o := range s.call.OpNames() {
			if !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
	}
	return out
}

// drawnAccess is how the drawing classifies a call named name into component (accessOf of the undeclared
// name), nil when it does not decide.
func drawnAccess(p design, mc *managerChains, component, name string) *Access {
	a, src := accessOf(p, component, name, mc)
	if src == SourceUndetermined {
		return nil
	}
	return &a
}

// rankOps is the op names in rank order: name matches, then access matches (when a is decided), then the
// ops drawn (by name, under Normalize) nowhere in drawn, then the rest; stable within a tier.
func rankOps(ops []methodcheck.ContractOperation, wants []string, a *Access, drawn []string) []string {
	tier := func(o methodcheck.ContractOperation) int {
		switch {
		case slices.ContainsFunc(wants, func(w string) bool { return nameMatches(o.Name, w) }):
			return 0
		case a != nil && isWrites(*a) == isWrites(declaredAccess(o)):
			return 1
		case !slices.ContainsFunc(drawn, func(d string) bool { return scenario.Normalize(d) == scenario.Normalize(o.Name) }):
			return 2
		}
		return 3
	}
	sorted := slices.Clone(ops)
	slices.SortStableFunc(sorted, func(x, y methodcheck.ContractOperation) int { return tier(x) - tier(y) })
	names := make([]string, 0, len(sorted))
	for _, o := range sorted {
		names = append(names, o.Name)
	}
	return names
}

// nameMatches: two op names are equal under Normalize, or share their leading word (ShowList, ShowAll).
func nameMatches(a, b string) bool {
	return scenario.Normalize(a) == scenario.Normalize(b) || strings.EqualFold(leadingWord(a), leadingWord(b))
}

// leadingWord is an exported name's first word: its first rune and the runes up to the next upper case.
func leadingWord(name string) string {
	for i, r := range name {
		if i > 0 && unicode.IsUpper(r) {
			return name[:i]
		}
	}
	return name
}

// drawnFindings is OBS-E and PRE-E for one stateful component at architecture. OBS-E: a stimulated drawn
// op that AccessOf determines a write, on a surface (its own ops and those of its same-layer peers sharing
// its state) with no determined non-blocking read and no undetermined op. PRE-E (an uncontracted
// component whose chains reach a Resource): a stimulated determined read, on a surface with no write and
// no undetermined op. One finding per op, at the first view node that draws it.
func drawnFindings(p design, mc *managerChains, sys methodcheck.System, g chains, c methodcheck.Component, scns []scenario.Scenario) []Finding {
	surface := drawnSurface(p, g, mc, c)
	if slices.ContainsFunc(surface, func(so SurfaceOp) bool { return so.Undetermined }) {
		return nil // an ∃ gate never fires on what the drawing does not decide
	}
	hasRead := slices.ContainsFunc(surface, func(so SurfaceOp) bool { r, ok := so.Access.(Reads); return ok && !r.Blocking })
	hasWrite := slices.ContainsFunc(surface, func(so SurfaceOp) bool { _, ok := so.Access.(Writes); return ok })
	over := drawnState(sys, g, c)
	sites := stimulatedOps(mc, scns)
	var fs []Finding
	if !hasRead {
		fs = drawnNoReader(p, mc, c, sites, over)
	}
	read := slices.IndexFunc(sites, func(s drawnSite) bool {
		a, src := accessOf(p, c.ID, s.op, mc)
		return src != SourceUndetermined && !isWrites(a)
	})
	if read >= 0 && !hasWrite && len(contractsOf(p, c.ID)) == 0 && len(g.resourcesFrom(c.ID)) > 0 {
		fs = append(fs, drawnNoWriter(sites[read], over, c))
	}
	return fs
}

// drawnNoReader is OBS-E at architecture: each site that is a drawn op its chain or name determines a
// write, on a surface with no non-blocking read. A declared op is its contract record's.
func drawnNoReader(p design, mc *managerChains, c methodcheck.Component, sites []drawnSite, over string) []Finding {
	var fs []Finding
	for _, s := range sites {
		if a, src := accessOf(p, c.ID, s.op, mc); src == SourceDrawn && isWrites(a) {
			fs = append(fs, viewFinding(OBSE, CodeObsNoReader, s.at, fmt.Sprintf(
				"the drawn %s into %s writes, and no non-blocking read is drawn into %s or a same-layer peer sharing its state", s.op, c.ID, c.ID),
				AmendView{UseCase: s.at.UseCase, Node: s.at.Node, Change: DrawRead{Into: c.ID, Over: over}}))
		}
	}
	return fs
}

// drawnNoWriter is PRE-E at architecture: the stateful component's stimulated read s has no drawn writer.
func drawnNoWriter(s drawnSite, over string, c methodcheck.Component) Finding {
	return viewFinding(PREE, CodePreNoWriter, s.at, fmt.Sprintf(
		"the drawn %s reads %s, and no write is drawn into %s or a same-layer peer sharing its state", s.op, over, c.ID),
		AmendView{UseCase: s.at.UseCase, Node: s.at.Node, Change: DrawWriter{Into: c.ID, Over: over}})
}

// drawnSite is a drawn op and the first view node that draws it.
type drawnSite struct {
	op string
	at ViewLocus
}

// stimulatedOps is each op the projected stimuli call (callOps: the resolved op, else the ops the drawn
// call's label leads with), once, at the first node that calls it, in scenario then step order.
func stimulatedOps(mc *managerChains, scns []scenario.Scenario) []drawnSite {
	var out []drawnSite
	seen := map[string]bool{}
	for _, sn := range scns {
		for _, st := range sn.Stimuli {
			for _, op := range mc.callOps(st) {
				if !seen[op] {
					seen[op] = true
					out = append(out, drawnSite{op: op, at: ViewLocus{UseCase: sn.UseCase, Node: st.Node}})
				}
			}
		}
	}
	return out
}

// drawnSurface is a component's surface at architecture: its ops (declared, then drawn), then those of
// each same-layer peer that shares its state (by id).
func drawnSurface(p design, g chains, mc *managerChains, self methodcheck.Component) []SurfaceOp {
	out := peerSurfaceOps(p, g, mc, self, map[string]bool{})
	for _, c := range byID(g.sharingPeers(self)) {
		out = append(out, peerSurfaceOps(p, g, mc, c, map[string]bool{})...)
	}
	return out
}

// drawnState names a component's state for a remedy: the first Resource its chains reach, by id, else
// the component itself.
func drawnState(sys methodcheck.System, g chains, c methodcheck.Component) string {
	var ids []string
	for k := range g.resourcesFrom(c.ID) {
		if r, ok := findComponent(sys, k); ok {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return c.ID
	}
	slices.Sort(ids)
	return ids[0]
}

// viewCallsAt is the calls use case uc's dynamic view draws at node, in view order.
func viewCallsAt(sys methodcheck.System, uc, node string) []methodcheck.TraceCall {
	var out []methodcheck.TraceCall
	for _, v := range sys.DynamicViews {
		if v.UseCaseID != uc {
			continue
		}
		for _, st := range v.Steps {
			if st.ActivityNodeID == node {
				out = append(out, st.Calls...)
			}
		}
	}
	return out
}

// ---- RUNAS-E: an actor's act with no actor ----

// runAsFindings is one RUNAS-E per use-case node that opens a chain reaching a stimulus into component
// key (of the full scenarios all) that resolves no actor (actorless): its test would run as nobody. Only a
// callee that authorizes its caller (a Manager or a Client: authorizing) needs a principal. The finding is
// at the node of the act (or the Client's call) that opened the chain, so a stimulus behind a Client
// (a call, whose actor it inherits) is reported where the cure is, never as an underivable witness.
func runAsFindings(p design, sys methodcheck.System, in scenario.Input, all []scenario.Scenario, key string, authorizing bool) []Finding {
	if !authorizing {
		return nil
	}
	var out []Finding
	for _, h := range actorless(sys, all, key) {
		out = append(out, runAsFinding(p, in, h))
	}
	return Merge(out)
}

// actorlessHit is a stimulus that resolves no actor, and the stimulus that opened its chain.
type actorlessHit struct {
	uc         string
	st, opener scenario.Stimulus
}

// actorless is every stimulus into component key (by Normalize, as ForComponentAs projects) that resolves
// no actor in a chain an actor's act (an event's sender's too) or a Client's call opened (openerOf). A
// chain a timer opens runs as no actor by design.
func actorless(sys methodcheck.System, all []scenario.Scenario, key string) []actorlessHit {
	k := scenario.Normalize(key)
	var out []actorlessHit
	for _, sn := range all {
		for i, st := range sn.Stimuli {
			if st.Input.To != k || len(originators(st)) > 0 {
				continue
			}
			if j, ok := openerOf(sys, sn.Stimuli, i); ok {
				out = append(out, actorlessHit{uc: sn.UseCase, st: st, opener: sn.Stimuli[j]})
			}
		}
	}
	return out
}

// openerOf is the stimulus that opened the chain stimulus i is on: the nearest act at or before it
// (actorOriginated: an acceptEvent too, whose sender is an originating party, SPEC §5.4), else the first
// call from a Client (a Client-rooted chain). False for a stimulus on a chain a timer opened (it runs as no
// actor by design: a principal of the harness's own, RUNAS-E/platform), or on one neither an act nor a
// Client opened.
func openerOf(sys methodcheck.System, stims []scenario.Stimulus, i int) (int, bool) {
	for j := i; j >= 0; j-- {
		switch ev := stims[j].Input; {
		case ev.Kind == "timeEvent":
			return 0, false
		case actorOriginated(ev):
			return j, true
		}
	}
	for j := 0; j <= i; j++ {
		if c, ok := findComponent(sys, stims[j].Input.From); ok && isKind(c, "client") {
			return j, true
		}
	}
	return 0, false
}

// runAsFinding is the RUNAS-E of one actorless stimulus, at the node that opened its chain. When the
// node's lane names a person or an agent of the use case (laneActor over linkable), the use case owns it
// and links that actor. Otherwise the drawing owns it (drawActorFinding). A use case with no such actor is
// the use case's to cure (LinkActor names none, which no tool can apply). An acceptEvent's sender is
// eventSenderFinding's.
func runAsFinding(p design, in scenario.Input, h actorlessHit) Finding {
	node := h.opener.Node
	msg := fmt.Sprintf("node %s of %s opens a chain that reaches %s, but no actor is linked to it or draws it: its test would run as nobody", node, h.uc, h.st.Input.To)
	actors := useCaseActors(p)[h.uc]
	if h.opener.Input.Kind == "acceptEvent" {
		return eventSenderFinding(p, in, h, actors, msg)
	}
	people := linkable(actors)
	actor := laneActor(in, people, h.uc, node)
	if actor != "" || len(people) == 0 {
		return useCaseFinding(RUNASE, CodeRunAsNoActor, UseCaseLocus{UseCase: h.uc, Node: node}, msg,
			AmendUseCase{UseCase: h.uc, Node: node, Change: LinkActor{Actor: actor}})
	}
	return drawActorFinding(h, people, msg)
}

// linkable is the actors a node may be linked to: every one but a system actor, which is a lane by its
// role alone (UC-SYSTEM-ACTOR).
func linkable(actors []methodcheck.Actor) []methodcheck.Actor {
	return slices.DeleteFunc(slices.Clone(actors), func(a methodcheck.Actor) bool { return a.Kind == "system" })
}

// drawActorFinding is the drawing's RUNAS-E: the view draws the act from no actor the use case names, and
// the remedy draws it from one of people (one alternative per actor; people is not empty).
func drawActorFinding(h actorlessHit, people []methodcheck.Actor, msg string) Finding {
	node := h.opener.Node
	rs := make([]AmendView, 0, len(people))
	for _, a := range people {
		rs = append(rs, AmendView{UseCase: h.uc, Node: node, Change: DrawActorAct{Actor: a.ID}})
	}
	return viewFinding(RUNASE, CodeRunAsNoActor, ViewLocus{UseCase: h.uc, Node: node}, msg, rs[0], rs[1:]...)
}

// eventSenderFinding is the RUNAS-E of a chain an actorless acceptEvent opened. It links the person or agent
// the event's lane names. Otherwise the sender is an external party, which the use case declares
// (DeclareActor: a system actor, a lane by its role, never linked), named as the system actor the lane
// names, else the event's caller when the view draws one nobody is, else the lane. A system enters through
// a machine Client only (UC-SYSTEM-ACTOR): a sender drawn calling a browser surface is a person, so
// DeclareActor is unavailable and the drawing owns the finding (drawActorFinding over the people).
// Redrawing that browser call into a machine Client is no coherent change: it would leave the browser
// Client's chain drawn from no one (CONTRACT-OP-REACHED, CONTRACT-CLIENT-OPS) or label the machine Client
// with the browser's ops (CONTRACT-LABEL-OP).
func eventSenderFinding(p design, in scenario.Input, h actorlessHit, actors []methodcheck.Actor, msg string) Finding {
	node := h.opener.Node
	at := UseCaseLocus{UseCase: h.uc, Node: node}
	lane := laneOf(in, h.uc, node)
	named := func(a methodcheck.Actor) bool {
		return lane != "" && (scenario.Normalize(a.Role) == scenario.Normalize(lane) || scenario.Normalize(a.ID) == scenario.Normalize(lane))
	}
	people := linkable(actors)
	if i := slices.IndexFunc(people, named); i >= 0 {
		return useCaseFinding(RUNASE, CodeRunAsNoActor, at, msg, AmendUseCase{UseCase: h.uc, Node: node, Change: LinkActor{Actor: people[i].ID}})
	}
	sys, _, _ := p.System()
	sender := h.opener.Input.From
	if len(people) > 0 && senderUsesABrowser(sys, h.uc, node, sender) {
		return drawActorFinding(h, people, msg+"; the event's sender uses a browser, so it is a person")
	}
	return useCaseFinding(RUNASE, CodeRunAsNoActor, at, msg+"; the event's sender is no actor of the use case",
		AmendUseCase{UseCase: h.uc, Node: node, Change: senderDeclaration(p, sys, actors, named, lane, node, sender)})
}

// senderDeclaration is the DeclareActor of an event's sender (eventSenderFinding).
func senderDeclaration(p design, sys methodcheck.System, actors []methodcheck.Actor, named func(methodcheck.Actor) bool, lane, node, sender string) DeclareActor {
	id, role := methodcheck.Slug(lane), lane
	if i := slices.IndexFunc(actors, named); i >= 0 {
		id, role = actors[i].ID, actors[i].Role
	} else if sender != "" && strayCaller(p, sys)(sender) {
		id = sender
	}
	if id == "" {
		id = methodcheck.Slug(node + " sender")
	}
	if role == "" {
		role = id
	}
	return DeclareActor{Actor: id, Role: role}
}

// senderUsesABrowser: use case uc's views draw sender calling a browser surface at node.
func senderUsesABrowser(sys methodcheck.System, uc, node, sender string) bool {
	return sender != "" && slices.ContainsFunc(viewCallsAt(sys, uc, node), func(c methodcheck.TraceCall) bool {
		to, ok := findComponent(sys, c.To)
		return c.From == sender && ok && isBrowserSurface(to)
	})
}

// actorOriginated: an actor's act opens the stimulus. A component's call, a timer, and a decision (or
// switch) nobody is recorded as taking are not an actor's.
func actorOriginated(ev scenario.InputEv) bool {
	switch ev.Kind {
	case "call", "timeEvent", "decision", "switch":
		return false
	}
	return true
}

// laneActor is the actor the node's lane names (by role or id), else the use case's only actor, else ""
// (the use case links none: the owner picks).
func laneActor(in scenario.Input, actors []methodcheck.Actor, uc, node string) string {
	lane := scenario.Normalize(laneOf(in, uc, node))
	for _, a := range actors {
		if lane != "" && (scenario.Normalize(a.Role) == lane || scenario.Normalize(a.ID) == lane) {
			return a.ID
		}
	}
	if len(actors) == 1 {
		return actors[0].ID
	}
	return ""
}

// laneOf is the lane (RoleName) of node in use case uc's activity diagram, "" when there is none.
func laneOf(in scenario.Input, uc, node string) string {
	for _, d := range in.Diagrams {
		if d.UseCaseID != uc {
			continue
		}
		if i := slices.IndexFunc(d.Nodes, func(n scenario.Node) bool { return n.ID == node }); i >= 0 {
			return d.Nodes[i].RoleName
		}
	}
	return ""
}

// useCaseActors is every committed use case's actors, by use-case id.
func useCaseActors(p design) map[string][]methodcheck.Actor {
	out := map[string][]methodcheck.Actor{}
	for _, s := range p.Slots {
		if s.Kind != 4 || s.Status != 2 || len(s.Model) == 0 {
			continue
		}
		var cu methodcheck.CoreUseCases
		if json.Unmarshal(s.Model, &cu) != nil {
			continue
		}
		for _, d := range cu.Decisions {
			out[d.UseCase.ID] = d.UseCase.Actors
		}
	}
	return out
}

// ---- VALUE: a schema of the contract that admits no value ----

// valueFindings is, per op of the contract, one finding when a parameter or result schema admits no
// value anywhere in it (a dead part, optional members included: CodeValueAdmitsNone), and one when a
// schema cannot be read at all (an unknown $def, malformed JSON: CodeValueSchemaInvalid). Both are the
// contract's defects, not the generator's; a value the generator merely cannot spell is reported by the
// witness (CodeValuePlatform).
func valueFindings(key string, sc methodcheck.ServiceContract) []Finding {
	var fs []Finding
	for _, op := range sc.Interface.Operations {
		dead, invalid, recursive := judgeSchemas(key, sc, op)
		at := ContractLocus{Contract: key, Op: op.Name}
		if len(recursive) > 0 {
			fs = append(fs, platformFinding(VALUE, CodeValuePlatform, at,
				op.Name+": a hole schema cannot inline a recursive $def: "+strings.Join(recursive, "; "), PlatformGap{Capability: "recursive-schema"}))
		}
		if len(invalid.rs) > 0 {
			fs = append(fs, contractFinding(VALUE, CodeValueSchemaInvalid, at, DetailedDesign{Component: key},
				op.Name+": the schema cannot be read: "+strings.Join(invalid.where, "; "), invalid.rs[0], invalid.rs[1:]...))
		}
		if len(dead.rs) > 0 {
			fs = append(fs, contractFinding(VALUE, CodeValueAdmitsNone, at, DetailedDesign{Component: key},
				op.Name+": no value satisfies "+strings.Join(dead.where, ", "), dead.rs[0], dead.rs[1:]...))
		}
	}
	return fs
}

// schemaJudgement is the remedies for one op's schemas of one kind of defect, and where each sits.
type schemaJudgement struct {
	rs    []AmendContract
	where []string
}

func (j *schemaJudgement) add(r AmendContract, where ...string) {
	j.rs = append(j.rs, r)
	j.where = append(j.where, where...)
}

// judgeSchemas is, for one op, a WidenParam per parameter and a WidenResult for a result whose schema has
// a dead part (dead) or cannot be read (invalid); and where a schema reaches a recursive $def, which the
// platform's hole schemas cannot inline (recursive: the platform's gap, not the contract's).
func judgeSchemas(key string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation) (dead, invalid schemaJudgement, recursive []string) {
	judge := func(raw json.RawMessage, at string, change ContractChange) {
		r := AmendContract{Contract: key, Op: op.Name, Change: change}
		parts, err := deadPartsOf(sc, raw, at)
		var rec ErrRecursiveSchema
		switch {
		case errors.As(err, &rec):
			recursive = append(recursive, at+": "+err.Error())
		case err != nil:
			invalid.add(r, at+": "+err.Error())
		case len(parts) > 0:
			dead.add(r, parts...)
		}
	}
	for _, prm := range op.Params {
		judge(prm.Schema, prm.Name, WidenParam{Param: prm.Name})
	}
	if hasResult(op) {
		judge(op.Result, "result", WidenResult{})
	}
	return dead, invalid, recursive
}

// deadPartsOf is the parts of a schema of contract sc (inlined) that admit no value, by path from at; the
// error is a schema that cannot be inlined.
func deadPartsOf(sc methodcheck.ServiceContract, raw json.RawMessage, at string) ([]string, error) {
	v, err := inlineDecoded(sc.Defs, raw)
	if err != nil {
		return nil, err
	}
	return deadParts(v, at), nil
}

// deadParts is the schema itself when it admits no value (admitsNoValue), else the dead parts of its
// members (every one, optional included), its items and its map values.
func deadParts(v any, at string) []string {
	if admitsNoValue(v) {
		return []string{at}
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var out []string
	props, _ := m["properties"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(props)) {
		out = append(out, deadParts(props[name], at+"."+name)...)
	}
	if items, ok := m["items"]; ok {
		out = append(out, deadParts(items, at+"[]")...)
	}
	if ap, ok := m["additionalProperties"].(map[string]any); ok {
		out = append(out, deadParts(ap, at+".*")...)
	}
	return out
}

// admitsNoValue: no JSON value satisfies the schema (inlined). The schema false; an enum none of whose
// members has the schema's type; a choice every branch of which admits none; bounds that cross (minimum
// over maximum, minLength over maxLength, minItems over maxItems); an array that needs an item none can
// be; an object with a required member that admits none.
func admitsNoValue(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return v == false
	}
	if _, pinned := m["const"]; pinned {
		return false
	}
	if e, ok := enumMembers(m); ok {
		return len(e) == 0
	}
	if bs := branches(m); len(bs) > 0 {
		return !slices.ContainsFunc(bs, func(b any) bool { return !admitsNoValue(b) })
	}
	return typedAdmitsNoValue(m)
}

// typedAdmitsNoValue is admitsNoValue by the schema's type (witnessType).
func typedAdmitsNoValue(m map[string]any) bool {
	switch witnessType(m) {
	case "integer", "number":
		return crossed(m, "minimum", "maximum")
	case "string":
		return crossed(m, "minLength", "maxLength")
	case "array":
		lo, _ := number(m["minItems"])
		items, has := m["items"]
		return crossed(m, "minItems", "maxItems") || (lo >= 1 && has && admitsNoValue(items))
	case "object":
		props, _ := m["properties"].(map[string]any)
		required, _ := m["required"].([]any)
		return slices.ContainsFunc(required, func(r any) bool {
			name, _ := r.(string)
			p, has := props[name]
			return has && admitsNoValue(p)
		})
	}
	return false
}

// crossed: both bounds are set and the lower exceeds the upper.
func crossed(m map[string]any, lo, hi string) bool {
	l, okL := number(m[lo])
	h, okH := number(m[hi])
	return okL && okH && l > h
}

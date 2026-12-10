package scenario

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Derive enumerates every scenario of every diagram in in, sorted by ID.
// Errors only on malformed input (unknown node kind, edge to unknown node, duplicate node id).
func Derive(in Input) ([]Scenario, error) {
	r, err := DeriveReport(in)
	return r.Scenarios, err
}

// DeriveReport is Derive plus the design facts the derivation established: the
// use cases whose start family it dropped (Amendment A3). Ids number the KEPT
// paths of a use case in canonical order, so a dropped path leaves no gap.
func DeriveReport(in Input) (Report, error) {
	in = indexed(in)
	var r Report
	diagrams := append([]Diagram{}, in.Diagrams...)
	sort.SliceStable(diagrams, func(i, j int) bool { return diagrams[i].UseCaseID < diagrams[j].UseCaseID })
	for _, d := range diagrams {
		kept, dropped, problems, err := deriveDiagram(in, d)
		if err != nil {
			return Report{}, err
		}
		if dropped > 0 {
			r.StartRedundant = append(r.StartRedundant, StartRedundancy{UseCase: d.UseCaseID, Dropped: dropped})
		}
		r.Scenarios = append(r.Scenarios, kept...)
		r.Problems = append(r.Problems, problems...)
	}
	sort.SliceStable(r.Scenarios, func(i, j int) bool { return r.Scenarios[i].ID < r.Scenarios[j].ID })
	sortProblems(r.Problems)
	return r, nil
}

// deriveDiagram enumerates one diagram's paths from every entry, derives each
// path's stimuli, drops a redundant start family (A3), numbers what is kept and
// reports the defects of every kept scenario (SCN-*): nothing is dropped silently.
func deriveDiagram(in Input, d Diagram) (kept []Scenario, dropped int, problems []Problem, err error) {
	g, err := buildGraph(d)
	if err != nil {
		return nil, 0, nil, err
	}
	view := viewFor(in, d.UseCaseID)
	clients := altClients(in, view)
	var cands []Scenario
	for _, entry := range g.entries() {
		ps, backs := g.elementary(entry)
		for _, rp := range append(ps, unrollOnce(ps, backs)...) {
			s := Scenario{UseCase: d.UseCaseID, Path: rp.nodes, Guards: rp.guards, Title: title(d.Title, rp.guards)}
			s.Stimuli = stimuli(in, g, d, view, clients, rp)
			cands = append(cands, s)
		}
	}
	kept, dropped = dropRedundantStart(g, cands)
	for i := range kept {
		kept[i].ID = fmt.Sprintf("%s-P%d", d.UseCaseID, i+1)
		problems = append(problems, scenarioProblems(in, g, kept[i])...)
	}
	return kept, dropped, problems, nil
}

// dropRedundantStart is Amendment A3. When a diagram has both a start node and
// an event entry, a start-family path is dropped when it carries no stimulus of
// its own: it has none at all, or its walk after start is the tail of an
// event-entry path, so every stimulus it carries that event path carries too
// (with the entry's stimulus besides). A start-family path that reaches a
// stimulus no event path reaches is kept.
func dropRedundantStart(g graph, cands []Scenario) (kept []Scenario, dropped int) {
	var events [][]string
	hasStart := false
	for _, s := range cands {
		switch g.nodes[s.Path[0]].Kind {
		case "start":
			hasStart = true
		case "timeEvent", "acceptEvent":
			events = append(events, s.Path)
		}
	}
	if !hasStart || len(events) == 0 {
		return cands, 0
	}
	for _, s := range cands {
		if g.nodes[s.Path[0]].Kind == "start" && (len(s.Stimuli) == 0 || tailOfAny(s.Path[1:], events)) {
			dropped++
			continue
		}
		kept = append(kept, s)
	}
	return kept, dropped
}

// tailOfAny reports whether tail is a suffix of some path in paths.
func tailOfAny(tail []string, paths [][]string) bool {
	for _, p := range paths {
		if len(p) >= len(tail) && slices.Equal(p[len(p)-len(tail):], tail) {
			return true
		}
	}
	return false
}

func viewFor(in Input, uc string) *View {
	for i := range in.Views {
		if in.Views[i].UseCaseID == uc {
			return &in.Views[i]
		}
	}
	return nil
}

func title(base string, guards []Guard) string {
	var gs []string
	for _, g := range guards {
		if g.Guard != "" {
			gs = append(gs, g.Guard)
		}
	}
	if len(gs) == 0 {
		return base
	}
	return base + " — " + strings.Join(gs, " · ")
}

// stimuli walks the path. At each node it opens one stimulus per dynamic-view
// call into a component (A1, callStimuli) — or, for an input-classified node
// with no such call, the single §2.2 input stimulus — then, for a sendSignal,
// attaches the reply to the actor stimuli before it (observeReply). Nothing
// attaches to a component stimulus: what a component owes comes from its
// contract, not from the diagram.
// A node visited more than once (a loop unrolled) takes, at each visit, the
// guard taken at that visit.
func stimuli(in Input, g graph, d Diagram, view *View, clients map[string]bool, rp rawPath) []Stimulus {
	w := stimulusWalk{in: in}
	guards := visitGuards(rp)
	for _, id := range rp.nodes {
		w.visit++
		n := g.nodes[id]
		cls := classify(n, in)
		guard := guards.next(id)
		evs := callStimuli(in, d, view, clients, n, guard)
		if len(evs) == 0 && cls == classInput {
			evs = []InputEv{inputEvent(in, n, guard)}
		}
		for _, ev := range evs {
			// resolved one at a time: a later call of this node inherits from the earlier ones
			w.resolveActors(&ev, n)
			w.out = append(w.out, Stimulus{Seq: len(w.out) + 1, Node: id, Input: ev})
			w.visits = append(w.visits, w.visit)
		}
		if cls == classReply {
			w.observeReply(n)
		}
	}
	w.markFinal()
	return w.out
}

// resolveActors sets ev's Actor and, when ev has alternative callers (Via) or
// inherits from a stimulus that had them, its ViaActors. With Via, Actor stays
// From's and ViaActors are the actors of every Via caller, without repeats, in
// Via order.
func (w *stimulusWalk) resolveActors(ev *InputEv, n Node) {
	ev.Actor, ev.ViaActors = w.actorsOf(ev.From, n)
	if len(ev.Via) == 0 {
		return
	}
	var all []string
	for _, caller := range ev.Via {
		actor, via := w.actorsOf(caller, n)
		for _, a := range append([]string{actor}, via...) {
			if a != "" && !slices.Contains(all, a) {
				all = append(all, a)
			}
		}
	}
	ev.ViaActors = all
}

// actorsOf is the actor, and the alternative actors, behind caller at node n:
// caller itself when it is an actor; else those of the nearest preceding
// stimulus (this node's earlier ones included) into caller; else the node's
// linked actor or decider; else the actor of the nearest preceding
// actor-originated stimulus; else none.
func (w *stimulusWalk) actorsOf(caller string, n Node) (string, []string) {
	if w.in.Actors[caller] {
		return caller, nil
	}
	if actor, via, ok := w.actorsIntoCaller(caller); ok {
		return actor, via
	}
	for _, id := range []string{n.LinkedActorID, n.DecidedBy} {
		if w.in.Actors[id] {
			return id, nil
		}
	}
	// a caller with no contract and a node with no actor of its own (a decision
	// nobody is recorded as taking): the chain is still the one the nearest
	// preceding actor-originated stimulus opened.
	if i, ok := w.lastActor(); ok && w.out[i].Input.Actor != "" {
		in := w.out[i].Input
		return in.Actor, slices.Clone(in.ViaActors)
	}
	return "", nil
}

// actorsIntoCaller is the actors of the nearest stimulus opened so far into caller.
func (w *stimulusWalk) actorsIntoCaller(caller string) (string, []string, bool) {
	key := Normalize(caller)
	if key == "" {
		return "", nil, false
	}
	for i := len(w.out) - 1; i >= 0; i-- {
		if in := w.out[i].Input; in.To == key {
			return in.Actor, slices.Clone(in.ViaActors), true
		}
	}
	return "", nil, false
}

// guardCursor hands out, per node, the guards taken there in path order: the
// i-th call of next(node) is the guard of the node's i-th visit ("" once the
// node's guards run out, e.g. a path that ends on it).
type guardCursor map[string][]string

func visitGuards(rp rawPath) guardCursor {
	c := guardCursor{}
	for _, gd := range rp.guards {
		c[gd.At] = append(c[gd.At], gd.Guard)
	}
	return c
}

func (c guardCursor) next(node string) string {
	gs := c[node]
	if len(gs) == 0 {
		return ""
	}
	c[node] = gs[1:]
	return gs[0]
}

// stimulusWalk is the state of one stimuli walk.
type stimulusWalk struct {
	in  Input
	out []Stimulus
	// visits is, per stimulus of out, the visit of its node that opened it: a node a loop
	// revisits opens its stimuli under a new visit each time.
	visits []int
	visit  int
}

// lastActor is the index of the nearest stimulus opened so far that an actor
// originates (Input.Kind != "call"); false when none is open.
func (w *stimulusWalk) lastActor() (int, bool) {
	for i := len(w.out) - 1; i >= 0; i-- {
		if w.out[i].Input.Kind != "call" {
			return i, true
		}
	}
	return 0, false
}

// actorStimuli is the stimuli a reply attaches to: the nearest actor-originated
// stimulus at index last and its alternatives, the actor-originated stimuli of the
// same visit of the same node (an alt group's calls into different clients each keep
// their own stimulus, and each client's actor is told). A reply belongs to the visit
// that reached it: an earlier visit of a node a loop revisits is not told again.
func (w *stimulusWalk) actorStimuli(last int) []*Stimulus {
	var ss []*Stimulus
	for i := 0; i <= last; i++ {
		if w.out[i].Input.Kind != "call" && w.out[i].Node == w.out[last].Node && w.visits[i] == w.visits[last] {
			ss = append(ss, &w.out[i])
		}
	}
	return ss
}

// observeReply attaches the reply of sendSignal n to the actor stimuli of the
// nearest actor-originated stimulus before it (actorStimuli). The reply is
// Immediate when that stimulus is the last one open, so no component call came
// since it. A reply before any actor stimulus answers no stimulus and attaches
// to none.
func (w *stimulusWalk) observeReply(n Node) {
	last, ok := w.lastActor()
	if !ok {
		return
	}
	r := Reply{Node: n.ID, To: n.LinkedActorID, Lane: n.RoleName, Immediate: last == len(w.out)-1, Stage: w.callNodes(last+1, len(w.out))}
	for _, st := range w.actorStimuli(last) {
		st.Replies = append(st.Replies, r)
	}
}

// callNodes is the number of component-call nodes among stimuli out[from:to]: a run of them at one node
// counted once.
func (w *stimulusWalk) callNodes(from, to int) int {
	n := 0
	for i := from; i < to; i++ {
		if i == from || w.out[i].Node != w.out[i-1].Node {
			n++
		}
	}
	return n
}

// markFinal marks the replies each actor stimulus's step settles on: those of the step's last stage, no
// component call lying between them and the next actor stimulus (or the path's end). The step's calls
// follow its alt group (the actor stimuli of one visit of its node) and run to the next actor stimulus.
func (w *stimulusWalk) markFinal() {
	for i := range w.out {
		if w.out[i].Input.Kind == "call" {
			continue
		}
		total := w.callNodes(w.stepCalls(i))
		for k := range w.out[i].Replies {
			w.out[i].Replies[k].Final = w.out[i].Replies[k].Stage == total
		}
	}
}

// stepCalls is the stimuli out[from:to] actor stimulus i's step drives: those after its alt group (the
// actor stimuli of one visit of its node) up to the next actor stimulus, or the path's end.
func (w *stimulusWalk) stepCalls(i int) (from, to int) {
	g := i
	for g+1 < len(w.out) && w.out[g+1].Input.Kind != "call" && w.out[g+1].Node == w.out[i].Node && w.visits[g+1] == w.visits[i] {
		g++
	}
	to = g + 1
	for to < len(w.out) && w.out[to].Input.Kind == "call" {
		to++
	}
	return g + 1, to
}

// callGroup is the calls of one node that land as one stimulus: a single call,
// or the calls of one alt group into the same component (A4).
type callGroup struct {
	idx   int // index of the first call, for provenance
	calls []Call
}

// altClients is, under Normalize, the components an actor calls in an alternative group of view: the
// Clients of a use case's alternative surfaces (the web app, the MCP App, ...). Each is a stimulus target
// whether or not it has a contract yet, and a call it makes is a component call: a sibling's contract
// must never decide which stimulus an act's reply answers. The shape is the layer: CC-ACTOR-EDGE
// (methodcheck) admits an actor's call only into a Client, so what an actor calls is a Client.
func altClients(in Input, view *View) map[string]bool {
	out := map[string]bool{}
	if view == nil {
		return out
	}
	for _, st := range view.Steps {
		for _, c := range st.Calls {
			if c.Alt != "" && in.Actors[c.From] && !in.Actors[c.To] {
				out[Normalize(c.To)] = true
			}
		}
	}
	return out
}

// callTarget reports whether call c opens a stimulus: its callee has a contract, or it is one of the
// view's alternative Clients (altClients), which is the target at its own node of every call into it,
// in an alternative group or not, before its contract exists (as callKind makes every call it makes a
// component call). An uncontracted Client no actor calls in an alternative group passes through, and
// the call behind it carries the actor (RUN-040).
func callTarget(in Input, clients map[string]bool, c Call) bool {
	return isComponent(in, c.To) || clients[Normalize(c.To)]
}

// callStimuli is Amendment A1/A2/A4 for node n. Every call into a component
// (callTarget) yields a stimulus into it, in call order — into the facet that declares the
// resolved op when the component's operations are published by several
// contracts (Contract.FacetOf). Calls sharing an Alt tag into the
// same component are alternatives and collapse to one stimulus whose Via lists
// the alternative callers; alternatives into different components (e.g. the
// web and MCP clients) each keep their own. Each op the call's label names (A2)
// is its own stimulus, with the call's provenance and an index suffix; a label
// naming none leaves Op "". Kind is callKind: "call" when the caller is a
// component or an alternative Client, the node's kind otherwise; a decision/switch node's guard rides on each.
func callStimuli(in Input, d Diagram, view *View, clients map[string]bool, n Node, guard string) []InputEv {
	var groups []*callGroup
	byAlt := map[string]*callGroup{}
	for i, c := range stepCalls(view, n.ID) {
		if !callTarget(in, clients, c) {
			continue
		}
		if c.Alt != "" {
			key := c.Alt + "\x00" + Normalize(c.To)
			if g, ok := byAlt[key]; ok {
				g.calls = append(g.calls, c)
				continue
			}
			g := &callGroup{idx: i, calls: []Call{c}}
			byAlt[key] = g
			groups = append(groups, g)
			continue
		}
		groups = append(groups, &callGroup{idx: i, calls: []Call{c}})
	}
	var out []InputEv
	for _, g := range groups {
		out = append(out, groupStimuli(in, d, clients, n, guard, g, stepCalls(view, n.ID))...)
	}
	return out
}

// groupStimuli expands one call group into one stimulus per resolved op, each
// on the contract that declares it (a facet of the callee, or the callee).
func groupStimuli(in Input, d Diagram, clients map[string]bool, n Node, guard string, g *callGroup, step []Call) []InputEv {
	first := g.calls[0]
	base := InputEv{Kind: callKind(in, clients, n, first.From), From: first.From, To: Normalize(first.To)}
	if n.Kind == "decision" || n.Kind == "switch" {
		base.Guard = guard
	}
	if len(g.calls) > 1 {
		for _, c := range g.calls {
			base.Via = append(base.Via, c.From)
		}
	}
	call := fmt.Sprintf("%s/%s/%d", d.UseCaseID, n.ID, g.idx)
	ops := groupOpsOrThrough(in, g.calls, first.To, step)
	if len(ops) == 0 {
		base.Call = call
		return []InputEv{base}
	}
	out := make([]InputEv, 0, len(ops))
	for k, ot := range ops {
		ev := base
		ev.Via = append([]string(nil), base.Via...)
		ev.To = ot.to
		ev.Op = ot.op
		ev.Call = call
		if len(ops) > 1 {
			ev.Call = fmt.Sprintf("%s.%d", call, k)
			ev.Alternation = call
		}
		out = append(out, ev)
	}
	return out
}

// callKind is "call" for a call a component makes, or one of the view's
// alternative Clients (altClients) makes whether or not it has a contract yet;
// for a call an actor makes it is the node's kind.
func callKind(in Input, clients map[string]bool, n Node, from string) string {
	if isComponent(in, from) || clients[Normalize(from)] {
		return "call"
	}
	return n.Kind
}

// groupOpsOrThrough is groupOps, or, when the labels name none, what the callee's own calls do. Into a
// callee with no contract (an alternative Client not designed yet) the ops are the ones the labels draw.
func groupOpsOrThrough(in Input, calls []Call, callee string, step []Call) []opTarget {
	if !isComponent(in, callee) {
		return drawnOps(calls)
	}
	if ops := groupOps(in, calls); len(ops) > 0 {
		return ops
	}
	return throughManagerOps(in, callee, step)
}

// groupOps is the union, in call then label order and without repeats, of the
// ops every call of a group resolves (A2), each with the contract it lands on.
func groupOps(in Input, calls []Call) []opTarget {
	var ops []opTarget
	seen := map[opTarget]bool{}
	for _, c := range calls {
		for _, ot := range resolveOps(in, c.To, c.Label) {
			if !seen[ot] {
				seen[ot] = true
				ops = append(ops, ot)
			}
		}
	}
	return ops
}

// drawnOps is the union, in call then label order and without repeats, of the
// op names the calls' labels draw (LabelOpNames), each on its own callee.
func drawnOps(calls []Call) []opTarget {
	var ops []opTarget
	seen := map[opTarget]bool{}
	for _, c := range calls {
		for _, name := range LabelOpNames(c.Label) {
			ot := opTarget{to: Normalize(c.To), op: name}
			if !seen[ot] {
				seen[ot] = true
				ops = append(ops, ot)
			}
		}
	}
	return ops
}

// inputEvent is the §2.2 input of an input-classified node that makes no call
// into a component: the actor (or deciding actor) is the source, and the
// rule-5 component-lane fallback supplies the target.
func inputEvent(in Input, n Node, guard string) InputEv {
	ev := InputEv{Kind: n.Kind, To: componentLane(in, n)}
	if n.Kind == "decision" || n.Kind == "switch" {
		ev.From = n.DecidedBy
		ev.Guard = guard
	} else {
		ev.From = n.LinkedActorID
	}
	return ev
}

// componentLane is the §2.2 rule-5 fallback: a node in a component's lane with no
// dynamic-view call targets that component.
func componentLane(in Input, n Node) string {
	if n.RoleName == "" {
		return ""
	}
	if isComponent(in, n.RoleName) {
		return Normalize(n.RoleName)
	}
	return ""
}

// ForComponent is ForComponentAs for a component that is not a Client: its
// stimuli carry no Replies.
func ForComponent(all []Scenario, component string) []Scenario {
	return ForComponentAs(all, component, false)
}

// ForComponentAs keeps scenarios with ≥1 stimulus whose Input.To == Normalize(component),
// with Stimuli filtered to those (Seq renumbered from 1, original seq kept in Stimulus.Node provenance).
// A Client's projection (client) keeps each stimulus's Replies; an Engine's or
// ResourceAccess's has them zeroed, because only a Client's test observes what an actor is told.
func ForComponentAs(all []Scenario, component string, client bool) []Scenario {
	key := Normalize(component)
	var out []Scenario
	for _, s := range all {
		kept := stimuliTo(s.Stimuli, key, client)
		if len(kept) == 0 {
			continue
		}
		cp := s
		cp.Stimuli = kept
		out = append(out, cp)
	}
	return out
}

// stimuliTo is the stimuli whose Input.To is key, renumbered from 1, each without
// its Replies unless client.
func stimuliTo(all []Stimulus, key string, client bool) []Stimulus {
	var kept []Stimulus
	for _, st := range all {
		if st.Input.To != key {
			continue
		}
		st.Seq = len(kept) + 1
		if !client {
			st.Replies = nil
		}
		kept = append(kept, st)
	}
	return kept
}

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
	var r Report
	diagrams := append([]Diagram{}, in.Diagrams...)
	sort.SliceStable(diagrams, func(i, j int) bool { return diagrams[i].UseCaseID < diagrams[j].UseCaseID })
	calls := componentCalls(in)
	for _, d := range diagrams {
		kept, dropped, problems, err := deriveDiagram(in, calls, d)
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
func deriveDiagram(in Input, calls callGraph, d Diagram) (kept []Scenario, dropped int, problems []Problem, err error) {
	g, err := buildGraph(d)
	if err != nil {
		return nil, 0, nil, err
	}
	view := viewFor(in, d.UseCaseID)
	var cands []Scenario
	for _, entry := range g.entries() {
		ps, backs := g.elementary(entry)
		for _, rp := range append(ps, unrollOnce(ps, backs)...) {
			s := Scenario{UseCase: d.UseCaseID, Path: rp.nodes, Guards: rp.guards, Title: title(d.Title, rp.guards)}
			s.Preconditions, s.Stimuli = stimuli(in, calls, g, d, view, rp)
			cands = append(cands, s)
		}
	}
	kept, dropped = dropRedundantStart(g, cands)
	for i := range kept {
		kept[i].ID = fmt.Sprintf("%s-P%d", d.UseCaseID, i+1)
		problems = append(problems, scenarioProblems(in, g, view, kept[i])...)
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
// with no such call, the single §2.2 input stimulus — then attaches the node's
// outputs/states/hints by the performer rule (A1): to the latest stimulus opened
// so far whose callee is, or reaches over the component call graph, a performer
// of the node (performersOf; a node with none inherits those of the nearest
// preceding node on the path that had any, as inheritable gives them). A performer
// need not have a contract (isPerformer): bottom-up construction builds a Utility or
// ResourceAccess before its Manager's contract exists, and the Manager is known from
// its calls. With no performer, or no stimulus reaching it, they attach to the last
// stimulus open (preconditions before the first) — unless no performer has a contract,
// when no stimulus can be into it and the observation is dropped, not given to an
// unrelated callee such as a trailing publish.
// A node visited more than once (a loop unrolled) takes, at each visit, the
// guard taken at that visit.
func stimuli(in Input, calls callGraph, g graph, d Diagram, view *View, rp rawPath) (Outcome, []Stimulus) {
	w := stimulusWalk{in: in, view: view, calls: calls, hints: hintsByAnchor(d)}
	guards := visitGuards(rp)
	for _, id := range rp.nodes {
		n := g.nodes[id]
		cls := classify(n, in, view)
		guard := guards.next(id)
		evs := callStimuli(in, d, view, n, guard)
		if len(evs) == 0 && cls == classInput {
			evs = []InputEv{inputEvent(in, n, guard)}
		}
		for _, ev := range evs {
			// resolved one at a time: a later call of this node inherits from the earlier ones
			w.resolveActors(&ev, n)
			w.out = append(w.out, Stimulus{Seq: len(w.out) + 1, Node: id, Input: ev})
		}
		own := performersOf(in, view, n)
		if len(own) > 0 {
			w.performers = own
		}
		w.observe(n, cls)
		if len(own) > 0 {
			w.performers = inheritable(in, view, n, own)
		}
	}
	return w.pre, w.out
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
	in    Input
	view  *View
	calls callGraph
	hints map[string][]string
	pre   Outcome
	out   []Stimulus
	// performers is those of the current node, or else the inheritable ones of the
	// nearest preceding node on the path that had any; empty until one has.
	performers []string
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

// actorStimuli is the stimuli an actor-visible observation attaches to: the
// nearest actor-originated stimulus at index last and its alternatives, the
// actor-originated stimuli of the same node (an alt group's calls into different
// clients each keep their own stimulus, and each client's actor sees the outcome).
func (w *stimulusWalk) actorStimuli(last int) []*Stimulus {
	var ss []*Stimulus
	for i := 0; i <= last; i++ {
		if w.out[i].Input.Kind != "call" && w.out[i].Node == w.out[last].Node {
			ss = append(ss, &w.out[i])
		}
	}
	return ss
}

// cur is the outcome the current node's observations attach to (the performer
// rule, A1): the latest stimulus opened whose callee is or reaches a performer;
// with no performer or no such stimulus, the last stimulus, or preconditions.
func (w *stimulusWalk) cur() *Outcome {
	if len(w.performers) > 0 {
		for i := len(w.out) - 1; i >= 0; i-- {
			if w.calls.reaches(componentOf(w.in, w.out[i].Input.To), w.performers) {
				return &w.out[i].Outcome
			}
		}
	}
	if len(w.out) == 0 {
		return &w.pre
	}
	if w.uncontracted() {
		// every performer has no contract, so no stimulus can be into it and none
		// of the opened ones reaches it: the observation is its own, not theirs
		return &Outcome{}
	}
	return &w.out[len(w.out)-1].Outcome
}

// uncontracted reports whether the current node has performers and none of them
// has a contract.
func (w *stimulusWalk) uncontracted() bool {
	if len(w.performers) == 0 {
		return false
	}
	for _, p := range w.performers {
		if isComponent(w.in, p) {
			return false
		}
	}
	return true
}

// observe attaches what node n contributes as an observation: its output or
// state by classification, then any notes anchored to it.
func (w *stimulusWalk) observe(n Node, cls class) {
	switch cls {
	case classOutput:
		w.observeOutput(n)
	case classState:
		w.observeState(n)
	case classInput, classInternal, classHint, classStructural:
	}
	if hs, ok := w.hints[n.ID]; ok {
		c := w.cur()
		c.Hints = append(c.Hints, hs...)
	}
}

// observeOutput attaches n's output by the performer rule (A1, cur) and, when the
// actor sees it (a sendSignal, or an inferred output of a step that calls an
// actor), to the actor-originated stimulus before it. The output is Immediate
// when that stimulus is the last one open, so no component call came since it.
func (w *stimulusWalk) observeOutput(n Node) {
	o := outputOf(n)
	last, ok := w.lastActor()
	toActor := ok && (n.Kind == "sendSignal" || callsActor(w.in, w.view, n.ID))
	if toActor {
		o.Immediate = last == len(w.out)-1
	}
	c := w.cur()
	c.ExpectedOutputs = append(c.ExpectedOutputs, o)
	if !toActor {
		return
	}
	for _, st := range w.actorStimuli(last) {
		st.ActorOutcome.ExpectedOutputs = append(st.ActorOutcome.ExpectedOutputs, o)
	}
}

// observeState attaches n's object state by the performer rule (A1, cur) and to
// the actor-originated stimulus before it.
func (w *stimulusWalk) observeState(n Node) {
	st := State{Node: n.ID, Object: n.Label, InState: n.InState}
	c := w.cur()
	c.ExpectedStates = append(c.ExpectedStates, st)
	last, ok := w.lastActor()
	if !ok {
		return
	}
	for _, as := range w.actorStimuli(last) {
		as.ActorOutcome.ExpectedStates = append(as.ActorOutcome.ExpectedStates, st)
	}
}

// performersOf is the components that perform node n: the distinct component
// From ends of its own view calls, in call order; else its lane when that is a
// component; else none.
func performersOf(in Input, view *View, n Node) []string {
	var ps []string
	for _, c := range stepCalls(view, n.ID) {
		if !isPerformer(in, c.From) {
			continue
		}
		if p := componentOf(in, c.From); !slices.Contains(ps, p) {
			ps = append(ps, p)
		}
	}
	if len(ps) == 0 && n.RoleName != "" && isPerformer(in, n.RoleName) {
		ps = []string{componentOf(in, n.RoleName)}
	}
	return ps
}

// isPerformer reports whether id is a component for the performer rule: a
// contracted component, or any non-actor id that is an endpoint of a dynamic-view
// call. Bottom-up construction builds a Utility or ResourceAccess before its
// Manager's contract exists, so the Manager is known only from the calls it
// makes. Stimuli, classification and the input target still ask isComponent.
func isPerformer(in Input, id string) bool {
	if id == "" || in.Actors[id] {
		return false
	}
	key := Normalize(id)
	for a := range in.Actors {
		if Normalize(a) == key {
			return false
		}
	}
	if isComponent(in, id) {
		return true
	}
	for _, c := range allCalls(in) {
		if Normalize(c.From) == key || Normalize(c.To) == key {
			return true
		}
	}
	return false
}

// inheritable is what a later node with no performer of its own inherits from n:
// its performers ps less those another performer that is not a front door calls
// in n's step. Such a nested callee (a ResourceAccess reading its store for the
// Manager) performs n but does not take over the reply of the component that
// asked it. A front door (a Client, or a component an actor calls in the step)
// hands the request on, so its callee stays. ps itself when nothing is left.
func inheritable(in Input, view *View, n Node, ps []string) []string {
	nested := nestedCallees(in, stepCalls(view, n.ID), ps)
	var out []string
	for _, p := range ps {
		if !nested[p] {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return ps
	}
	return out
}

// nestedCallees is the components one of the performers ps calls in calls,
// unless that caller is a front door: a Client, or a component an actor calls.
func nestedCallees(in Input, calls []Call, ps []string) map[string]bool {
	doors := map[string]bool{}
	for _, c := range calls {
		if in.Actors[c.From] {
			doors[componentOf(in, c.To)] = true
		}
	}
	nested := map[string]bool{}
	for _, c := range calls {
		from, to := componentOf(in, c.From), componentOf(in, c.To)
		if from != to && slices.Contains(ps, from) && !doors[from] && !isClientComponent(in, c.From) {
			nested[to] = true
		}
	}
	return nested
}

// componentOf is the normalized component id names: the one its contract is a
// facet of, else id itself.
func componentOf(in Input, id string) string {
	if key, ok := contractKey(in, id); ok && in.Contracts[key].FacetOf != "" {
		return Normalize(in.Contracts[key].FacetOf)
	}
	return Normalize(id)
}

// callGraph is, per component, the components it calls in any dynamic view.
type callGraph map[string][]string

// componentCalls is the call graph of every view of in: each call From a
// component To a component.
func componentCalls(in Input) callGraph {
	g := callGraph{}
	for _, c := range allCalls(in) {
		if !isPerformer(in, c.From) || !isPerformer(in, c.To) {
			continue
		}
		from, to := componentOf(in, c.From), componentOf(in, c.To)
		if !slices.Contains(g[from], to) {
			g[from] = append(g[from], to)
		}
	}
	return g
}

// reaches reports whether from is one of targets or calls one, transitively.
func (g callGraph) reaches(from string, targets []string) bool {
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if slices.Contains(targets, cur) {
			return true
		}
		for _, next := range g[cur] {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

// callGroup is the calls of one node that land as one stimulus: a single call,
// or the calls of one alt group into the same component (A4).
type callGroup struct {
	idx   int // index of the first call, for provenance
	calls []Call
}

// callStimuli is Amendment A1/A2/A4 for node n. Every call into a component
// yields a stimulus into it, in call order — into the facet that declares the
// resolved op when the component's operations are published by several
// contracts (Contract.FacetOf). Calls sharing an Alt tag into the
// same component are alternatives and collapse to one stimulus whose Via lists
// the alternative callers; alternatives into different components (e.g. the
// web and MCP clients) each keep their own. Each op the call's label names (A2)
// is its own stimulus, with the call's provenance and an index suffix; a label
// naming none leaves Op "". Kind is "call" when the caller is a component and
// the node's kind otherwise; a decision/switch node's guard rides on each.
func callStimuli(in Input, d Diagram, view *View, n Node, guard string) []InputEv {
	var groups []*callGroup
	byAlt := map[string]*callGroup{}
	for i, c := range stepCalls(view, n.ID) {
		if !isComponent(in, c.To) {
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
		out = append(out, groupStimuli(in, d, n, guard, g, stepCalls(view, n.ID))...)
	}
	return out
}

// groupStimuli expands one call group into one stimulus per resolved op, each
// on the contract that declares it (a facet of the callee, or the callee).
func groupStimuli(in Input, d Diagram, n Node, guard string, g *callGroup, step []Call) []InputEv {
	first := g.calls[0]
	base := InputEv{Kind: n.Kind, From: first.From, To: Normalize(first.To)}
	if isComponent(in, first.From) {
		base.Kind = "call"
	}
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
		}
		out = append(out, ev)
	}
	return out
}

// groupOpsOrThrough is groupOps, or, when the labels name none, what the callee's own calls do.
func groupOpsOrThrough(in Input, calls []Call, callee string, step []Call) []opTarget {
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

// hintsByAnchor collects anchored note labels per anchor node, in declaration order.
func hintsByAnchor(d Diagram) map[string][]string {
	hints := map[string][]string{}
	for _, n := range d.Nodes {
		if n.Kind == "note" && n.Anchor != "" {
			hints[n.Anchor] = append(hints[n.Anchor], n.Label)
		}
	}
	return hints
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

// outputOf is the expected output an output-classified node contributes: a
// sendSignal as declared, any other node as an inference from its dynamic view.
func outputOf(n Node) Output {
	o := Output{Node: n.ID, Kind: "inferred", To: n.LinkedActorID, Label: n.Label}
	if n.Kind == "sendSignal" {
		o.Kind = "sendSignal"
	}
	return o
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
// stimuli carry no ActorOutcome.
func ForComponent(all []Scenario, component string) []Scenario {
	return ForComponentAs(all, component, false)
}

// ForComponentAs keeps scenarios with ≥1 stimulus whose Input.To == Normalize(component),
// with Stimuli filtered to those (Seq renumbered from 1, original seq kept in Stimulus.Node provenance).
// A Client's projection (client) keeps each stimulus's ActorOutcome; an Engine's or
// ResourceAccess's has it zeroed, because only a Client's test observes what an actor sees.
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
// its ActorOutcome unless client.
func stimuliTo(all []Stimulus, key string, client bool) []Stimulus {
	var kept []Stimulus
	for _, st := range all {
		if st.Input.To != key {
			continue
		}
		st.Seq = len(kept) + 1
		if !client {
			st.ActorOutcome = Outcome{}
		}
		kept = append(kept, st)
	}
	return kept
}

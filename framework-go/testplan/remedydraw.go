package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// A remedy that adds an operation, or draws a call, is one coherent design change only when the design it
// leaves raises no other Error (gate 3). So:
//   - an op a contract declares must be called by some use case's dynamic view (CONTRACT-OP-REACHED): a
//     remedy that declares an op also draws its call;
//   - an op a view draws into a contracted component must be declared there (CONTRACT-LABEL-OP): a remedy
//     that draws a call into a contracted component also declares its op;
//   - a Manager's drawn op is classified by its drawn chain, which runs from a call into the Manager to the
//     next one (access_chain.go). A call drawn into a Manager right after another would take that call's
//     chain as its own: a read observing a write is drawn after the write's whole chain (chainEnd), where
//     it opens its own, and a write or mint is drawn right before the call it precedes. A write drawn from
//     a Manager into a leaf would make a Manager read whose chain it joins a write, so there it is drawn in
//     a chain of its own: a call of the same name into the Manager, right before the call that opens the
//     chain it would have joined. When that opening op is a write already, the write is drawn in its chain.

// callSite is one drawn call of the System's dynamic views: use case uc's node, and the call's index among
// the calls the views draw at that node (viewCallsAt order, the provenance's "<useCase>/<node>/<index>").
type callSite struct {
	uc, node string
	index    int
	call     methodcheck.TraceCall
}

// opSite is the first drawn call, in derivation order, that the scenarios of contract key resolve to op:
// where the op the finding is about is drawn.
func opSite(p design, key, op string) (callSite, error) {
	s, err := newSubject(p, key)
	if err != nil {
		return callSite{}, err
	}
	sys, _, err := p.System()
	if err != nil {
		return callSite{}, err
	}
	for _, pv := range opProvenances(s.scenarios, op) {
		if site, ok := siteOf(sys, pv); ok {
			return site, nil
		}
	}
	return callSite{}, fmt.Errorf("no view draws a call of %s.%s", key, op)
}

// opProvenances is the provenance of every stimulus of scns on op, in scenario then step order.
func opProvenances(scns []scenario.Scenario, op string) []string {
	var out []string
	for _, sn := range scns {
		for _, st := range sn.Stimuli {
			if st.Input.Op == op {
				out = append(out, st.Input.Call)
			}
		}
	}
	return out
}

// siteOf is the drawn call a stimulus provenance ("<useCase>/<node>/<index>[.<k>]") names.
func siteOf(sys methodcheck.System, provenance string) (callSite, bool) {
	parts := strings.Split(provenance, "/")
	if len(parts) < 3 {
		return callSite{}, false
	}
	idx, _, _ := strings.Cut(parts[len(parts)-1], ".")
	i, err := strconv.Atoi(idx)
	if err != nil {
		return callSite{}, false
	}
	uc, node := strings.Join(parts[:len(parts)-2], "/"), parts[len(parts)-2]
	calls := viewCallsAt(sys, uc, node)
	if i < 0 || i >= len(calls) {
		return callSite{}, false
	}
	return callSite{uc: uc, node: node, index: i, call: calls[i]}, true
}

// nodeSite is the node's first drawn call into component into.
func nodeSite(sys methodcheck.System, uc, node, into string) (callSite, error) {
	calls := viewCallsAt(sys, uc, node)
	i := slices.IndexFunc(calls, func(c methodcheck.TraceCall) bool { return scenario.Normalize(c.To) == scenario.Normalize(into) })
	if i < 0 {
		return callSite{}, fmt.Errorf("node %s of %s draws no call into %s", node, uc, into)
	}
	return callSite{uc: uc, node: node, index: i, call: calls[i]}, nil
}

// chainOpening is the call that opens the drawn chain of Manager mgr that site's call (a call from mgr)
// belongs to: the nearest call into mgr drawn at or before it in its use case's views (view, step and
// call order).
func chainOpening(sys methodcheck.System, site callSite, mgr string) (callSite, bool) {
	var opening callSite
	found := false
	for _, s := range useCaseSites(sys, site.uc) {
		if s.node == site.node && s.index == site.index {
			break
		}
		if scenario.Normalize(s.call.To) == scenario.Normalize(mgr) {
			opening, found = s, true
		}
	}
	return opening, found
}

// useCaseSites is every call use case uc's views draw, in view, step and call order, each indexed among
// its node's calls as viewCallsAt indexes them (across the use case's views).
func useCaseSites(sys methodcheck.System, uc string) []callSite {
	var out []callSite
	perNode := map[string]int{}
	for _, v := range sys.DynamicViews {
		if v.UseCaseID != uc {
			continue
		}
		for _, st := range v.Steps {
			for _, c := range st.Calls {
				out = append(out, callSite{uc: uc, node: st.ActivityNodeID, index: perNode[st.ActivityNodeID], call: c})
				perNode[st.ActivityNodeID]++
			}
		}
	}
	return out
}

// drawnCallSpec is a call to draw: from, to and label, in mode ("": its site's).
type drawnCallSpec struct{ from, to, label, mode string }

// insertCalls draws calls, in order, right before (or after) the call at site, each with the site call's
// mode and no alternative group. A call the site's step already draws (same ends and label) is not drawn
// again, so applying the same remedy twice changes nothing.
func insertCalls(model map[string]any, site callSite, before bool, calls ...drawnCallSpec) error {
	i := site.index
	for _, st := range nodeSteps(model, site.uc, site.node) {
		stepCalls, _ := st["calls"].([]any)
		if i >= len(stepCalls) {
			i -= len(stepCalls)
			continue
		}
		at := i
		if !before {
			at++
		}
		siteCall, _ := stepCalls[i].(map[string]any)
		st["calls"] = slices.Insert(stepCalls, at, newCalls(st, siteCall["mode"], calls)...)
		return nil
	}
	return fmt.Errorf("no call %s/%s/%d is drawn", site.uc, site.node, site.index)
}

// newCalls is each of calls step st does not draw yet, as a drawn call in its own mode, else in mode (when
// it has one).
func newCalls(st map[string]any, mode any, calls []drawnCallSpec) []any {
	var add []any
	for _, c := range calls {
		if drawnAt(st, c) {
			continue
		}
		m := map[string]any{"from": c.from, "to": c.to, "label": c.label}
		if c.mode != "" {
			m["mode"] = c.mode
		} else if mode != nil {
			m["mode"] = mode
		}
		add = append(add, m)
	}
	return add
}

// drawnAt: step st already draws call c (same ends and label).
func drawnAt(st map[string]any, c drawnCallSpec) bool {
	return slices.ContainsFunc(objects(st["calls"]), func(m map[string]any) bool {
		return scenario.Normalize(stringOf(m["from"])) == scenario.Normalize(c.from) &&
			scenario.Normalize(stringOf(m["to"])) == scenario.Normalize(c.to) && m["label"] == c.label
	})
}

// ---- declarations ----

// opShape is how a remedy declares an op it draws: a read over a state, or a write of it.
type opShape int

const (
	readShape opShape = iota
	writeShape
)

// declaredShape is op name of shape over, in the terms of contract sc (stateSchema), declaring an error
// when sc's layer returns one from every op (declaresError).
func declaredShape(sc methodcheck.ServiceContract, name string, shape opShape, over string) methodcheck.ContractOperation {
	if shape == readShape {
		return methodcheck.ContractOperation{Name: name, ReadOnly: true, Result: readResult(sc, over), Error: declaresError(sc)}
	}
	return methodcheck.ContractOperation{Name: name, Params: []methodcheck.ContractParam{{Name: "value", Schema: stateSchema(sc, over)}}, Error: declaresError(sc)}
}

// readResult is the result of a read a remedy adds over state over: the state's schema, or, when the
// state's answer would be wholly minted (a string id, or a state whose every member is one: mintedParts,
// which no expectation can state), the state beside whether it is held, so a Returns of found: true can
// kill the read (a declared error is no kill: k1 needs a reachable failure).
func readResult(sc methodcheck.ServiceContract, over string) json.RawMessage {
	state := stateSchema(sc, over)
	if !stringID(sc, Def(over)) && !mintsWholeResult(sc, methodcheck.ContractOperation{Name: "Read" + exportName(over), ReadOnly: true, Result: state}) {
		return state
	}
	raw, err := json.Marshal(map[string]any{
		"type":       "object",
		"properties": map[string]any{lowerFirstRune(over): json.RawMessage(state), "found": map[string]any{"type": "boolean"}},
		"required":   []string{lowerFirstRune(over), "found"},
	})
	if err != nil {
		return state
	}
	return raw
}

// declaresError: an op declared on contract sc declares error:true, because every op of its layer (a
// Manager, Engine or ResourceAccess) returns an error (CONTRACT-OP-ERROR).
func declaresError(sc methodcheck.ServiceContract) bool {
	return methodcheck.OpsReturnError(contractLayerOf(sc))
}

// contractLayerOf is a contract's layer: its interface's, else its own (as CONTRACT-OP-ERROR reads it).
func contractLayerOf(sc methodcheck.ServiceContract) string {
	if sc.Interface.Layer != "" {
		return sc.Interface.Layer
	}
	return sc.Layer
}

// declareDrawn declares op name (of shape, over) on component's contract when the component has one and
// none of its contracts declares the name yet: the first contract of the component by key.
func declareDrawn(p methodcheck.Project, component, name string, shape opShape, over string) (methodcheck.Project, error) {
	return declareOn(p, component, name, func(sc *methodcheck.ServiceContract) methodcheck.ContractOperation {
		return declaredShape(*sc, name, shape, over)
	})
}

// declareOn declares the op decl builds on component's first contract (by key, a copy decl may amend),
// when the component has one and none of its contracts declares name yet.
func declareOn(p methodcheck.Project, component, name string, decl func(*methodcheck.ServiceContract) methodcheck.ContractOperation) (methodcheck.Project, error) {
	keys := contractKeysOf(newDesign(p), component)
	if len(keys) == 0 || slices.ContainsFunc(keys, func(k string) bool { _, ok := contractOp(p.ServiceContracts[k], name); return ok }) {
		return p, nil
	}
	sc := cloneContract(p.ServiceContracts[keys[0]])
	if err := addOp(&sc, decl(&sc)); err != nil {
		return p, err
	}
	p.ServiceContracts = maps.Clone(p.ServiceContracts)
	p.ServiceContracts[keys[0]] = sc
	return p, nil
}

// declareMirror declares op name on machine Client component's contract (when it has one and none of its
// contracts declares the name yet) as the Manager op it fronts, m: the app derives a machine Client's
// contract from the Manager ops the views reach through it, each with the Manager op's parameters,
// result, error and access (RecordMachineClientContracts), so a Client op in a shape of its own (a write
// with no result and no error) would be an op no app holds, and one whose reply nothing can state. The
// Manager contract's $defs the Client lacks come along, so the mirrored schemas resolve (a copy, not a walk
// of what the op reaches). A Manager op not declared (an uncontracted Manager) is declared in d's shape, as
// declareDrawn does.
func declareMirror(p methodcheck.Project, component, name string, m OpRef, d drawSpec) (methodcheck.Project, error) {
	src, op, ok := declaredContractOp(newDesign(p), m.Component, m.Op)
	if !ok {
		return declareDrawn(p, component, name, d.shape, d.over)
	}
	return declareOn(p, component, name, func(sc *methodcheck.ServiceContract) methodcheck.ContractOperation {
		defs := map[string]json.RawMessage{}
		maps.Copy(defs, src.Defs)
		maps.Copy(defs, sc.Defs) // the Client's own $defs win: only the ones it lacks come along
		sc.Defs = defs
		op.Name, op.Params = name, slices.Clone(op.Params)
		return op
	})
}

// contractKeysOf is the keys of every contract that answers for the component (contractsOf), in key order.
func contractKeysOf(p design, component string) []string {
	want := scenario.Normalize(component)
	var out []string
	for _, k := range sortedContractKeys(p) {
		target := p.ServiceContracts[k].Component
		if target == "" {
			target = k
		}
		if scenario.Normalize(k) == want || scenario.Normalize(target) == want {
			out = append(out, k)
		}
	}
	return out
}

// ---- drawing a remedy's op ----

// drawSpec is one op a remedy draws beside a site: its name, its shape and the state it is over.
type drawSpec struct {
	name  string
	shape opShape
	over  string
	// after: draw it after the site's call (a read observing the write the site makes); else before.
	after bool
	// chainTo, for an op drawn into a Manager, is the leaf (ResourceAccess, Utility) its drawn chain calls,
	// by the same name, so the chain decides the op's access; "" draws no chain (a declared op, which its
	// contract classifies).
	chainTo string
}

// drawBeside draws d's call beside site's call, from the site's caller into the site's callee, and
// declares every op it draws on the contracted components it draws them into (declareDrawn).
func drawBeside(p methodcheck.Project, site callSite, d drawSpec) (methodcheck.Project, error) {
	dp := newDesign(p)
	sys, committed, err := dp.System()
	if err != nil || !committed {
		return p, errors.Join(errors.New("no committed System to draw into"), err)
	}
	pl, err := placeDraw(dp, sys, site, d)
	if err != nil {
		return p, err
	}
	q, err := editSlot(p, systemKind, func(model map[string]any) error { return insertCalls(model, pl.at, pl.before, pl.calls...) })
	if err != nil {
		return p, err
	}
	for _, c := range pl.declare {
		if c.mirrors != nil {
			q, err = declareMirror(q, c.component, c.name, *c.mirrors, d)
		} else {
			q, err = declareDrawn(q, c.component, c.name, d.shape, d.over)
		}
		if err != nil {
			return p, fmt.Errorf("declare %s on %s: %w", c.name, c.component, err)
		}
	}
	return q, nil
}

// placement is where drawBeside draws: the calls, right before (or after) the call at at, and the ops the
// contracts of the components drawn into must declare.
type placement struct {
	at      callSite
	before  bool
	calls   []drawnCallSpec
	declare []declaration
}

// declaration is an op a placement draws into a component, by the name that component's contract
// declares it under. mirrors, set on a machine Client's op, is the Manager op it fronts: the Client
// declares it as the app derives it (declareMirror), never in a shape of its own.
type declaration struct {
	component, name string
	mirrors         *OpRef
}

// placeDraw places d beside site's call (see the file comment).
func placeDraw(p design, sys methodcheck.System, site callSite, d drawSpec) (placement, error) {
	callee, ok := findComponent(sys, site.call.To)
	if !ok {
		return placement{}, fmt.Errorf("%s is no component of the System", site.call.To)
	}
	pl := placement{at: site, before: !d.after, calls: []drawnCallSpec{{from: site.call.From, to: site.call.To, label: d.name}}, declare: []declaration{{component: callee.ID, name: d.name}}}
	caller, callerOK := findComponent(sys, site.call.From)
	switch {
	case isKind(callee, "manager"):
		return requested(p, sys, site, intoManager(sys, site, d, callee, pl)), nil
	case d.shape == writeShape && callerOK && isKind(caller, "manager"):
		opening, found := chainOpening(sys, site, caller.ID)
		if !found {
			return placement{}, fmt.Errorf("no call into %s opens the chain of %s/%s/%d", caller.ID, site.uc, site.node, site.index)
		}
		if openingWrites(p, caller.ID, opening.call) {
			break // the Manager op whose chain it joins is a write already: drawn in it, it changes nothing there
		}
		// a write joining a Manager read's chain would make that op a write: draw it in a chain of its own
		pl = placement{at: opening, before: true,
			calls:   []drawnCallSpec{{from: opening.call.From, to: caller.ID, label: d.name}, {from: caller.ID, to: callee.ID, label: d.name}},
			declare: []declaration{{component: caller.ID, name: d.name}, {component: callee.ID, name: d.name}}}
	}
	return requested(p, sys, site, pl), nil
}

// requested is pl with each call it draws from a built machine Client into a Manager asked for: right
// before it, the Client's own caller (its nearest call into the Client in the use case's views, at or
// before site, else after it) calls the Client by the op as the Client exposes it (scenario.ClientOpName,
// the Manager's interface name without its stereotype then the op; the bare op when the Manager has no
// contract), in that call's mode, and the Client's contract declares that op. A machine Client is a
// generated facade: it calls a Manager only when asked, and its contract is derived from the Manager ops
// the views reach through it (scenario.ManagerOpsThrough), each of which a call into it must ask for, or it
// is an op no use case reaches (CONTRACT-OP-REACHED). Its caller's prose request resolves only to what the
// Client calls in that request's step, and a named request only to what it names, so a call drawn from the
// Client anywhere else (a read after a write's whole chain, often in a later step) is asked for by nothing.
// A Client nobody calls in the use case is left as drawn: nothing reaches through it there.
func requested(p design, sys methodcheck.System, site callSite, pl placement) placement {
	var calls []drawnCallSpec
	for _, c := range pl.calls {
		client, ok := findComponent(sys, c.from)
		mgr, mgrOK := findComponent(sys, c.to)
		if !ok || !mgrOK || !isMachineSurface(client) || !isBuilt(client) || !isKind(mgr, "manager") {
			calls = append(calls, c)
			continue
		}
		req, asked := clientRequest(sys, site, client.ID)
		if !asked {
			calls = append(calls, c)
			continue
		}
		op := c.label
		if keys := contractKeysOf(p, mgr.ID); len(keys) > 0 {
			op = scenario.ClientOpName(p.ServiceContracts[keys[0]].Interface.Name, c.label)
		}
		calls = append(calls, drawnCallSpec{from: req.From, to: client.ID, label: op, mode: req.Mode}, c)
		pl.declare = append(pl.declare, declaration{component: client.ID, name: op, mirrors: &OpRef{Component: mgr.ID, Op: c.label}})
	}
	pl.calls = calls
	return pl
}

// clientRequest is the call into client nearest site in use case site.uc's views: the last one drawn at or
// before site, else the first after it.
func clientRequest(sys methodcheck.System, site callSite, client string) (methodcheck.TraceCall, bool) {
	var (
		req         methodcheck.TraceCall
		found, past bool
	)
	for _, s := range useCaseSites(sys, site.uc) {
		into := scenario.Normalize(s.call.To) == scenario.Normalize(client)
		switch {
		case into && !past:
			req, found = s.call, true
		case into && !found:
			return s.call, true
		}
		if s.node == site.node && s.index == site.index {
			past = true
		}
	}
	return req, found
}

// isBuilt: a component the design expects code for (neither planned nor external).
func isBuilt(c methodcheck.Component) bool {
	return c.BuildStatus != "planned" && c.BuildStatus != "external"
}

// intoManager is pl for a call drawn into Manager mgr: with its chain call into d.chainTo, and a read
// after the site call's whole drawn chain, so it opens a chain of its own.
func intoManager(sys methodcheck.System, site callSite, d drawSpec, mgr methodcheck.Component, pl placement) placement {
	if d.chainTo != "" {
		pl.calls = append(pl.calls, drawnCallSpec{from: mgr.ID, to: d.chainTo, label: d.name})
		pl.declare = append(pl.declare, declaration{component: d.chainTo, name: d.name})
	}
	if d.after {
		pl.at, pl.before = chainEnd(sys, site, mgr.ID)
	}
	return pl
}

// openingWrites: every op the call opening a chain of Manager mgr names is a write, by its contract or by
// its drawn chain.
func openingWrites(p design, mgr string, opening methodcheck.TraceCall) bool {
	ops := opening.OpNames()
	return len(ops) > 0 && !slices.ContainsFunc(ops, func(op string) bool {
		a, src := accessOf(p, mgr, op, nil)
		return !isWrites(a) || src == SourceUndetermined
	})
}

// chainEnd is where the drawn chain of Manager mgr that site's call (a call into mgr) opens ends, as a
// place to draw at: right before the next call into mgr naming other ops than the site call (a sibling
// caller of the same op drawn side by side shares its chain) or the next call from no component (an act,
// which opens a new chain), in the use case's view order; else right after the use case's last call.
func chainEnd(sys methodcheck.System, site callSite, mgr string) (callSite, bool) {
	sites := useCaseSites(sys, site.uc)
	i := slices.IndexFunc(sites, func(s callSite) bool { return s.node == site.node && s.index == site.index })
	ops := site.call.OpNames()
	siblings := true
	for _, s := range sites[i+1:] {
		into := scenario.Normalize(s.call.To) == scenario.Normalize(mgr)
		if siblings && into && slices.Equal(s.call.OpNames(), ops) {
			continue
		}
		siblings = false
		if _, fromComponent := findComponent(sys, s.call.From); into || !fromComponent {
			return s, true
		}
	}
	return sites[len(sites)-1], false
}

func isKind(c methodcheck.Component, kind string) bool { return strings.EqualFold(c.Kind, kind) }

// stateLeaf is the leaf (ResourceAccess, then Utility; by id) Manager mgr calls whose drawn chains reach
// Resource over: the component a read or write of that state goes through. "" when none does.
func stateLeaf(p design, mgr, over string) string {
	g := p.chains()
	var leaves []methodcheck.Component
	for _, next := range g.edges[scenario.Normalize(mgr)] {
		c, ok := findComponent(g.sys, next)
		if ok && (isKind(c, "resourceAccess") || isKind(c, "utility")) && g.resourcesFrom(c.ID)[scenario.Normalize(over)] {
			leaves = append(leaves, c)
		}
	}
	if len(leaves) == 0 {
		return ""
	}
	return slices.MinFunc(leaves, leafOrder).ID
}

// leafOrder orders leaves ResourceAccess first, then by id.
func leafOrder(a, b methodcheck.Component) int {
	ra := func(c methodcheck.Component) int {
		if isKind(c, "resourceAccess") {
			return 0
		}
		return 1
	}
	if d := ra(a) - ra(b); d != 0 {
		return d
	}
	return strings.Compare(a.ID, b.ID)
}

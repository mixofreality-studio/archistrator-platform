package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// ---- ArchitectureScope: the drawn ops of the System ----

// architectureFindings is Unsatisfiable at ArchitectureScope. Scenarios are derived with every System
// component (but a Resource) standing as a component with no declared op, so every stimulus is a drawn
// call and every op is classified by its name and layer, never by a contract.
func architectureFindings(p methodcheck.Project) []Finding {
	sys, committed, err := p.System()
	if err != nil {
		return []Finding{underivable("the architecture", err)}
	}
	if !committed {
		return nil
	}
	in, err := methodcheck.ScenarioInput(p)
	if err != nil {
		return []Finding{underivable("the architecture", fmt.Errorf("testplan: scenario input: %w", err))}
	}
	in.Contracts = drawnContracts(sys)
	r, err := scenario.DeriveReport(in)
	if err != nil {
		return []Finding{underivable("the architecture", fmt.Errorf("testplan: derive scenarios: %w", err))}
	}
	drawn := p
	drawn.ServiceContracts = nil
	g := newChains(sys)
	var fs []Finding
	for _, c := range byID(slices.Clone(sys.Components)) {
		if strings.EqualFold(c.Kind, "resource") {
			continue
		}
		scns := scenario.ForComponentAs(r.Scenarios, c.ID, strings.EqualFold(c.Kind, "client"))
		fs = append(fs, runAsFindings(p, in, scns)...)
		if strings.EqualFold(c.Kind, "engine") || strings.EqualFold(c.Kind, "client") {
			continue // an Engine holds no state; a Client's duty is its replies, which no drawing states
		}
		fs = append(fs, drawnFindings(drawn, sys, g, c, scns)...)
	}
	return mergeFindings(fs)
}

// drawnContracts is every System component but a Resource as a derivation contract with no op.
func drawnContracts(sys methodcheck.System) map[string]scenario.Contract {
	out := map[string]scenario.Contract{}
	for _, c := range sys.Components {
		if !strings.EqualFold(c.Kind, "resource") {
			out[c.ID] = scenario.Contract{Component: c.ID, Client: strings.EqualFold(c.Kind, "client")}
		}
	}
	return out
}

// drawnFindings is OBS-E and PRE-E for one stateful component at architecture (drawn is the project with
// no contracts, so AccessOf classifies by name): a stimulated drawn write with no drawn non-blocking read
// on its surface (its own drawn ops and those of its same-layer peers sharing its state), and a
// component whose chains reach a Resource, whose stimulated drawn ops include a read and whose surface
// draws no write. One finding per op, at the first view node that draws it.
func drawnFindings(drawn methodcheck.Project, sys methodcheck.System, g chains, c methodcheck.Component, scns []scenario.Scenario) []Finding {
	surface := drawnSurface(drawn, g, c)
	hasRead := slices.ContainsFunc(surface, func(so SurfaceOp) bool { r, ok := so.Access.(Reads); return ok && !r.Blocking })
	hasWrite := slices.ContainsFunc(surface, func(so SurfaceOp) bool { _, ok := so.Access.(Writes); return ok })
	over := drawnState(sys, g, c)
	sites := stimulatedDrawnOps(sys, c, scns)
	writes := func(s drawnSite) bool {
		a, _ := AccessOf(drawn, c.ID, s.op)
		_, w := a.(Writes)
		return w
	}
	var fs []Finding
	for _, s := range sites {
		if !hasRead && writes(s) {
			fs = append(fs, viewFinding(OBSE, CodeObsNoReader, s.at, fmt.Sprintf(
				"the drawn %s into %s writes, and no non-blocking read is drawn into %s or a same-layer peer sharing its state", s.op, c.ID, c.ID),
				AmendView{UseCase: s.at.UseCase, Node: s.at.Node, Change: DrawRead{Over: over}}))
		}
	}
	read := slices.IndexFunc(sites, func(s drawnSite) bool { return !writes(s) })
	if read >= 0 && !hasWrite && len(g.resourcesFrom(c.ID)) > 0 {
		fs = append(fs, drawnNoWriter(sites[read], over, c))
	}
	return fs
}

// drawnNoWriter is PRE-E at architecture: the stateful component's stimulated read s has no drawn writer.
func drawnNoWriter(s drawnSite, over string, c methodcheck.Component) Finding {
	return viewFinding(PREE, CodePreNoWriter, s.at, fmt.Sprintf(
		"the drawn %s reads %s, and no write is drawn into %s or a same-layer peer sharing its state", s.op, over, c.ID),
		AmendView{UseCase: s.at.UseCase, Node: s.at.Node, Change: DrawMint{Def: over}})
}

// drawnSite is a drawn op and the first view node that draws it.
type drawnSite struct {
	op string
	at ViewLocus
}

// stimulatedDrawnOps is each op drawn into c at a node its projected scenarios stimulate, once, at the
// first such node, in scenario then step order.
func stimulatedDrawnOps(sys methodcheck.System, c methodcheck.Component, scns []scenario.Scenario) []drawnSite {
	var out []drawnSite
	seen := map[string]bool{}
	for _, sn := range scns {
		for _, st := range sn.Stimuli {
			for _, op := range drawnOpsAt(sys, sn.UseCase, st.Node, c) {
				if !seen[op] {
					seen[op] = true
					out = append(out, drawnSite{op: op, at: ViewLocus{UseCase: sn.UseCase, Node: st.Node}})
				}
			}
		}
	}
	return out
}

// drawnSurface is a component's surface at architecture: the ops drawn into it, then those drawn into
// each same-layer peer that shares its state (by id), classified by name.
func drawnSurface(drawn methodcheck.Project, g chains, self methodcheck.Component) []SurfaceOp {
	out := peerSurfaceOps(drawn, g, self, map[string]bool{})
	for _, c := range byID(g.sharingPeers(self)) {
		out = append(out, peerSurfaceOps(drawn, g, c, map[string]bool{})...)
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

// drawnOpsAt is the ops the labels of use case uc's calls into c at node lead with.
func drawnOpsAt(sys methodcheck.System, uc, node string, c methodcheck.Component) []string {
	var out []string
	for _, call := range viewCallsAt(sys, uc, node) {
		if to, ok := findComponent(sys, call.To); ok && sameComponent(to, c) {
			out = append(out, scenario.LabelOpNames(call.Label)...)
		}
	}
	return out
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

// runAsFindings is one RUNAS-E per use-case node whose actor-originated stimulus resolves no actor: its
// test would run as nobody. The use case owns it; the remedy links the actor of the node's lane.
func runAsFindings(p methodcheck.Project, in scenario.Input, scns []scenario.Scenario) []Finding {
	var actors map[string][]methodcheck.Actor
	var out []Finding
	for _, sn := range scns {
		for _, st := range sn.Stimuli {
			ev := st.Input
			if !actorOriginated(ev) || ev.Actor != "" || len(ev.ViaActors) > 0 {
				continue
			}
			if actors == nil {
				actors = useCaseActors(p)
			}
			at := UseCaseLocus{UseCase: sn.UseCase, Node: st.Node}
			out = append(out, useCaseFinding(RUNASE, CodeRunAsNoActor, at, fmt.Sprintf(
				"node %s of %s opens a call into %s, but no actor is linked to it: its test would run as nobody", st.Node, sn.UseCase, ev.To),
				AmendUseCase{UseCase: at.UseCase, Node: at.Node, Change: LinkActor{Actor: laneActor(in, actors[sn.UseCase], sn.UseCase, st.Node)}}))
		}
	}
	return out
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
func useCaseActors(p methodcheck.Project) map[string][]methodcheck.Actor {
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

// valueFindings is one finding per op of the contract with a parameter or result schema that admits no
// value anywhere in it (a dead part, optional members included): the contract's defect, not the
// generator's. A value the generator merely cannot spell is reported by the witness (CodeValuePlatform).
func valueFindings(key string, sc methodcheck.ServiceContract) []Finding {
	var fs []Finding
	for _, op := range sc.Interface.Operations {
		rs, where := deadSchemaRemedies(key, sc, op)
		if len(rs) == 0 {
			continue
		}
		fs = append(fs, contractFinding(VALUE, CodeValueAdmitsNone, ContractLocus{Contract: key, Op: op.Name}, DetailedDesign{Component: key},
			op.Name+": no value satisfies "+strings.Join(where, ", "), rs[0], rs[1:]...))
	}
	return fs
}

// deadSchemaRemedies is, for one op, a WidenParam per parameter and a WidenResult for a result that has a
// dead part, and the dead parts' paths.
func deadSchemaRemedies(key string, sc methodcheck.ServiceContract, op methodcheck.ContractOperation) ([]AmendContract, []string) {
	var rs []AmendContract
	var where []string
	for _, prm := range op.Params {
		if dead := deadPartsOf(sc, prm.Schema, prm.Name); len(dead) > 0 {
			rs = append(rs, AmendContract{Contract: key, Op: op.Name, Change: WidenParam{Param: prm.Name}})
			where = append(where, dead...)
		}
	}
	if !hasResult(op) {
		return rs, where
	}
	if dead := deadPartsOf(sc, op.Result, "result"); len(dead) > 0 {
		rs = append(rs, AmendContract{Contract: key, Op: op.Name, Change: WidenResult{}})
		where = append(where, dead...)
	}
	return rs, where
}

// deadPartsOf is the parts of a schema of contract sc (inlined) that admit no value, by path from at.
func deadPartsOf(sc methodcheck.ServiceContract, raw json.RawMessage, at string) []string {
	v, err := inlineDecoded(sc.Defs, raw)
	if err != nil {
		return nil
	}
	return deadParts(v, at)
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

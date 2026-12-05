package methodcheck

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// rules_testplan_v2.go is the TP-* rules of binding model v2 (FPC plan 2, Task 2.4).
// They close the ways a plan record could describe a vacuous test: a step that asserts
// nothing, an argument that points at nothing, a setup that performs the stimulus itself,
// a probe that can change state, an actor-visible outcome no step observes, and an
// actor with no identity to run as. Every finding is an Error (tpFinding).

// Rule ids of the v2 TP family.
const (
	// ruleTPHook: the plan hands the test a hook. The removed `hook` / `unobservable`
	// fields are refused when the record decodes (bindings.go); the arrange form of the same
	// defect, a setup call that performs the scenario's own stimulus, is reported here.
	ruleTPHook RuleID = "TP-HOOK"
	// ruleTPExpectRequired: a step (or its probes) must assert something.
	ruleTPExpectRequired RuleID = "TP-EXPECT-REQUIRED"
	// ruleTPArgRef: a ref or arrangeRef argument names an earlier result that exists at that path.
	ruleTPArgRef RuleID = "TP-ARG-REF"
	// ruleTPArrange: each arrange call is well-formed against the committed design.
	ruleTPArrange RuleID = "TP-ARRANGE"
	// ruleTPActorObserved: a Client step whose stimulus is answered by replies asserts what the actor is told.
	ruleTPActorObserved RuleID = "TP-ACTOR-OBSERVED"
	// ruleTPPrincipal: every actor that originates a stimulus has an identity to run as.
	ruleTPPrincipal RuleID = "TP-PRINCIPAL"
	// ruleTPPrincipalResolves: every principal is one a call resolves to, and, in a plan
	// TP-PRINCIPAL does not hold to principals (an Engine's, a ResourceAccess's), every step
	// call that authorizes its caller resolves to one. In every other plan a missing principal
	// is TP-PRINCIPAL's alone.
	ruleTPPrincipalResolves RuleID = "TP-PRINCIPAL-RESOLVES"
)

// tpEnv is what the v2 rules read from the design beyond the contracts: the actor ids
// and the committed System. Both are empty before the architecture is committed.
type tpEnv struct {
	actors map[string]bool
	agents map[string]bool // the actors a use case classifies as agents (isAgentActor)
	sys    System
	sysOK  bool
}

// newTPEnv reads the design context once per validation. A malformed slot leaves the
// matching half empty: the slot's own rules report it.
func newTPEnv(p Project) tpEnv {
	env := tpEnv{actors: map[string]bool{}}
	if in, err := ScenarioInput(p); err == nil {
		env.actors = in.Actors
	}
	env.agents = agentActors(p)
	if sys, ok, err := p.System(); err == nil && ok {
		env.sys, env.sysOK = sys, true
	}
	return env
}

// agentActors is the set of actor ids the core use cases classify as agents (isAgentActor).
func agentActors(p Project) map[string]bool {
	agents := map[string]bool{}
	cu, ok, err := p.coreUseCases()
	if err != nil || !ok {
		return agents
	}
	for _, d := range cu.Decisions {
		for _, a := range d.UseCase.Actors {
			if isAgentActor(a) {
				agents[a.ID] = true
			}
		}
	}
	return agents
}

// component resolves a plan's (or contract's) component to its System component by
// scenario.Normalize equality of id or name.
func (e tpEnv) component(id string) (Component, bool) {
	want := scenario.Normalize(id)
	for _, c := range e.sys.Components {
		if scenario.Normalize(c.ID) == want || scenario.Normalize(c.Name) == want {
			return c, true
		}
	}
	return Component{}, false
}

// isWeb reports whether the plan's component (the facet's parent when the contract is a
// facet) is a browser surface.
func (e tpEnv) isWeb(comp string, sc ServiceContract) bool {
	target := comp
	if sc.Component != "" {
		target = sc.Component
	}
	c, ok := e.component(target)
	return ok && c.isBrowserSurface()
}

// isClient reports whether the plan's component (the facet's parent when the contract is a
// facet) is a Client of any surface.
func (e tpEnv) isClient(comp string, sc ServiceContract) bool {
	target := comp
	if sc.Component != "" {
		target = sc.Component
	}
	c, ok := e.component(target)
	return ok && strings.EqualFold(c.Layer, kindClient)
}

// ---- TP-EXPECT-REQUIRED ----

// emptyValue reports a Returns value that asserts nothing: absent, whitespace, null or {}. A
// value of [], 0, false or "" is a legal assertion.
func emptyValue(v json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(v))
	if trimmed == "" || trimmed == "null" {
		return true
	}
	var m map[string]any
	return json.Unmarshal([]byte(trimmed), &m) == nil && len(m) == 0
}

// resultText is the JSON text of a Returns expectation's value, "" for any other expectation.
func resultText(e Expect) string {
	if r, ok := e.(Returns); ok {
		return strings.TrimSpace(string(r.Value))
	}
	return ""
}

// expectFails reports an expectation of an error.
func expectFails(e Expect) bool {
	_, ok := e.(Fails)
	return ok
}

// sameExpect reports two expectations asserting the same outcome.
func sameExpect(a, b Expect) bool {
	switch x := a.(type) {
	case Returns:
		y, ok := b.(Returns)
		return ok && sameJSON(x.Value, y.Value)
	case Fails:
		y, ok := b.(Fails)
		return ok && x.Code == y.Code
	case Succeeds:
		_, ok := b.(Succeeds)
		return ok
	}
	return b == nil
}

// expectAsserts reports an expectation that asserts an outcome: an error, a bare success, or a
// non-empty result.
func expectAsserts(e Expect) bool {
	switch v := e.(type) {
	case Returns:
		return !emptyValue(v.Value)
	case Fails, Succeeds:
		return true
	}
	return false
}

// expectRequiredFindings is TP-EXPECT-REQUIRED: a step carries its own expect (a result, an error,
// or succeeds for a void operation; a probe never stands in for it), and every probe carries one
// too. A missing expect and a Returns whose value is empty, null or {} assert nothing.
func expectRequiredFindings(st StepBinding, section string, l *Location) []Finding {
	var out []Finding
	if !expectAsserts(st.Expect) {
		out = append(out, tpFinding(ruleTPExpectRequired, l,
			"%s: the step asserts nothing: expect a non-empty result, an error, or succeeds for a void operation (a missing expect, null or {} passes whether or not the action worked)", section))
	}
	for i, pr := range st.Probes {
		if !probeAsserts(pr) {
			out = append(out, tpFinding(ruleTPExpectRequired, l,
				"%s: probe %d (%s.%s) asserts nothing: a probe states the result it expects to read", section, i, pr.Component, pr.Operation))
		}
	}
	return out
}

// probeAsserts reports a probe that states a non-empty result or expects an error.
func probeAsserts(pr Probe) bool {
	return expectAsserts(pr.Expect)
}

// ---- TP-ARG-REF ----

// refFindings is TP-ARG-REF over one input list. seq is the step the inputs belong to
// (0 for arrange, which runs before every step); probeIdx is the probe's index within
// its step, or -1 for a step's own inputs. A step input may name an earlier step; a
// probe may also name its own step and an earlier probe of it. Every step and probe input may
// arrangeRef any of the binding's arrange calls, since all of them run before the first step.
func (sc tpScope) refFindings(inputs []TestArg, seq, probeIdx int, section string) []Finding {
	return sc.inputRefFindings(inputs, seq, probeIdx, len(sc.arrange), section)
}

// inputRefFindings is refFindings with the number of arrange calls that have run when the inputs
// are used: arrange call i sees the i before it.
func (sc tpScope) inputRefFindings(inputs []TestArg, seq, probeIdx, arranged int, section string) []Finding {
	var out []Finding
	for _, in := range inputs {
		msg := ""
		switch v := in.Value.(type) {
		case LiteralValue, PlanRef: // a planRef is ATP-REF's
		case RefValue:
			msg = sc.refProblem(v, seq, probeIdx)
		case ArrangeRef:
			msg = sc.arrangeRefProblem(v, arranged)
		}
		if msg != "" {
			out = append(out, tpFinding(ruleTPArgRef, sc.l, "%s: input %q: %s", section, in.Name, msg))
		}
	}
	return out
}

// arrangeRefProblem is the reason an arrangeRef does not resolve when the first arranged arrange
// calls have run, or "" when it does (or when the operation it points at is unresolved, which
// TP-ARRANGE reports).
func (sc tpScope) arrangeRefProblem(v ArrangeRef, arranged int) string {
	if v.Arrange < 0 || v.Arrange >= len(sc.arrange) {
		return fmt.Sprintf("refers to arrange %d, which this binding does not have (it has %d)", v.Arrange, len(sc.arrange))
	}
	if v.Arrange >= arranged {
		return fmt.Sprintf("refers to arrange %d, which does not run before it", v.Arrange)
	}
	call, ok := sc.arrange[v.Arrange].(ContractCall)
	if !ok {
		return fmt.Sprintf("refers to arrange %d, a %s, which returns no result: only a contractCall does", v.Arrange, sc.arrange[v.Arrange].Kind())
	}
	contract, look := findContract(sc.p, call.Component)
	op, ok := look(call.Operation)
	if !ok {
		return ""
	}
	if len(op.Result) == 0 || string(op.Result) == "null" {
		return fmt.Sprintf("refers to the result of %s, which declares none", op.Name)
	}
	if !schemaHasPath(op.Result, contract.Defs, v.Path) {
		return fmt.Sprintf("path %q does not resolve in the result of %s", v.Path, op.Name)
	}
	return ""
}

// refProblem is the reason a ref does not resolve, or "" when it does (or when the
// operation it points at is unresolved, which its own rule reports).
func (sc tpScope) refProblem(v RefValue, seq, probeIdx int) string {
	inProbe := probeIdx >= 0
	var target *StepBinding
	for i := range sc.steps {
		if sc.steps[i].Seq == v.Step {
			target = &sc.steps[i]
		}
	}
	if target == nil {
		return fmt.Sprintf("refers to step %d, which this scenario does not have", v.Step)
	}
	if v.Step >= seq && (!inProbe || v.Step != seq) {
		return fmt.Sprintf("refers to step %d, which does not run before it", v.Step)
	}
	op, contract, ok := sc.refOp(v, *target, seq, probeIdx)
	if !ok {
		return sc.refShapeProblem(v, *target, seq, probeIdx)
	}
	if len(op.Result) == 0 {
		return fmt.Sprintf("refers to the result of %s, which declares none", op.Name)
	}
	if !schemaHasPath(op.Result, contract.Defs, v.Path) {
		return fmt.Sprintf("path %q does not resolve in the result of %s", v.Path, op.Name)
	}
	return ""
}

// refShapeProblem reports an out-of-range or not-yet-run probe index; "" when the ref's
// operation is merely unresolved (another rule's finding).
func (sc tpScope) refShapeProblem(v RefValue, target StepBinding, seq, probeIdx int) string {
	if v.Probe == nil {
		return ""
	}
	if *v.Probe < 0 || *v.Probe >= len(target.Probes) {
		return fmt.Sprintf("refers to probe %d of step %d, which has %d", *v.Probe, v.Step, len(target.Probes))
	}
	if probeIdx >= 0 && v.Step == seq && *v.Probe >= probeIdx {
		return fmt.Sprintf("refers to probe %d of step %d, which does not run before it", *v.Probe, v.Step)
	}
	return ""
}

// refOp resolves the operation whose result a ref reads: the target step's, or the
// target probe's. ok is false when the ref is out of range, not yet run, or its
// operation is not designed.
func (sc tpScope) refOp(v RefValue, target StepBinding, seq, probeIdx int) (ContractOperation, ServiceContract, bool) {
	if v.Probe == nil {
		ts := sc.scopeOfSeq(target.Seq)
		op, ok := ts.op(target.Operation)
		return op, ts.contract, ok
	}
	if *v.Probe < 0 || *v.Probe >= len(target.Probes) || (probeIdx >= 0 && v.Step == seq && *v.Probe >= probeIdx) {
		return ContractOperation{}, ServiceContract{}, false
	}
	pr := target.Probes[*v.Probe]
	pc, pop := findContract(sc.p, pr.Component)
	op, ok := pop(pr.Operation)
	return op, pc, ok
}

// pathStatus is how one schema node answers "does it carry this member".
type pathStatus int

const (
	pathFound  pathStatus = iota // the member exists and is the returned node
	pathAbsent                   // the node is closed and has no such member
	pathOpen                     // the node does not state its shape: indeterminate, never a finding
)

// schemaHasPath reports whether path (dot-separated member names, a trailing "[]" per
// array level) resolves in schema, following $refs into defs. A node that does not state
// its shape (no properties, a oneOf, an unresolvable $ref) is indeterminate and counts
// as resolving: the rule never fires on ambiguity.
func schemaHasPath(schema json.RawMessage, defs map[string]json.RawMessage, path string) bool {
	if path == "" {
		return true
	}
	cur := schema
	for seg := range strings.SplitSeq(path, ".") {
		next, st := walkSegment(cur, defs, seg)
		switch st {
		case pathAbsent:
			return false
		case pathOpen:
			return true
		case pathFound:
			cur = next
		}
	}
	return true
}

// walkSegment follows one path segment: a member name, each trailing "[]" an array level.
// An empty segment is absent.
func walkSegment(cur json.RawMessage, defs map[string]json.RawMessage, seg string) (json.RawMessage, pathStatus) {
	if seg == "" {
		return nil, pathAbsent
	}
	name, arrays := seg, 0
	for strings.HasSuffix(name, "[]") {
		name = strings.TrimSuffix(name, "[]")
		arrays++
	}
	st := pathFound
	if name != "" {
		cur, st = schemaMember(cur, defs, name)
	}
	for ; arrays > 0 && st == pathFound; arrays-- {
		cur, st = schemaItems(cur, defs)
	}
	return cur, st
}

// schemaType is a JSON Schema "type", which is a string or an array of strings. A nullable node
// ({"type":["null","array"]}) reads as its one non-null type; any other array (a real union, or null
// alone) is an error, so the node is undecodable and every reader treats it as undetermined.
type schemaType string

// UnmarshalJSON accepts the string and the array form.
func (t *schemaType) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*t = schemaType(one)
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	many = slices.DeleteFunc(many, func(s string) bool { return s == "null" })
	if len(many) != 1 {
		// A real union, or null alone: the node is undetermined, which is what an undecodable node means.
		return fmt.Errorf("methodcheck: schema type %s names %d non-null types, want exactly 1", b, len(many))
	}
	*t = schemaType(many[0])
	return nil
}

// schemaNode is the slice of a JSON Schema node the path walk reads.
type schemaNode struct {
	Type       schemaType                 `json:"type"`
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
	Items      json.RawMessage            `json:"items"`
	AddlProps  json.RawMessage            `json:"additionalProperties"`
	OneOf      []json.RawMessage          `json:"oneOf"`
	AnyOf      []json.RawMessage          `json:"anyOf"`
	AllOf      []json.RawMessage          `json:"allOf"`
}

// openSchemaNode decodes a node after following its $ref chain; ok is false when the
// shape cannot be determined.
func openSchemaNode(node json.RawMessage, defs map[string]json.RawMessage) (schemaNode, bool) {
	for range 8 {
		tail, isRef := schemaRefTail(node)
		if !isRef {
			break
		}
		def, ok := defs[tail]
		if !ok {
			return schemaNode{}, false
		}
		node = def
	}
	var n schemaNode
	if len(node) == 0 || json.Unmarshal(node, &n) != nil {
		return schemaNode{}, false
	}
	if _, isRef := schemaRefTail(node); isRef {
		return schemaNode{}, false
	}
	if len(n.OneOf)+len(n.AnyOf)+len(n.AllOf) > 0 {
		return schemaNode{}, false
	}
	return n, true
}

// schemaMember is the named member of an object schema.
func schemaMember(node json.RawMessage, defs map[string]json.RawMessage, name string) (json.RawMessage, pathStatus) {
	n, ok := openSchemaNode(node, defs)
	if !ok {
		return nil, pathOpen
	}
	if sub, has := n.Properties[name]; has {
		return sub, pathFound
	}
	switch n.Type {
	case "string", "integer", "number", "boolean", "array":
		return nil, pathAbsent
	}
	if len(n.Properties) == 0 || (len(n.AddlProps) > 0 && string(n.AddlProps) != "false") {
		return nil, pathOpen
	}
	return nil, pathAbsent
}

// schemaItems is the element schema of an array schema.
func schemaItems(node json.RawMessage, defs map[string]json.RawMessage) (json.RawMessage, pathStatus) {
	n, ok := openSchemaNode(node, defs)
	if !ok {
		return nil, pathOpen
	}
	if n.Type != "array" {
		return nil, pathAbsent
	}
	if len(n.Items) == 0 {
		return nil, pathOpen
	}
	return n.Items, pathFound
}

// ---- TP-ARRANGE and TP-HOOK (arrange form) ----

// arrangeFindings is TP-ARRANGE over a binding's setup: a contract call names a designed
// operation with well-typed arguments and refs and, into a Manager or a Client, the plan
// principal it runs as (an `as`; any other layer carries none), a failNext names a designed operation
// of a ResourceAccess, a Utility or a Manager (never an Engine: it runs inline in the Manager's
// workflow code, so a one-shot fault cannot survive replay), a
// clock advance is a Go duration. A mutating stimulus of the
// scenario may not be arranged (TP-HOOK): the test would set up by doing the very thing it is
// meant to observe. A read-only stimulus may be arranged, since a read builds no state, with
// inputs that differ from every step of it (TP-HOOK otherwise).
func (sc tpScope) arrangeFindings(arrange []ArrangeCall) []Finding {
	var out []Finding
	for i, a := range arrange {
		out = append(out, sc.arrangeOne(a, i, fmt.Sprintf("%s %s arrange %d", sc.comp, sc.scenario, i))...)
	}
	return out
}

// arrangeOne checks arrange call i.
func (sc tpScope) arrangeOne(a ArrangeCall, i int, section string) []Finding {
	switch v := a.(type) {
	case ContractCall:
		return sc.contractCallFindings(v, i, section)
	case AdvanceClock:
		if _, err := time.ParseDuration(v.Duration); err != nil {
			return []Finding{tpFinding(ruleTPArrange, sc.l, "%s: advanceClock %q is not a Go duration (for example 90s, 5m, 36h)", section, v.Duration)}
		}
	case FailNext:
		return sc.failNextFindings(v, section)
	}
	return nil
}

// failNextFindings checks one failNext: a designed operation, and not an Engine's.
func (sc tpScope) failNextFindings(v FailNext, section string) []Finding {
	contract, op := findContract(sc.p, v.Component)
	if !opExists(op, v.Operation) {
		return []Finding{tpFinding(ruleTPArrange, sc.l, "%s: failNext %s.%s is not a designed operation", section, v.Component, v.Operation)}
	}
	if layer, _ := sc.calleeLayer(v.Component, contract); strings.EqualFold(layer, layerEngine) {
		return []Finding{tpFinding(ruleTPArrange, sc.l,
			"%s: failNext %s.%s targets an Engine: an Engine runs inline in the Manager's workflow code, so an arranged fault cannot be replayed; failNext targets a ResourceAccess, a Utility reached through an activity, or a Manager. Drive the branch with an input the Engine decides on; if no designed input can reach it, the branch is an upstream design defect to report, not a plan to write",
			section, v.Component, v.Operation)}
	}
	return nil
}

// opExists reports whether look resolves name.
func opExists(look opLookup, name string) bool {
	_, ok := look(name)
	return ok
}

// contractCallFindings checks one arrange contract call: the operation is designed, its
// arguments and expectation are well typed, and the principal it runs as fits the called
// component's layer (callPrincipalFindings). It is TP-HOOK when it performs a mutating stimulus
// of the scenario, or when it performs a read-only one with the inputs of a step of it; a
// read-only stimulus may be arranged with inputs that differ from every step of it.
func (sc tpScope) contractCallFindings(v ContractCall, i int, section string) []Finding {
	contract, look := findContract(sc.p, v.Component)
	cop, ok := look(v.Operation)
	if !ok {
		return []Finding{tpFinding(ruleTPArrange, sc.l, "%s: contractCall %s.%s is not a designed operation", section, v.Component, v.Operation)}
	}
	out := sc.callPrincipalFindings(v, contract, section)
	out = append(out, sc.arrangedStimulusFindings(v, cop, section)...)
	out = append(out, argFindings(v.Inputs, cop, contract, ruleTPArrange, ruleTPArrange, section, sc.l)...)
	if _, bare := v.Expect.(Succeeds); !bare { // an arrange call may Succeeds on a result op: it builds state
		out = append(out, expectFindings(v.Expect, cop, contract, ruleTPArrange, section, sc.l)...)
	}
	return append(out, sc.inputRefFindings(v.Inputs, 0, -1, i, section)...)
}

// callPrincipalFindings is the TP-ARRANGE rule on who an arrange contract call runs as. A call
// always runs somewhere: into a Manager or a Client it runs as the plan principal `as` names,
// because those layers authorize their caller and an anonymous call is refused at run time;
// into any other layer it reads no principal, so `as` has nothing to set. The called
// component's layer is the design's (the System component), else its contract's.
func (sc tpScope) callPrincipalFindings(v ContractCall, contract ServiceContract, section string) []Finding {
	layer, servesPrincipal := sc.calleeLayer(v.Component, contract)
	callee := v.Component + "." + v.Operation
	switch servesPrincipal {
	case true:
		switch _, known := sc.principals[v.As]; {
		case v.As == "":
			return []Finding{tpFinding(ruleTPArrange, sc.l,
				"%s: contractCall %s has no `as`: a %s authorizes its caller, so the call is refused when it runs anonymously; set `as` to one of the plan's principals (%s)",
				section, callee, layer, principalKeys(sc.principals))}
		case !known:
			return []Finding{tpFinding(ruleTPArrange, sc.l,
				"%s: contractCall %s runs as %q, which is none of the plan's principals (%s); record who the call runs as",
				section, callee, v.As, principalKeys(sc.principals))}
		}
	default:
		if v.As != "" {
			return []Finding{tpFinding(ruleTPArrange, sc.l,
				"%s: contractCall %s sets as %q, but a %s reads no principal: drop `as`",
				section, callee, v.As, layer)}
		}
	}
	return nil
}

// calleeLayer is the Method layer of the component a contract call targets, and whether that
// layer is served behind the principal edge (Manager or Client). The design's System component
// decides, found by the call's name and then by the contract's parent component (a facet
// contract's key is no System component); a contract's own layer is the last resort. System
// layers are lowercase wire names and contract layers are capitalized, so they compare
// case-insensitively.
func (sc tpScope) calleeLayer(comp string, contract ServiceContract) (string, bool) {
	layer := ""
	for _, name := range []string{comp, contract.Component} {
		if c, ok := sc.env.component(name); ok && c.Layer != "" {
			layer = c.Layer
			break
		}
	}
	if layer == "" {
		layer = contract.Layer
	}
	if layer == "" {
		layer = contract.Interface.Layer
	}
	return layer, strings.EqualFold(layer, layerManager) || strings.EqualFold(layer, layerClient)
}

// principalKeys lists a plan's principal names, sorted, for a finding's message.
func principalKeys(principals map[string]TestPrincipal) string {
	if len(principals) == 0 {
		return "none recorded"
	}
	keys := make([]string, 0, len(principals))
	for k := range principals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// arrangedStimulusFindings is TP-HOOK over one arrange contract call of operation cop: a mutating
// stimulus may not be arranged; a read-only stimulus may, with inputs that differ from every step
// of it (with a step's inputs it reads what that step reads).
func (sc tpScope) arrangedStimulusFindings(v ContractCall, cop ContractOperation, section string) []Finding {
	stimuli := sc.performsOwnStimulus(v)
	if len(stimuli) == 0 {
		return nil
	}
	if !cop.ReadOnly {
		return []Finding{tpFinding(ruleTPHook, sc.l,
			"%s: the setup calls %s.%s, which is a stimulus of this scenario; arranging by performing the action under test proves nothing about it", section, v.Component, v.Operation)}
	}
	for _, i := range stimuli {
		if i < len(sc.steps) && sc.steps[i].Operation == v.Operation && sameInputs(v.Inputs, sc.steps[i].Inputs) {
			return []Finding{tpFinding(ruleTPHook, sc.l,
				"%s: the setup calls %s.%s with the inputs of step %d, so it reads what that step reads and cannot disagree with it; arrange the read for a different subject (other inputs) whose answer the null fails", section, v.Component, v.Operation, sc.steps[i].Seq)}
		}
	}
	return nil
}

// performsOwnStimulus is the indexes of the scenario's stimuli an arrange call performs: those of
// its operation on the component it calls. Whether that is refused depends on the operation
// (arrangedStimulusFindings).
func (sc tpScope) performsOwnStimulus(v ContractCall) []int {
	callee := scenario.Normalize(v.Component)
	var out []int
	for i, stim := range sc.scn.Stimuli {
		if stim.Input.Op != v.Operation {
			continue
		}
		own := sc.forStimulus(stim)
		if callee == scenario.Normalize(own.comp) || callee == scenario.Normalize(own.contract.Component) {
			out = append(out, i)
		}
	}
	return out
}

// ---- TP-ACTOR-OBSERVED ----

// actorObservedFindings is TP-ACTOR-OBSERVED (interim predicate until S6, SPEC §14 S3): on a
// Client plan, a step whose stimulus is answered by replies (Replies, which only a Client's
// projection keeps) asserts what the actor is told. A browser surface asserts it as a UI
// observation; a machine client as the step's response, an Expect that Returns a result or
// Fails with an error. What the reply says is the test engineer's to state: the diagram draws
// only that the actor is told.
func (sc tpScope) actorObservedFindings(stim scenario.Stimulus, st StepBinding, cop ContractOperation, section string) []Finding {
	if len(stim.Replies) == 0 {
		return nil
	}
	if sc.web {
		return sc.webObservedFindings(stim.Replies, st, cop, section)
	}
	return sc.machineObservedFindings(stim.Replies, st, section)
}

// machineObservedFindings is the machine-client branch of TP-ACTOR-OBSERVED: the step's own
// expectation asserts the response the actor is told, so it Returns a result or Fails with an
// error; a bare Succeeds (or no expect) asserts nothing the actor could be told.
func (sc tpScope) machineObservedFindings(replies []scenario.Reply, st StepBinding, section string) []Finding {
	switch st.Expect.(type) {
	case Returns, Fails:
		return nil
	case Succeeds, nil:
	}
	return []Finding{tpFinding(ruleTPActorObserved, sc.l,
		"%s: the actor is told %s after this stimulus, but the step's expect asserts no response: expect the result it returns (returns) or the error it fails with (fails)", section, describeReplies(replies))}
}

// webObservedFindings: a browser surface's step must expect at least one UI observable.
func (sc tpScope) webObservedFindings(replies []scenario.Reply, st StepBinding, cop ContractOperation, section string) []Finding {
	if observesUI(cop, st.Expect) {
		if obs, err := ParseUIObservation(resultText(st.Expect)); err == nil && len(obs) > 0 {
			return nil
		}
	}
	return []Finding{tpFinding(ruleTPActorObserved, sc.l,
		"%s: the actor is told %s after this action, but the step expects no UI observable: assert what the user sees", section, describeReplies(replies))}
}

// describeReplies names the reply nodes, in path order.
func describeReplies(replies []scenario.Reply) string {
	nodes := make([]string, 0, len(replies))
	for _, r := range replies {
		nodes = append(nodes, r.Node)
	}
	return strings.Join(nodes, ", ")
}

// ---- TP-PRINCIPAL ----

// originatingActors is the sorted set of actors that originate a stimulus of the scenarios.
func originatingActors(env tpEnv, live []scenario.Scenario) []string {
	actors := map[string]bool{}
	for _, s := range live {
		for _, st := range s.Stimuli {
			for _, a := range stimulusActors(st) {
				actors[a] = env.actors[a] || actors[a]
			}
		}
	}
	var names []string
	for a, isActor := range actors {
		if isActor {
			names = append(names, a)
		}
	}
	sort.Strings(names)
	return names
}

// stimulusActors is the actor whose act reaches a stimulus and the alternative actors it stands
// for (Input.Actor and Input.ViaActors), without repeats; empty for a chain no actor opens. The
// stimulus's From and Via are its immediate callers, often components, and name no identity.
func stimulusActors(st scenario.Stimulus) []string {
	var out []string
	for _, a := range append([]string{st.Input.Actor}, st.Input.ViaActors...) {
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// principalFindings is TP-PRINCIPAL: every actor that originates a stimulus of a
// scenario the plan binds (not skips) has a principal with a subject to run as. One
// finding per missing actor, in actor order. required is false for a plan of a component
// that reads no principal (an Engine, a ResourceAccess): no actor needs one there, though
// a principal it does record is still held to TP-PRINCIPAL-DELEGATION.
func principalFindings(env tpEnv, comp string, rec TestPlanRecord, live []scenario.Scenario, required bool, l *Location) []Finding {
	var out []Finding
	for _, a := range originatingActors(env, live) {
		pr, ok := rec.Principals[a]
		switch {
		case !ok && required:
			out = append(out, tpFinding(ruleTPPrincipal, l, "%s: actor %q originates stimuli but the plan has no principal for it; record who the test runs as", comp, a))
		case !ok:
		case pr.Subject == "" && required:
			out = append(out, tpFinding(ruleTPPrincipal, l, "%s: the principal for actor %q has an empty subject", comp, a))
		default:
			out = append(out, delegationFindings(env, comp, a, pr, l)...)
		}
	}
	return out
}

// delegationFindings is TP-PRINCIPAL-DELEGATION over the principal of actor a.
func delegationFindings(env tpEnv, comp, a string, pr TestPrincipal, l *Location) []Finding {
	switch {
	case env.agents[a] && pr.OnBehalfOf == "":
		return []Finding{tpFinding(ruleTPPrincipalDelegation, l,
			"%s: actor %q is an agent, so its principal must say whose behalf it acts on: set onBehalfOf to the delegating human's subject (an agent call with no delegation is refused at run time)", comp, a)}
	case len(pr.Intents) > 0 && pr.OnBehalfOf == "":
		return []Finding{tpFinding(ruleTPPrincipalDelegation, l,
			"%s: the principal for actor %q declares intents but no onBehalfOf: intents are what a delegating human lets the agent do, so name the human in onBehalfOf or drop the intents", comp, a)}
	}
	return nil
}

// ---- TP-PRINCIPAL-RESOLVES ----

// servesPrincipal reports a component whose layer authorizes its caller (calleeLayer).
func servesPrincipal(p Project, env tpEnv, comp string) bool {
	contract, _ := findContract(p, comp)
	_, served := tpScope{env: env}.calleeLayer(comp, contract)
	return served
}

// principalResolveFindings is TP-PRINCIPAL-RESOLVES over one plan (label names it, live are the
// scenarios it binds and does not skip). A generated test runs a step, and its probes, as the
// principal keyed by one of the stimulus's actors, so a principal keyed by anything else is never
// run as (one finding per key, in every plan) unless an arrange call or a probe names it in `as`.
// A call into a Manager or a Client that finds no principal runs anonymously and is refused. Where
// required (principalFindings' flag: a Manager or Client plan, and the acceptance plan) that is
// TP-PRINCIPAL's finding, which names each missing actor, and it is not repeated here. Where not
// required (an Engine or ResourceAccess plan) TP-PRINCIPAL asks for none, so this rule reports it,
// one finding per step.
func principalResolveFindings(p Project, env tpEnv, label string, bindings []ScenarioBinding, live []scenario.Scenario, principals map[string]TestPrincipal, required bool, l *Location) []Finding {
	used := map[string]bool{}
	for _, a := range originatingActors(env, live) {
		used[a] = true
	}
	byID := map[string]scenario.Scenario{}
	for _, s := range live {
		byID[s.ID] = s
	}
	var out []Finding
	for _, b := range bindings {
		s, ok := byID[b.Scenario]
		if !ok || b.Skip != nil {
			continue
		}
		delete(byID, b.Scenario) // a scenario bound twice is judged once (TP-BOUND reports it)
		namedPrincipals(b, used)
		if !required {
			out = append(out, unresolvedStepFindings(p, env, label, s, b, principals, l)...)
		}
	}
	return append(out, unusedPrincipalFindings(label, principals, used, l)...)
}

// unresolvedStepFindings is the per-step half of TP-PRINCIPAL-RESOLVES over one live binding of a
// plan TP-PRINCIPAL does not hold to principals (an Engine's, a ResourceAccess's): a step, or a
// probe without `as`, calls into a Manager or a Client and none of the stimulus's actors has a
// principal. In every other plan TP-PRINCIPAL owns that case.
func unresolvedStepFindings(p Project, env tpEnv, label string, s scenario.Scenario, b ScenarioBinding, principals map[string]TestPrincipal, l *Location) []Finding {
	if len(b.Steps) != len(s.Stimuli) {
		return nil // TP-STEP reports it
	}
	var out []Finding
	for i, st := range b.Steps {
		actors := stimulusActors(s.Stimuli[i])
		resolved := slices.ContainsFunc(actors, func(a string) bool { _, ok := principals[a]; return ok })
		if len(actors) == 0 || resolved || !stepAuthorizes(p, env, s.Stimuli[i], st) {
			continue
		}
		out = append(out, tpFinding(ruleTPPrincipalResolves, l,
			"%s %s step %d: the stimulus is originated by %s, and the plan has a principal for none of them (%s): the call would run anonymously and be refused",
			label, s.ID, st.Seq, strings.Join(actors, " or "), principalKeys(principals)))
	}
	return out
}

// unusedPrincipalFindings is the per-key half of TP-PRINCIPAL-RESOLVES.
func unusedPrincipalFindings(label string, principals map[string]TestPrincipal, used map[string]bool, l *Location) []Finding {
	var out []Finding
	for _, key := range slices.Sorted(maps.Keys(principals)) {
		if !used[key] {
			out = append(out, tpFinding(ruleTPPrincipalResolves, l,
				"%s: principal %q is no originating actor of a bound scenario and no arrange or probe `as`: principals are keyed by the originating actor, not a calling component", label, key))
		}
	}
	return out
}

// namedPrincipals marks the principals a binding's arrange contract calls and probes name in `as`.
func namedPrincipals(b ScenarioBinding, used map[string]bool) {
	for _, a := range b.Arrange {
		if c, ok := a.(ContractCall); ok {
			used[c.As] = true
		}
	}
	for _, st := range b.Steps {
		for _, pr := range st.Probes {
			used[pr.As] = true
		}
	}
}

// stepAuthorizes reports a step that makes a call as the stimulus's actor into a component that
// authorizes its caller: the stimulus itself, or a probe that names no `as` of its own.
func stepAuthorizes(p Project, env tpEnv, stim scenario.Stimulus, st StepBinding) bool {
	return servesPrincipal(p, env, stim.Input.To) || slices.ContainsFunc(st.Probes, func(pr Probe) bool {
		return pr.As == "" && servesPrincipal(p, env, pr.Component)
	})
}

package methodcheck

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// rules_testplan_probes.go is the TP rules of FPC plan 2, Task 2.13c: the ways a probe or an
// expectation can look like evidence and be none. A probe that re-asks the question the step just
// answered agrees with itself (TP-PROBE-SELF); a probe on a long-poll verb hangs the test that
// generated it (TP-PROBE-POLLING); an agent with no delegation is refused at run time
// (TP-PRINCIPAL-DELEGATION, in principalFindings); an expectation an operation that did nothing
// already satisfies cannot tell the operation from its absence (TP-EXPECT-ZERO), and a plan whose
// every observation a null operation satisfies as well proves nothing of it (TP-NULL-SATISFIED).

const (
	// ruleTPProbeSelf: a probe may not call the step's own stimulus operation on the same component
	// with the same inputs. Error.
	ruleTPProbeSelf RuleID = "TP-PROBE-SELF"
	// ruleTPProbePolling: a probe on a Utility long-poll verb (Subscribe, Await, Wait*) blocks. Error.
	ruleTPProbePolling RuleID = "TP-PROBE-POLLING"
	// ruleTPPrincipalDelegation: an agent actor's principal must declare onBehalfOf. Error.
	ruleTPPrincipalDelegation RuleID = "TP-PRINCIPAL-DELEGATION"
	// ruleTPExpectZero: an expectation equal to the operation's zero result is almost certainly
	// vacuous. Warning. A zero step is legitimate only beside evidence TP-NULL-SATISFIED accepts.
	ruleTPExpectZero RuleID = "TP-EXPECT-ZERO"
	// ruleTPNullSatisfied: a stimulus operation whose every step expects its zero result and whose
	// effect the plan never observes is indistinguishable from a null subject; so is a read-only
	// operation whose every step expects its zero result and whose answer no later step uses. Error.
	ruleTPNullSatisfied RuleID = "TP-NULL-SATISFIED"
	// ruleTPFalsifiable: a success step on a read-only operation carries no probe. A read cannot change
	// state, so a probe's observation is the same before and after it and can never pass the generated
	// differential; the step asserts its own result instead. Error.
	ruleTPFalsifiable RuleID = "TP-FALSIFIABLE"
)

// tpWarning builds a Warning finding of the family.
func tpWarning(id RuleID, l *Location, format string, args ...any) Finding {
	return Finding{RuleID: id, Severity: SeverityWarning, Message: fmt.Sprintf(format, args...), Location: l}
}

// ---- TP-PRINCIPAL-DELEGATION (classification half; the check is in principalFindings) ----

// agentWords are the words of an actor's role that classify it as an automated agent.
var agentWords = map[string]bool{"agent": true, "agents": true, "assistant": true, "assistants": true}

// isAgentActor reports an actor the use case classifies as an agent: kind "agent", or a role
// with the word agent or assistant in it.
func isAgentActor(a Actor) bool {
	if strings.EqualFold(a.Kind, "agent") {
		return true
	}
	words := strings.FieldsFunc(strings.ToLower(a.Role), func(r rune) bool { return !unicode.IsLetter(r) })
	for _, w := range words {
		if agentWords[w] {
			return true
		}
	}
	return false
}

// ---- TP-FALSIFIABLE ----

// falsifiableFindings is TP-FALSIFIABLE: a step that does not expect an error, on a read-only
// operation, with any probe. The generated test runs a probe before and after the step and requires
// the two observations to differ; a read changes nothing, so no probe can differ. The step asserts
// its result, which discharges what the plan observes (TP-STATE, TP-ACTOR-OBSERVED).
func (sc tpScope) falsifiableFindings(st StepBinding, op ContractOperation, section string) []Finding {
	if !op.ReadOnly || expectFails(st.Expect) || len(st.Probes) == 0 {
		return nil
	}
	return []Finding{tpFinding(ruleTPFalsifiable, sc.l,
		"%s: %s is read-only and the step carries a probe; a read cannot change state, so the probe can never pass the generated differential: drop the probe and assert the step's result instead", section, op.Name)}
}

// ---- TP-PROBE-SELF ----

// probeSelfFindings is TP-PROBE-SELF: a probe that calls the step's own operation on the step's own
// component with the same inputs reads the very thing the step returned, so it is true whether or not
// the step did anything.
func (sc tpScope) probeSelfFindings(st StepBinding, section string) []Finding {
	var out []Finding
	for i, pr := range st.Probes {
		if pr.Operation != st.Operation || !sc.isOwnComponent(pr.Component) || !sameInputs(pr.Inputs, st.Inputs) {
			continue
		}
		out = append(out, tpFinding(ruleTPProbeSelf, sc.l,
			"%s: probe %d calls %s.%s with the step's own inputs, so it re-reads the step's result and cannot disagree with it; probe a different read (another operation or another component) that shows the step's effect", section, i, pr.Component, pr.Operation))
	}
	return out
}

// isOwnComponent reports a component name that is the plan's own (its key, or the component a facet
// contract belongs to).
func (sc tpScope) isOwnComponent(name string) bool {
	callee := scenario.Normalize(name)
	return callee == scenario.Normalize(sc.comp) || (sc.contract.Component != "" && callee == scenario.Normalize(sc.contract.Component))
}

// sameInputs reports two input lists that supply the same values to the same parameters.
func sameInputs(a, b []TestArg) bool {
	if len(a) != len(b) {
		return false
	}
	byName := make(map[string]TestArgValue, len(b))
	for _, x := range b {
		byName[x.Name] = x.Value
	}
	for _, x := range a {
		other, ok := byName[x.Name]
		if !ok || !sameValue(x.Value, other) {
			return false
		}
	}
	return true
}

// sameValue compares two argument values: literals as JSON documents, refs structurally.
func sameValue(a, b TestArgValue) bool {
	switch x := a.(type) {
	case LiteralValue:
		y, ok := b.(LiteralValue)
		return ok && sameJSON(x.JSON, y.JSON)
	case RefValue:
		y, ok := b.(RefValue)
		return ok && reflect.DeepEqual(x, y)
	case PlanRef:
		y, ok := b.(PlanRef)
		return ok && x == y
	case ArrangeRef:
		y, ok := b.(ArrangeRef)
		return ok && x == y
	}
	return false
}

// sameJSON compares two JSON texts as documents (whitespace and key order do not matter).
func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return string(a) == string(b)
	}
	return reflect.DeepEqual(x, y)
}

// ---- TP-PROBE-POLLING ----

// pollingVerbs are the Utility long-poll verbs: an operation named with one of them as its leading
// word waits for something to happen.
var pollingVerbs = []string{"Subscribe", "Await", "Wait"}

// PollingOperation reports an operation name whose leading word is a long-poll verb: the verb itself,
// or the verb followed by a capitalised word (SubscribeInvoice, WaitForInvoice).
func PollingOperation(name string) bool {
	for _, v := range pollingVerbs {
		rest, ok := strings.CutPrefix(name, v)
		if !ok {
			continue
		}
		if rest == "" || unicode.IsUpper([]rune(rest)[0]) {
			return true
		}
	}
	return false
}

// pollingFindings is TP-PROBE-POLLING for one probe's operation.
func pollingFindings(op ContractOperation, section string, l *Location) []Finding {
	if !PollingOperation(op.Name) {
		return nil
	}
	return []Finding{tpFinding(ruleTPProbePolling, l,
		"%s: %s is a long-poll verb: a probe that waits for an event can hang the test (the generated harness bounds it and fails the step as timed out); probe a non-blocking read of the same state instead", section, op.Name)}
}

// ---- TP-EXPECT-ZERO ----

// expectZeroFindings is TP-EXPECT-ZERO: an expected result that the operation's zero result (an empty
// string, zero, false, every member of an object unset) already satisfies. A null subject returns
// exactly that, so the assertion cannot tell the operation from its absence. An empty result, which
// asserts nothing at all, is TP-EXPECT-REQUIRED's. A deliberately-zero outcome is legitimate, hence
// a Warning: a zero step is legitimate only beside evidence TP-NULL-SATISFIED accepts, and that rule
// is the Error when the plan holds no such evidence (for a read-only operation, c3 of that rule: a
// read has no effect to observe, so its zero steps are evidence of nothing unless a later step uses
// the answer). Both rules share zeroResult, the zero a null subject returns as the generated
// comparator sees it, so an expectation like {"todos":[]} on a required array, or {"note":""} on an
// optional member, is not zero here: the null's null array and omitted member do not satisfy it.
func expectZeroFindings(expect Expect, op ContractOperation, contract ServiceContract, section string, l *Location) []Finding {
	if !expectsZero(expect, op, contract) {
		return nil
	}
	return []Finding{tpWarning(ruleTPExpectZero, l,
		"%s: the expected result %s is what %s returns when it does nothing (its zero result), so a null subject satisfies it; assert a value the operation has to produce, or pair the step with evidence TP-NULL-SATISFIED accepts (a read that differs from the state before it, a call that targets something an earlier step created)", section, resultText(expect), op.Name)}
}

// expectsZero reports a non-error, non-empty expected result that the operation's zero result satisfies.
// An uncomputable zero result predicts nothing.
func expectsZero(expect Expect, op ContractOperation, contract ServiceContract) bool {
	r, ok := expect.(Returns)
	if !ok || emptyValue(r.Value) || len(op.Result) == 0 {
		return false
	}
	zero, ok := zeroResult(op.Result, contract.Defs, 0)
	if !ok {
		return false
	}
	var want any
	if json.Unmarshal(r.Value, &want) != nil {
		return false // a Returns value is JSON; an undecodable one predicts nothing
	}
	return zeroSatisfies(want, zero)
}

// ZeroResult is what a null subject returns for a result schema (zeroResult), as JSON, or nil when that
// is undecidable. The schema is self-contained: its references resolve against its own top-level $defs
// (a schema with none, such as a form's inlined hole schema, resolves nothing). It is the one null model,
// reached through testplan.ZeroResult; Task 6.7 moves the body into testplan and deletes this wrapper.
func ZeroResult(schema json.RawMessage) json.RawMessage {
	var top struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	_ = json.Unmarshal(schema, &top) // a schema that is no object has no $defs, and zeroResult refuses it
	zero, ok := zeroResult(schema, top.Defs, 0)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(zero)
	if err != nil {
		return nil
	}
	return raw
}

// ZeroSatisfies reports whether the zero result satisfies the expectation want (decoded with
// json.Unmarshal), with the generated subset assertion's semantics (zeroSatisfies).
func ZeroSatisfies(want, zero any) bool { return zeroSatisfies(want, zero) }

// EmptyValue reports a Returns value that asserts nothing: absent, null or {} (TP-EXPECT-REQUIRED).
func EmptyValue(v json.RawMessage) bool { return emptyValue(v) }

// zeroResult is the JSON form of what a null subject returns, as the generated comparator sees it: the
// json.Marshal of the Go zero value modelgen emits for schema (modelgen/emit_defs.go emitStructField),
// judged by the generated subset() (testgen/emit_go.go matchHelpers). The correspondence:
//   - a string, number or boolean is "", 0, false;
//   - an array or map is a nil slice or map, which marshals null (never []);
//   - an object is a struct: a required member keeps its zero (a required nested object is its zero
//     object), while a non-required member is a pointer with omitempty, so the zero OMITS it and an
//     expectation naming it ({"note":""} on an optional note) is not satisfied by the null.
//
// ok is false for a schema that does not state its shape.
func zeroResult(schema json.RawMessage, defs map[string]json.RawMessage, depth int) (any, bool) {
	if depth > 8 {
		return nil, false
	}
	n, ok := openSchemaNode(schema, defs)
	if !ok {
		return nil, false
	}
	switch n.Type {
	case "string":
		return "", true
	case "integer", "number":
		return float64(0), true
	case "boolean":
		return false, true
	case "array":
		return nil, true
	case "object", "":
		return zeroObject(n, defs, depth)
	}
	return nil, false
}

// zeroObject is the zero result of an object schema: a map of its required properties' zeros; a
// non-required property is omitted (see zeroResult). ok is false when the object states no properties.
func zeroObject(n schemaNode, defs map[string]json.RawMessage, depth int) (any, bool) {
	if len(n.Properties) == 0 {
		return nil, false
	}
	required := make(map[string]bool, len(n.Required))
	for _, r := range n.Required {
		required[r] = true
	}
	obj := make(map[string]any, len(n.Properties))
	for name, sub := range n.Properties {
		if !required[name] {
			continue
		}
		if z, ok := zeroResult(sub, defs, depth+1); ok {
			obj[name] = z
		}
	}
	return obj, true
}

// zeroSatisfies reports whether the zero result is a JSON superset of want, with the generated
// assertion's semantics: every expected member present and matching, arrays element-wise, scalars equal.
func zeroSatisfies(want, zero any) bool {
	switch w := want.(type) {
	case map[string]any:
		return zeroSatisfiesObject(w, zero)
	case []any:
		return zeroSatisfiesArray(w, zero)
	default:
		return reflect.DeepEqual(want, zero)
	}
}

// zeroSatisfiesObject is zeroSatisfies for an expected object: every expected member present and matching.
func zeroSatisfiesObject(w map[string]any, zero any) bool {
	z, ok := zero.(map[string]any)
	if !ok {
		return false
	}
	for k, wv := range w {
		zv, ok := z[k]
		if !ok || !zeroSatisfies(wv, zv) {
			return false
		}
	}
	return true
}

// zeroSatisfiesArray is zeroSatisfies for an expected array: same length, element-wise.
func zeroSatisfiesArray(w []any, zero any) bool {
	z, ok := zero.([]any)
	if !ok || len(z) != len(w) {
		return false // a null zero (nil) is not an array
	}
	for i := range w {
		if !zeroSatisfies(w[i], z[i]) {
			return false
		}
	}
	return true
}

// ---- TP-NULL-SATISFIED ----

// nullSatisfiedFindings is TP-NULL-SATISFIED. The null-subject run nulls one stimulus operation across
// the whole scenario (arrange included): it returns its zero result (zeroResult) with a nil error and
// has no effect, while the other operations are real. An operation O on the plan's own component is
// indistinguishable from that run when (a) no arrange call calls O, (b) every step calling O expects a
// non-error, non-empty result O's zero result satisfies, and (c) one of:
//   - c1: everything the plan observes at or after the first O step repeats an observation made since
//     the last state-changing step before it;
//   - c2: every O step is inert: it addresses, by a literal, an id the contract mints, so the real
//     operation addresses an id never handed out and does nothing (a binding that seeds a resource may
//     hand that id out in its fixture, so c2 does not apply to it);
//   - c3, for a read-only O of a client plan: no later step or probe input refs (RefValue.Step) an O
//     step. A read has no effect to observe, so its zero answers are all the plan could show, and the
//     null's (zero, nil error) survives them. An arrange call of a read-only O does not exempt it.
//
// A prediction the rule cannot compute (no zero result, an unknown operation) is no finding. One
// finding per (binding, operation), in the order of first call.
func (sc tpScope) nullSatisfiedFindings(b ScenarioBinding) []Finding {
	var out []Finding
	done := map[string]bool{}
	for _, st := range b.Steps {
		if done[st.Operation] {
			continue
		}
		done[st.Operation] = true
		if f, ok := sc.nullSatisfiedOp(b, st.Operation); ok {
			out = append(out, f)
		}
	}
	return out
}

// nullSatisfiedOp judges one stimulus operation of the binding.
func (sc tpScope) nullSatisfiedOp(b ScenarioBinding, name string) (Finding, bool) {
	op, ok := sc.op(name)
	if !ok {
		return Finding{}, false
	}
	if op.ReadOnly {
		return sc.nullSatisfiedRead(b, name, op)
	}
	if sc.arrangeCalls(b.Arrange, name) {
		return Finding{}, false
	}
	first, seqs, zero := sc.zeroCalls(b.Steps, name, op)
	if !zero {
		return Finding{}, false
	}
	var held []string
	if onlyRepeatsEarlier(sc, b.Steps, first, name) {
		held = append(held, "c1: everything the plan observes at or after the first call repeats an observation made before it")
	}
	if sc.allInert(b.Arrange, b.Steps, name, op) && sc.nothingObservedDiffers(b.Steps, first, name) {
		held = append(held, "c2: every call addresses by a literal an id the contract mints, which no step handed out")
	}
	if len(held) == 0 {
		return Finding{}, false
	}
	return tpFinding(ruleTPNullSatisfied, sc.l,
		"%s %s: %s (steps %v) is satisfied by a null subject: it expects only its zero result and the plan observes no effect (%s); give %s an effect the plan observes: create the target in an earlier step and ref its result, expect a non-zero result, or add a later read that differs from the state before it",
		sc.comp, sc.scenario, name, seqs, strings.Join(held, "; "), name), true
}

// nullSatisfiedRead is c3: a read-only operation every one of whose steps expects its zero result, and
// whose answer no later step or probe input refs. The null subject also serves the plan's own arrange
// calls and own-component probes, and the scenario asserts their expectations, so an arrange call or probe
// of the operation expecting an error or a result the zero does not satisfy fails the null run (it is
// killed, not a survivor) and exempts the operation; one with an empty or zero-satisfied expectation does
// not. The remedy is in-plan only, never an extra step (TP-STEP fixes one step per projected stimulus):
// bind an existing step of the operation to inputs whose answer is non-zero, ref its answer from a later
// step or probe input, add a probe the null fails on a mutating step, or add an own-component arrange call
// the null fails. That arrange call reads a different subject (inputs that differ from every step of the
// operation, TP-HOOK) whose state something other than a stimulus built, so it cures a branch that fixes
// the steps' answer to zero. Only when no input of the contract can make the read answer non-zero or fail
// is it a contract defect for detailedDesign, and the all-steps-call message says so
// [DISC-E].
func (sc tpScope) nullSatisfiedRead(b ScenarioBinding, name string, op ContractOperation) (Finding, bool) {
	_, seqs, zero := sc.zeroCalls(b.Steps, name, op)
	if !zero || stepsRefd(b.Steps, seqs) || sc.killedByNullOutsideSteps(b, name, op) {
		return Finding{}, false
	}
	head := "%s %s: %s (steps %v) is satisfied by a null subject: it is read-only and every call expects its zero result (c3); " +
		"adding a step is no cure: TP-STEP binds one step per projected stimulus; "
	// The arrange outlet both messages name: TP-HOOK admits it only with inputs no step of the read has.
	const arranged = "an own-component arrange call of %s for a different subject (another owner, say: inputs that differ from every step of it), " +
		"after arranging the state that makes its answer non-zero (by an operation that is no stimulus of this scenario), " +
		"expecting that non-zero answer or an error the operation declares"
	if allStepsCall(b.Steps, name) {
		// Every step is a successful call of the read, so TP-FALSIFIABLE refuses a probe on any of them and
		// no later step is anything but the same read: only the answer itself or an arrange call remains.
		msg := head + "bind a step of %s to inputs whose contract answer is non-zero (a permitted read for the owner, non-blank wording, a list with an incomplete todo), " +
			"or, also when the scenario's branch fixes the steps' answer to the zero result, add " + arranged +
			"; a probe is no outlet here, since TP-FALSIFIABLE refuses a probe on a read-only step. " +
			"Only when no input of the contract can make %s answer non-zero or fail does no binding cure it: that is a contract defect for detailedDesign [DISC-E] " +
			"(an outcome enum with no empty member, or the refusal as a contract error code), not the plan's to fix"
		return tpFinding(ruleTPNullSatisfied, sc.l, msg, sc.comp, sc.scenario, name, seqs, name, name, name), true
	}
	msg := head + "bind an existing step of %s to inputs whose contract answer is non-zero " +
		"(a permitted read for the owner, non-blank wording, a list with an incomplete todo); ref its answer from a later step's or probe's input; " +
		"add a probe of it (on a mutating step) whose expectation the null fails; or add " + arranged
	return tpFinding(ruleTPNullSatisfied, sc.l, msg, sc.comp, sc.scenario, name, seqs, name, name), true
}

// allStepsCall reports whether every step of the binding calls name: under TP-STEP, every projected
// stimulus is that read, so the plan has no other step to bind.
func allStepsCall(steps []StepBinding, name string) bool {
	for _, st := range steps {
		if st.Operation != name {
			return false
		}
	}
	return true
}

// killedByNullOutsideSteps reports an arrange call or own-component probe of name whose expectation the
// null's (zero, nil error) fails.
func (sc tpScope) killedByNullOutsideSteps(b ScenarioBinding, name string, op ContractOperation) bool {
	return sc.arrangeKilled(b.Arrange, name, op) || sc.probeKilled(b.Steps, name, op)
}

func (sc tpScope) arrangeKilled(arrange []ArrangeCall, name string, op ContractOperation) bool {
	for _, a := range arrange {
		if c, ok := a.(ContractCall); ok && c.Operation == name && sc.isOwnComponent(c.Component) && sc.failsNull(c.Expect, op) {
			return true
		}
	}
	return false
}

func (sc tpScope) probeKilled(steps []StepBinding, name string, op ContractOperation) bool {
	for _, st := range steps {
		for _, pr := range st.Probes {
			if pr.Operation == name && sc.isOwnComponent(pr.Component) && sc.failsNull(pr.Expect, op) {
				return true
			}
		}
	}
	return false
}

// failsNull reports an expectation the null subject's zero result and nil error does not satisfy: an
// expected error, or a non-empty result the zero does not satisfy. An empty expectation asserts nothing.
func (sc tpScope) failsNull(expect Expect, op ContractOperation) bool {
	switch v := expect.(type) {
	case Fails:
		return true
	case Returns:
		return !emptyValue(v.Value) && !expectsZero(v, op, sc.contract)
	case Succeeds:
		return false // a null subject returns without error
	}
	return false // an absent expectation asserts nothing
}

// stepsRefd reports whether any step input or probe input refs one of the steps seqs.
func stepsRefd(steps []StepBinding, seqs []int) bool {
	called := map[int]bool{}
	for _, q := range seqs {
		called[q] = true
	}
	for _, st := range steps {
		if refsCalled(st.Inputs, called) {
			return true
		}
		for _, pr := range st.Probes {
			if refsCalled(pr.Inputs, called) {
				return true
			}
		}
	}
	return false
}

// refsCalled reports whether an input is a RefValue to one of the called steps. An ArrangeRef
// names an arrange call and never a step, so it uses no step's answer.
func refsCalled(ins []TestArg, called map[int]bool) bool {
	for _, in := range ins {
		if r, ok := in.Value.(RefValue); ok && called[r.Step] {
			return true
		}
	}
	return false
}

// zeroCalls is b of the rule: the index of the first step calling name, the seqs of all of them, and
// whether every one expects a non-error result the operation's zero result satisfies (false when none).
func (sc tpScope) zeroCalls(steps []StepBinding, name string, op ContractOperation) (first int, seqs []int, zero bool) {
	first = -1
	for i, st := range steps {
		if st.Operation != name {
			continue
		}
		if !expectsZero(st.Expect, op, sc.contract) {
			return 0, nil, false
		}
		if first < 0 {
			first = i
		}
		seqs = append(seqs, st.Seq)
	}
	return first, seqs, first >= 0
}

// allInert is c2: every step calling name is inert.
func (sc tpScope) allInert(arrange []ArrangeCall, steps []StepBinding, name string, op ContractOperation) bool {
	minted := mintedDefs(sc.contract)
	for i, st := range steps {
		if st.Operation == name && !literalMintedInput(st, op, minted, handedOut(arrange, steps[:i], name)) {
			return false
		}
	}
	return true
}

// nothingObservedDiffers is the observation half of c2: an inert call changes nothing, so what the plan
// observes at or after it must be what it observed before it. When it observed nothing before it (it is the first step) there is no earlier state to compare with, and the arranged state is not an
// observation, so the call stays inert; otherwise it is c1's comparison.
func (sc tpScope) nothingObservedDiffers(steps []StepBinding, first int, name string) bool {
	if first == 0 {
		return true
	}
	return onlyRepeatsEarlier(sc, steps, first, name)
}

// handedOut are the literal values the plan itself passes to the component before a step: the inputs of
// every arrange contract call and of every earlier step that does not call name. A value the plan hands
// out is a key or an owner the plan chose, so a later call addressing it may find something.
func handedOut(arrange []ArrangeCall, earlier []StepBinding, name string) map[string]bool {
	out := map[string]bool{}
	for _, a := range arrange {
		if c, ok := a.(ContractCall); ok {
			addLiterals(out, c.Inputs)
		}
	}
	for _, st := range earlier {
		if st.Operation != name {
			addLiterals(out, st.Inputs)
		}
	}
	return out
}

// addLiterals records the elements of every literal input into set.
func addLiterals(set map[string]bool, ins []TestArg) {
	for _, in := range ins {
		if lit, ok := in.Value.(LiteralValue); ok {
			for _, v := range literalElements(lit.JSON) {
				set[v] = true
			}
		}
	}
}

// literalElements is a literal's canonical JSON, or each element's when it is an array, or each leaf's
// when it is an object: a key chosen inside an object literal is a value the plan hands out.
func literalElements(raw json.RawMessage) []string {
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		var out []string
		for _, e := range arr {
			out = append(out, literalElements(e)...)
		}
		return out
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		var out []string
		for _, e := range obj {
			out = append(out, literalElements(e)...)
		}
		return out
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return []string{string(b)}
}

// arrangeCalls reports an arrange call to the plan's own component operation name.
func (sc tpScope) arrangeCalls(arrange []ArrangeCall, name string) bool {
	for _, a := range arrange {
		if c, ok := a.(ContractCall); ok && c.Operation == name && sc.isOwnComponent(c.Component) {
			return true
		}
	}
	return false
}

// observation is one read the plan makes: a step or a probe, with what it expects.
type observation struct {
	component, operation string
	inputs               []TestArg
	expect               Expect
}

// sameObservation reports two reads of the same operation on the same inputs expecting the same outcome.
func sameObservation(a, b observation) bool {
	return scenario.Normalize(a.component) == scenario.Normalize(b.component) &&
		a.operation == b.operation && sameInputs(a.inputs, b.inputs) &&
		sameExpect(a.expect, b.expect)
}

// stepObservations is the step's own call followed by its probes.
func (sc tpScope) stepObservations(st StepBinding) []observation {
	obs := []observation{{sc.comp, st.Operation, st.Inputs, st.Expect}}
	for _, pr := range st.Probes {
		obs = append(obs, observation{pr.Component, pr.Operation, pr.Inputs, pr.Expect})
	}
	return obs
}

// onlyRepeatsEarlier is c1: every step at or after index first that does not call op, and every probe
// of any step at or after it, repeats an observation of the state the first call found. That state is
// what was observed since the last state-changing step before first (that step's own probes included),
// or everything observed before first when no such step exists: an observation older than a
// state-changing step describes a state that step replaced. Vacuously true when nothing else follows.
func onlyRepeatsEarlier(sc tpScope, steps []StepBinding, first int, op string) bool {
	var before []observation
	for _, st := range steps[lastChangeBefore(sc, steps, first):first] {
		before = append(before, sc.stepObservations(st)...)
	}
	for _, st := range steps[first:] {
		obs := sc.stepObservations(st)
		if st.Operation == op {
			obs = obs[1:]
		}
		for _, o := range obs {
			if !slices.ContainsFunc(before, func(e observation) bool { return sameObservation(o, e) }) {
				return false
			}
		}
	}
	return true
}

// lastChangeBefore is the index of the last step before first that is not a read-only call (an
// unknown operation counts as a change), or 0 when every step before it only reads.
func lastChangeBefore(sc tpScope, steps []StepBinding, first int) int {
	for i := first - 1; i > 0; i-- {
		if o, ok := sc.op(steps[i].Operation); !ok || !o.ReadOnly {
			return i
		}
	}
	return 0
}

// literalMintedInput is c2 for one step: the step addresses, only through non-empty literals, an id the
// contract mints. A target taken from a result (a RefValue to an earlier step, an ArrangeRef to the
// arrange call that created it) is no literal, so such a step is never inert. Every input whose parameter is a minted def (or an array of it) is the one addressing
// the target: all of them must be non-empty literals the plan did not hand out, and there must be one.
// Other inputs (an owner, a flag) say nothing about the target.
func literalMintedInput(st StepBinding, op ContractOperation, minted map[string]bool, handed map[string]bool) bool {
	found := false
	for _, p := range op.Params {
		in, ok := inputNamed(st.Inputs, p.Name)
		if !ok || !minted[paramDef(p.Schema)] {
			continue
		}
		if !inertLiteral(in, handed) {
			return false
		}
		found = true
	}
	return found
}

// inertLiteral reports a non-empty literal none of whose elements the plan handed out.
func inertLiteral(in TestArg, handed map[string]bool) bool {
	lit, ok := in.Value.(LiteralValue)
	if !ok || !nonEmptyLiteral(lit.JSON) {
		return false
	}
	return !slices.ContainsFunc(literalElements(lit.JSON), func(v string) bool { return handed[v] })
}

func inputNamed(ins []TestArg, name string) (TestArg, bool) {
	for _, in := range ins {
		if in.Name == name {
			return in, true
		}
	}
	return TestArg{}, false
}

// nonEmptyLiteral reports a non-empty string or a non-empty array.
func nonEmptyLiteral(raw json.RawMessage) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	}
	return false
}

// paramDef is the $def a parameter's schema names, directly or as the items of an array; "" when none.
func paramDef(schema json.RawMessage) string {
	if tail, ok := SchemaRefTail(schema); ok {
		return tail
	}
	var n schemaNode
	if json.Unmarshal(schema, &n) != nil || n.Type != "array" {
		return ""
	}
	tail, _ := SchemaRefTail(n.Items)
	return tail
}

// mintedDefs are the $defs the contract hands out: some state-changing operation returns D somewhere in
// its result and takes no parameter of D (or an array of it). A read only echoes what is stored, so it
// mints nothing. Recall of a list that carries its owner mints no
// OwnerID, since it takes one.
func mintedDefs(c ServiceContract) map[string]bool {
	minted := map[string]bool{}
	for _, op := range c.Interface.Operations {
		if op.ReadOnly {
			continue
		}
		taken := map[string]bool{}
		for _, p := range op.Params {
			addAll(taken, DefsReached(p.Schema, c.Defs))
		}
		returned := map[string]bool{}
		addAll(returned, DefsReached(op.Result, c.Defs))
		for d := range returned {
			minted[d] = minted[d] || !taken[d]
		}
	}
	return minted
}

// DefsReached is every $def a schema reaches, in name order, through $ref, properties and items,
// following each $def's own schema. A type written as an array ({"type":["null","array"]}) is walked
// like its non-null type. It is the one structural Def walk: mintedDefs and testplan.Mints share it.
func DefsReached(schema json.RawMessage, defs map[string]json.RawMessage) []string {
	reached := map[string]bool{}
	walkDefs(schema, defs, reached)
	out := make([]string, 0, len(reached))
	for d := range reached {
		out = append(out, d)
	}
	slices.Sort(out)
	return out
}

func addAll(into map[string]bool, names []string) {
	for _, n := range names {
		into[n] = true
	}
}

// walkDefs is a reachability closure: a $def's expansion does not depend on the path that reached it, so
// the visited set alone bounds $ref cycles and the result is independent of map order. Inline nesting is
// finite (it is a decoded JSON document). The node's "type" is not read: the walk follows the
// structure, so a nullable or union type cannot cut it short.
func walkDefs(node json.RawMessage, defs map[string]json.RawMessage, into map[string]bool) {
	if len(node) == 0 {
		return
	}
	if tail, ok := SchemaRefTail(node); ok {
		if into[tail] {
			return
		}
		into[tail] = true
		walkDefs(defs[tail], defs, into)
		return
	}
	var n struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
	}
	if json.Unmarshal(node, &n) != nil {
		return
	}
	for _, sub := range n.Properties {
		walkDefs(sub, defs, into)
	}
	walkDefs(n.Items, defs, into)
}

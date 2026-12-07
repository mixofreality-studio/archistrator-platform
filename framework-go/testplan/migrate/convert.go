package migrate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/sumwire"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// ConvertPlan maps an old (S1–S5 shape, raw JSON) plan onto the form's holes per SPEC §11.3; anything it
// cannot map is listed.
//
// old is a contract's plan (.phaseArtifacts.testPlan[<key>], keyed by "component") or the acceptance plan
// (keyed by variant, with a "browserActor"), decoded strictly: an unknown field or kind is an error, never
// a value silently dropped. The fill answers form (its contract and digest) and fills only holes of it.
//
// The conversion is mechanical and conservative: a value goes into a hole only when it is legal there (a
// kind the hole accepts, an option or catalog entry the hole offers, a ref target it lists, a value its
// schema admits, testplan.PlanForm.ValueFault), and anything ambiguous is listed, never guessed. What maps:
//   - a principal of the old plan to the RunAs hole of the same actor;
//   - a step's inputs to its input holes by (scenario, seq, param): a literal, a ref to an earlier step's
//     result the hole lists, and an absent optional parameter as Omit; a browser step's action literals
//     to its act hole;
//   - a step's expect to Returns, Fails or Succeeds on its expect hole; a browser step's (the screen it
//     shows) to its one observable reply hole;
//   - its probes to the effect hole's Choose, when they are one observation through one of the hole's
//     options, every hole of the option converted (the principal is the step's actor unless the probe
//     names one);
//   - contractCall arranges into a component of the Surface to the setup list, whole or not at all;
//   - an arrangeRef-minted input whose parameter a Precondition fixes to that Precondition's mint Choose;
//   - failNext and advanceClock arranges to the environment list, whole or not at all;
//   - the browser actor to each acceptance variant's browser hole.
//
// What is listed, among the rest: an arrange into a lower layer the Surface excludes (the whole setup
// list), a probe that is no option of the effect (the effect, even beside a probe that is one), a mint
// call that asserted a result or a failure or names no principal of its own (the Precondition), UI
// targets the surface's design does not resolve (the act or reply hole), an input naming another plan (a
// planRef) or an arrange call's result outside a Precondition, arranges whose order the new model would
// change (setup, environment and Preconditions alike), a skipped binding's scenario, and Before: it was
// deleted (SPEC §5.7), so it converts into nothing and the step's effect, whose differential replaces it,
// is listed rather than carried over without its pre-state.
//
// unfilled is every hole of the form that accepts a fill and is not filled, in form order: the RunAs
// holes, then each scenario's top-level holes. A Choose is filled only whole, so no hole of an option is
// ever listed on its own. What the old plan asserted that no hole of the form can hold at all is not
// here: LostAssertions lists it.
//
// ui judges the UI targets of a browser step's actions and shown screen as Check does
// (testplan.UITargets of the form's project and contract); the form alone does not carry the UI design.
func ConvertPlan(old json.RawMessage, form testplan.PlanForm, ui testplan.UIJudge) (fill testplan.TestPlanRecord, unfilled []testplan.HoleID, err error) {
	if ui == nil {
		return testplan.TestPlanRecord{}, nil, errors.New("migrate: ConvertPlan needs the UI judge of the form's project")
	}
	plan, err := decodeFor(old, form)
	if err != nil {
		return testplan.TestPlanRecord{}, nil, err
	}
	c := converter{form: form, plan: plan, ui: ui, catalog: map[testplan.OptionID]testplan.Option{}}
	for _, o := range form.Catalog {
		c.catalog[o.ID] = o
	}
	fill = testplan.TestPlanRecord{
		Contract: form.Contract, FormDigest: form.Digest,
		Principals: map[string]testplan.Principal{}, Subjects: map[string]testplan.ExtraSubject{},
		Holes: map[testplan.HoleID]testplan.Fill{},
	}
	c.principals(fill.Principals)
	bindings := map[string][]oldBinding{}
	for _, b := range plan.Bindings {
		bindings[b.Scenario] = append(bindings[b.Scenario], b)
	}
	for _, sf := range form.Scenarios {
		if bs := bindings[sf.ID]; len(bs) == 1 && bs[0].Skip == nil { // two bindings of one scenario: ambiguous
			c.scenario(sf, bs[0], fill.Holes)
		}
	}
	return fill, Unfilled(form, fill), nil
}

// decodeFor decodes the old plan strictly and holds it to the form's contract.
func decodeFor(old json.RawMessage, form testplan.PlanForm) (oldPlan, error) {
	plan, err := decodeOldPlan(old)
	if err != nil {
		return oldPlan{}, fmt.Errorf("migrate: old plan: %w", err)
	}
	if plan.Component != "" && plan.Component != form.Contract {
		return oldPlan{}, fmt.Errorf("migrate: the old plan is %q's, the form %q's", plan.Component, form.Contract)
	}
	return plan, nil
}

// Unfilled is every hole of the form the fill does not answer, in form order: a principal per RunAs
// actor, then every top-level hole of every scenario that accepts a fill (a Choose answers its option's
// holes whole, so none of them is listed on its own). ConvertPlan's unfilled is it; a fill completed
// since is judged by it too.
func Unfilled(form testplan.PlanForm, fill testplan.TestPlanRecord) []testplan.HoleID {
	var out []testplan.HoleID
	for _, id := range formHoles(form) {
		_, filled := fill.Holes[id]
		if actor, ok := strings.CutPrefix(string(id), "principal/"); ok {
			_, filled = fill.Principals[actor]
		}
		if !filled {
			out = append(out, id)
		}
	}
	return out
}

// formHoles is every hole of the form a fill answers, in form order: a principal per RunAs actor, then
// every top-level hole of every scenario that accepts something.
func formHoles(f testplan.PlanForm) []testplan.HoleID {
	var out []testplan.HoleID
	for _, h := range f.Principals {
		out = append(out, h.ID)
	}
	for _, sf := range f.Scenarios {
		for _, h := range topHoles(sf) {
			if len(h.Accepts) > 0 {
				out = append(out, h.ID)
			}
		}
	}
	return out
}

// topHoles is a scenario's top-level holes in form order (testplan's scenarioHoles).
func topHoles(sf testplan.ScenarioForm) []testplan.Hole {
	out := []testplan.Hole{sf.Setup, sf.Env}
	if sf.Browser != nil {
		out = append(out, *sf.Browser)
	}
	out = append(out, sf.Pre...)
	for _, st := range sf.Steps {
		out = append(append(out, st.Inputs...), st.Expect)
		if st.Effect != nil {
			out = append(out, *st.Effect)
		}
		out = append(out, st.Replies...)
	}
	return out
}

type converter struct {
	form    testplan.PlanForm
	plan    oldPlan
	ui      testplan.UIJudge
	catalog map[testplan.OptionID]testplan.Option
}

// principals fills the RunAs hole of every actor the old plan names, with a principal its schema admits.
func (c converter) principals(out map[string]testplan.Principal) {
	for _, h := range c.form.Principals {
		actor, _ := strings.CutPrefix(string(h.ID), "principal/")
		old, ok := c.plan.Principals[actor]
		if !ok || !slices.Contains(h.Accepts, testplan.FillPrincipal) {
			continue
		}
		pr := testplan.Principal{Subject: old.Subject, Roles: nonNil(old.Roles), OnBehalfOf: old.OnBehalfOf, Intents: old.Intents}
		raw, err := json.Marshal(pr)
		if err == nil && c.form.ValueFault(h.Schema, raw, false) == nil {
			out[actor] = pr
		}
	}
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// ---- one scenario ----

// arrangeRole is what an old arrange becomes, in the order the new model runs them: free setup calls,
// then the Precondition mints, then the environment steps (testgen.Lower).
type arrangeRole int

const (
	roleSetup arrangeRole = iota
	roleMint
	roleEnv
)

func (c converter) scenario(sf testplan.ScenarioForm, b oldBinding, holes map[testplan.HoleID]testplan.Fill) {
	steps := stepsBySeq(b.Steps)
	mints, ordered := c.arrangeRoles(sf, b, steps)
	if ordered {
		c.preconditions(sf, b, steps, holes)
		c.setup(sf.Setup, b.Arrange, mints, holes)
		c.env(sf.Env, b.Arrange, holes)
	}
	if sf.Browser != nil && c.plan.BrowserActor != "" {
		f, ok := choosePrincipal(*sf.Browser, c.plan.BrowserActor)
		put(holes, *sf.Browser, f, ok)
	}
	for _, sfStep := range sf.Steps {
		if st, ok := steps[sfStep.Seq]; ok && st.Operation == sfStep.Op {
			c.step(sfStep, st, holes)
		}
	}
}

// stepsBySeq is the old steps by seq; a seq two steps share is ambiguous and left out.
func stepsBySeq(old []oldStep) map[int]oldStep {
	steps := map[int]oldStep{}
	seen := map[int]int{}
	for _, st := range old {
		seen[st.Seq]++
		steps[st.Seq] = st
	}
	for seq, n := range seen {
		if n > 1 {
			delete(steps, seq)
		}
	}
	return steps
}

// put fills hole h when the conversion produced a fill (ok).
func put(holes map[testplan.HoleID]testplan.Fill, h testplan.Hole, f testplan.Fill, ok bool) {
	if ok {
		holes[h.ID] = f
	}
}

// arrangeRoles is, by arrange index, the arranges a Precondition mints (those an input with a pre hole
// names through arrangeRef, and those such a mint call's inputs name in turn), and whether the old order
// is the one the new model runs (setup calls, then the mints in the order their Preconditions take them,
// each nested mint before its parent, then the environment), with no arrange minted twice. When it is
// not, the setup, environment and Precondition holes are all left unfilled: converting them would change
// what the plan sets up.
func (c converter) arrangeRoles(sf testplan.ScenarioForm, b oldBinding, steps map[int]oldStep) (map[int]bool, bool) {
	m := minting{arranges: b.Arrange, mints: map[int]bool{}, ok: true}
	for _, h := range sf.Pre {
		seq, param, found := preHoleStep(sf.ID, h.ID)
		if !found {
			continue
		}
		if v, one := inputNamed(steps[seq].Inputs, param); one {
			m.visit(v)
		}
	}
	return m.mints, m.ok && slices.IsSorted(m.order) && inRunOrder(b.Arrange, m.mints)
}

// minting walks the arrange calls the Preconditions mint, each nested mint before its parent.
type minting struct {
	arranges []oldArrange
	mints    map[int]bool
	order    []int
	ok       bool // false once one call mints for two Preconditions
}

func (m *minting) visit(v oldArgValue) {
	ar, isRef := v.(oldArrangeRef)
	if !isRef || ar.Arrange < 0 || ar.Arrange >= len(m.arranges) {
		return // names no arrange: the pre hole will not convert
	}
	cc, isCall := m.arranges[ar.Arrange].(oldContractCall)
	switch {
	case !isCall:
		return // names no call: the pre hole will not convert
	case m.mints[ar.Arrange]:
		m.ok = false
		return
	}
	m.mints[ar.Arrange] = true
	for _, in := range cc.Inputs {
		m.visit(in.Value)
	}
	m.order = append(m.order, ar.Arrange)
}

// inRunOrder: the arranges come as the new model runs them, setup calls, then mints, then environment.
func inRunOrder(arranges []oldArrange, mints map[int]bool) bool {
	last := roleSetup
	for i, a := range arranges {
		role := roleOf(a, mints[i])
		if role < last {
			return false
		}
		last = role
	}
	return true
}

func roleOf(a oldArrange, mint bool) arrangeRole {
	if _, isCall := a.(oldContractCall); !isCall {
		return roleEnv // failNext, advanceClock
	}
	if mint {
		return roleMint
	}
	return roleSetup
}

// preHoleStep is the step seq and parameter of a top-level pre hole, <scn>/pre/s<seq>/<param>.
func preHoleStep(scn string, id testplan.HoleID) (int, string, bool) {
	rest, ok := strings.CutPrefix(string(id), scn+"/pre/s")
	if !ok {
		return 0, "", false
	}
	seqText, param, found := strings.Cut(rest, "/")
	seq, err := strconv.Atoi(seqText)
	if !found || err != nil || param == "" || strings.Contains(param, "/") {
		return 0, "", false
	}
	return seq, param, true
}

// inputNamed is the value of the one old input named param; false when there is none or more than one.
func inputNamed(inputs []oldArg, param string) (oldArgValue, bool) {
	var found []oldArgValue
	for _, in := range inputs {
		if in.Name == param {
			found = append(found, in.Value)
		}
	}
	if len(found) != 1 {
		return nil, false
	}
	return found[0], true
}

// preconditions fills each Precondition hole whose parameter the old step took from an arrange call.
func (c converter) preconditions(sf testplan.ScenarioForm, b oldBinding, steps map[int]oldStep, holes map[testplan.HoleID]testplan.Fill) {
	for _, h := range sf.Pre {
		seq, param, found := preHoleStep(sf.ID, h.ID)
		if !found {
			continue
		}
		st, hasStep := steps[seq]
		if v, one := inputNamed(st.Inputs, param); hasStep && one {
			f, ok := c.mint(h, v, b.Arrange)
			put(holes, h, f, ok)
		}
	}
}

// mint converts the arrange call an arrangeRef names into the pre hole's mint option of that call and
// path: its inputs, its principal (the call's own as, never a default) and its own nested Preconditions.
// A mint has no expect: an old call that asserted a result or a failure would lose it to an implicit
// Succeeds, so it is listed.
func (c converter) mint(h testplan.Hole, v oldArgValue, arranges []oldArrange) (testplan.Fill, bool) {
	ar, ok := v.(oldArrangeRef)
	if !ok || ar.Arrange < 0 || ar.Arrange >= len(arranges) || !slices.Contains(h.Accepts, testplan.FillChoose) {
		return nil, false
	}
	cc, ok := arranges[ar.Arrange].(oldContractCall)
	if !ok || !assertsOnlySuccess(cc.Expect) {
		return nil, false
	}
	o, ok := mintOption(h, cc, ar.Path)
	if !ok {
		return nil, false
	}
	fills, _, ok := c.callFills(o, oldCallOf(cc), cc.As, false, func(nh testplan.Hole, nv oldArgValue) (testplan.Fill, bool) {
		return c.mint(nh, nv, arranges)
	})
	if !ok {
		return nil, false
	}
	return testplan.Choose{Option: o.ID, Holes: fills}, true
}

// assertsOnlySuccess: the old expect asserts nothing beyond success (absent or Succeeds).
func assertsOnlySuccess(e oldExpect) bool {
	_, succeeds := e.(oldSucceeds)
	return e == nil || succeeds
}

// mintOption is the one option of pre hole h, mint:<component id>.<op>#/<pointer>, that mints the old
// call's result at path.
func mintOption(h testplan.Hole, cc oldContractCall, path string) (testplan.Option, bool) {
	ptr, ok := oldPointer(path)
	if !ok {
		return testplan.Option{}, false
	}
	var found []testplan.Option
	for _, o := range h.Options {
		rest, isMint := strings.CutPrefix(string(o.ID), "mint:")
		head, p, hasPath := strings.Cut(rest, "#/")
		cid, op, named := cutLast(head, ".")
		if isMint && hasPath && named && op == cc.Operation && p == ptr && sameComponent(cid, cc.Component) {
			found = append(found, o)
		}
	}
	if len(found) != 1 {
		return testplan.Option{}, false
	}
	return found[0], true
}

// setup fills the setup list when every arrange call that is no mint converts through the hole's catalog.
func (c converter) setup(h testplan.Hole, arranges []oldArrange, mints map[int]bool, holes map[testplan.HoleID]testplan.Fill) {
	calls := []testplan.SetupCall{}
	for i, a := range arranges {
		cc, isCall := a.(oldContractCall)
		if !isCall || mints[i] {
			continue
		}
		call, ok := c.setupCall(h, cc)
		if !ok {
			return
		}
		calls = append(calls, call)
	}
	put(holes, h, testplan.Setup{Calls: calls}, slices.Contains(h.Accepts, testplan.FillSetup))
}

func (c converter) setupCall(h testplan.Hole, cc oldContractCall) (testplan.SetupCall, bool) {
	id, ok := optionFor(h.Catalog, "setup:", cc.Component, cc.Operation)
	if !ok {
		return testplan.SetupCall{}, false
	}
	o := c.catalog[id]
	fills, as, ok := c.callFills(o, oldCallOf(cc), cc.As, true, noNested)
	if !ok {
		return testplan.SetupCall{}, false
	}
	call := testplan.SetupCall{Op: id, As: as, Inputs: map[string]testplan.Fill{}}
	for _, oh := range o.Holes {
		switch oh.Kind {
		case testplan.HoleKindInput:
			param, _ := inputParam(oh.ID)
			call.Inputs[param] = fills[oh.ID]
		case testplan.HoleKindExpect:
			call.Expect = fills[oh.ID]
		}
	}
	return call, call.Expect != nil
}

// env fills the environment list when every failNext and advanceClock arrange is one of its catalog's.
func (c converter) env(h testplan.Hole, arranges []oldArrange, holes map[testplan.HoleID]testplan.Fill) {
	steps := []testplan.EnvStep{}
	for _, a := range arranges {
		step, isEnv, ok := envStep(h, a)
		if !ok {
			return
		}
		if isEnv {
			steps = append(steps, step)
		}
	}
	put(holes, h, testplan.Env{Steps: steps}, slices.Contains(h.Accepts, testplan.FillEnv))
}

// envStep converts one arrange that is an environment step (isEnv) through the env hole's catalog.
func envStep(h testplan.Hole, a oldArrange) (step testplan.EnvStep, isEnv, ok bool) {
	switch v := a.(type) {
	case oldContractCall:
		return nil, false, true
	case oldFailNext:
		id, offered := optionFor(h.Catalog, "failNext:", v.Component, v.Operation)
		cid, op, _ := cutLast(strings.TrimPrefix(string(id), "failNext:"), ".")
		return testplan.FailNext{Component: cid, Op: op, Code: v.ErrorCode}, true, offered && strings.TrimSpace(v.ErrorCode) != ""
	case oldAdvanceClock:
		d, err := time.ParseDuration(v.Duration)
		return testplan.AdvanceClock{Duration: v.Duration}, true, err == nil && d > 0 && slices.Contains(h.Catalog, "advanceClock")
	}
	return nil, false, false
}

// ---- one step ----

func (c converter) step(sf testplan.StepForm, st oldStep, holes map[testplan.HoleID]testplan.Fill) {
	browser := false
	for _, h := range sf.Inputs {
		switch h.Kind {
		case testplan.HoleKindAct:
			browser = true
			f, ok := actions(h, st.Inputs)
			put(holes, h, f, ok && c.ui(sf.Contract, f) == nil)
		case testplan.HoleKindInput:
			param, _ := inputParam(h.ID)
			f, ok := c.input(h, st.Inputs, param)
			put(holes, h, f, ok)
		}
	}
	if len(sf.Expect.Accepts) > 0 {
		f, ok := c.outcome(sf.Expect, st.Expect, false)
		put(holes, sf.Expect, f, ok)
	}
	if browser {
		c.shown(sf, st.Expect, holes)
	}
	if sf.Effect != nil && st.Before == nil {
		f, ok := c.effect(*sf.Effect, st, sf.Principal)
		put(holes, *sf.Effect, f, ok)
	}
}

// input converts the one old input named param for an input hole; an absent one is Omit on an optional
// parameter.
func (c converter) input(h testplan.Hole, inputs []oldArg, param string) (testplan.Fill, bool) {
	n := 0
	for _, in := range inputs {
		if in.Name == param {
			n++
		}
	}
	if n == 0 {
		return testplan.Omit{}, slices.Contains(h.Accepts, testplan.FillOmit)
	}
	v, ok := inputNamed(inputs, param)
	if !ok {
		return nil, false
	}
	return c.value(h, v)
}

// value converts one old argument value for an input hole.
func (c converter) value(h testplan.Hole, v oldArgValue) (testplan.Fill, bool) {
	switch x := v.(type) {
	case oldLiteral:
		if slices.Contains(h.Accepts, testplan.FillLiteral) && c.form.ValueFault(h.Schema, x.JSON, false) == nil {
			return testplan.Literal{JSON: x.JSON}, true
		}
		// a null pointer parameter was an omitted one
		return testplan.Omit{}, bytes.Equal(bytes.TrimSpace(x.JSON), []byte("null")) && slices.Contains(h.Accepts, testplan.FillOmit)
	case oldRef:
		if x.Probe != nil || !slices.Contains(h.Accepts, testplan.FillRef) {
			return nil, false // a probe's result: the old index names no option of the new effect
		}
		id, ok := stepRef(x.Step, x.Path)
		return testplan.Ref{Target: id}, ok && slices.Contains(h.RefTargets, id)
	case oldPlanRef, oldArrangeRef:
	}
	return nil, false
}

// outcome converts an old expect for an expect hole; an absent one is Succeeds where absentSucceeds (a
// setup call, which had to succeed to set anything up).
func (c converter) outcome(h testplan.Hole, e oldExpect, absentSucceeds bool) (testplan.Fill, bool) {
	if e == nil {
		return testplan.Succeeds{}, absentSucceeds && slices.Contains(h.Accepts, testplan.FillSucceeds)
	}
	switch x := e.(type) {
	case oldReturns:
		return testplan.Returns{Value: x.Value}, slices.Contains(h.Accepts, testplan.FillReturns) && c.form.ValueFault(h.Schema, x.Value, true) == nil
	case oldFails:
		return testplan.Fails{Code: x.Code}, slices.Contains(h.Accepts, testplan.FillFails) && strings.TrimSpace(x.Code) != ""
	case oldSucceeds:
		return testplan.Succeeds{}, slices.Contains(h.Accepts, testplan.FillSucceeds)
	}
	return nil, false
}

// actions converts a browser step's inputs, every one a UI action literal, into its act hole.
func actions(h testplan.Hole, inputs []oldArg) (testplan.Fill, bool) {
	items := []methodcheck.UIAction{}
	for _, in := range inputs {
		lit, ok := in.Value.(oldLiteral)
		if !ok {
			return nil, false
		}
		a, err := methodcheck.UnmarshalUIAction(lit.JSON)
		if err != nil {
			return nil, false
		}
		items = append(items, a)
	}
	return testplan.UIActions{Items: items}, len(items) > 0 && slices.Contains(h.Accepts, testplan.FillUIActions)
}

// shown converts a browser step's expect (what the screen shows after it) into the step's one observable
// reply; with several, which one the old expect observed is ambiguous.
func (c converter) shown(sf testplan.StepForm, e oldExpect, holes map[testplan.HoleID]testplan.Fill) {
	var replies []testplan.Hole
	for _, h := range sf.Replies {
		if slices.Contains(h.Accepts, testplan.FillUIObservations) {
			replies = append(replies, h)
		}
	}
	ret, ok := e.(oldReturns)
	if len(replies) != 1 || !ok {
		return
	}
	var raws []json.RawMessage
	if json.Unmarshal(ret.Value, &raws) != nil || len(raws) == 0 {
		return
	}
	items := make([]methodcheck.UIObservable, 0, len(raws))
	for _, raw := range raws {
		o, err := methodcheck.UnmarshalUIObservable(raw)
		if err != nil {
			return
		}
		items = append(items, o)
	}
	f := testplan.UIObservations{Items: items}
	put(holes, replies[0], f, c.ui(sf.Contract, f) == nil)
}

// effect is the effect hole's Choose: the old probes must all be one observation (the same call, inputs
// and expect, as for several path nodes) through one of the hole's options, converted whole. A probe that
// is no option (outside the Surface, or a browser probe) is an observation the Choose cannot carry, so the
// effect is listed rather than filled without it.
func (c converter) effect(h testplan.Hole, st oldStep, stepActor string) (testplan.Fill, bool) {
	var chosen testplan.Fill
	var chosenRaw []byte
	for _, pr := range st.Probes {
		f, isOption, ok := c.probe(h, pr, stepActor)
		raw, err := json.Marshal(f)
		if !isOption || !ok || err != nil || (chosenRaw != nil && !bytes.Equal(raw, chosenRaw)) {
			return nil, false // a probe that is no option or does not convert, or two different observations
		}
		chosen, chosenRaw = f, raw
	}
	return chosen, chosen != nil && slices.Contains(h.Accepts, testplan.FillChoose)
}

// probe converts one old probe into the effect hole's Choose of its option, when it is one (isOption);
// it runs as the step's actor unless it names another.
func (c converter) probe(h testplan.Hole, pr oldProbe, stepActor string) (f testplan.Fill, isOption, ok bool) {
	id, isOption := optionFor(optionIDs(h.Options), "probe:", pr.Component, pr.Operation)
	if !isOption {
		return nil, false, false
	}
	o := h.Options[slices.IndexFunc(h.Options, func(o testplan.Option) bool { return o.ID == id })]
	as := pr.As
	if as == "" {
		as = stepActor
	}
	fills, _, ok := c.callFills(o, oldCall{inputs: pr.Inputs, expect: pr.Expect}, as, false, noNested)
	return testplan.Choose{Option: id, Holes: fills}, true, ok
}

func optionIDs(os []testplan.Option) []testplan.OptionID {
	out := make([]testplan.OptionID, 0, len(os))
	for _, o := range os {
		out = append(out, o.ID)
	}
	return out
}

// ---- one call through an option ----

// oldCall is what an old probe or arrange call carries into an option's holes.
type oldCall struct {
	inputs []oldArg
	expect oldExpect
}

func oldCallOf(cc oldContractCall) oldCall { return oldCall{inputs: cc.Inputs, expect: cc.Expect} }

// nestedFn converts the old value of a parameter a nested Precondition fixes.
type nestedFn func(h testplan.Hole, v oldArgValue) (testplan.Fill, bool)

func noNested(testplan.Hole, oldArgValue) (testplan.Fill, bool) { return nil, false }

// callFills converts an old call into every hole of option o: an input per parameter, its expect (an
// absent one Succeeds where absentSucceeds), the principal it runs as (as, which must be one of the
// hole's catalog), and its nested Preconditions (nested). Every hole converts and every old input lands
// in one, or nothing does. It also returns the principal key the call runs as ("" when the callee does
// not authorize).
func (c converter) callFills(o testplan.Option, call oldCall, as string, absentSucceeds bool, nested nestedFn) (map[testplan.HoleID]testplan.Fill, string, bool) {
	fills := map[testplan.HoleID]testplan.Fill{}
	used := map[string]bool{}
	runAs := ""
	for _, h := range o.Holes {
		f, param, ok := c.holeFill(h, call, as, absentSucceeds, nested)
		if !ok {
			return nil, "", false
		}
		fills[h.ID] = f
		used[param] = true
		if h.Kind == testplan.HoleKindPrincipal {
			runAs = as
		}
	}
	for _, in := range call.inputs {
		if !used[in.Name] {
			return nil, "", false // a parameter the op no longer takes
		}
	}
	return fills, runAs, true
}

// holeFill converts an old call's part into one hole of its option; param is the parameter the hole
// takes ("" for its expect and principal).
func (c converter) holeFill(h testplan.Hole, call oldCall, as string, absentSucceeds bool, nested nestedFn) (f testplan.Fill, param string, ok bool) {
	switch h.Kind {
	case testplan.HoleKindInput:
		param, _ = inputParam(h.ID)
		f, ok = c.input(h, call.inputs, param)
		return f, param, ok
	case testplan.HoleKindPre:
		param = string(h.ID[strings.LastIndex(string(h.ID), "/")+1:])
		v, one := inputNamed(call.inputs, param)
		if !one {
			return nil, param, false
		}
		f, ok = nested(h, v)
		return f, param, ok
	case testplan.HoleKindExpect:
		f, ok = c.outcome(h, call.expect, absentSucceeds)
		return f, "", ok
	case testplan.HoleKindPrincipal:
		f, ok = choosePrincipal(h, as)
		return f, "", ok
	}
	return nil, "", false
}

// choosePrincipal is the Choose of principal key on a principal hole, when its catalog offers it.
func choosePrincipal(h testplan.Hole, key string) (testplan.Fill, bool) {
	id := testplan.OptionID("principal:" + key)
	return testplan.Choose{Option: id, Holes: map[testplan.HoleID]testplan.Fill{}},
		key != "" && slices.Contains(h.Accepts, testplan.FillChoose) && slices.Contains(h.Catalog, id)
}

// ---- names ----

// sameComponent: an old plan names a component by its contract key ("todoListAccess"), the form by its
// System component id ("todo-list-access"); they are one component when they normalize alike, the
// identity rule scenario.Normalize is.
func sameComponent(cid, old string) bool {
	return old != "" && scenario.Normalize(cid) == scenario.Normalize(old)
}

// optionFor is the one option of ids, "<prefix><component id>.<op>", whose component is the old
// component and whose op is op; false when none or several match.
func optionFor(ids []testplan.OptionID, prefix, component, op string) (testplan.OptionID, bool) {
	var found []testplan.OptionID
	for _, id := range ids {
		rest, ok := strings.CutPrefix(string(id), prefix)
		if cid, o, named := cutLast(rest, "."); ok && named && o == op && sameComponent(cid, component) {
			found = append(found, id)
		}
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}

// cutLast cuts s around the last sep.
func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+len(sep):], true
}

// inputParam is the parameter of an input hole, …/in/<param>.
func inputParam(id testplan.HoleID) (string, bool) {
	i := strings.LastIndex(string(id), "/in/")
	if i < 0 {
		return "", false
	}
	return string(id[i+len("/in/"):]), true
}

// oldPathSeg is one segment of an old result path: a member, or (Index) the first item of an array.
type oldPathSeg struct {
	member string
	index  bool
}

// parseOldPath reads an old ref path: "."-separated members, each followed by any number of "[]", the
// first item of an array (the old "[] means first" convention, made an explicit index 0); "" is the
// whole result.
func parseOldPath(path string) ([]oldPathSeg, bool) {
	var out []oldPathSeg
	if path == "" {
		return out, true
	}
	for _, seg := range strings.Split(path, ".") {
		segs, ok := parseOldSeg(seg)
		if !ok {
			return nil, false
		}
		out = append(out, segs...)
	}
	return out, true
}

// parseOldSeg reads one "."-separated segment: a member, then an index 0 per "[]".
func parseOldSeg(seg string) ([]oldPathSeg, bool) {
	name, arrays := seg, 0
	for strings.HasSuffix(name, "[]") {
		name, arrays = strings.TrimSuffix(name, "[]"), arrays+1
	}
	if strings.ContainsAny(name, "[]") || (name == "" && arrays == 0) {
		return nil, false
	}
	var out []oldPathSeg
	if name != "" {
		out = append(out, oldPathSeg{member: name})
	}
	for range arrays {
		out = append(out, oldPathSeg{index: true})
	}
	return out, true
}

var identName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$-]*$`)

// stepRef is the canonical RefTargetID of step seq's result at an old path.
func stepRef(seq int, path string) (testplan.RefTargetID, bool) {
	segs, ok := parseOldPath(path)
	if !ok || seq < 1 {
		return "", false
	}
	var b strings.Builder
	b.WriteString("s" + strconv.Itoa(seq) + ".result")
	for _, s := range segs {
		switch {
		case s.index:
			b.WriteString("[0]")
		case identName.MatchString(s.member):
			b.WriteString("." + s.member)
		default:
			quoted, err := json.Marshal(s.member)
			if err != nil {
				return "", false
			}
			b.WriteString("[" + string(quoted) + "]")
		}
	}
	id := testplan.RefTargetID(b.String())
	_, _, err := testplan.ParseRefTargetID(id) // the canonical rendering, or none
	return id, err == nil
}

// oldPointer is the JSON-pointer tokens of an old path, as a mint option names its minted id.
func oldPointer(path string) (string, bool) {
	segs, ok := parseOldPath(path)
	if !ok {
		return "", false
	}
	tokens := make([]string, 0, len(segs))
	for _, s := range segs {
		if s.index {
			tokens = append(tokens, "0")
			continue
		}
		tokens = append(tokens, strings.NewReplacer("~", "~0", "/", "~1").Replace(s.member))
	}
	return strings.Join(tokens, "/"), true
}

// ---- the old wire (S1–S5), decoded strictly ----

// oldPlan is a contract's old plan (methodcheck.TestPlanRecord until Task 6.7) or the old acceptance plan
// (AcceptancePlanRecord): the same bindings, keyed by component or with a browser actor.
type oldPlan struct {
	Component    string                  `json:"component,omitempty"`
	Principals   map[string]oldPrincipal `json:"principals"`
	Bindings     []oldBinding            `json:"bindings"`
	BrowserActor string                  `json:"browserActor,omitempty"`
	AuthoredAt   string                  `json:"authoredAt,omitempty"`
}

type oldPrincipal struct {
	Subject    string   `json:"subject"`
	Roles      []string `json:"roles"`
	OnBehalfOf string   `json:"onBehalfOf,omitempty"`
	Intents    []string `json:"intents,omitempty"`
}

type oldBinding struct {
	Scenario string
	Arrange  []oldArrange
	Steps    []oldStep
	Skip     *oldSkip
}

type oldSkip struct {
	Reason string `json:"reason"`
	Until  string `json:"until"`
}

type oldStep struct {
	Seq       int
	Operation string
	Inputs    []oldArg
	Expect    oldExpect
	Probes    []oldProbe
	Before    oldExpect
}

type oldProbe struct {
	For       string
	Component string
	Operation string
	Inputs    []oldArg
	Expect    oldExpect
	As        string
}

type oldArg struct {
	Name  string
	Value oldArgValue
}

// oldArgValue is an old argument's value. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type oldArgValue interface{ oldArgValue() }

type oldLiteral struct {
	JSON json.RawMessage `json:"json"`
}

type oldRef struct {
	Step  int    `json:"step"`
	Path  string `json:"path"`
	Probe *int   `json:"probe,omitempty"`
}

type oldPlanRef struct {
	Component string `json:"component"`
	Scenario  string `json:"scenario"`
	Seq       int    `json:"seq"`
	Input     string `json:"input"`
}

type oldArrangeRef struct {
	Arrange int    `json:"arrange"`
	Path    string `json:"path"`
}

func (oldLiteral) oldArgValue()    {}
func (oldRef) oldArgValue()        {}
func (oldPlanRef) oldArgValue()    {}
func (oldArrangeRef) oldArgValue() {}

// oldExpect is an old outcome; nil is an absent one. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type oldExpect interface{ oldExpect() }

type oldReturns struct {
	Value json.RawMessage `json:"value"`
}

type oldFails struct {
	Code string `json:"code"`
}

type oldSucceeds struct{}

func (oldReturns) oldExpect()  {}
func (oldFails) oldExpect()    {}
func (oldSucceeds) oldExpect() {}

// oldArrange is an old setup action. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type oldArrange interface{ oldArrange() }

type oldContractCall struct {
	Component string
	Operation string
	As        string
	Inputs    []oldArg
	Expect    oldExpect
}

type oldAdvanceClock struct {
	Duration string `json:"duration"`
}

type oldFailNext struct {
	Component string `json:"component"`
	Operation string `json:"operation"`
	ErrorCode string `json:"errorCode"`
}

func (oldContractCall) oldArrange() {}
func (oldAdvanceClock) oldArrange() {}
func (oldFailNext) oldArrange()     {}

func decodeOldPlan(raw json.RawMessage) (oldPlan, error) {
	var p oldPlan
	if err := sumwire.StrictDecode(raw, &p); err != nil {
		return oldPlan{}, err
	}
	return p, nil
}

// UnmarshalJSON decodes a binding strictly, each arrange through its envelope.
func (b *oldBinding) UnmarshalJSON(raw []byte) error {
	var aux struct {
		Scenario string            `json:"scenario"`
		Arrange  []json.RawMessage `json:"arrange"`
		Steps    []oldStep         `json:"steps"`
		Skip     *oldSkip          `json:"skip"`
	}
	if err := sumwire.StrictDecode(raw, &aux); err != nil {
		return fmt.Errorf("binding: %w", err)
	}
	*b = oldBinding{Scenario: aux.Scenario, Steps: aux.Steps, Skip: aux.Skip}
	for i, a := range aux.Arrange {
		v, err := decodeOldArrange(a)
		if err != nil {
			return fmt.Errorf("binding %q arrange[%d]: %w", aux.Scenario, i, err)
		}
		b.Arrange = append(b.Arrange, v)
	}
	return nil
}

// UnmarshalJSON decodes a step strictly, its expect and before through their envelopes.
func (s *oldStep) UnmarshalJSON(raw []byte) error {
	var aux struct {
		Seq       int             `json:"seq"`
		Operation string          `json:"operation"`
		Inputs    []oldArg        `json:"inputs"`
		Expect    json.RawMessage `json:"expect"`
		Probes    []oldProbe      `json:"probes"`
		Before    json.RawMessage `json:"before"`
	}
	if err := sumwire.StrictDecode(raw, &aux); err != nil {
		return fmt.Errorf("step: %w", err)
	}
	expect, err1 := decodeOldExpect(aux.Expect)
	before, err2 := decodeOldExpect(aux.Before)
	if err := errors.Join(err1, err2); err != nil {
		return fmt.Errorf("step %d: %w", aux.Seq, err)
	}
	*s = oldStep{Seq: aux.Seq, Operation: aux.Operation, Inputs: aux.Inputs, Expect: expect, Probes: aux.Probes, Before: before}
	return nil
}

// UnmarshalJSON decodes a probe strictly, its expect through its envelope.
func (p *oldProbe) UnmarshalJSON(raw []byte) error {
	var aux struct {
		For       string          `json:"for"`
		Component string          `json:"component"`
		Operation string          `json:"operation"`
		Inputs    []oldArg        `json:"inputs"`
		Expect    json.RawMessage `json:"expect"`
		As        string          `json:"as"`
	}
	if err := sumwire.StrictDecode(raw, &aux); err != nil {
		return fmt.Errorf("probe: %w", err)
	}
	expect, err := decodeOldExpect(aux.Expect)
	if err != nil {
		return fmt.Errorf("probe %s.%s: %w", aux.Component, aux.Operation, err)
	}
	*p = oldProbe{For: aux.For, Component: aux.Component, Operation: aux.Operation, Inputs: aux.Inputs, Expect: expect, As: aux.As}
	return nil
}

// UnmarshalJSON decodes an argument strictly, its value through its envelope.
func (a *oldArg) UnmarshalJSON(raw []byte) error {
	var aux struct {
		Name      string          `json:"name"`
		Value     json.RawMessage `json:"value"`
		SchemaRef string          `json:"schemaRef"`
	}
	if err := sumwire.StrictDecode(raw, &aux); err != nil {
		return fmt.Errorf("input: %w", err)
	}
	v, err := decodeOldArgValue(aux.Value)
	if err != nil {
		return fmt.Errorf("input %q: %w", aux.Name, err)
	}
	*a = oldArg{Name: aux.Name, Value: v}
	return nil
}

func decodeOldArgValue(raw []byte) (oldArgValue, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "literal":
		var v oldLiteral
		return v, sumwire.StrictDecode(model, &v)
	case "ref":
		var v oldRef
		return v, sumwire.StrictDecode(model, &v)
	case "planRef":
		var v oldPlanRef
		return v, sumwire.StrictDecode(model, &v)
	case "arrangeRef":
		var v oldArrangeRef
		return v, sumwire.StrictDecode(model, &v)
	}
	return nil, fmt.Errorf("unknown value kind %q (want literal|ref|planRef|arrangeRef)", kind)
}

// decodeOldExpect decodes an optional expect: absent is nil.
func decodeOldExpect(raw json.RawMessage) (oldExpect, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "returns":
		var v oldReturns
		return v, sumwire.StrictDecode(model, &v)
	case "fails":
		var v oldFails
		return v, sumwire.StrictDecode(model, &v)
	case "succeeds":
		var v oldSucceeds
		return v, sumwire.StrictDecode(model, &v)
	}
	return nil, fmt.Errorf("unknown expect kind %q (want returns|fails|succeeds)", kind)
}

func decodeOldArrange(raw []byte) (oldArrange, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "contractCall":
		var aux struct {
			Component string          `json:"component"`
			Operation string          `json:"operation"`
			As        string          `json:"as"`
			Inputs    []oldArg        `json:"inputs"`
			Expect    json.RawMessage `json:"expect"`
		}
		if err := sumwire.StrictDecode(model, &aux); err != nil {
			return nil, err
		}
		expect, err := decodeOldExpect(aux.Expect)
		return oldContractCall{Component: aux.Component, Operation: aux.Operation, As: aux.As, Inputs: aux.Inputs, Expect: expect}, err
	case "advanceClock":
		var v oldAdvanceClock
		return v, sumwire.StrictDecode(model, &v)
	case "failNext":
		var v oldFailNext
		return v, sumwire.StrictDecode(model, &v)
	}
	return nil, fmt.Errorf("unknown arrange kind %q (want contractCall|advanceClock|failNext)", kind)
}

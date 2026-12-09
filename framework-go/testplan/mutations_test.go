package testplan

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// The gate-2 mutation catalog (SPEC §12.2, rulespec.go Mutations), read with S6's semantics:
//   - a browser step states no outcome (its expect accepts nothing), so only a step whose expect accepts
//     an outcome is zeroed;
//   - Separate means conflict (a subset or the final page), so a pair is made equal by giving the later
//     scenario the earlier one's assertions, which then conflict with nothing;
//   - effects are owed per path, so a dropped probe leaves its own scenario's effect unanswered;
//   - an incomplete scenario is a derived skip and counts for nothing in DISC.
//
// A mutation with no meaningful target on a fixture skips it with its reason (mutationSkip); gate 2
// counts the skips.

// mutationSubject is one witnessed contract a mutation is applied to.
type mutationSubject struct {
	p   methodcheck.Project
	d   design
	key string
	f   PlanForm
	w   TestPlanRecord // the witness
	obs []Obligation
	// apply applies a plan remedy: ApplyPlanRemedy (TestGate2_DetectsAFamilyConflict injects a faulty one).
	apply func(PlanForm, TestPlanRecord, PlanRemedy) (TestPlanRecord, error)
}

func newMutationSubject(t *testing.T, p methodcheck.Project, key string) mutationSubject {
	t.Helper()
	d := newDesign(p)
	obs, err := planObligations(d, key)
	if err != nil {
		t.Fatalf("obligations of %s: %v", key, err)
	}
	return mutationSubject{p: p, d: d, key: key, f: formOf(t, p, key), w: witnessOf(t, p, key), obs: obs, apply: ApplyPlanRemedy}
}

// check is Check over r's wire form.
func (m mutationSubject) check(t *testing.T, r TestPlanRecord) []Finding {
	t.Helper()
	return checkRecord(t, m.p, m.key, r, CheckOptions{})
}

// mutated is a mutation's outcome: the mutated record and what it changed, or why the fixture offers the
// mutation no target.
type mutated struct {
	r      TestPlanRecord
	target string
	skip   string
}

func skipMutation(reason string) mutated { return mutated{skip: reason} }

// mutationFn applies one mutation to the subject's witness.
type mutationFn func(t *testing.T, m mutationSubject) mutated

// mutationCatalog is the catalog, by name (rulespec.go Mutations).
var mutationCatalog = map[string]mutationFn{
	MutationDropProbe:       dropProbe,
	MutationZeroExpect:      zeroExpect,
	MutationEqualSeparate:   equalSeparate,
	MutationRemovePrincipal: removePrincipal,
	MutationDeleteMint:      deleteMint,
	MutationBlockingProbe:   blockingProbe,
	MutationLowerSetup:      lowerSetup,
	MutationJSONForString:   jsonForString,
}

// steps is every step of the form with its scenario, in form order.
func (m mutationSubject) steps() []struct {
	sf ScenarioForm
	st StepForm
} {
	var out []struct {
		sf ScenarioForm
		st StepForm
	}
	for _, sf := range m.f.Scenarios {
		for _, st := range sf.Steps {
			out = append(out, struct {
				sf ScenarioForm
				st StepForm
			}{sf, st})
		}
	}
	return out
}

// dropProbe drops the first effect probe the witness chooses: its scenario's effect is unanswered.
func dropProbe(_ *testing.T, m mutationSubject) mutated {
	for _, s := range m.steps() {
		if s.st.Effect == nil {
			continue
		}
		if _, ok := m.w.Holes[s.st.Effect.ID].(Choose); ok {
			r := cloneRecord(m.w)
			delete(r.Holes, s.st.Effect.ID)
			return mutated{r: r, target: string(s.st.Effect.ID)}
		}
	}
	return skipMutation("no step has an effect probe: the contract's stimuli owe no observed effect (no write, or every write unobserved by design)")
}

// zeroExpect states, at every step of one op, what the op's null also passes: the first op, in form order,
// whose steps then leave it unkilled or its Returns empty, so Check finds something. Per step, the S6
// analog of a zeroed expectation:
//   - a Returns becomes the zero result (ZeroResult, what the null answers): k2 no longer kills;
//   - a Fails on an op that may also succeed becomes Succeeds: k1 no longer kills (the null's nil error);
//   - a browser step, which states no outcome, observes in every reply only the gesture's own state (its
//     acted element, or the route it navigated to): k4 no longer kills (ownState, the web null).
func zeroExpect(t *testing.T, m mutationSubject) mutated {
	var ops []string
	for _, s := range m.steps() {
		if _, ok := zeroStep(m, s.st); ok && !slices.Contains(ops, s.st.Op) {
			ops = append(ops, s.st.Op)
		}
	}
	if len(ops) == 0 {
		return skipMutation("no step states an outcome its null could also pass: no Returns with a decidable zero, no Fails of an op that may succeed, no browser reply")
	}
	for _, op := range ops {
		r := cloneRecord(m.w)
		var at []string
		for _, s := range m.steps() {
			if s.st.Op != op {
				continue
			}
			if fills, ok := zeroStep(m, s.st); ok {
				maps.Copy(r.Holes, fills)
				at = append(at, fmt.Sprintf("%s/s%d", s.sf.ID, s.st.Seq))
			}
		}
		if len(m.check(t, r)) > 0 {
			return mutated{r: r, target: op + " at " + strings.Join(at, ", ")}
		}
	}
	return skipMutation("every op whose outcomes are zeroed is still killed by another assertion (an effect probe, or an outcome of a step the null cannot pass)")
}

// zeroStep is step st's null-passing analog of its witness outcome (zeroExpect), by hole.
func zeroStep(m mutationSubject, st StepForm) (map[HoleID]Fill, bool) {
	switch m.w.Holes[st.Expect.ID].(type) {
	case Returns:
		if zero := ZeroResult(m.f.Schemas[st.Expect.Schema]); zero != nil {
			return map[HoleID]Fill{st.Expect.ID: Returns{Value: zero}}, true
		}
	case Fails:
		if slices.Contains(st.Expect.Accepts, FillSucceeds) {
			return map[HoleID]Fill{st.Expect.ID: Succeeds{}}, true
		}
	case nil:
		return ownStateReplies(m, st)
	case Literal, Ref, Omit, Succeeds, Choose, Principal, UIActions, UIObservations, Setup, Env, Subjects:
	}
	return nil, false
}

// ownStateReplies is every answered reply of browser step st observing only its gesture's own state: the
// text of the element its first action acts on, or the URL its navigate went to.
func ownStateReplies(m mutationSubject, st StepForm) (map[HoleID]Fill, bool) {
	var own methodcheck.UIObservable
	for _, h := range st.Inputs {
		acts, ok := m.w.Holes[h.ID].(UIActions)
		if !ok || h.Kind != HoleKindAct || len(acts.Items) == 0 {
			continue
		}
		if nav, isNav := acts.Items[0].(methodcheck.UINavigate); isNav {
			own = methodcheck.UIURL(nav)
		} else if target, acting := methodcheck.ActionTarget(acts.Items[0]); acting {
			own = methodcheck.UIText{Target: target, Text: "w-own"}
		}
	}
	out := map[HoleID]Fill{}
	for _, h := range st.Replies {
		if _, ok := m.w.Holes[h.ID].(UIObservations); ok && own != nil {
			out[h.ID] = UIObservations{Items: []methodcheck.UIObservable{own}}
		}
	}
	return out, len(out) > 0
}

// equalSeparate gives the later scenario of a Separate pair the earlier one's assertions at and after
// its step (its expects, the probe it chooses and its expectation, its replies), so the two assert alike:
// the first pair, in obligation order, whose copy Check then refuses.
func equalSeparate(t *testing.T, m mutationSubject) mutated {
	pairs := 0
	for _, o := range m.obs {
		sp, ok := o.(Separate)
		if !ok {
			continue
		}
		pairs++
		a, okA := scenarioFormOf(m.f, sp.A)
		b, okB := scenarioFormOf(m.f, sp.B)
		if !okA || !okB {
			continue
		}
		r := cloneRecord(m.w)
		copied := 0
		for _, sb := range b.Steps {
			sa, ok := stepFormAt(a, sb.Seq)
			if sb.Seq < sp.From || !ok {
				continue
			}
			// Effects are owed per path: the two steps need not have the same holes (one may owe an effect
			// the other does not), so a hole of B takes A's same hole, by its id relative to the scenario,
			// when A has it.
			for _, hb := range assertionHoles(sb) {
				ha := HoleID(sp.A + strings.TrimPrefix(string(hb), sp.B))
				if !slices.Contains(assertionHoles(sa), ha) {
					continue
				}
				if fa, ok := m.w.Holes[ha]; ok && !strings.HasSuffix(string(hb), "/act") {
					if _, has := m.w.Holes[hb]; has {
						r.Holes[hb] = rescope(fa, sp.A+"/", sp.B+"/")
						copied++
					}
				}
			}
			copied += sameFinalPage(r, a, b, sa, sb)
		}
		if copied > 0 && len(m.check(t, r)) > 0 {
			return mutated{r: r, target: fmt.Sprintf("%s takes %s's assertions from step %d", sp.B, sp.A, sp.From)}
		}
	}
	if pairs == 0 {
		return skipMutation("no Separate pair: no decision splits two scenarios of one op sequence")
	}
	return skipMutation("no Separate pair whose later scenario, given the earlier one's assertions, is refused")
}

// sameFinalPage gives step sb of scenario b the final page of step sa of scenario a: a browser pair
// separates by its final pages (finalShown), whose replies sit at nodes of each branch's own, so they have
// no hole in common. Every final reply of sb observes a's final page; the count is of replies changed.
func sameFinalPage(r TestPlanRecord, a, b ScenarioForm, sa, sb StepForm) int {
	page := finalShown(r, a, sa)
	if len(page) == 0 {
		return 0
	}
	n := 0
	for _, h := range sb.Replies {
		if _, ok := r.Holes[h.ID].(UIObservations); ok && replyFinal(b, h.ID) {
			r.Holes[h.ID] = UIObservations{Items: slices.Clone(page)}
			n++
		}
	}
	return n
}

// rescope is fill f of a hole of one scenario moved to another: the ids of its nested holes (a Choose's)
// re-prefixed.
func rescope(f Fill, from, to string) Fill {
	ch, ok := f.(Choose)
	if !ok {
		return f
	}
	holes := map[HoleID]Fill{}
	for id, n := range ch.Holes {
		holes[HoleID(to+strings.TrimPrefix(string(id), from))] = rescope(n, from, to)
	}
	return Choose{Option: ch.Option, Holes: holes}
}

// removePrincipal removes a principal: the first human actor's from the record's principals, and every
// agent's delegator (its onBehalfOf, the principal it acts for).
func removePrincipal(_ *testing.T, m mutationSubject) mutated {
	agents := map[string]bool{}
	for _, o := range m.obs {
		if ra, ok := o.(RunAs); ok && ra.Agent {
			agents[ra.Actor] = true
		}
	}
	r := cloneRecord(m.w)
	var did []string
	for _, h := range m.f.Principals {
		actor, _ := principalActor(h.ID)
		if !agents[actor] {
			delete(r.Principals, actor)
			did = append(did, "principal "+actor)
			break
		}
	}
	for _, actor := range slices.Sorted(maps.Keys(agents)) {
		if pr, ok := r.Principals[actor]; ok {
			pr.OnBehalfOf, pr.Intents = "", nil
			r.Principals[actor] = pr
			did = append(did, "the delegator of "+actor)
		}
	}
	if len(did) == 0 {
		return skipMutation("the form has no RunAs actor: no call carries a principal")
	}
	return mutated{r: r, target: strings.Join(did, ", ")}
}

// deleteMint deletes the first Precondition's mint: the step's id is minted by nothing.
func deleteMint(_ *testing.T, m mutationSubject) mutated {
	for _, sf := range m.f.Scenarios {
		for _, h := range sf.Pre {
			if _, ok := m.w.Holes[h.ID]; ok {
				r := cloneRecord(m.w)
				delete(r.Holes, h.ID)
				return mutated{r: r, target: string(h.ID)}
			}
		}
	}
	return skipMutation("no step takes a minted id: the form has no Precondition")
}

// blockingProbe switches the first effect probe to a blocking read (a long poll) of the design, on the
// probed component when it has one.
func blockingProbe(_ *testing.T, m mutationSubject) mutated {
	var blocking []OptionID
	for _, k := range sortedKeys(m.p.ServiceContracts) {
		comp := subjectComponentID(m.d, k)
		for _, o := range m.p.ServiceContracts[k].Interface.Operations {
			if rd, _ := AccessOf(m.p, comp, o.Name); rd != nil {
				if r, isRead := rd.(Reads); isRead && r.Blocking {
					blocking = append(blocking, probeOption(comp, o.Name))
				}
			}
		}
	}
	if len(blocking) == 0 {
		return skipMutation("the design declares no blocking read (no long poll to switch a probe to)")
	}
	for _, s := range m.steps() {
		if s.st.Effect == nil {
			continue
		}
		ch, ok := m.w.Holes[s.st.Effect.ID].(Choose)
		if !ok {
			continue
		}
		comp, _, _ := strings.Cut(strings.TrimPrefix(string(ch.Option), "probe:"), ".")
		pick := blocking[0]
		if i := slices.IndexFunc(blocking, func(o OptionID) bool { return strings.HasPrefix(string(o), "probe:"+comp+".") }); i >= 0 {
			pick = blocking[i]
		}
		r := cloneRecord(m.w)
		r.Holes[s.st.Effect.ID] = Choose{Option: pick, Holes: map[HoleID]Fill{}}
		return mutated{r: r, target: fmt.Sprintf("%s probes %s", s.st.Effect.ID, pick)}
	}
	return skipMutation("no step has an effect probe to switch")
}

// lowerSetup points a setup at a lower layer: the first Precondition's mint at an op of a component the
// subject calls (PRE: no mint option of the hole), else the first scenario's free setup list at one (a
// call off the setup surface).
func lowerSetup(t *testing.T, m mutationSubject) mutated {
	callee, op, ok := lowerLayerOp(t, m)
	if !ok {
		return skipMutation("the subject calls no lower layer")
	}
	r := cloneRecord(m.w)
	for _, sf := range m.f.Scenarios {
		for _, h := range sf.Pre {
			if _, ok := r.Holes[h.ID]; ok {
				r.Holes[h.ID] = Choose{Option: OptionID("mint:" + callee + "." + op + "#/"), Holes: map[HoleID]Fill{}}
				return mutated{r: r, target: fmt.Sprintf("%s mints by %s.%s", h.ID, callee, op)}
			}
		}
	}
	if len(m.f.Scenarios) == 0 {
		return skipMutation("the form has no scenario")
	}
	setup := m.f.Scenarios[0].Setup
	if slices.Contains(setup.Catalog, setupOption(callee, op)) {
		return skipMutation(fmt.Sprintf("%s.%s is on the setup surface", callee, op))
	}
	r.Holes[setup.ID] = Setup{Calls: []SetupCall{{Op: setupOption(callee, op), Inputs: map[string]Fill{}, Expect: Succeeds{}}}}
	return mutated{r: r, target: fmt.Sprintf("%s calls %s.%s", setup.ID, callee, op)}
}

// lowerLayerOp is a component the subject calls (its first callee, a Resource included) and an op of its
// contract (the first; "Seed" for a callee with none: a seed of a store).
func lowerLayerOp(t *testing.T, m mutationSubject) (string, string, bool) {
	t.Helper()
	sys, ok, err := m.p.System()
	if err != nil || !ok {
		return "", "", false
	}
	self := subjectComponentID(m.d, m.key)
	for _, rel := range sys.Relationships {
		if rel.From != self || rel.To == self {
			continue
		}
		for _, k := range sortedKeys(m.p.ServiceContracts) {
			if subjectComponentID(m.d, k) == rel.To && len(m.p.ServiceContracts[k].Interface.Operations) > 0 {
				return rel.To, m.p.ServiceContracts[k].Interface.Operations[0].Name, true
			}
		}
		return rel.To, "Seed", true
	}
	return "", "", false
}

// jsonForString sends a JSON value where a string is required: the first Literal input (a step's, or a
// chosen option's) whose schema is a string takes an object holding the string instead.
func jsonForString(_ *testing.T, m mutationSubject) mutated {
	isString := func(h Hole) bool {
		var s map[string]any
		return json.Unmarshal(m.f.Schemas[h.Schema], &s) == nil && s["type"] == "string"
	}
	for _, sf := range m.f.Scenarios {
		for _, h := range ScenarioHoles(sf) {
			if h.Kind == HoleKindInput && isString(h) {
				if lit, ok := m.w.Holes[h.ID].(Literal); ok {
					r := cloneRecord(m.w)
					r.Holes[h.ID] = Literal{JSON: json.RawMessage(`{"value":` + string(lit.JSON) + `}`)}
					return mutated{r: r, target: string(h.ID)}
				}
			}
			ch, ok := m.w.Holes[h.ID].(Choose)
			if !ok {
				continue
			}
			o, ok := optionIn(h.Options, ch.Option)
			if !ok {
				continue
			}
			for _, oh := range o.Holes {
				if lit, ok := ch.Holes[oh.ID].(Literal); ok && oh.Kind == HoleKindInput && isString(oh) {
					r := cloneRecord(m.w)
					nested := maps.Clone(ch.Holes)
					nested[oh.ID] = Literal{JSON: json.RawMessage(`{"value":` + string(lit.JSON) + `}`)}
					r.Holes[h.ID] = Choose{Option: ch.Option, Holes: nested}
					return mutated{r: r, target: string(oh.ID)}
				}
			}
		}
	}
	return skipMutation("no input takes a string")
}

// familiesOf is the families of fs, sorted.
func familiesOf(fs []Finding) []Family {
	var out []Family
	for _, f := range fs {
		if !slices.Contains(out, f.Family) {
			out = append(out, f.Family)
		}
	}
	slices.SortFunc(out, func(a, b Family) int { return cmp.Compare(a, b) })
	return out
}

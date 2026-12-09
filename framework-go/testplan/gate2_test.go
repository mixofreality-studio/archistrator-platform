package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// gate2Rounds is the most rounds of remedy application a mutated plan may need to reach a clean Check.
const gate2Rounds = 6

// closureStep is one remedy applied in a closure: the finding it belongs to and the families Check
// reports after it.
type closureStep struct {
	finding  Finding
	remedy   PlanRemedy
	families []Family
}

// closure is a remedy closure from a mutated plan: the families its findings had, the steps it took, how
// many of them unmasked a DISC finding (unmasked) and, when it failed, why (a family conflict names both
// families).
type closure struct {
	initial  []Family
	steps    []closureStep
	unmasked int
	fail     string
}

// unmasked: every DISC finding after holds that before did not is one the remedy unmasked, not caused.
// Phase 6 counts nothing of an incomplete scenario (IncompleteScenarios, the 6.12b exclusion), so a
// remedy that completes one (a principal, a top-level hole) shows the DISC findings its assertions
// already had. A finding is excused only if both hold:
//   - before, it was held under the lifted view (check with the exclusion lifted) and not under the real
//     one: it was there, masked;
//   - the remedy wrote no assertion hole (expect, effect, reply, act) of the steps it names: its own
//     values did not leave the op unkilled or the pair unseparated.
//
// A finding is keyed by its code and what it is about: a kill's op, a Separate's pair (heldDisc).
func (m mutationSubject) unmasked(t *testing.T, before, after TestPlanRecord) (bool, string) {
	t.Helper()
	real, lifted := heldKeys(m.held(t, before, false)), heldKeys(m.held(t, before, true))
	written := writtenHoles(before, after)
	for _, h := range m.held(t, after, false) {
		switch {
		case real[h.key]:
		case !lifted[h.key]:
			return false, h.key + " was not held, masked, before the remedy"
		default:
			if i := slices.IndexFunc(h.holes, func(id HoleID) bool { return written[id] }); i >= 0 {
				return false, fmt.Sprintf("%s: the remedy wrote its assertion hole %s", h.key, h.holes[i])
			}
		}
	}
	return true, ""
}

// held is the DISC findings Check holds against r, by identity; lift judges with the 6.12b exclusion
// lifted (check's test view).
func (m mutationSubject) held(t *testing.T, r TestPlanRecord, lift bool) []heldDisc {
	t.Helper()
	_, h := check(m.p, m.key, mustJSON(t, r), CheckOptions{}, lift)
	return h
}

func heldKeys(hs []heldDisc) map[string]bool {
	out := map[string]bool{}
	for _, h := range hs {
		out[h.key] = true
	}
	return out
}

// writtenHoles is every top-level hole whose answer differs between a and b (added, removed or changed).
func writtenHoles(a, b TestPlanRecord) map[HoleID]bool {
	out := map[HoleID]bool{}
	for _, id := range slices.Concat(slices.Collect(maps.Keys(a.Holes)), slices.Collect(maps.Keys(b.Holes))) {
		if !sameFill(a.Holes[id], b.Holes[id]) {
			out[id] = true
		}
	}
	return out
}

// remedyClosure applies remedies to r until Check is clean, round by round: in each round, for each finding
// of the round still standing (an earlier remedy of the round may have cleared it), each of its remedies
// in order, first is the remedy a mechanical agent applies first (index 0), then, when all is set, every
// later alternative too. After every remedy Check runs again, and no family may appear that the step
// before did not have: a remedy that clears its finding by raising another family's is a family conflict.
// first, when set, is applied (as a remedy of finding of) before the rounds: an alternative replayed on
// its own.
func remedyClosure(t *testing.T, m mutationSubject, r TestPlanRecord, all bool, of Finding, first PlanRemedy) closure {
	t.Helper()
	fs := m.check(t, r)
	c := closure{initial: familiesOf(fs)}
	prev := fs
	apply := func(f Finding, rem PlanRemedy) bool {
		next, err := m.apply(m.f, r, rem)
		if err != nil {
			c.fail = fmt.Sprintf("%s %s at %+v: remedy %T%+v cannot be applied: %v", f.Family, f.Code, f.At(), rem, rem, err)
			return false
		}
		got := m.check(t, next)
		c.steps = append(c.steps, closureStep{finding: f, remedy: rem, families: familiesOf(got)})
		raised := newFamilies(prev, got)
		why := ""
		if slices.Contains(raised, DISC) {
			ok, reason := m.unmasked(t, r, next)
			if ok {
				raised = slices.DeleteFunc(raised, func(x Family) bool { return x == DISC })
				c.unmasked++
			} else {
				why = " (" + reason + ")"
			}
		}
		if len(raised) > 0 {
			c.fail = fmt.Sprintf("family conflict: a remedy of %s (%s at %+v: %T%+v) raises %s%s: %s",
				f.Family, f.Code, f.At(), rem, rem, joinFamilies(raised), why, renderFindings(onlyFamilies(got, raised)))
			return false
		}
		r, prev = next, got
		return true
	}
	if first != nil && !apply(of, first) {
		return c
	}
	for range gate2Rounds {
		if len(prev) == 0 {
			return c
		}
		round := prev
		for _, f := range round {
			rs := f.Remedies()
			if !all {
				rs = rs[:1]
			}
			for _, rem := range rs {
				if !standing(prev, f) {
					break
				}
				pr, ok := rem.(PlanRemedy)
				if !ok {
					c.fail = fmt.Sprintf("%s %s at %+v, owned by %T, offers %T: no plan remedy can clear it", f.Family, f.Code, f.At(), f.Owner(), rem)
					return c
				}
				if !apply(f, pr) {
					return c
				}
			}
		}
	}
	if len(prev) > 0 {
		c.fail = fmt.Sprintf("no clean Check within %d rounds: %s", gate2Rounds, renderFindings(prev))
	}
	return c
}

// standing: f's finding (its family, code and locus) is still among fs.
func standing(fs []Finding, f Finding) bool {
	return slices.ContainsFunc(fs, func(g Finding) bool { return keyOf(g) == keyOf(f) })
}

// newFamilies is the families of got that before did not have.
func newFamilies(before, got []Finding) []Family {
	had := familiesOf(before)
	return slices.DeleteFunc(familiesOf(got), func(f Family) bool { return slices.Contains(had, f) })
}

func onlyFamilies(fs []Finding, fams []Family) []Finding {
	return slices.DeleteFunc(slices.Clone(fs), func(f Finding) bool { return !slices.Contains(fams, f.Family) })
}

func joinFamilies(fs []Family) string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, string(f))
	}
	return strings.Join(out, ", ")
}

// gate2Result is one (fixture, contract, mutation) sub-test's outcome, for the matrix and the
// interaction rows: variant names a variant of the mutation ("stale"), orig the design families the
// subject's original design had (gate2Subject).
type gate2Result struct {
	fixture, contract, mutation, variant string
	skip, target                         string
	families, orig                       []Family
	steps                                int
}

// gate2Subject is one design gate 2 mutates the witnesses of, and the design families its original design
// had (designFindings, every scope): a design remedied to its fixpoint had them before its remedies, so a
// cell on it replays a plan family beside the design family its design once raised.
type gate2Subject struct {
	p    methodcheck.Project
	orig []Family
}

// gate2Subjects is every witnessed contract with a scenario of every design gate 3 replays (gate3Subjects:
// the fixtures and kits, the halted runs, the recorded runs and the corners), by "<fixture>/<contract>";
// and, by "<fixture>~fixed/<contract>", every contract with no witness there that has one once gate 3's
// design remedies bring its design to their fixpoint (the corners' contracts, the recorded runs'). A
// contract whose form has no scenario has nothing to mutate and is left out.
func gate2Subjects(t *testing.T) map[string]gate2Subject {
	t.Helper()
	out := map[string]gate2Subject{}
	add := func(name, key string, p methodcheck.Project, orig []Family) bool {
		if _, err := Witness(p, key); err != nil {
			return false
		}
		if f, err := Form(p, key); err == nil && len(f.Scenarios) > 0 {
			out[name+"/"+key] = gate2Subject{p: p, orig: orig}
		}
		return true
	}
	designs := gate3Subjects(t)
	maps.Copy(designs, gate2Corners(t))
	for name, p := range designs {
		orig := familiesOf(designFindings(p))
		var unwitnessed []string
		for _, key := range sortedKeys(p.ServiceContracts) {
			if !add(name, key, p, orig) {
				unwitnessed = append(unwitnessed, key)
			}
		}
		if len(unwitnessed) == 0 {
			continue
		}
		q, left, err := fixpoint(t, p)
		if err != nil || len(left) > 0 {
			continue // gate 3 fails it
		}
		for _, key := range unwitnessed {
			add(name+"~fixed", key, q, orig)
		}
	}
	return out
}

// gate2Corners is the designs gate 2 adds to gate 3's, each a design defect whose fixpoint carries a plan
// family the corners of gate 3 cannot raise, by "<kit>~<defect>":
//   - agent_actor.json~no-actor: the agent's act of assign-task actorless (unlinked, in a lane naming no
//     actor, its call drawn from "someone"): RUNAS-E, whose remedy links the agent back; its fixpoint has
//     an agent actor, whose delegator remove-principal strips (RUNAS/delegation), so the RUNAS–RUNAS-E row
//     tests its pair (no gate-3 corner with RUNAS-E has an agent).
func gate2Corners(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	p := loadKitJSON(t, "agent_actor.json", func(doc map[string]any) {
		for _, d := range objects(doc["slots"].(map[string]any)["4"].(map[string]any)["model"].(map[string]any)["decisions"]) {
			uc := d["useCase"].(map[string]any)
			if uc["id"] != "assign-task" {
				continue
			}
			for _, n := range objects(uc["activity"].(map[string]any)["nodes"]) {
				if n["id"] == "a" {
					n["linkedActorId"], n["roleName"] = nil, "Front desk"
				}
			}
		}
		for _, st := range nodeSteps(systemOf(doc), "assign-task", "a") {
			for _, c := range objects(st["calls"]) {
				if c["from"] == "team-agent" {
					c["from"] = "someone"
				}
			}
		}
	})
	if !slices.ContainsFunc(designFindings(p), func(f Finding) bool { return f.Family == RUNASE }) {
		t.Fatalf("agent_actor.json~no-actor raises no RUNAS-E: %s", renderFindings(designFindings(p)))
	}
	return map[string]methodcheck.Project{"agent_actor.json~no-actor": p}
}

// assertClosure: the mutated plan is refused (Check finds at least one finding), and the remedy closure
// from it, by first remedies and then with every alternative, reaches a clean Check with no family
// conflict on the way; and each alternative of each initial finding, applied on its own first, does too.
func assertClosure(t *testing.T, m mutationSubject, r TestPlanRecord) closure {
	t.Helper()
	fs := m.check(t, r)
	if len(fs) == 0 {
		t.Fatal("Check finds nothing in the mutated plan: the mutation is vacuous")
	}
	c := remedyClosure(t, m, r, false, Finding{}, nil)
	if c.fail != "" {
		t.Fatalf("by first remedies, from %s: %s", renderFindings(fs), c.fail)
	}
	if all := remedyClosure(t, m, r, true, Finding{}, nil); all.fail != "" {
		t.Fatalf("with every remedy, from %s: %s", renderFindings(fs), all.fail)
	}
	for _, f := range fs {
		for i, alt := range f.Remedies()[1:] {
			pr, ok := alt.(PlanRemedy)
			if !ok {
				continue // remedyClosure reports a non-plan remedy
			}
			if alt := remedyClosure(t, m, r, false, f, pr); alt.fail != "" {
				t.Errorf("alternative %d of %s %s at %+v (%T%+v): %s", i+1, f.Family, f.Code, f.At(), pr, pr, alt.fail)
			}
		}
	}
	return c
}

// TestGate2_DetectsAFamilyConflict is the closure's self-test: a faulty applier that, with each remedy,
// also gives a Separate pair's later scenario the earlier one's assertions (equalSeparate) raises DISC
// from a plan whose only finding is a VALUE (jsonForString), and the closure names both families. Without
// it a clean gate 2 would mean nothing.
func TestGate2_DetectsAFamilyConflict(t *testing.T) {
	m := newMutationSubject(t, loadProjectFile(t, todomvcPath), lm)
	value, equal := jsonForString(t, m), equalSeparate(t, m)
	if value.skip != "" || equal.skip != "" {
		t.Fatalf("todomvc %s offers no target: %s %s", lm, value.skip, equal.skip)
	}
	if got := familiesOf(m.check(t, value.r)); !slices.Equal(got, []Family{VALUE}) {
		t.Fatalf("the json-for-string plan raises %v, want VALUE alone", got)
	}
	m.apply = func(f PlanForm, r TestPlanRecord, rem PlanRemedy) (TestPlanRecord, error) {
		next, err := ApplyPlanRemedy(f, r, rem)
		for id, fill := range equal.r.Holes {
			if !sameFill(fill, m.w.Holes[id]) {
				next.Holes[id] = fill
			}
		}
		return next, err
	}
	c := remedyClosure(t, m, value.r, false, Finding{}, nil)
	if !strings.Contains(c.fail, "family conflict: a remedy of VALUE") || !strings.Contains(c.fail, "raises DISC") {
		t.Fatalf("the closure does not name the conflict of VALUE and DISC: %q", c.fail)
	}
}

// TestGate2_IncompletenessUnmasksDISC pins the ruling on stacked defects. A missing principal makes every
// scenario run as it incomplete, and phase 6 counts nothing of an incomplete scenario (the 6.12b
// exclusion), so a zeroed expectation in those scenarios is masked: Check says VALUE alone. Filling the
// principal unmasks the DISC/kill, which the closure excuses (unmasked): it was held under the lifted view
// before, and the remedy wrote none of its steps' assertion holes. A remedy whose own written value leaves
// the op unkilled is still a conflict.
func TestGate2_IncompletenessUnmasksDISC(t *testing.T) {
	stacked := func(t *testing.T) (mutationSubject, TestPlanRecord, []HoleID) {
		t.Helper()
		m := newMutationSubject(t, contradictionKit(t, "ra_empty_list.json~required"), "listManager")
		zero, gone := zeroExpect(t, m), removePrincipal(t, m)
		if zero.skip != "" || gone.skip != "" {
			t.Fatalf("no target: %q %q", zero.skip, gone.skip)
		}
		r := cloneRecord(zero.r)
		r.Principals = gone.r.Principals
		if got := familiesOf(m.check(t, r)); !slices.Equal(got, []Family{VALUE}) {
			t.Fatalf("the stacked plan raises %v, want VALUE alone (the DISC masked)", got)
		}
		var zeroed []HoleID
		for id := range writtenHoles(m.w, zero.r) {
			zeroed = append(zeroed, id)
		}
		return m, r, zeroed
	}
	t.Run("stacked_unmasks", func(t *testing.T) {
		m, r, _ := stacked(t)
		c := remedyClosure(t, m, r, false, Finding{}, nil)
		if c.fail != "" {
			t.Fatalf("the closure fails: %s", c.fail)
		}
		if c.unmasked == 0 {
			t.Fatal("no step unmasked a DISC finding: the stacked plan does not exercise the ruling")
		}
	})
	t.Run("own_value_leaves_op_unkilled", func(t *testing.T) {
		m, r, zeroed := stacked(t)
		unkilled := Returns{Value: json.RawMessage(`{"active":0}`)}
		for _, id := range zeroed {
			if returnsKill(m.f.Schemas[m.holeSchema(t, id)], unkilled.Value) {
				t.Fatalf("%s kills at %s: the negative case needs a value the null passes", unkilled.Value, id)
			}
		}
		m.apply = func(f PlanForm, r TestPlanRecord, rem PlanRemedy) (TestPlanRecord, error) {
			next, err := ApplyPlanRemedy(f, r, rem)
			for _, id := range zeroed {
				next.Holes[id] = unkilled // the remedy writes a value of its own that the null passes
			}
			return next, err
		}
		c := remedyClosure(t, m, r, false, Finding{}, nil)
		if !strings.Contains(c.fail, "family conflict: a remedy of VALUE") || !strings.Contains(c.fail, "raises DISC") || !strings.Contains(c.fail, "wrote its assertion hole") {
			t.Fatalf("a remedy writing an unkilling value is not named a conflict: %q", c.fail)
		}
	})
}

// holeSchema is the schema key of top-level hole id of the form.
func (m mutationSubject) holeSchema(t *testing.T, id HoleID) SchemaKey {
	t.Helper()
	for _, sf := range m.f.Scenarios {
		for _, h := range ScenarioHoles(sf) {
			if h.ID == id {
				return h.Schema
			}
		}
	}
	t.Fatalf("no hole %s", id)
	return ""
}

// TestApplyPlanRemedy_TieMovesAwayFromRivals: of two candidates conflicting with as many rivals, the one
// equal to fewer rivals is taken, not the lower variant (pickVariant's tie-break).
func TestApplyPlanRemedy_TieMovesAwayFromRivals(t *testing.T) {
	same, other := Returns{Value: json.RawMessage(`{"k":1}`)}, Returns{Value: json.RawMessage(`{"j":2}`)}
	rivals := []Fill{Returns{Value: json.RawMessage(`{}`)}, same}
	if got := mostApart([]Fill{same, other}, rivals, asIs); !sameFill(got, other) {
		t.Errorf("mostApart = %v, want %v (it conflicts with as many rivals and equals none)", got, other)
	}
	conflicting := Returns{Value: json.RawMessage(`{"k":2}`)}
	if got := mostApart([]Fill{other, conflicting}, rivals, asIs); !sameFill(got, conflicting) {
		t.Errorf("mostApart = %v, want %v (it conflicts with a rival)", got, conflicting)
	}
}

// TestApplyPlanRemedy_RecordHole: FillHole{RecordHole} names the form's contract on a record that names
// another, and is an error on one that already names it (the finding is about another of its fields).
func TestApplyPlanRemedy_RecordHole(t *testing.T) {
	p := todomvc(t)
	f, w := formOf(t, p, lm), witnessOf(t, p, lm)
	other := cloneRecord(w)
	other.Contract = "todoListAccess"
	got, err := ApplyPlanRemedy(f, other, FillHole{Hole: RecordHole})
	if err != nil || got.Contract != lm {
		t.Errorf("on a record of another contract: contract %q, err %v; want %s", got.Contract, err, lm)
	}
	if _, err := ApplyPlanRemedy(f, w, FillHole{Hole: RecordHole}); err == nil {
		t.Error("on a record that names the form's contract: no error, want one (no witness value answers another field)")
	}
}

// TestGate2_RemedyClosure is SPEC §12 gate 2 (remedy closure): for every witnessed contract of every
// fixture and kit and every mutation of the catalog (mutations_test.go), Check refuses the mutated
// witness, and applying the findings' own remedies mechanically (ApplyPlanRemedy) reaches a clean Check
// with no step raising a family the step before did not have. A mutation with no meaningful target on a
// fixture is skipped with its reason, and counted. REVIEW §2b's contradictions 1–8 are named sub-tests,
// each on the kit that reproduces it. Then the interaction table (rulespec.go Interactions) is held to
// what ran: every plan-mutation row is replayed (its mutation raises a plan family of the row somewhere),
// and every pair of families one mutated plan raises together has a row under that mutation.
func TestGate2_RemedyClosure(t *testing.T) {
	var (
		mu      sync.Mutex
		results []gate2Result
	)
	subjects := gate2Subjects(t)
	t.Run("matrix", func(t *testing.T) {
		for _, name := range sortedKeys(subjects) {
			fixture, key := name[:strings.LastIndex(name, "/")], name[strings.LastIndex(name, "/")+1:]
			s := subjects[name]
			for _, mut := range Mutations {
				for _, variant := range mutationVariants(mut) {
					t.Run(name+"/"+mut+variant, func(t *testing.T) {
						t.Parallel()
						m := newMutationSubject(t, s.p, key)
						res := gate2Result{fixture: fixture, contract: key, mutation: mut, variant: variant, orig: s.orig}
						out := mutationCatalog[mut](t, m)
						if out.skip == "" && variant == staleVariant {
							out = staleDigest(out)
						}
						if out.skip != "" {
							res.skip = out.skip
						} else {
							res.target = out.target
							c := assertClosure(t, m, out.r)
							res.families, res.steps = c.initial, len(c.steps)
						}
						mu.Lock()
						results = append(results, res)
						mu.Unlock()
					})
				}
			}
		}
	})
	t.Run("contradictions", func(t *testing.T) { gate2Contradictions(t) })
	if t.Failed() {
		return
	}
	logMatrix(t, results)
	assertInteractionRows(t, results)
}

// staleVariant is drop-probe on a fill of an older form (its digest not the form's): the dropped probe's
// hole is then STALE/missing, not VALUE/shape, so STALE replays its row with VALUE.
const staleVariant = "~stale"

// mutationVariants is the variants a mutation runs in: as itself (""), and drop-probe also stale.
func mutationVariants(mut string) []string {
	if mut == MutationDropProbe {
		return []string{"", staleVariant}
	}
	return []string{""}
}

// staleDigest is the mutated fill recorded against an older form.
func staleDigest(out mutated) mutated {
	out.r = cloneRecord(out.r)
	out.r.FormDigest = "stale-" + out.r.FormDigest
	out.target += ", on an older form's digest"
	return out
}

// logMatrix logs the (fixture × mutation) matrix: per cell the families the mutation raised, or the skip
// and its reason; and the count of skips.
func logMatrix(t *testing.T, results []gate2Result) {
	t.Helper()
	slices.SortFunc(results, func(a, b gate2Result) int {
		return strings.Compare(a.fixture+"/"+a.contract+"/"+a.mutation+a.variant, b.fixture+"/"+b.contract+"/"+b.mutation+b.variant)
	})
	skips := 0
	for _, r := range results {
		if r.skip != "" {
			skips++
			t.Logf("%s/%s × %s%s: SKIP (%s)", r.fixture, r.contract, r.mutation, r.variant, r.skip)
			continue
		}
		t.Logf("%s/%s × %s%s: %s → clean in %d steps (%s) [design had: %s]", r.fixture, r.contract, r.mutation, r.variant, joinFamilies(r.families), r.steps, r.target, joinFamilies(r.orig))
	}
	t.Logf("%d cells, %d skipped", len(results), skips)
	if skips == len(results) {
		t.Fatal("every cell skipped: vacuous")
	}
}

// assertInteractionRows holds Interactions to the matrix: a row naming a plan mutation is replayed only if
// its mutation raised a plan family of the row in some cell; and two families one cell raised together
// need a row under the cell's mutation.
func assertInteractionRows(t *testing.T, results []gate2Result) {
	t.Helper()
	raised := map[string]map[Family]bool{} // by mutation
	for _, r := range results {
		if raised[r.mutation] == nil {
			raised[r.mutation] = map[Family]bool{}
		}
		for _, f := range r.families {
			raised[r.mutation][f] = true
		}
		for i, a := range r.families {
			for _, b := range r.families[i+1:] {
				if !slices.ContainsFunc(Interactions, func(row Interaction) bool { return row.Mutation == r.mutation && samePair(row, a, b) }) {
					t.Errorf("%s/%s × %s raises %s and %s together, and Interactions has no row {%s, %s, %s}", r.fixture, r.contract, r.mutation, a, b, a, b, r.mutation)
				}
			}
		}
	}
	for _, row := range Interactions {
		if row.Mutation == MutationDesignRemedies {
			continue // gate 3's (TestGate3_InteractionRowsUnderDesignRemedies)
		}
		var plan, design []Family
		for _, f := range []Family{row.A, row.B} {
			if s, _ := Spec(f); s.Tier == PlanForAll {
				plan = append(plan, f)
			} else {
				design = append(design, f)
			}
		}
		if len(design) == 1 {
			assertPlanDesignRow(t, row, plan[0], design[0], results)
			continue
		}
		if !slices.ContainsFunc(plan, func(f Family) bool { return raised[row.Mutation][f] }) {
			t.Errorf("interaction %+v is not replayed: %s raises none of %s in any cell (it raises %v)", row, row.Mutation, joinFamilies(plan), slices.Sorted(maps.Keys(raised[row.Mutation])))
		}
	}
}

// assertPlanDesignRow holds a row of a plan family and a design family to a cell that tests the pair: under
// the row's mutation, the plan family raised on a subject whose original design had the design family
// (gate2Subject.orig: a design remedied to its fixpoint, as contradiction 8's bus is). Its remedies then
// clear the plan family on a design that the design family's own remedies shaped, raising nothing.
func assertPlanDesignRow(t *testing.T, row Interaction, plan, design Family, results []gate2Result) {
	t.Helper()
	tests := func(r gate2Result) bool {
		return slices.Contains(r.families, plan) && slices.Contains(r.orig, design)
	}
	if slices.ContainsFunc(results, func(r gate2Result) bool { return r.mutation == row.Mutation && tests(r) }) {
		return
	}
	var could []string
	for _, r := range results {
		if tests(r) && !slices.Contains(could, r.mutation) {
			could = append(could, r.mutation)
		}
	}
	slices.Sort(could)
	t.Errorf("interaction %+v does not test its pair: no cell under %s raises %s on a design that had %s (mutations that do: %v)", row, row.Mutation, plan, design, could)
}

func samePair(row Interaction, a, b Family) bool {
	return (row.A == a && row.B == b) || (row.A == b && row.B == a)
}

// ---- REVIEW §2b's contradictions, replayed ----

// gate2Contradictions replays REVIEW §2b's eight shipped contradictions, each on the kit that reproduces
// it: the mutation that once drove two rules into conflict, its remedies, and the closure, which must
// reach a clean Check with no family conflict; plus what each conflict was, asserted gone.
func gate2Contradictions(t *testing.T) {
	cases := []struct {
		name, kit, contract, mutation string
		also                          func(t *testing.T, m mutationSubject, fs []Finding)
	}{
		// 1. TP-ARRANGE vs the scenario host: a setup named a Resource the host could not seed. A setup now
		// runs on the real constructor: one into a lower layer is off the setup surface, and its only remedy
		// picks a setup op of the catalog.
		{"contradiction1_setup_seeds_a_resource", "ra_empty_list.json", "todoListAccess", MutationLowerSetup, onlyCatalogPicks},
		// 2. TP-ACTOR-OBSERVED vs the vacuity differential: a probe was required on a read step, and the
		// differential fails every probe on a read. A Reads step has no effect hole: a probe written on one is
		// a hole the form does not have, and its remedy removes it.
		{"contradiction2_probe_on_a_read", "ra_empty_list.json", "listManager", "", readStepsHaveNoEffect},
		// 3. TP-OP-OBSERVABLE vs TP-STATE/TP-PROBE: a write's result was counted as its observer. An effect
		// hole offers non-blocking reads only, never the write itself.
		{"contradiction3_write_result_is_no_observer", "failnext_branch.json", "listManager", MutationDropProbe, effectOffersReadsOnly},
		// 4. SYS-RESOURCE-UNREAD vs TP-OP-OBSERVABLE: the architecture and the contract counted readers
		// differently. Both scopes now decide through Discharges: neither reports the drawn peer read's
		// write, and the probe the plan drops comes back from the same offer.
		{"contradiction4_architecture_and_contract_agree_on_readers", "drawn_peer_read.json", "", MutationDropProbe, scopesAgreeOnReaders},
		// 5. TP-NULL-SATISFIED c3 vs TP-STEP: the kill remedy said "add a step". RUN-039's zero refusal: every
		// DISC remedy names a hole the form has.
		{"contradiction5_kill_remedy_adds_no_step", "engine_zero_refusal.json~required", "policyEngine", MutationZeroExpect, remediesNameFormHoles},
		// 6. c3 vs TP-FALSIFIABLE: the kill remedy offered a probe of a read. RUN-043's empty list: no DISC
		// remedy picks a probe on a Reads step.
		{"contradiction6_kill_remedy_offers_no_probe_of_a_read", "ra_empty_list.json~required", "todoListAccess", MutationZeroExpect, noProbeOfARead},
		// 7. c3 vs TP-HOOK: the kill remedy offered an arrange call of the stimulus. No DISC remedy points into
		// a setup or a Precondition.
		{"contradiction7_kill_remedy_arranges_no_stimulus", "ra_empty_list.json~required", "todoListAccess", MutationZeroExpect, noRemedyIntoSetup},
		// 8. TP-OP-OBSERVABLE vs TP-PROBE-POLLING: a long poll was counted as an observer. The bus with a
		// non-blocking read added (OBS-E's own remedy): a probe switched to the long poll is refused, and the
		// options offered never include it.
		{"contradiction8_long_poll_is_no_probe", "bus_longpoll_declared.json~read", "", MutationBlockingProbe, pickExcludesBlocking},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := contradictionKit(t, tc.kit)
			keys := []string{tc.contract}
			if tc.contract == "" {
				keys = nil
				for _, k := range sortedKeys(p.ServiceContracts) {
					if len(Unsatisfiable(p, ContractScope{Contract: k})) == 0 {
						keys = append(keys, k)
					}
				}
			}
			ran := 0
			for _, key := range keys {
				m := newMutationSubject(t, p, key)
				var out mutated
				if tc.mutation == "" {
					out = probeOnARead(t, m)
				} else {
					out = mutationCatalog[tc.mutation](t, m)
				}
				if out.skip != "" {
					continue
				}
				ran++
				fs := m.check(t, out.r)
				t.Logf("%s: %s → %s", key, out.target, renderFindings(fs))
				tc.also(t, m, fs)
				assertClosure(t, m, out.r)
			}
			if ran == 0 {
				t.Fatalf("%s offers the mutation no target: the contradiction is not replayed", tc.kit)
			}
		})
	}
}

// contradictionKit is a kit by name, with a variant:
//   - "~read": the design remedies applied to a fixpoint (bus_longpoll_declared gains OBS-E's AddReadOp, so
//     the long poll is not its only read);
//   - "~required": every op's object result requires its members, so its null answers each member's zero
//     (a refusal {"permitted":false}, an empty count {"active":0,"total":0}) instead of omitting it, and a
//     Returns of the zero is the legitimately zero branch RUN-039 and RUN-043 stated: one its null
//     satisfies.
func contradictionKit(t *testing.T, name string) methodcheck.Project {
	t.Helper()
	kit, variant, _ := strings.Cut(name, "~")
	p := loadKit(t, kit)
	switch variant {
	case "read":
		q, _, err := fixpoint(t, p)
		if err != nil {
			t.Fatal(err)
		}
		return q
	case "required":
		for _, k := range sortedKeys(p.ServiceContracts) {
			editOps(p, k, func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
				for i := range ops {
					var res map[string]any
					if json.Unmarshal(ops[i].Result, &res) != nil {
						continue
					}
					if props, ok := res["properties"].(map[string]any); ok && res["required"] == nil {
						res["required"] = slices.Sorted(maps.Keys(props))
						ops[i].Result = mustJSON(t, res)
					}
				}
				return ops
			})
		}
	}
	return p
}

// probeOnARead writes an effect probe on the first Reads step (a hole the form does not have).
func probeOnARead(_ *testing.T, m mutationSubject) mutated {
	for _, s := range m.steps() {
		if _, ok := s.st.Access.(Reads); ok {
			r := cloneRecord(m.w)
			id := HoleID(string(s.st.Expect.ID[:len(s.st.Expect.ID)-len("/expect")]) + "/effect")
			r.Holes[id] = Choose{Option: probeOption(subjectComponentID(m.d, m.key), s.st.Op), Holes: map[HoleID]Fill{}}
			return mutated{r: r, target: string(id)}
		}
	}
	return skipMutation("no Reads step")
}

func onlyCatalogPicks(t *testing.T, m mutationSubject, fs []Finding) {
	t.Helper()
	for _, f := range fs {
		for _, rem := range f.Remedies() {
			if pk, ok := rem.(PickOption); ok {
				for _, o := range pk.Options {
					if !strings.HasPrefix(string(o), "setup:") && !strings.HasPrefix(string(o), "mint:") {
						t.Errorf("%s offers %s, which is no setup call", f.Code, o)
					}
				}
			}
		}
	}
}

func readStepsHaveNoEffect(t *testing.T, m mutationSubject, fs []Finding) {
	t.Helper()
	for _, s := range m.steps() {
		if _, ok := s.st.Access.(Reads); ok && s.st.Effect != nil {
			t.Errorf("Reads step %s/s%d has an effect hole", s.sf.ID, s.st.Seq)
		}
	}
	if slices.ContainsFunc(fs, func(f Finding) bool { return f.Family == DISC || f.Family == OBS }) {
		t.Errorf("a probe on a read is judged by OBS or DISC, not refused as a hole the form lacks: %s", renderFindings(fs))
	}
}

func effectOffersReadsOnly(t *testing.T, m mutationSubject, _ []Finding) {
	t.Helper()
	for _, s := range m.steps() {
		if s.st.Effect == nil {
			continue
		}
		for _, o := range s.st.Effect.Options {
			pv := o.Discharge.(ProbeVia)
			a, _ := AccessOf(m.p, pv.Component, pv.Op)
			if rd, ok := a.(Reads); !ok || rd.Blocking || pv.Op == s.st.Op {
				t.Errorf("effect %s offers %s, which is no non-blocking read other than the step's own op", s.st.Effect.ID, o.ID)
			}
		}
	}
}

func scopesAgreeOnReaders(t *testing.T, m mutationSubject, _ []Finding) {
	t.Helper()
	a := NewAnalysis(m.p)
	arch := slices.ContainsFunc(a.Unsatisfiable(ArchitectureScope{}), func(f Finding) bool { return f.Family == OBSE })
	contract := slices.ContainsFunc(a.Unsatisfiable(ContractScope{Contract: m.key}), func(f Finding) bool { return f.Family == OBSE })
	if arch != contract {
		t.Errorf("OBS-E at architecture = %v, at contract %s = %v: the scopes disagree on the readers", arch, m.key, contract)
	}
}

func remediesNameFormHoles(t *testing.T, m mutationSubject, fs []Finding) {
	t.Helper()
	holes := map[HoleID]bool{}
	for _, sf := range m.f.Scenarios {
		for _, h := range ScenarioHoles(sf) {
			holes[h.ID] = true
		}
	}
	for _, f := range discFindings(t, fs) {
		for _, rem := range f.Remedies() {
			if h := remedyHole(rem); !holes[h] {
				t.Errorf("%s offers %T on %s, which is no hole of the form", f.Code, rem, h)
			}
		}
	}
}

// noProbeOfARead: no DISC remedy (a) names a hole under a Reads step other than that step's own expect (a
// probe, a reply or a gesture of a read), nor (b) offers a probe of the op it would kill (a read probing
// itself).
func noProbeOfARead(t *testing.T, m mutationSubject, fs []Finding) {
	t.Helper()
	checked := 0
	for _, f := range discFindings(t, fs) {
		killing := ""
		for _, s := range m.steps() {
			if f.At() == Locus(HoleLocus{Hole: s.st.Expect.ID}) {
				killing = s.st.Op
			}
		}
		if f.Code == CodeDiscKill && killing == "" {
			t.Errorf("%s at %+v sits at no step's expect: the op it kills is unknown", f.Code, f.At())
		}
		for _, rem := range f.Remedies() {
			checked++
			h := remedyHole(rem)
			for _, s := range m.steps() {
				_, read := s.st.Access.(Reads)
				if read && h != s.st.Expect.ID && slices.Contains(assertionHoles(s.st), h) {
					t.Errorf("%s offers %T on %s, a hole of the read %s other than its expect", f.Code, rem, h, s.st.Op)
				}
			}
			pk, ok := rem.(PickOption)
			if !ok {
				continue
			}
			for _, o := range pk.Options {
				if _, op, isProbe := strings.Cut(strings.TrimPrefix(string(o), "probe:"), "."); isProbe && strings.HasPrefix(string(o), "probe:") && op == killing {
					t.Errorf("%s offers %s, a probe of %s, the op it kills", f.Code, o, killing)
				}
			}
		}
	}
	if checked == 0 {
		t.Error("no DISC remedy to judge: vacuous")
	}
}

func noRemedyIntoSetup(t *testing.T, m mutationSubject, fs []Finding) {
	t.Helper()
	for _, f := range discFindings(t, fs) {
		for _, rem := range f.Remedies() {
			h := remedyHole(rem)
			if strings.HasSuffix(string(h), "/setup") || strings.Contains(string(h), "/pre/") || strings.HasSuffix(string(h), "/env") {
				t.Errorf("%s offers %T on %s: an arrangement, not an assertion", f.Code, rem, h)
			}
		}
	}
}

func pickExcludesBlocking(t *testing.T, m mutationSubject, fs []Finding) {
	t.Helper()
	if !slices.ContainsFunc(fs, func(f Finding) bool { return f.Code == CodeObsIllegalOption }) {
		t.Errorf("a probe switched to the long poll is not OBS/illegal-option: %s", renderFindings(fs))
	}
	for _, f := range fs {
		for _, rem := range f.Remedies() {
			pk, ok := rem.(PickOption)
			if !ok {
				continue
			}
			for _, o := range pk.Options {
				comp, op, _ := strings.Cut(strings.TrimPrefix(string(o), "probe:"), ".")
				if a, _ := AccessOf(m.p, comp, op); reflect.DeepEqual(a, Access(Reads{Blocking: true})) {
					t.Errorf("%s offers the blocking read %s", f.Code, o)
				}
			}
		}
	}
}

// discFindings is fs's DISC findings, which must not be none.
func discFindings(t *testing.T, fs []Finding) []Finding {
	t.Helper()
	out := onlyFamilies(fs, []Family{DISC})
	if len(out) == 0 {
		t.Errorf("no DISC finding: %s", renderFindings(fs))
	}
	return out
}

// remedyHole is the hole a plan remedy names.
func remedyHole(r Remedy) HoleID {
	switch r := r.(type) {
	case FillHole:
		return r.Hole
	case PickOption:
		return r.Hole
	case AmendContract, AmendView, AmendUseCase, PlatformGap:
	}
	return ""
}

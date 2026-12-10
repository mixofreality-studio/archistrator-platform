package testplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

const greenfieldPath = "../../framework-go-conformance/testdata/greenfield/project.json"

// gapKits are the kits that exist to produce a gap, each with the reason; their contracts with a gap are
// left out of the satisfiable fixtures (their other contracts are still witnessed), and each must show
// at least one gap. (bus_longpoll.json, the AccessOf kit, draws no scenario: it has no obligation and no
// gap; its declared, scenario-bearing twin is bus_longpoll_declared.json.)
var gapKits = map[string]string{
	"bus_longpoll_declared.json":      "messageBus.Publish has only a blocking long poll to observe it (OBS-E) and no result or error (DISC-E)",
	"mint_cycle.json":                 "ApplyTag has no read to observe it (OBS-E); its TagId mint options include a cycle (CreateTag ↔ CreateGroup), exercised by TestUnsatisfiable_PreconditionIsExistsOverOptions",
	"cross_manager_precondition.json": "approvalManager's ReportId is minted only off its Surface (PRE-E: a Precondition with no mint option)",
	"reads_without_writer.json":       "the catalog's reads are asserted and nothing on its surface writes it (PRE-E: no writer)",
}

// witnessFixtures is todomvc, greenfield and every kit, by name.
func witnessFixtures(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := fixtures(t)
	out["greenfield"] = loadProjectFile(t, greenfieldPath)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestWitness_ExistsForSatisfiableFixtures(t *testing.T) {
	fx := witnessFixtures(t)
	for name := range gapKits {
		if _, ok := fx[name]; !ok {
			t.Errorf("gap kit %s does not exist", name)
		}
	}
	witnessed := 0
	for _, name := range sortedKeys(fx) {
		p := fx[name]
		// Gate 1 witnesses only designs the design gates admit: a fixture the methodcheck rules refuse is
		// no design a project could hold, so a witness of it proves nothing (the kit defect table,
		// testdata/defects.txt, names each kit's own defect, and none is a methodcheck Error).
		if refused := methodcheckErrors(t, p); len(refused) > 0 {
			t.Errorf("%s: the design gates refuse it (%s); gate 1 witnesses only admitted designs", name, strings.Join(refused, "; "))
			continue
		}
		_, isGapKit := gapKits[name]
		kitGaps := 0
		for _, key := range sortedKeys(p.ServiceContracts) {
			gaps := Unsatisfiable(p, ContractScope{Contract: key})
			kitGaps += len(gaps)
			if len(gaps) > 0 {
				if !isGapKit {
					t.Errorf("%s/%s: Unsatisfiable = %s; want none (a satisfiable fixture)", name, key, renderFindings(gaps))
				}
				// The converse: Witness gates on the findings and names every one of them.
				var unsat ErrUnsatisfiable
				if _, err := Witness(p, key); !errors.As(err, &unsat) || !containsFindings(unsat.Findings, gaps) {
					t.Errorf("%s/%s: Witness error = %v, want ErrUnsatisfiable with %s", name, key, err, renderFindings(gaps))
				}
				continue
			}
			t.Run(name+"/"+key, func(t *testing.T) {
				checkWitness(t, p, key)
			})
			witnessed++
		}
		if isGapKit && kitGaps == 0 {
			t.Errorf("gap kit %s has no gap: %s", name, gapKits[name])
		}
	}
	if witnessed < 20 {
		t.Fatalf("only %d contracts witnessed: vacuous", witnessed)
	}
}

// methodcheckErrors is every Error of the methodcheck rules over p on a platform that generates every
// surface, as "RULE-ID: message".
func methodcheckErrors(t *testing.T, p methodcheck.Project) []string {
	t.Helper()
	fs, err := methodcheck.ValidateProject(p, methodcheck.ValidateOptions{SupportedSurfaces: methodcheck.Surfaces()})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range fs {
		if f.Severity == methodcheck.SeverityError {
			out = append(out, string(f.RuleID)+": "+f.Message)
		}
	}
	return out
}

// checkWitness asserts Witness succeeds, fills every hole of the form and nothing else, and validates
// against FormSchema.
func checkWitness(t *testing.T, p methodcheck.Project, key string) {
	t.Helper()
	r, err := Witness(p, key)
	if err != nil {
		t.Fatalf("Witness: %v", err)
	}
	f := formOf(t, p, key)
	if r.Contract != key || r.FormDigest != f.Digest {
		t.Fatalf("record names %s/%s, want %s/%s", r.Contract, r.FormDigest, key, f.Digest)
	}
	var actors []string
	for _, h := range f.Principals {
		a, _ := principalActor(h.ID)
		actors = append(actors, a)
	}
	if got := sortedKeys(r.Principals); !slices.Equal(got, sortedStrings(actors)) {
		t.Fatalf("principals %v, want the form's RunAs actors %v", got, actors)
	}
	var top []Hole
	for _, sf := range f.Scenarios {
		for _, h := range ScenarioHoles(sf) {
			if len(h.Accepts) > 0 { // a hole that accepts nothing (a browser step's expect) takes no answer
				top = append(top, h)
			} else if _, answered := r.Holes[h.ID]; answered {
				t.Errorf("hole %s accepts nothing, yet the witness answers it", h.ID)
			}
		}
	}
	if len(r.Holes) != len(top) {
		t.Errorf("record has %d holes, form has %d top-level holes", len(r.Holes), len(top))
	}
	for _, h := range top {
		fill, ok := r.Holes[h.ID]
		if !ok {
			t.Errorf("hole %s is not filled", h.ID)
			continue
		}
		checkFilled(t, f, h, fill)
	}
	raw := mustJSON(t, r)
	if back, err := DecodePlan(raw); err != nil || !reflect.DeepEqual(back, r) {
		t.Fatalf("witness record does not round-trip through DecodePlan: err=%v", err)
	}
	if errs := validateSchema(FormSchema(f), raw); len(errs) > 0 {
		t.Fatalf("witness does not validate against FormSchema (%d errors), first: %s", len(errs), strings.Join(errs[:min(5, len(errs))], "; "))
	}
}

func sortedStrings(s []string) []string { return slices.Sorted(slices.Values(s)) }

// checkFilled: the fill is of a kind the hole accepts and, for a choice, names one of its options and
// fills exactly that option's holes, recursively.
func checkFilled(t *testing.T, f PlanForm, h Hole, fill Fill) {
	t.Helper()
	if !slices.Contains(h.Accepts, fillKindOf(fill)) {
		t.Errorf("hole %s: fill %s, accepts %v", h.ID, fillKindOf(fill), h.Accepts)
		return
	}
	c, ok := fill.(Choose)
	if !ok {
		return
	}
	var holes []Hole
	switch {
	case slices.ContainsFunc(h.Options, func(o Option) bool { return o.ID == c.Option }):
		holes = h.Options[slices.IndexFunc(h.Options, func(o Option) bool { return o.ID == c.Option })].Holes
	case slices.Contains(h.Catalog, c.Option):
		holes = f.Catalog[slices.IndexFunc(f.Catalog, func(o Option) bool { return o.ID == c.Option })].Holes
	default:
		t.Errorf("hole %s chose %s, not one of its options", h.ID, c.Option)
		return
	}
	if len(c.Holes) != len(holes) {
		t.Errorf("hole %s option %s: %d holes filled, option has %d", h.ID, c.Option, len(c.Holes), len(holes))
	}
	for _, oh := range holes {
		of, ok := c.Holes[oh.ID]
		if !ok {
			t.Errorf("hole %s option %s: hole %s not filled", h.ID, c.Option, oh.ID)
			continue
		}
		checkFilled(t, f, oh, of)
	}
}

func TestWitness_SeparatePairsGetDistinctValues(t *testing.T) {
	fx := witnessFixtures(t)
	pairs, nonString := 0, 0
	for _, name := range sortedKeys(fx) {
		p := fx[name]
		for _, key := range sortedKeys(p.ServiceContracts) {
			if len(Unsatisfiable(p, ContractScope{Contract: key})) > 0 {
				continue
			}
			var seps []Separate
			for _, o := range obligationsOf(t, p, key) {
				if sp, ok := o.(Separate); ok {
					seps = append(seps, sp)
				}
			}
			if len(seps) == 0 {
				continue
			}
			r, err := Witness(p, key)
			if err != nil {
				t.Fatalf("%s/%s: Witness: %v", name, key, err)
			}
			f := formOf(t, p, key)
			for _, sp := range seps {
				pairs++
				a, b := assertionsFrom(t, f, r, sp.A, sp.From), assertionsFrom(t, f, r, sp.B, sp.From)
				if bytes.Equal(a, b) {
					t.Errorf("%s/%s: Separate %s/%s from s%d: the witness asserts the same at and after it: %s", name, key, sp.A, sp.B, sp.From, a)
				}
				if bytes.Equal(blankStrings(t, a), blankStrings(t, b)) {
					continue
				}
				nonString++
			}
		}
	}
	if pairs == 0 {
		t.Fatal("no fixture has a satisfiable Separate pair: vacuous")
	}
	// Generated strings embed the hole id, which names the scenario, so they differ by construction.
	// At least one pair must differ in something else (a boolean, a number, an enum): the variants.
	if nonString == 0 {
		t.Fatalf("all %d Separate pairs differ only in hole-named strings: the variant rule is untested", pairs)
	}
}

// assertionsFrom is the JSON of scenario scn's assertions at and after step from, in step order: each
// step's expect, its effect choice and its replies, with option hole ids made relative to the scenario
// (the hole ids differ between scenarios; the values must).
func assertionsFrom(t *testing.T, f PlanForm, r TestPlanRecord, scn string, from int) []byte {
	t.Helper()
	sf := scenarioOf(t, f, scn)
	var out []any
	for _, st := range sf.Steps {
		if st.Seq < from {
			continue
		}
		var ids []HoleID
		if len(st.Expect.Accepts) > 0 { // a browser step's expect takes no answer
			ids = append(ids, st.Expect.ID)
		}
		if st.Effect != nil {
			ids = append(ids, st.Effect.ID)
		}
		ids = append(ids, holeIDs(st.Replies)...)
		for _, id := range ids {
			out = append(out, relativeFill(r.Holes[id], scn))
		}
	}
	return mustJSON(t, out)
}

// relativeFill is the fill's wire value with every hole id key stripped of the scenario prefix.
func relativeFill(fill Fill, scn string) any {
	c, ok := fill.(Choose)
	if !ok {
		return json.RawMessage(mustWire(fill))
	}
	holes := map[string]any{}
	for id, x := range c.Holes {
		holes[strings.TrimPrefix(string(id), scn+"/")] = relativeFill(x, scn)
	}
	return map[string]any{"kind": "choose", "model": map[string]any{"option": c.Option, "holes": holes}}
}

// blankStrings is the JSON with every string value replaced by "".
func blankStrings(t *testing.T, raw []byte) []byte {
	t.Helper()
	v, err := decodeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	var blank func(any) any
	blank = func(x any) any {
		switch y := x.(type) {
		case string:
			return ""
		case []any:
			for i := range y {
				y[i] = blank(y[i])
			}
		case map[string]any:
			for k := range y {
				y[k] = blank(y[k])
			}
		}
		return x
	}
	return mustJSON(t, blank(v))
}

func TestUnsatisfiable_BusLongPollOnly(t *testing.T) {
	// bus_longpoll, declared: order-manager publishes on the message bus, whose only read is the blocking
	// long poll Subscribe. Publish is a Writes op of a stateful Utility that no non-blocking read observes
	// (OBS-E), and with no result and no error nothing can kill it (DISC-E). The detailed design of
	// messageBus owns both.
	p := loadKit(t, "bus_longpoll_declared.json")
	got := Unsatisfiable(p, ContractScope{Contract: "messageBus"})
	at := ContractLocus{Contract: "messageBus", Op: "Publish"}
	if len(got) != 2 {
		t.Fatalf("Unsatisfiable = %s, want OBS-E and DISC-E on Publish", renderFindings(got))
	}
	for i, want := range []struct {
		fam  Family
		code string
	}{{OBSE, CodeObsNoReader}, {DISCE, CodeDiscNoKill}} {
		if got[i].Family != want.fam || got[i].Code != want.code || got[i].At() != Locus(at) ||
			got[i].Owner() != Owner(DetailedDesign{Component: "messageBus"}) || got[i].Message() == "" {
			t.Fatalf("finding %d = %s, want %s %s at %+v owned by DetailedDesign{messageBus}", i, renderFindings(got[i:i+1]), want.fam, want.code, at)
		}
	}
	if _, err := Witness(p, "messageBus"); err == nil {
		t.Fatal("Witness(messageBus) succeeded on an unsatisfiable contract")
	}
	// The manager that publishes is satisfiable: its own read observes its write.
	if gaps := Unsatisfiable(p, ContractScope{Contract: "orderManager"}); len(gaps) != 0 {
		t.Fatalf("Unsatisfiable(orderManager) = %s, want none", renderFindings(gaps))
	}
}

// editOps applies edit to contract key's operations of p (a freshly loaded kit).
func editOps(p methodcheck.Project, key string, edit func([]methodcheck.ContractOperation) []methodcheck.ContractOperation) {
	sc := p.ServiceContracts[key]
	sc.Interface.Operations = edit(slices.Clone(sc.Interface.Operations))
	p.ServiceContracts[key] = sc
}

// dropOp deletes op from contract key of p (a freshly loaded kit) and from the drawing: every drawn call
// whose label names it, and the machine Clients' mirrors of it (their op and the calls asking for it). A
// kit draws every op it declares (CONTRACT-OP-REACHED), so deleting only the declaration would leave
// drawn calls naming no op, a defect of their own (DISC-E/unresolved-op).
func dropOp(t *testing.T, p methodcheck.Project, key, op string) methodcheck.Project {
	t.Helper()
	names := []string{op, scenario.ClientOpName(p.ServiceContracts[key].Interface.Name, op)}
	named := func(o methodcheck.ContractOperation) bool { return slices.Contains(names, o.Name) }
	editOps(p, key, func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		return slices.DeleteFunc(ops, named)
	})
	for k, sc := range p.ServiceContracts {
		if strings.EqualFold(contractLayerOf(sc), "client") {
			editOps(p, k, func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
				return slices.DeleteFunc(ops, named)
			})
		}
	}
	q, err := editSlot(p, systemKind, func(model map[string]any) error {
		for _, v := range objects(model["dynamicViews"]) {
			for _, st := range objects(v["steps"]) {
				st["calls"] = slices.DeleteFunc(st["calls"].([]any), func(c any) bool {
					return slices.ContainsFunc(scenario.LabelOpNames(stringOf(c.(map[string]any)["label"])), func(n string) bool { return slices.Contains(names, n) })
				})
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

// setOp replaces op name's result and error.
func setOp(p methodcheck.Project, key, name, result string, hasError bool) {
	editOps(p, key, func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		for i := range ops {
			if ops[i].Name == name {
				ops[i].Result, ops[i].Error = json.RawMessage(result), hasError
			}
		}
		return ops
	})
}

// PRE-E is an ∃ over mint options: mint_cycle's TagId is minted by CreateTag (which needs a GroupId,
// whose only mint needs a TagId: a cycle) or by CopyTag (which needs a LabelId, minted by CreateLabel from
// a name). One acyclic option suffices; with it removed, the cycle is the gap.
func TestUnsatisfiable_PreconditionIsExistsOverOptions(t *testing.T) {
	withRead := func() methodcheck.Project {
		p := loadKit(t, "mint_cycle.json")
		editOps(p, "tagManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
			return append(ops, methodcheck.ContractOperation{Name: "ListTags", Result: json.RawMessage(`{"type":"object","properties":{"total":{"type":"integer"}}}`), Error: true, ReadOnly: true})
		})
		return p
	}
	if gaps := Unsatisfiable(loadKit(t, "mint_cycle.json"), ContractScope{Contract: "tagManager"}); slices.ContainsFunc(gaps, func(g Finding) bool { return g.Family == PREE }) {
		t.Fatalf("mint_cycle: Unsatisfiable = %s, want no PRE-E (CopyTag is acyclic)", renderFindings(gaps))
	}
	p := withRead()
	if gaps := Unsatisfiable(p, ContractScope{Contract: "tagManager"}); len(gaps) != 0 {
		t.Fatalf("mint_cycle + a read: Unsatisfiable = %s, want none", renderFindings(gaps))
	}
	r, err := Witness(p, "tagManager")
	if err != nil {
		t.Fatal(err)
	}
	pre, ok := r.Holes[PreHole("apply-tag-P1", 1, "tagId")].(Choose)
	if !ok || !strings.HasPrefix(string(pre.Option), "mint:tag-manager.CopyTag#") {
		t.Fatalf("pre hole fill = %+v, want the acyclic CopyTag option", r.Holes[PreHole("apply-tag-P1", 1, "tagId")])
	}
	checkWitness(t, p, "tagManager")

	cyclic := dropOp(t, withRead(), "tagManager", "CopyTag")
	gaps := Unsatisfiable(cyclic, ContractScope{Contract: "tagManager"})
	if len(gaps) != 1 || gaps[0].Family != PREE || !strings.Contains(gaps[0].Message(), "cyclic mint chain TagId → GroupId → TagId") {
		t.Fatalf("mint_cycle without CopyTag: Unsatisfiable = %s, want one PRE-E naming the cycle", renderFindings(gaps))
	}

	// cross_manager_precondition: approvalManager takes a ReportId that only report-manager, off its
	// Surface, mints. The Precondition has no mint option.
	none := Unsatisfiable(loadKit(t, "cross_manager_precondition.json"), ContractScope{Contract: "approvalManager"})
	if len(none) != 1 || none[0].Family != PREE || none[0].Code != CodePreNoMint || !strings.Contains(none[0].Message(), "ReportId") {
		t.Fatalf("cross_manager_precondition: Unsatisfiable = %s, want one PRE-E on ReportId", renderFindings(none))
	}
}

// A bare {type:object} result admits only {}, which asserts nothing and which the null cannot be judged
// against: with no error and no probe (an Engine owes none), nothing can state the op's outcome.
func TestUnsatisfiable_KillNeedsADecidableAssertion(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	setOp(p, "policyEngine", "Evaluate", `{"type":"object"}`, false)
	evaluate := Locus(ContractLocus{Contract: "policyEngine", Op: "Evaluate"})
	gaps := Unsatisfiable(p, ContractScope{Contract: "policyEngine"})
	if !slices.ContainsFunc(gaps, func(g Finding) bool { return g.Family == DISCE && g.Code == CodeDiscNoOutcome && g.At() == evaluate }) {
		t.Fatalf("bare object, no error: Unsatisfiable = %s, want DISC-E no-outcome on Evaluate", renderFindings(gaps))
	}
	// A result the null satisfies decidably ({permitted:false} required, the only value) kills nothing.
	p = loadKit(t, "engine_zero_refusal.json")
	setOp(p, "policyEngine", "Evaluate", `{"type":"object","required":["permitted"],"properties":{"permitted":{"type":"boolean","enum":[false]}}}`, false)
	if gaps := Unsatisfiable(p, ContractScope{Contract: "policyEngine"}); !slices.ContainsFunc(gaps, func(g Finding) bool { return g.Code == CodeDiscNoKill && g.At() == evaluate }) {
		t.Fatalf("zero-only result: Unsatisfiable = %s, want DISC-E no-kill on Evaluate", renderFindings(gaps))
	}
}

// TestWitness_KillsEveryOp: no witness asserts an empty Returns, and every op a plan stimulates is killed
// by a step on it (SPEC §5.11): a Fails, a Returns the null decidably fails, an effect probe, or a browser
// observation.
func TestWitness_KillsEveryOp(t *testing.T) {
	fx := witnessFixtures(t)
	for _, name := range sortedKeys(fx) {
		p := fx[name]
		for _, key := range sortedKeys(p.ServiceContracts) {
			r, err := Witness(p, key)
			if err != nil {
				continue // gap contracts: TestWitness_ExistsForSatisfiableFixtures holds the converse
			}
			f := formOf(t, p, key)
			for id, fill := range r.Holes {
				assertNoEmptyReturns(t, name+"/"+key+" "+string(id), fill)
			}
			killed := map[string]bool{}
			for _, sf := range f.Scenarios {
				for _, st := range sf.Steps {
					op, _ := contractOp(p.ServiceContracts[key], st.Op)
					if stepKills(p.ServiceContracts[key], op, st, r) {
						killed[st.Op] = true
					}
				}
			}
			for _, o := range obligationsOf(t, p, key) {
				if k, ok := o.(Kill); ok && !killed[k.Op] {
					t.Errorf("%s/%s: the witness kills no step on %s", name, key, k.Op)
				}
			}
		}
	}
}

func assertNoEmptyReturns(t *testing.T, at string, fill Fill) {
	t.Helper()
	if f, ok := fill.(Returns); ok && emptyValue(f.Value) {
		t.Errorf("%s: Returns %s asserts nothing", at, f.Value)
	}
	if f, ok := fill.(Choose); ok {
		for id, x := range f.Holes {
			assertNoEmptyReturns(t, at+" "+string(id), x)
		}
	}
}

// stepKills: one of k1–k4 holds at the step.
func stepKills(sc methodcheck.ServiceContract, op methodcheck.ContractOperation, st StepForm, r TestPlanRecord) bool {
	if _, ok := r.Holes[st.Expect.ID].(Fails); ok {
		return true
	}
	if e, ok := r.Holes[st.Expect.ID].(Returns); ok && returnsKills(sc, op, e.Value) {
		return true
	}
	if st.Effect != nil {
		if _, ok := r.Holes[st.Effect.ID].(Choose); ok {
			return true
		}
	}
	return slices.ContainsFunc(st.Replies, func(h Hole) bool {
		_, ok := r.Holes[h.ID].(UIObservations)
		return ok
	})
}

// A Separate pair on an op whose result cannot differ (a const) but which can fail: the later scenario
// fails with its own code, so the pair asserts differently.
func TestWitness_SeparateFallsBackToFails(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	setOp(p, "policyEngine", "Evaluate", `{"type":"object","properties":{"permitted":{"const":true}}}`, true)
	if gaps := Unsatisfiable(p, ContractScope{Contract: "policyEngine"}); len(gaps) != 0 {
		t.Fatalf("const result with an error: Unsatisfiable = %s, want none", renderFindings(gaps))
	}
	r, err := Witness(p, "policyEngine")
	if err != nil {
		t.Fatal(err)
	}
	a, b := r.Holes[ExpectHole("request-access-P1", 1)], r.Holes[ExpectHole("request-access-P2", 1)]
	if _, ok := a.(Returns); !ok {
		t.Fatalf("A's expect = %#v, want Returns (it kills the null)", a)
	}
	if f, ok := b.(Fails); !ok || f.Code == "" {
		t.Fatalf("B's expect = %#v, want Fails with the variant's code", b)
	}
	checkWitness(t, p, "policyEngine")
}

// M-2: the two reply gaps.
func TestUnsatisfiable_ReplyGaps(t *testing.T) {
	t.Run("browser surface without a UI design", func(t *testing.T) {
		p := loadKit(t, "browser_surface.json")
		p.PhaseArtifacts.UIDesign = nil
		gaps := Unsatisfiable(p, UIDesignScope{Surface: "webApp"})
		if len(gaps) == 0 || !slices.ContainsFunc(gaps, func(g Finding) bool { return g.Family == OBSE && g.Code == CodeObsNoUIEntry }) {
			t.Fatalf("Unsatisfiable(webApp) = %s, want OBS-E on its replies", renderFindings(gaps))
		}
	})
	t.Run("machine reply with neither result nor error", func(t *testing.T) {
		p := loadKit(t, "browser_surface.json")
		setOp(p, "webApi", "RequestCreateRequest", ``, false)
		gaps := Unsatisfiable(p, ContractScope{Contract: "webApi"})
		if !slices.ContainsFunc(gaps, func(g Finding) bool { return g.Family == OBSE && g.Code == CodeObsReplyUnstated }) {
			t.Fatalf("Unsatisfiable(webApi) = %s, want OBS-E on the machine reply", renderFindings(gaps))
		}
	})
}

// TestUnsatisfiable_SeparateNeedsAVaryingAssertion: engine_zero_refusal's policyEngine separates its two
// branches on {permitted: boolean}. Pinned to one value (const), with no error (the kit's Evaluate declares
// one, as CONTRACT-OP-ERROR has every Engine op do; the corner takes it away) and no probe (an Engine owes
// none), nothing can assert differently: DISC-E on the pair, and no witness. The Kill still holds: the
// result is there to assert.
func TestUnsatisfiable_SeparateNeedsAVaryingAssertion(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	if gaps := Unsatisfiable(p, ContractScope{Contract: "policyEngine"}); len(gaps) != 0 {
		t.Fatalf("boolean result: Unsatisfiable = %s, want none", renderFindings(gaps))
	}
	sc := p.ServiceContracts["policyEngine"]
	ops := slices.Clone(sc.Interface.Operations)
	ops[0].Result = json.RawMessage(`{"type":"object","properties":{"permitted":{"const":true}}}`)
	ops[0].Error = false
	sc.Interface.Operations = ops
	p.ServiceContracts["policyEngine"] = sc
	got := Unsatisfiable(p, ContractScope{Contract: "policyEngine"})
	if len(got) != 1 || got[0].Family != DISCE || got[0].Code != CodeDiscSeparate ||
		!strings.Contains(got[0].Message(), "request-access-P1 and request-access-P2") {
		t.Fatalf("const result: Unsatisfiable = %s, want one DISC-E on the request-access pair", renderFindings(got))
	}
}

func TestAdmitsTwo(t *testing.T) {
	for _, c := range []struct {
		schema string
		want   bool
	}{
		{`{"type":"boolean"}`, true},
		{`{"type":"string"}`, true},
		{`{"type":"null"}`, false},
		{`{"const":1}`, false},
		{`{"enum":["a"]}`, false},
		{`{"enum":["a","b"]}`, true},
		{`{"type":"object"}`, false},
		{`{"type":"object","properties":{"a":{"const":1},"b":{"enum":["x"]}}}`, false},
		{`{"type":"object","properties":{"a":{"const":1},"b":{"type":"integer"}}}`, true},
		{`{"type":"object","additionalProperties":{"type":"string"}}`, true},
		{`{"type":"array","items":{"const":1}}`, true}, // the length varies
		{`{"type":"array","items":{"const":1},"maxItems":1}`, false},
		{`{"type":"array","items":{"const":1},"minItems":2,"maxItems":3}`, true},
		{`{"type":"array"}`, true},
		{`{"oneOf":[{"const":1},{"type":"string"}]}`, true}, // the variant picks the branch
		{`{"oneOf":[{"const":1}]}`, false},
		{`{"type":"string","format":"uuid"}`, true},
		{`{"type":"string","format":"date-time"}`, true},
		{`{"enum":["","a"]}`, true},
		{`{"type":["null","integer"]}`, true},
	} {
		v, err := decodeJSON(json.RawMessage(c.schema))
		if err != nil {
			t.Fatal(err)
		}
		if got := admitsTwo(v); got != c.want {
			t.Errorf("admitsTwo(%s) = %v, want %v", c.schema, got, c.want)
		}
		// The generator agrees: variants 0 and 1 differ exactly when the schema admits two.
		a, errA := witnessValue(v, "w", 0)
		b, errB := witnessValue(v, "w", 1)
		if errA != nil || errB != nil {
			t.Fatalf("witnessValue(%s): %v %v", c.schema, errA, errB)
		}
		if differ := !jsonEqual(a, b); differ != c.want {
			t.Errorf("witnessValue(%s) variants differ = %v (%v vs %v), want %v", c.schema, differ, a, b, c.want)
		}
	}
}

func TestWitnessValue_Constraints(t *testing.T) {
	for _, c := range []struct{ schema, want string }{
		{`{"type":"string","format":"uuid"}`, `"00000000-0000-4000-8000-000000000001"`},
		{`{"type":"string","format":"date-time"}`, `"2026-01-01T00:00:00Z"`},
		{`{"type":"string","format":"date"}`, `"2026-01-01"`},
		{`{"type":"string","format":"email"}`, `"w0@example.com"`},
		{`{"type":"string","format":"uri"}`, `"https://example.com/w0"`},
		{`{"enum":["",0,"b"],"type":"string"}`, `"b"`}, // the first non-zero member of the type
		{`{"enum":[0,1],"type":["integer","null"]}`, `1`},
		{`{"type":"integer","minimum":5,"multipleOf":4}`, `8`},
		{`{"type":"string","minLength":3}`, `"wxx"`},
		{`{"type":"array","items":{"const":1},"minItems":2}`, `[1,1]`},
		// An optional member no value satisfies (an enum none of whose members has the type) is left out.
		{`{"type":"object","properties":{"k":{"enum":[0,1],"type":["null"]},"n":{"type":"integer"}}}`, `{"n":1}`},
	} {
		v, _ := decodeJSON(json.RawMessage(c.schema))
		got, err := witnessValue(v, "w", 0)
		if err != nil {
			t.Errorf("witnessValue(%s): %v", c.schema, err)
			continue
		}
		if raw := mustJSON(t, got); string(raw) != c.want {
			t.Errorf("witnessValue(%s) = %s, want %s", c.schema, raw, c.want)
		}
		if errs := validateSchema(json.RawMessage(c.schema), mustJSON(t, got)); len(errs) > 0 {
			t.Errorf("witnessValue(%s) = %v does not validate: %v", c.schema, got, errs)
		}
	}
	// A pattern, an unknown format and a required member without a value are platform gaps, typed.
	for _, s := range []string{
		`{"type":"string","pattern":"^[a-z]+$"}`,
		`{"type":"string","format":"hostname"}`,
		`{"type":"object","required":["k"],"properties":{"k":{"enum":[0],"type":"string"}}}`,
	} {
		v, _ := decodeJSON(json.RawMessage(s))
		var noValue ErrNoCanonicalValue
		if _, err := witnessValue(v, "w", 0); !errors.As(err, &noValue) {
			t.Errorf("witnessValue(%s) error = %v, want ErrNoCanonicalValue", s, err)
		}
	}
	// Through Unsatisfiable, such a value is a platform finding, not a witness error.
	p := loadKit(t, "engine_zero_refusal.json")
	editOps(p, "policyEngine", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params = []methodcheck.ContractParam{{Name: "resource", Schema: json.RawMessage(`{"type":"string","pattern":"^r"}`)}}
		return ops
	})
	gaps := Unsatisfiable(p, ContractScope{Contract: "policyEngine"})
	if len(gaps) != 1 || gaps[0].Owner() != Owner(Platform{Capability: "witness-value"}) || gaps[0].Family != VALUE || gaps[0].Code != CodeValuePlatform {
		t.Fatalf("pattern param: Unsatisfiable = %s, want one platform finding", renderFindings(gaps))
	}
}

// containsFindings: every finding of want is in got.
func containsFindings(got, want []Finding) bool {
	for _, w := range want {
		if !slices.ContainsFunc(got, func(g Finding) bool { return reflect.DeepEqual(g, w) }) {
			return false
		}
	}
	return true
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// ---- a JSON Schema (2020-12) validator for the keywords FormSchema and the fixtures' contracts use ----

// validateSchema is every violation of schema by instance. Keywords outside the supported set fail the
// validation loudly, so the validator never passes a value it did not judge.
func validateSchema(schema, instance json.RawMessage) []string {
	s, err := decodeJSON(schema)
	if err != nil {
		return []string{err.Error()}
	}
	v, err := decodeJSON(instance)
	if err != nil {
		return []string{err.Error()}
	}
	root, _ := s.(map[string]any)
	var errs []string
	validateNode(root, s, v, "", &errs)
	return errs
}

// ignoredKeywords are annotations: they never constrain a value. contentEncoding is annotation-only in
// 2020-12; the x-go-* keywords are the codec's Go-binding annotations.
var ignoredKeywords = map[string]bool{
	"$schema": true, "title": true, "description": true, "$defs": true, "contentEncoding": true,
	"x-enum-varnames": true, "x-go-base": true, "x-go-type": true, "x-go-name": true, "x-go-import": true, "x-go-sumtype": true,
}

// validateBranch is the violations of branch br by v. A keyword the validator cannot judge inside the
// branch is not a mismatch: it is propagated to errs, so it fails the validation loudly at the top.
func validateBranch(root map[string]any, br, v any, at string, errs *[]string) []string {
	var sub []string
	validateNode(root, br, v, at, &sub)
	for _, e := range sub {
		if strings.Contains(e, ": unsupported ") {
			*errs = append(*errs, e)
		}
	}
	return sub
}

func validateNode(root map[string]any, s, v any, at string, errs *[]string) {
	fail := func(format string, args ...any) { *errs = append(*errs, at+": "+fmt.Sprintf(format, args...)) }
	switch b := s.(type) {
	case bool:
		if !b {
			fail("false schema")
		}
		return
	case map[string]any:
	default:
		fail("schema %v is not an object", s)
		return
	}
	m := s.(map[string]any)
	validateMembers(root, m, v, at, errs)
	for k, kv := range m {
		switch k {
		case "$ref":
			ref, _ := kv.(string)
			name, ok := strings.CutPrefix(ref, "#/$defs/")
			if !ok {
				fail("unsupported $ref %s", ref)
				continue
			}
			name = strings.NewReplacer("~1", "/", "~0", "~").Replace(name)
			def, ok := root["$defs"].(map[string]any)[name]
			if !ok {
				fail("no $def %s", name)
				continue
			}
			validateNode(root, def, v, at, errs)
		case "type":
			if !typeMatches(kv, v) {
				fail("type %v, got %T %v", kv, v, v)
			}
		case "const":
			if !jsonEqual(kv, v) {
				fail("const %v, got %v", kv, v)
			}
		case "enum":
			if !slices.ContainsFunc(kv.([]any), func(e any) bool { return jsonEqual(e, v) }) {
				fail("enum %v, got %v", kv, v)
			}
		case "oneOf", "anyOf":
			n := 0
			for _, br := range kv.([]any) {
				if len(validateBranch(root, br, v, at, errs)) == 0 {
					n++
				}
			}
			if (k == "oneOf" && n != 1) || (k == "anyOf" && n == 0) {
				fail("%s: %d branches match", k, n)
			}
		case "not":
			if len(validateBranch(root, kv, v, at, errs)) == 0 {
				fail("not: matched")
			}
		case "pattern":
			s, isString := v.(string)
			pat, _ := kv.(string)
			re, err := regexp.Compile(pat)
			switch {
			case err != nil:
				fail("unsupported pattern %q: %v", pat, err)
			case isString && !re.MatchString(s):
				fail("pattern %q, got %q", pat, s)
			}
		case "required":
			validateRequired(m, v, at, errs)
		case "properties", "patternProperties", "additionalProperties":
			// judged together, once, by validateMembers
		case "items", "minItems":
			validateArray(root, m, v, at, errs, k)
		case "minLength", "maxLength", "minimum", "maximum":
			validateBound(k, kv, v, fail)
		case "multipleOf":
			n, okN := number(v)
			step, _ := number(kv)
			if okN && math.Mod(n, step) != 0 {
				fail("multipleOf %v, got %v", step, n)
			}
		case "format":
			// an annotation in 2020-12 (its assertion vocabulary is off by default); the generator's
			// format values are pinned by TestWitnessValue_Constraints
		default:
			if !ignoredKeywords[k] {
				fail("unsupported keyword %s", k)
			}
		}
	}
}

func typeMatches(ty, v any) bool {
	var types []any
	if l, ok := ty.([]any); ok {
		types = l
	} else {
		types = []any{ty}
	}
	return slices.ContainsFunc(types, func(t any) bool {
		switch t {
		case "string":
			_, ok := v.(string)
			return ok
		case "boolean":
			_, ok := v.(bool)
			return ok
		case "null":
			return v == nil
		case "object":
			_, ok := v.(map[string]any)
			return ok
		case "array":
			_, ok := v.([]any)
			return ok
		case "number":
			_, ok := v.(json.Number)
			return ok
		case "integer":
			n, ok := number(v)
			return ok && n == math.Trunc(n)
		}
		return false
	})
}

func validateRequired(m map[string]any, v any, at string, errs *[]string) {
	obj, ok := v.(map[string]any)
	if !ok {
		return
	}
	for _, r := range m["required"].([]any) {
		if _, ok := obj[r.(string)]; !ok {
			*errs = append(*errs, fmt.Sprintf("%s: missing required %s", at, r))
		}
	}
}

// validateMembers judges an object's members against properties, patternProperties and
// additionalProperties together.
func validateMembers(root, m map[string]any, v any, at string, errs *[]string) {
	obj, ok := v.(map[string]any)
	if !ok {
		return
	}
	props, _ := m["properties"].(map[string]any)
	pps, _ := m["patternProperties"].(map[string]any)
	for name, x := range obj {
		matched := false
		if ps, ok := props[name]; ok {
			matched = true
			validateNode(root, ps, x, at+"/"+name, errs)
		}
		for pat, ps := range pps {
			if regexp.MustCompile(pat).MatchString(name) {
				matched = true
				validateNode(root, ps, x, at+"/"+name, errs)
			}
		}
		if ap, has := m["additionalProperties"]; has && !matched {
			validateNode(root, ap, x, at+"/"+name, errs)
		}
	}
}

func validateArray(root, m map[string]any, v any, at string, errs *[]string, k string) {
	arr, ok := v.([]any)
	if !ok {
		return
	}
	switch k {
	case "items":
		for i, x := range arr {
			validateNode(root, m["items"], x, fmt.Sprintf("%s[%d]", at, i), errs)
		}
	case "minItems":
		if n, _ := number(m["minItems"]); float64(len(arr)) < n {
			*errs = append(*errs, fmt.Sprintf("%s: %d items, minItems %v", at, len(arr), n))
		}
	}
}

func validateBound(k string, bound, v any, fail func(string, ...any)) {
	b, _ := number(bound)
	switch k {
	case "minLength", "maxLength":
		s, ok := v.(string)
		if !ok {
			return
		}
		n := float64(len([]rune(s)))
		if (k == "minLength" && n < b) || (k == "maxLength" && n > b) {
			fail("%s %v, length %v", k, b, n)
		}
	case "minimum", "maximum":
		n, ok := number(v)
		if !ok {
			return
		}
		if (k == "minimum" && n < b) || (k == "maximum" && n > b) {
			fail("%s %v, got %v", k, b, n)
		}
	}
}

func TestValidateSchema_Rejects(t *testing.T) {
	// The test validator must refuse what it is shown: a wrong type, a missing required member, an
	// extra member of a closed object, a oneOf with two matches, an unknown $def.
	schema := json.RawMessage(`{"$defs":{"s":{"type":"string","minLength":2}},"type":"object","additionalProperties":false,"required":["a"],"properties":{"a":{"$ref":"#/$defs/s"},"b":{"oneOf":[{"type":"integer"},{"type":"number"}]},"m":{"type":"object","additionalProperties":false,"patternProperties":{"^x":{"type":"boolean"}}}}}`)
	for _, bad := range []string{`{"a":1}`, `{}`, `{"a":"ok","z":1}`, `{"a":"ok","b":1}`, `{"a":"o"}`, `{"a":"ok","m":{"y":true}}`, `{"a":"ok","m":{"x":1}}`} {
		if errs := validateSchema(schema, json.RawMessage(bad)); len(errs) == 0 {
			t.Errorf("%s validated", bad)
		}
	}
	for _, good := range []string{`{"a":"ok"}`, `{"a":"ok","b":1.5,"m":{"x":true}}`} {
		if errs := validateSchema(schema, json.RawMessage(good)); len(errs) != 0 {
			t.Errorf("%s: %v", good, errs)
		}
	}
}

// The codec's x-go-* keywords and contentEncoding are annotations: they constrain nothing.
func TestValidateSchema_AnnotationsConstrainNothing(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","x-go-name":"T","x-go-import":"p","x-go-sumtype":"S","properties":{"b":{"type":"string","contentEncoding":"base64"}}}`)
	if errs := validateSchema(schema, json.RawMessage(`{"b":"not base64 at all!"}`)); len(errs) != 0 {
		t.Fatalf("annotations constrained: %v", errs)
	}
}

// pattern is an assertion (regexp), and a pattern the validator cannot compile fails loudly.
func TestValidateSchema_Pattern(t *testing.T) {
	schema := json.RawMessage(`{"type":"string","pattern":"^r[0-9]+$"}`)
	if errs := validateSchema(schema, json.RawMessage(`"r12"`)); len(errs) != 0 {
		t.Errorf("r12: %v", errs)
	}
	if errs := validateSchema(schema, json.RawMessage(`"x12"`)); len(errs) == 0 {
		t.Error("x12 validated against ^r[0-9]+$")
	}
	if errs := validateSchema(json.RawMessage(`{"pattern":"("}`), json.RawMessage(`"a"`)); len(errs) == 0 {
		t.Error("an uncompilable pattern validated")
	}
}

// A keyword the validator cannot judge inside a oneOf, anyOf or not branch is propagated as unsupported,
// never counted as a branch mismatch (which an anyOf with another matching branch would hide).
func TestValidateSchema_UnsupportedInBranchPropagates(t *testing.T) {
	for _, schema := range []string{
		`{"anyOf":[{"type":"string","bogusKeyword":1},{"type":"string"}]}`,
		`{"oneOf":[{"type":"integer"},{"type":"string","bogusKeyword":1}]}`,
		`{"not":{"type":"integer","bogusKeyword":1}}`,
	} {
		errs := validateSchema(json.RawMessage(schema), json.RawMessage(`"a"`))
		if !slices.ContainsFunc(errs, func(e string) bool { return strings.Contains(e, "unsupported keyword bogusKeyword") }) {
			t.Errorf("%s: errors %v do not name the unsupported keyword", schema, errs)
		}
	}
}

// TestBaseline_HaltFixturesLoad: the seven committed halt fixtures (RUN-039..044 and RUN-047, trimmed and
// stripped by cmd/testplan-baseline) decode under the strict codec and every contract's obligations derive.
func TestBaseline_HaltFixturesLoad(t *testing.T) {
	contracts := 0
	for _, n := range []string{"039", "040", "041", "042", "043", "044", "047"} {
		path := "testdata/halts/run" + n + ".json"
		p := loadProjectFile(t, path)
		// RUN-042 and RUN-043 halted before any service contract was committed: they must still decode.
		contracts += len(p.ServiceContracts)
		for _, key := range sortedKeys(p.ServiceContracts) {
			if _, err := Obligations(p, key); err != nil {
				t.Errorf("%s: Obligations(%s): %v", path, key, err)
			}
		}
	}
	if contracts == 0 {
		t.Error("no halt fixture carries a service contract")
	}
}

// TestWitness_ProbeFallbackNoStricterThanDiscE: the witness's probe is the one whose outcomes conflict on
// the most variant pairs, preferring one that conflicts on (0, 1), never simply the first listed. DISC-E
// admits a pair on a probe that conflicts for that pair alone, so when no probe conflicts on every pair
// (a 3-way decision over a boolean probe: (0,1) and (1,2) conflict, (0,2) does not), the fallback must
// still pick the probe that separates what it can; the first listed may separate nothing.
func TestWitness_ProbeFallbackNoStricterThanDiscE(t *testing.T) {
	for name, c := range map[string]struct {
		scores []probeScore
		want   int
	}{
		"one conflicts on every pair":             {[]probeScore{{0, false}, {2, true}, {3, true}}, 2},
		"none on every pair: the most pairs wins": {[]probeScore{{0, false}, {1, false}, {2, true}}, 2},
		"a tie prefers (0, 1)":                    {[]probeScore{{0, false}, {1, false}, {1, true}}, 2},
		"the first listed separates nothing":      {[]probeScore{{0, false}, {1, false}}, 1},
		"a full tie keeps the first":              {[]probeScore{{1, true}, {1, true}}, 0},
	} {
		if got := bestProbe(c.scores); got != c.want {
			t.Errorf("%s: bestProbe = %d, want %d", name, got, c.want)
		}
	}
}

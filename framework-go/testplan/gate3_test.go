package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// gate3Rounds is the most rounds of remedy application a design may need to reach its fixpoint.
const gate3Rounds = 5

// gate3Subjects is every fixture and kit (witnessFixtures) plus the halt fixtures (testdata/halts), by
// name: the designs gate 3 replays when their Unsatisfiable is non-empty.
func gate3Subjects(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := witnessFixtures(t)
	halts, err := filepath.Glob(filepath.Join("testdata", "halts", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range halts {
		out["halts/"+filepath.Base(h)] = loadHalt(t, filepath.Base(h))
	}
	maps.Copy(out, gate3Corners(t))
	return out
}

// gate3Corners is the design defects the Unsatisfiable tests build from the kits, one per remedy no
// committed fixture offers first, by "<kit>~<defect>".
func gate3Corners(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := map[string]methodcheck.Project{}
	// PRE-E/cycle (AddMintOp): TagId's only mint options are cyclic (TestUnsatisfiable_PreE_Cycle).
	p := loadKit(t, "mint_cycle.json")
	editOps(p, "tagManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops = slices.DeleteFunc(ops, func(o methodcheck.ContractOperation) bool { return o.Name == "CopyTag" })
		return append(ops, methodcheck.ContractOperation{Name: "ListTags", Result: json.RawMessage(`{"type":"object","properties":{"total":{"type":"integer"}}}`), Error: true, ReadOnly: true})
	})
	out["mint_cycle.json~cycle"] = p
	// RUNAS-E (LinkActor): an actor's act that links no actor (TestUnsatisfiable_RunAsE_EmptyActor).
	out["ra_empty_list.json~no-actor"] = loadKitEdited(t, "ra_empty_list.json",
		`{"id": "a", "kind": "action", "label": "Add a todo", "roleName": "List owner", "linkedActorId": "owner"}`,
		`{"id": "a", "kind": "action", "label": "Add a todo", "roleName": "List owner", "linkedActorId": null}`,
		`{"from": "owner", "to": "list-manager", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`,
		`{"from": "someone", "to": "list-manager", "mode": "sync", "label": "AddTodo(title)", "alt": ""}`)
	// DISC-E/prose-label (Relabel into a contracted callee): TestUnsatisfiable_ProseLabel.
	out["ra_empty_list.json~prose"] = loadKitEdited(t, "ra_empty_list.json", `"label": "RecallList()"`, `"label": "reads the list back"`)
	// DISC-E/unresolved-op (Relabel): the drawn ShowList names no declared op (TestUnsatisfiable_UnresolvedStep).
	p = loadKit(t, "ra_empty_list.json")
	editOps(p, "listManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		for i := range ops {
			if ops[i].Name == "ShowList" {
				ops[i].Name = "ShowAll"
			}
		}
		return ops
	})
	out["ra_empty_list.json~unresolved"] = p
	// OBS-E/no-reader (MarkReadOnly): a Manager op its drawn chain reads, declared a write.
	p = loadKit(t, "ra_empty_list.json")
	editOps(p, "listManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		for i := range ops {
			if ops[i].Name == "ShowList" {
				ops[i].ReadOnly = false
			}
		}
		return ops
	})
	out["ra_empty_list.json~read-as-write"] = p
	// VALUE/admits-none (WidenParam, then WidenResult): TestUnsatisfiable_ValueSplit.
	p = loadKit(t, "engine_zero_refusal.json")
	editOps(p, "policyEngine", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		ops[0].Params = []methodcheck.ContractParam{{Name: "resource", Schema: json.RawMessage(`{"type":["null"],"enum":[1,2]}`)}}
		ops[0].Result = json.RawMessage(`{"type":"object","properties":{"permitted":{"type":"boolean"},"k":{"enum":[0,1],"type":["null"]}}}`)
		return ops
	})
	out["engine_zero_refusal.json~dead-schema"] = p
	// OBS-E/reply-unstated (WidenResult): TestUnsatisfiable_ObsE_ReplyWithoutResult.
	p = loadKit(t, "browser_surface.json")
	setOp(p, "webApi", "CreateRequest", ``, false)
	out["browser_surface.json~reply-without-result"] = p
	// OBS-E/no-ui-entry (AddEntryRoute): TestUnsatisfiable_UIDesignScope.
	p = loadKit(t, "browser_surface.json")
	p.PhaseArtifacts.UIDesign = nil
	out["browser_surface.json~no-ui-design"] = p
	// PRE-E/no-writer at architecture, one merged finding with a DrawWriter per Into
	// (TestUnsatisfiable_ArchitectureNoWriter): the first clears its own cause, the other remains.
	p = loadKit(t, "reads_without_writer.json")
	p.ServiceContracts = nil
	out["reads_without_writer.json~architecture"] = p
	return out
}

// designFindings is Unsatisfiable of p under every scope: the architecture, then every contract's record
// and its UI-design record, in key order. A finding two scopes both raise (RUNAS-E) is one.
func designFindings(p methodcheck.Project) []Finding {
	fs := Unsatisfiable(p, ArchitectureScope{})
	for _, k := range sortedKeys(p.ServiceContracts) {
		fs = append(fs, Unsatisfiable(p, ContractScope{Contract: k})...)
		fs = append(fs, Unsatisfiable(p, UIDesignScope{Surface: k})...)
	}
	return mergeFindings(fs)
}

// findingKey is a finding's identity across rounds: its family, code and locus.
type findingKey struct {
	fam  Family
	code string
	at   Locus
}

func keyOf(f Finding) findingKey { return findingKey{f.Family, f.Code, f.At()} }

// stillOffers: fs still has f's finding, and it still offers remedy r (a merged finding whose other cause
// remains no longer offers the remedy that cleared its own cause).
func stillOffers(fs []Finding, f Finding, r Remedy) bool {
	return slices.ContainsFunc(fs, func(g Finding) bool {
		return keyOf(g) == keyOf(f) && slices.ContainsFunc(g.Remedies(), func(x Remedy) bool { return reflect.DeepEqual(x, r) })
	})
}

// applyFirstRemedies applies, for each finding of the round in order, the first remedy of that finding as
// the design now has it: the findings are re-run after each remedy, and a finding an earlier remedy of the
// round already cleared is skipped, so the design gains no change it does not need.
func applyFirstRemedies(p methodcheck.Project, fs []Finding) (methodcheck.Project, error) {
	for i, f := range fs {
		now := fs
		if i > 0 {
			now = designFindings(p)
		}
		j := slices.IndexFunc(now, func(g Finding) bool { return keyOf(g) == keyOf(f) })
		if j < 0 {
			continue
		}
		r := now[j].Remedies()[0]
		next, err := ApplyRemedy(p, f.At(), r)
		if err != nil {
			return p, fmt.Errorf("%s %s at %+v: remedy %T%+v: %w", f.Family, f.Code, f.At(), r, r, err)
		}
		p = next
	}
	return p, nil
}

// fixpoint applies the first remedy of every finding, round by round, until no finding is left or
// gate3Rounds rounds have run; it returns the design and the findings left, logging each round's.
func fixpoint(t *testing.T, p methodcheck.Project) (methodcheck.Project, []Finding, error) {
	t.Helper()
	for round := range gate3Rounds {
		fs := designFindings(p)
		if len(fs) == 0 {
			return p, nil, nil
		}
		t.Logf("round %d: %s", round+1, renderFindings(fs))
		next, err := applyFirstRemedies(p, fs)
		if err != nil {
			return p, fs, err
		}
		p = next
	}
	return p, designFindings(p), nil
}

// assertWitnessed: the design has reached a fixpoint with no finding under any scope, and every contract
// has a witness as gate 1 checks it (checkWitness: it fills every hole of the form and nothing else, and
// validates against FormSchema), a sub-test per contract.
func assertWitnessed(t *testing.T, p methodcheck.Project) {
	t.Helper()
	q, left, err := fixpoint(t, p)
	if err != nil {
		t.Fatalf("a remedy cannot be applied: %v", err)
	}
	if len(left) > 0 {
		t.Fatalf("no fixpoint within %d rounds: %s", gate3Rounds, renderFindings(left))
	}
	for _, k := range sortedKeys(q.ServiceContracts) {
		t.Run("witness/"+k, func(t *testing.T) { checkWitness(t, q, k) })
	}
}

// designVariant names a design remedy's change variant ("testplan.AddReadOp"); "" for a plan or platform
// remedy.
func designVariant(r Remedy) string {
	switch r := r.(type) {
	case AmendContract:
		return fmt.Sprintf("%T", r.Change)
	case AmendView:
		return fmt.Sprintf("%T", r.Change)
	case AmendUseCase:
		return fmt.Sprintf("%T", r.Change)
	case FillHole, PickOption, PlatformGap:
	}
	return ""
}

// designVariants is every ContractChange, ViewChange and UseCaseChange variant.
var designVariants = []any{
	AddReadOp{}, MarkNonBlocking{}, AddMintOp{}, AddWriterOp{}, WidenResult{}, WidenParam{}, AddEntryRoute{}, MarkReadOnly{},
	DrawRead{}, Relabel{}, DrawWriter{},
	LinkActor{},
}

// neverFirst is the variants no finding can offer first, by construction: OBS-E no-reader always offers
// AddReadOp (or MarkReadOnly) before the MarkNonBlocking per blocking read of the surface. Gate 3 covers it
// as an alternative (assertAlternativesWitnessed).
var neverFirst = []string{fmt.Sprintf("%T", MarkNonBlocking{})}

func variantNames(vs []any) []string {
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		out = append(out, fmt.Sprintf("%T", v))
	}
	return slices.Sorted(slices.Values(out))
}

// assertAlternativesWitnessed: each later remedy of f, applied in place of the first, clears f on its own
// and leads to a witness (the rest by first remedies), a sub-test per alternative.
func assertAlternativesWitnessed(t *testing.T, p methodcheck.Project, f Finding) {
	t.Helper()
	for i, alt := range f.Remedies()[1:] {
		t.Run(fmt.Sprintf("alt%d/%s", i+1, designVariant(alt)), func(t *testing.T) {
			q, err := ApplyRemedy(p, f.At(), alt)
			if err != nil {
				t.Fatalf("ApplyRemedy(%T%+v): %v", alt, alt, err)
			}
			// It must clear f on its own: the fixpoint's first remedies would rescue an alternative that
			// does nothing.
			if stillOffers(designFindings(q), f, alt) {
				t.Fatalf("the alternative %T%+v does not clear %s", alt, alt, renderFindings([]Finding{f}))
			}
			assertWitnessed(t, q)
		})
	}
}

// assertFirstRemedyClears: f's first remedy, applied alone, clears f. When it does not, say whether a
// later alternative would (the remedy order is wrong) or none does (the remedy is wrong).
func assertFirstRemedyClears(t *testing.T, p methodcheck.Project, f Finding) methodcheck.Project {
	t.Helper()
	rs := f.Remedies()
	q, err := ApplyRemedy(p, f.At(), rs[0])
	if err != nil {
		t.Fatalf("ApplyRemedy(%T%+v): %v", rs[0], rs[0], err)
	}
	if !stillOffers(designFindings(q), f, rs[0]) {
		return q
	}
	for i, alt := range rs[1:] {
		if r, err := ApplyRemedy(p, f.At(), alt); err == nil && !stillOffers(designFindings(r), f, alt) {
			t.Errorf("the first remedy %T%+v does not clear the finding, and alternative %d %T%+v does: the remedy order is wrong", rs[0], rs[0], i+1, alt, alt)
			return q
		}
	}
	t.Errorf("no remedy of %s clears it: the remedy is wrong", renderFindings([]Finding{f}))
	return q
}

// TestGate3_DesignRemedyYieldsWitness is SPEC §12 gate 3 (design-gate soundness): for every fixture and kit
// whose Unsatisfiable is non-empty under some scope, applying the first remedy of every finding to the
// design, round by round, reaches a fixpoint within gate3Rounds with no finding, and Witness then succeeds
// for every contract. A sub-test per (fixture, finding) applies that finding's remedy first and asserts it
// clears the finding, then runs the same fixpoint; and one per later alternative, which must lead to a
// witness too. Across all subjects the first remedies cover every design variant but neverFirst, and the
// remedies applied (first or alternative) cover every one.
func TestGate3_DesignRemedyYieldsWitness(t *testing.T) {
	subjects := 0
	first, applied := map[string]bool{}, map[string]bool{}
	for name, p := range gate3Subjects(t) {
		fs := designFindings(p)
		if len(fs) == 0 {
			continue
		}
		subjects++
		t.Run(name+"/all", func(t *testing.T) { assertWitnessed(t, p) })
		for _, f := range fs {
			first[designVariant(f.Remedies()[0])] = true
			for _, r := range f.Remedies() {
				applied[designVariant(r)] = true
			}
			t.Run(fmt.Sprintf("%s/%s@%+v", name, f.Code, f.At()), func(t *testing.T) {
				assertWitnessed(t, assertFirstRemedyClears(t, p, f))
				assertAlternativesWitnessed(t, p, f)
			})
		}
	}
	// bus_longpoll_declared, cross_manager_precondition, drawn_peer_read, mint_cycle, reads_without_writer
	// and halts/run044 have findings at a23751fc, and so does every corner (gate3Corners).
	if subjects < 6+len(gate3Corners(t)) {
		t.Fatalf("only %d designs with a finding: vacuous", subjects)
	}
	all := variantNames(designVariants)
	wantFirst := slices.DeleteFunc(slices.Clone(all), func(v string) bool { return slices.Contains(neverFirst, v) })
	if got := slices.Sorted(maps.Keys(first)); !slices.Equal(got, wantFirst) {
		t.Errorf("first-remedy variants = %v, want %v", got, wantFirst)
	}
	if got := slices.Sorted(maps.Keys(applied)); !slices.Equal(got, all) {
		t.Errorf("applied variants = %v, want %v", got, all)
	}
}

// TestGate3_RelabelRanksTheDeclaredOp: a relabel's first remedy names the declared op the label meant. The
// drawn ShowList, its op renamed ShowAll, matches by leading word; the prose "reads the list back" into the
// ResourceAccess is classified a read, so a declared read (RecallList) ranks before any write.
func TestGate3_RelabelRanksTheDeclaredOp(t *testing.T) {
	corners := gate3Corners(t)
	firstRelabel := func(t *testing.T, name string) Relabel {
		t.Helper()
		for _, f := range designFindings(corners[name]) {
			if av, ok := f.Remedies()[0].(AmendView); ok {
				if rl, ok := av.Change.(Relabel); ok {
					return rl
				}
			}
		}
		t.Fatalf("%s offers no Relabel", name)
		return Relabel{}
	}
	if got := firstRelabel(t, "ra_empty_list.json~unresolved"); got.Op != "ShowAll" {
		t.Errorf("~unresolved relabels to %s, want ShowAll", got.Op)
	}
	if got := firstRelabel(t, "ra_empty_list.json~prose"); got.Op != "RecallList" {
		t.Errorf("~prose relabels to %s, want the read RecallList", got.Op)
	}
}

// TestApplyRemedy_DoesNotMutateInput: ApplyRemedy returns a new design and leaves its input as decoded,
// for every remedy (not only the first) of every finding of every subject.
func TestApplyRemedy_DoesNotMutateInput(t *testing.T) {
	applied := 0
	pristines := gate3Subjects(t)
	for name, p := range gate3Subjects(t) {
		pristine := pristines[name]
		for _, f := range designFindings(p) {
			for _, r := range f.Remedies() {
				q, err := ApplyRemedy(p, f.At(), r)
				if err != nil {
					t.Errorf("%s: ApplyRemedy(%T%+v): %v", name, r, r, err)
					continue
				}
				applied++
				if !reflect.DeepEqual(p, pristine) {
					t.Fatalf("%s: ApplyRemedy(%T%+v) mutated its input", name, r, r)
				}
				if reflect.DeepEqual(q, p) {
					t.Errorf("%s: ApplyRemedy(%T%+v) changed nothing", name, r, r)
				}
			}
		}
	}
	if applied == 0 {
		t.Fatal("no remedy applied: vacuous")
	}
}

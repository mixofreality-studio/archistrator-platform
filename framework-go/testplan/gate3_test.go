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

// applyFirstRemedies applies the first remedy of every finding, each distinct remedy once, in order.
func applyFirstRemedies(p methodcheck.Project, fs []Finding) (methodcheck.Project, error) {
	var applied []Remedy
	for _, f := range fs {
		r := f.Remedies()[0]
		if slices.ContainsFunc(applied, func(x Remedy) bool { return reflect.DeepEqual(x, r) }) {
			continue
		}
		applied = append(applied, r)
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

// assertWitnessed: the design has reached a fixpoint with no finding under any scope, and Witness succeeds
// for every contract.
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
		if _, err := Witness(q, k); err != nil {
			t.Errorf("Witness(%s) after the remedies: %v", k, err)
		}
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
// clears the finding, then runs the same fixpoint.
func TestGate3_DesignRemedyYieldsWitness(t *testing.T) {
	subjects := 0
	for name, p := range gate3Subjects(t) {
		fs := designFindings(p)
		if len(fs) == 0 {
			continue
		}
		subjects++
		t.Run(name+"/all", func(t *testing.T) { assertWitnessed(t, p) })
		for _, f := range fs {
			t.Run(fmt.Sprintf("%s/%s@%+v", name, f.Code, f.At()), func(t *testing.T) {
				assertWitnessed(t, assertFirstRemedyClears(t, p, f))
			})
		}
	}
	// bus_longpoll_declared, cross_manager_precondition, drawn_peer_read, mint_cycle, reads_without_writer
	// and halts/run044 have findings at a23751fc, and so does every corner (gate3Corners).
	if subjects < 6+len(gate3Corners(t)) {
		t.Fatalf("only %d designs with a finding: vacuous", subjects)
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

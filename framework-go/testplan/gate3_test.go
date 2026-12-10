package testplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// gate3Rounds is the most rounds of remedy application a design may need to reach its fixpoint.
const gate3Rounds = 5

// gate3Subjects is every fixture and kit (witnessFixtures) plus the halt fixtures (testdata/halts) and the
// recorded run fixtures (testdata/recorded: APP's fresh-systems corpus, trimmed to the slots the gates
// read, each with the contracts its tests record onto it merged in), by name: the designs gate 3 replays
// when their Unsatisfiable is non-empty.
func gate3Subjects(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := witnessFixtures(t)
	for _, dir := range []string{"halts", "recorded"} {
		files, err := filepath.Glob(filepath.Join("testdata", dir, "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			out[dir+"/"+filepath.Base(f)] = loadKit(t, filepath.Join(dir, filepath.Base(f)))
		}
	}
	maps.Copy(out, gate3Corners(t))
	return out
}

// recordedSubjects is the recorded run fixtures gate 3 must replay (testdata/recorded): each has a
// finding whose remedy once cleared its own ∃ finding by raising another Error (an AddReadOp no view
// calls: CONTRACT-OP-REACHED) or never cleared it (a DrawRead into a Manager whose drawn chain made the
// read a write).
var recordedSubjects = []string{"recorded/run008.json", "recorded/run010.json", "recorded/run011.json", "recorded/run013.json", "recorded/run016.json"}

// WholeDocumentGate is the whole-document gate (validate.Run with every surface supported) over a design:
// its methodcheck findings and its testplan findings. validate imports testplan, so an internal test
// cannot import it: the external test package sets it (gate3_validate_test.go), and gate 3 fails when it
// is unset.
var WholeDocumentGate func(methodcheck.Project) ([]methodcheck.Finding, []Finding, error)

// gateErrors is the Error findings of the whole-document gate over p, by key: a methodcheck finding by
// rule, section and message; a testplan finding by its identity across rounds (keyOf: family, code and
// locus), so a merged finding whose other cause remains, its message now naming that cause alone, is the
// same finding.
func gateErrors(t *testing.T, p methodcheck.Project) map[string]string {
	t.Helper()
	id := designIdentity{reflect.ValueOf(p.Slots).Pointer(), reflect.ValueOf(p.ServiceContracts).Pointer(), reflect.ValueOf(p.PhaseArtifacts).Pointer()}
	gateErrorsMu.Lock()
	cached, ok := gateErrorsMemo[id]
	gateErrorsMu.Unlock()
	if ok {
		return cached.errors
	}
	out := judgeWholeDocument(t, p)
	gateErrorsMu.Lock()
	gateErrorsMemo[id] = judged{design: p, errors: out}
	gateErrorsMu.Unlock()
	return out
}

// designIdentity identifies a design gate 3 judges by the maps it is made of: ApplyRemedy never mutates
// a design and copies every map it changes, so two designs with the same maps are the same design. The
// memo keeps each judged design, so no map's address is reused while its entry stands.
type designIdentity struct{ slots, contracts, artifacts uintptr }

type judged struct {
	design methodcheck.Project
	errors map[string]string
}

var (
	gateErrorsMu   sync.Mutex
	gateErrorsMemo = map[designIdentity]judged{}
)

// judgeWholeDocument is gateErrors without the memo.
func judgeWholeDocument(t *testing.T, p methodcheck.Project) map[string]string {
	t.Helper()
	if WholeDocumentGate == nil {
		t.Fatal("WholeDocumentGate is unset: gate 3 cannot judge the whole document")
	}
	method, plan, err := WholeDocumentGate(p)
	if err != nil {
		t.Fatalf("the whole-document gate: %v", err)
	}
	out := map[string]string{}
	for _, f := range method {
		if f.Severity != methodcheck.SeverityError {
			continue
		}
		section := ""
		if f.Location != nil {
			section = f.Location.Section
		}
		k := fmt.Sprintf("[%s] (%s) %s", f.RuleID, section, f.Message)
		out[k] = k
	}
	for _, f := range plan {
		if f.ToMethodcheck().Severity == methodcheck.SeverityError {
			k := fmt.Sprintf("[%s] %s at %T%+v", f.Family, f.Code, f.At(), f.At())
			out[k] = k + ": " + f.Message()
		}
	}
	maps.Copy(out, derivedMirrorErrors(t, p))
	return out
}

// assertNoNewErrors: the whole-document gate raises no Error over q (p with what changed applied) that
// it did not raise over p, of any family: a remedy that clears its own finding by breaking another rule
// trades one Error for another.
func assertNoNewErrors(t *testing.T, p, q methodcheck.Project, what string) {
	t.Helper()
	before := gateErrors(t, p)
	var added []string
	for k, shown := range gateErrors(t, q) {
		if _, ok := before[k]; !ok {
			added = append(added, shown)
		}
	}
	if len(added) > 0 {
		slices.Sort(added)
		t.Errorf("%s raises Errors the design did not raise before:\n  %s", what, strings.Join(added, "\n  "))
	}
}

// The actorless-act variants of browser_surface's act a (runAsKit).
const (
	runAsStray        = "no-actor"      // unlinked, its acts drawn from "someone", a caller nobody is
	runAsClientRooted = "client-rooted" // unlinked, its acts not drawn: its chains open at the Clients' calls
	runAsNoLane       = "no-lane"       // as runAsStray, in a lane that names no actor of the use case
	runAsAcceptEvent  = "accept-event"  // an acceptEvent in lane "Partner", drawn from "partner" into both Clients
	runAsWebhook      = "webhook"       // as runAsAcceptEvent, drawn into the machine Client web-api only
	runAsTimer        = "time-event"    // a timeEvent, drawn from "clock": a chain no actor opens
)

// runAsVariant is how runAsKit makes act a actorless: its kind and lane (when changed), what its actor
// calls are drawn from ("" drops them), and which Client's chain at a it drops (with the actor's call).
var runAsVariant = map[string]struct{ kind, lane, from, dropClient string }{
	runAsStray:        {from: "someone"},
	runAsClientRooted: {},
	runAsNoLane:       {lane: "Front desk", from: "someone"},
	runAsAcceptEvent:  {kind: "acceptEvent", lane: "Partner", from: "partner"},
	runAsWebhook:      {kind: "acceptEvent", lane: "Partner", from: "partner", dropClient: "web-app"},
	runAsTimer:        {kind: "timeEvent", lane: "Clock", from: "clock"},
}

// runAsKit is browser_surface with act a of use case request made actorless as variant says.
func runAsKit(t *testing.T, variant string) methodcheck.Project {
	t.Helper()
	v, ok := runAsVariant[variant]
	if !ok {
		t.Fatalf("no runAs variant %q", variant)
	}
	return loadKitJSON(t, "browser_surface.json", func(doc map[string]any) {
		for _, d := range objects(doc["slots"].(map[string]any)["4"].(map[string]any)["model"].(map[string]any)["decisions"]) {
			if d["useCase"].(map[string]any)["id"] != "request" {
				continue
			}
			for _, n := range objects(d["useCase"].(map[string]any)["activity"].(map[string]any)["nodes"]) {
				if n["id"] != "a" {
					continue
				}
				n["linkedActorId"] = nil
				if v.lane != "" {
					n["roleName"] = v.lane
				}
				if v.kind != "" {
					n["kind"] = v.kind
				}
			}
		}
		for _, st := range nodeSteps(systemOf(doc), "request", "a") {
			var kept []any
			for _, c := range objects(st["calls"]) {
				if v.dropClient != "" && (c["to"] == v.dropClient || c["from"] == v.dropClient) {
					continue
				}
				if c["from"] == "user" {
					if v.from == "" {
						continue
					}
					c["from"] = v.from
				}
				kept = append(kept, c)
			}
			st["calls"] = kept
		}
	})
}

// gate3Corners is the design defects the Unsatisfiable tests build from the kits, one per remedy no
// committed fixture offers first, and the agent corner whose fixpoint gate 2's RUNAS–RUNAS-E row replays
// (agentNoActorKit), by "<kit>~<defect>".
func gate3Corners(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := map[string]methodcheck.Project{}
	// PRE-E/cycle (AddMintOp): TagId's only mint options are cyclic (TestUnsatisfiable_PreE_Cycle).
	p := dropOp(t, loadKit(t, "mint_cycle.json"), "tagManager", "CopyTag")
	editOps(p, "tagManager", func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
		return append(ops, methodcheck.ContractOperation{Name: "ListTags", Result: json.RawMessage(`{"type":"object","properties":{"total":{"type":"integer"}}}`), Error: true, ReadOnly: true})
	})
	out["mint_cycle.json~cycle"] = p
	// RUNAS-E (LinkActor, DrawActorAct, DeclareActor): actorless acts on a kit whose actor enters through
	// Clients and is told an outcome, so drawing the actor back raises none of the rules an actor's act owes
	// (SCN-ACTOR-PATH-CLIENT, UC-PATH-OUTCOME). TestUnsatisfiable_RunAsE_* judge the same designs. The timer
	// variant is no corner: a chain no actor opens is RUNAS-E/platform, which no design remedy cures.
	for _, v := range []string{runAsStray, runAsClientRooted, runAsNoLane, runAsAcceptEvent, runAsWebhook} {
		out["browser_surface.json~"+v] = runAsKit(t, v)
	}
	// DISC-E/prose-label (Relabel into a contracted callee): TestUnsatisfiable_ProseLabel.
	out["ra_empty_list.json~prose"] = loadKitEdited(t, "ra_empty_list.json", `"label": "RecallList()"`, `"label": "reads the list back"`)
	// DISC-E/unresolved-op (Relabel): the drawn ShowList names no declared op (TestUnsatisfiable_UnresolvedStep).
	// The Manager's op is renamed ShowAll, and with it what the app re-derives: list-api's mirror
	// (ListShowAll) and the owner's request naming it, so only the Manager's own drawn call is unresolved.
	p = loadKitEdited(t, "ra_empty_list.json", `{"from": "owner", "to": "list-api", "mode": "sync", "label": "ShowList()", "alt": ""}`,
		`{"from": "owner", "to": "list-api", "mode": "sync", "label": "ShowAll()", "alt": ""}`)
	for key, rename := range map[string][2]string{"listManager": {"ShowList", "ShowAll"}, "listApi": {"ListShowList", "ListShowAll"}} {
		editOps(p, key, func(ops []methodcheck.ContractOperation) []methodcheck.ContractOperation {
			for i := range ops {
				if ops[i].Name == rename[0] {
					ops[i].Name = rename[1]
				}
			}
			return ops
		})
	}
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
	setOp(p, "webApi", "RequestCreateRequest", ``, false)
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
	out["failnext_branch.json~"+machineReadLater] = machineReadKit(t)
	out["agent_actor.json~"+runAsStray] = agentNoActorKit(t)
	return out
}

// agentNoActorKit is agent_actor with the agent's act of assign-task actorless (unlinked, in a lane naming
// no actor, its call drawn from "someone"): RUNAS-E, whose remedy links the agent back. Its fixpoint has an
// agent actor, whose delegator gate 2's remove-principal strips (RUNAS/delegation), so the RUNAS–RUNAS-E
// interaction row tests its pair: no other corner with RUNAS-E has an agent.
//
// The kit's actors call TeamManager directly, which CC-ACTOR-EDGE refuses (an actor enters only through a
// Client). The act made actorless therefore enters through a REST Client, team-api, fronting AssignTask, so
// the remedies that draw the agent back draw a legal actor→Client edge and trade no finding for an Error.
func agentNoActorKit(t *testing.T) methodcheck.Project {
	t.Helper()
	p := loadKitJSON(t, "agent_actor.json", func(doc map[string]any) {
		sys := systemOf(doc)
		sys["components"] = append(sys["components"].([]any), map[string]any{
			"id": "team-api", "name": "TeamApi", "kind": "client", "layer": "client", "encapsulates": "team rest",
			"atomicBusinessVerbs": []any{}, "surface": "rest",
		})
		sys["relationships"] = append(sys["relationships"].([]any), map[string]any{"from": "team-api", "to": "team-manager", "mode": "sync", "label": "assigns"})
		for _, st := range nodeSteps(sys, "assign-task", "a") {
			calls := st["calls"].([]any)
			st["calls"] = append([]any{map[string]any{"from": "someone", "to": "team-api", "mode": "sync", "label": "AssignTask(title)", "alt": ""}}, calls...)
		}
		contracts := doc["serviceContracts"].(map[string]any)
		contracts["teamApi"] = map[string]any{
			"component": "teamApi", "layer": "Client", "$defs": map[string]any{},
			"interface": map[string]any{"name": "TeamApi", "layer": "Client", "operations": []any{
				map[string]any{"name": "AssignTask", "params": []any{map[string]any{"name": "title", "schema": map[string]any{"type": "string"}}}, "result": map[string]any{"type": "object"}, "error": true, "readOnly": false, "blocking": false},
			}},
		}
		for _, d := range objects(doc["slots"].(map[string]any)["4"].(map[string]any)["model"].(map[string]any)["decisions"]) {
			uc := d["useCase"].(map[string]any)
			if uc["id"] != "assign-task" {
				continue
			}
			act := uc["activity"].(map[string]any)
			for _, n := range objects(act["nodes"]) {
				if n["id"] == "a" {
					n["linkedActorId"], n["roleName"] = nil, "Front desk"
				}
			}
			act["nodes"] = append(act["nodes"].([]any),
				map[string]any{"id": "told", "kind": "sendSignal", "label": "Assignment proposed", "roleName": "Team assistant", "linkedActorId": "team-agent"},
				map[string]any{"id": "noted", "kind": "sendSignal", "label": "Assignment noted", "roleName": "Team lead", "linkedActorId": "lead"})
			for _, e := range objects(act["edges"]) {
				if e["from"] == "a" && e["to"] == "b" {
					e["to"] = "told"
				}
			}
			act["edges"] = append(act["edges"].([]any),
				map[string]any{"from": "told", "to": "noted", "kind": "controlFlow", "guard": ""},
				map[string]any{"from": "noted", "to": "b", "kind": "controlFlow", "guard": ""})
		}
		for _, st := range nodeSteps(systemOf(doc), "assign-task", "a") {
			for _, c := range objects(st["calls"]) {
				if c["from"] == "team-agent" {
					c["from"] = "team-api"
				}
			}
		}
	})
	if !slices.ContainsFunc(designFindings(p), func(f Finding) bool { return f.Family == RUNASE }) {
		t.Fatalf("agent_actor.json~%s raises no RUNAS-E: %s", runAsStray, renderFindings(designFindings(p)))
	}
	return p
}

// machineReadLater is the corner of a read a remedy draws into a Manager from a machine Client
// (derivedMirrorErrors): the owner's prose request into list-api at a resolves to what list-api calls in
// that step, and CreateList's chain ends in a later step (created), so the read drawn after it is asked
// for by nothing unless the remedy draws the request too (requested).
const machineReadLater = "machine-read-later"

// machineReadKit is failnext_branch with list-manager's reads removed (OBS-E/no-reader at CreateList,
// AddReadOp), the owner's request into list-api in prose, and CreateList's store (its call into list-access
// and that one's into the store) drawn in the step of node created. list-api's contract is the one the app
// derives (CLIENT-MACHINE-MIRROR): list-manager's ops as list-api exposes them, so a prose request into it
// resolves through what it calls.
func machineReadKit(t *testing.T) methodcheck.Project {
	t.Helper()
	p := loadKitJSON(t, "failnext_branch.json", func(doc map[string]any) {
		for _, v := range objects(systemOf(doc)["dynamicViews"]) {
			if v["useCaseId"] != "create-list" {
				continue
			}
			var store []any
			for _, st := range objects(v["steps"]) {
				var kept []any
				for _, c := range objects(st["calls"]) {
					switch {
					case c["from"] == "owner" && c["to"] == "list-api":
						c["label"] = "submits a new list"
					case c["to"] == "list-access" || c["from"] == "list-access":
						store = append(store, c)
						continue
					}
					kept = append(kept, c)
				}
				st["calls"] = kept
			}
			v["steps"] = append(v["steps"].([]any), map[string]any{"activityNodeId": "created", "calls": store})
		}
	})
	for _, read := range []string{"GetList", "WatchList"} {
		p = dropOp(t, p, "listManager", read)
	}
	return p
}

// TestGate3_MachineClientReadIsRequested: the read AddReadOp draws into list-manager from list-api, after
// CreateList's chain (in the step of created), comes with the owner's request into list-api naming it as
// list-api exposes it, so the derived machine-client contract's op is reached (derivedMirrorErrors).
func TestGate3_MachineClientReadIsRequested(t *testing.T) {
	p := machineReadKit(t)
	var add *Finding
	for _, f := range designFindings(p) {
		if f.Code == CodeObsNoReader && reflect.DeepEqual(f.At(), Locus(ContractLocus{Contract: "listManager", Op: "CreateList"})) {
			add = &f
		}
	}
	if add == nil {
		t.Fatalf("no OBS-E/no-reader at listManager.CreateList: %v", designFindings(p))
	}
	q, err := ApplyRemedy(p, add.At(), add.Remedies()[0])
	if err != nil {
		t.Fatal(err)
	}
	sys, _, err := q.System()
	if err != nil {
		t.Fatal(err)
	}
	var created []string
	for _, v := range sys.DynamicViews {
		for _, st := range v.Steps {
			if v.UseCaseID == "create-list" && st.ActivityNodeID == "created" {
				for _, c := range st.Calls {
					created = append(created, c.From+"→"+c.To+" "+c.Label)
				}
			}
		}
	}
	read := add.Remedies()[0].(AmendContract).Change.(AddReadOp)
	op := "Read" + exportName(read.Over)
	want := []string{"list-manager→list-access StoreList(title)", "list-access→list-store write the list row", "owner→list-api List" + op, "list-api→list-manager " + op}
	if !slices.Equal(created, want) {
		t.Errorf("step created draws %q, want %q", created, want)
	}
	if mirror := derivedMirrorErrors(t, q); len(mirror) > 0 {
		t.Errorf("the derived machine-client contract has unreached ops: %v", slices.Sorted(maps.Keys(mirror)))
	}
	assertNoNewErrors(t, p, q, "the read into list-manager")
}

// designFindings is Unsatisfiable of p under every scope: the architecture, then every contract's record
// and its UI-design record, in key order. A finding two scopes both raise (RUNAS-E) is one.
func designFindings(p methodcheck.Project) []Finding {
	a := NewAnalysis(p) // one derivation of the design for every scope
	fs := a.Unsatisfiable(ArchitectureScope{})
	for _, k := range sortedKeys(p.ServiceContracts) {
		fs = append(fs, a.Unsatisfiable(ContractScope{Contract: k})...)
		fs = append(fs, a.Unsatisfiable(UIDesignScope{Surface: k})...)
	}
	return Merge(fs)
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

// assertWitnessed: the design reaches a fixpoint with no finding under any scope, the whole-document gate
// raises no Error over it that it did not raise over p (assertNoNewErrors: no remedy on the way traded its
// finding for another Error), and every contract has a witness as gate 1 checks it (checkWitness: it
// fills every hole of the form and nothing else, and validates against FormSchema), a sub-test per
// contract.
func assertWitnessed(t *testing.T, p methodcheck.Project) {
	t.Helper()
	q, left, err := fixpoint(t, p)
	if err != nil {
		t.Fatalf("a remedy cannot be applied: %v", err)
	}
	if len(left) > 0 {
		t.Fatalf("no fixpoint within %d rounds: %s", gate3Rounds, renderFindings(left))
	}
	assertNoNewErrors(t, p, q, "the fixpoint")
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
	DrawRead{}, Relabel{}, DrawWriter{}, DrawActorAct{},
	LinkActor{}, DeclareActor{},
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
			assertNoNewErrors(t, p, q, fmt.Sprintf("the alternative %T%+v", alt, alt))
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
		assertNoNewErrors(t, p, q, fmt.Sprintf("the first remedy %T%+v", rs[0], rs[0]))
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
// witness too. The whole document judges every remedy: the first remedy, each alternative and each
// fixpoint raise no Error (validate.Run, every family, methodcheck included) the design did not raise
// before (assertNoNewErrors). Across all subjects the first remedies cover every design variant but
// neverFirst, and the remedies applied (first or alternative) cover every one.
func TestGate3_DesignRemedyYieldsWitness(t *testing.T) {
	subjects := 0
	first, applied := map[string]bool{}, map[string]bool{}
	all := gate3Subjects(t)
	for _, name := range recordedSubjects {
		if p, ok := all[name]; !ok || len(designFindings(p)) == 0 {
			t.Errorf("recorded subject %s is missing or has no finding: vacuous", name)
		}
	}
	var mu sync.Mutex
	t.Run("subjects", func(t *testing.T) { // returns once every parallel subject has
		for name, p := range all {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				fs := designFindings(p)
				if len(fs) == 0 {
					return
				}
				mu.Lock()
				subjects++
				for _, f := range fs {
					first[designVariant(f.Remedies()[0])] = true
					for _, r := range f.Remedies() {
						applied[designVariant(r)] = true
					}
				}
				mu.Unlock()
				t.Run("all", func(t *testing.T) {
					t.Parallel()
					assertWitnessed(t, p)
				})
				for _, f := range fs {
					t.Run(fmt.Sprintf("%s@%+v", f.Code, f.At()), func(t *testing.T) {
						t.Parallel() // ApplyRemedy never mutates p, so its findings replay independently
						assertWitnessed(t, assertFirstRemedyClears(t, p, f))
						assertAlternativesWitnessed(t, p, f)
					})
				}
			})
		}
	})
	// bus_longpoll_declared, cross_manager_precondition, drawn_peer_read, mint_cycle, reads_without_writer
	// and halts/run044 have findings at a23751fc, and so does every corner (gate3Corners).
	if subjects < 6+len(gate3Corners(t)) {
		t.Fatalf("only %d designs with a finding: vacuous", subjects)
	}
	variants := variantNames(designVariants)
	wantFirst := slices.DeleteFunc(slices.Clone(variants), func(v string) bool { return slices.Contains(neverFirst, v) })
	if got := slices.Sorted(maps.Keys(first)); !slices.Equal(got, wantFirst) {
		t.Errorf("first-remedy variants = %v, want %v", got, wantFirst)
	}
	if got := slices.Sorted(maps.Keys(applied)); !slices.Equal(got, variants) {
		t.Errorf("applied variants = %v, want %v", got, variants)
	}
}

// TestGate3_InteractionRowsUnderDesignRemedies replays the interaction rows of two design families
// (rulespec.go Interactions, Mutation MutationDesignRemedies) as gate 2 replays a plan row: for each row
// (A, B), every remedy of every finding of A or B, on every gate-3 subject, applied to the design on its
// own, leaves the design (designFindings, every scope) no finding of a family it did not have, and the
// row's partner above all; and the row is replayed: some subject has a finding of A or B.
func TestGate3_InteractionRowsUnderDesignRemedies(t *testing.T) {
	type replay struct {
		subject string
		f       Finding
		rem     Remedy
		raised  []Family
	}
	var (
		mu      sync.Mutex
		replays []replay
	)
	rowFamilies := map[Family]bool{}
	for _, row := range Interactions {
		if row.Mutation == MutationDesignRemedies {
			rowFamilies[row.A], rowFamilies[row.B] = true, true
		}
	}
	all := gate3Subjects(t)
	t.Run("subjects", func(t *testing.T) {
		for _, name := range sortedKeys(all) {
			p := all[name]
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				fs := designFindings(p)
				for _, f := range fs {
					if !rowFamilies[f.Family] {
						continue
					}
					for _, rem := range f.Remedies() {
						q, err := ApplyRemedy(p, f.At(), rem)
						if err != nil {
							t.Errorf("%s %s at %+v: ApplyRemedy(%T%+v): %v", f.Family, f.Code, f.At(), rem, rem, err)
							continue
						}
						raised := newFamilies(fs, designFindings(q))
						mu.Lock()
						replays = append(replays, replay{subject: name, f: f, rem: rem, raised: raised})
						mu.Unlock()
					}
				}
			})
		}
	})
	for _, row := range Interactions {
		if row.Mutation != MutationDesignRemedies {
			continue
		}
		replayed := 0
		for _, rp := range replays {
			if rp.f.Family != row.A && rp.f.Family != row.B {
				continue
			}
			replayed++
			if len(rp.raised) > 0 {
				t.Errorf("row %s–%s: on %s, a remedy of %s (%s at %+v: %s) raises %s", row.A, row.B, rp.subject, rp.f.Family, rp.f.Code, rp.f.At(), designVariant(rp.rem), joinFamilies(rp.raised))
			}
		}
		if replayed == 0 {
			t.Errorf("row %s–%s (%s) is not replayed: no gate-3 subject has a finding of either family", row.A, row.B, row.Mutation)
		}
		t.Logf("row %s–%s: %d remedies replayed", row.A, row.B, replayed)
	}
}

// TestGate3_RelabelRanksTheDeclaredOp: a relabel's first remedy names the declared op the label meant. The
// drawn ShowList, its op renamed ShowAll, matches by leading word; the prose "reads the list back" into the
// ResourceAccess is never read (gate 7), so the drawing ranks: its use case already draws RecordTodo into
// the ResourceAccess at another call, so RecallList, which it draws at none, ranks first.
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
		t.Errorf("~prose relabels to %s, want RecallList, the declared op its use case draws at no call (a prose label is never read)", got.Op)
	}
}

// TestRelabel_EveryRankBranch: one kit case per branch of relabelNames and rankOps the corners above do not
// reach, each judged by the finding's first Relabel and by whether its message says the op is a
// placeholder (a typed flag of the ranking, never a reading of the label).
//   - access match (rankOps tier 1): show-list's recall into todo-list-access relabelled FetchRows(),
//     which names no declared op and matches none by name; its drawn classification (a read, by its verb
//     and the ResourceAccess layer) ranks RecallList, the declared read, over RecordTodo, first by
//     declaration.
//   - wants[:1]: policy-engine's contract declares no op, so the name the label leads with is offered.
//   - the placeholder: the same contract, and a prose label no other call names an op beside: "Operation",
//     and the finding asks for the op this call invokes.
func TestRelabel_EveryRankBranch(t *testing.T) {
	noOps := func(p methodcheck.Project) methodcheck.Project {
		editOps(p, "policyEngine", func([]methodcheck.ContractOperation) []methodcheck.ContractOperation { return nil })
		return p
	}
	cases := []struct {
		name        string
		p           methodcheck.Project
		want        string
		placeholder bool
	}{
		{"access match", loadKitEdited(t, "ra_empty_list.json",
			`{"from": "list-manager", "to": "todo-list-access", "mode": "sync", "label": "RecallList()", "alt": ""},
              {"from": "todo-list-access", "to": "todo-store", "mode": "sync", "label": "read the todo rows", "alt": ""}`,
			`{"from": "list-manager", "to": "todo-list-access", "mode": "sync", "label": "FetchRows()", "alt": ""},
              {"from": "todo-list-access", "to": "todo-store", "mode": "sync", "label": "read the todo rows", "alt": ""}`), "RecallList", false},
		{"the name the label leads with", noOps(loadKit(t, "engine_zero_refusal.json")), "Evaluate", false},
		{"the placeholder", noOps(loadKitEdited(t, "engine_zero_refusal.json", `"label": "Evaluate(resource)"`, `"label": "evaluates the resource"`)), "Operation", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var f *Finding
			for _, g := range designFindings(c.p) {
				if av, ok := g.Remedies()[0].(AmendView); ok {
					if _, ok := av.Change.(Relabel); ok {
						f = &g
						break
					}
				}
			}
			if f == nil {
				t.Fatalf("no finding offers a Relabel: %s", renderFindings(designFindings(c.p)))
			}
			if got := f.Remedies()[0].(AmendView).Change.(Relabel); got.Op != c.want {
				t.Errorf("first Relabel = %s, want %s (%s)", got.Op, c.want, renderFindings([]Finding{*f}))
			}
			if got := strings.Contains(f.Message(), "name the op this call invokes"); got != c.placeholder {
				t.Errorf("message %q asks for the op = %v, want %v", f.Message(), got, c.placeholder)
			}
		})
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

// TestHalts_NoDesignCauseReachesStp replays the seven halted runs (testdata/halts, never edited): no design
// cause may reach the stp, and each halt closes for the reason SPEC §13's table gives.
//
// First the fixture: every contract it carries has a non-empty Unsatisfiable at ContractScope (the stp is
// never dispatched) or a Witness that succeeds. Most halt fixtures do not carry the halting contract (task
// 5.2 carry), so the architecture scope over the drawn ops is read too, and the log names which scope
// caught it. run039, run040, run041 and run047 carry contracts that witness; run044's design cause is
// architectural and is caught there; run042 and run043 halted before any contract was committed, so no
// scope of their fixtures can show the cause, and the test says so rather than pass them silently.
//
// Then the reason: each halt has one proof (haltProofs), required, which asserts SPEC §13's closing
// reason on the halt's shape. A halt with no proof fails.
func TestHalts_NoDesignCauseReachesStp(t *testing.T) {
	const (
		witnessed = "carried contracts witness"
		arch      = "architecture"
		unproven  = "no contract carried, architecture clean: the fixture cannot show its cause"
	)
	want := map[string]string{
		"run039": witnessed, "run040": witnessed, "run041": witnessed,
		"run042": unproven, "run043": unproven, "run044": arch, "run047": witnessed,
	}
	proofs := haltProofs()
	for _, n := range slices.Sorted(maps.Keys(want)) {
		t.Run(n, func(t *testing.T) {
			p := loadHalt(t, n+".json")
			a := NewAnalysis(p)
			caught := map[string]bool{}
			if fs := a.Unsatisfiable(ArchitectureScope{}); len(fs) > 0 {
				caught[arch] = true
				t.Logf("ArchitectureScope: %s", renderFindings(fs))
			}
			for _, k := range sortedKeys(p.ServiceContracts) {
				if fs := a.Unsatisfiable(ContractScope{Contract: k}); len(fs) > 0 {
					caught["contract:"+k] = true
					t.Logf("ContractScope %s: %s", k, renderFindings(fs))
					continue
				}
				if _, err := Witness(p, k); err != nil {
					t.Errorf("contract %s: no finding at ContractScope and Witness fails: %v", k, err)
					continue
				}
				caught[witnessed] = true
				t.Logf("contract %s: satisfiable, Witness succeeds", k)
			}
			got := unproven
			switch {
			case caught[arch]:
				got = arch
			case len(caught) > 0:
				got = witnessed
				for k := range caught {
					if k != witnessed {
						got = "contract finding"
					}
				}
			}
			t.Logf("%s: caught by %q", n, got)
			if got != want[n] {
				t.Errorf("%s: caught by %q, want %q", n, got, want[n])
			}
			proof, ok := proofs[n]
			if !ok {
				t.Fatalf("%s: no proof of SPEC §13's closing reason", n)
			}
			t.Logf("%s: closes because %s (proved on %s)", n, proof.reason, proof.on)
			proof.prove(t)
		})
	}
}

// haltProof is one halt's SPEC §13 closing reason: on names the shape it is proved on (the halt's kit,
// or the judged code), and prove asserts it there.
type haltProof struct {
	on, reason string
	prove      func(t *testing.T)
}

// haltProofs is the proof of each of the seven halts, each a helper its own family's test also runs.
func haltProofs() map[string]haltProof {
	runas := haltProof{
		on:     "the judged code (gate 4 source: testplan and testgen)",
		reason: "The entry-screen precondition and the principal-by-InputEv.Actor are one function shared by RUNAS and Lower",
		prove:  provePrincipalAndEntryShared,
	}
	return map[string]haltProof{
		"run039": {on: "engine_zero_refusal.json (zeroRefusalKit)", reason: "AuthorizeListAccess is Kill-ed by the permitted:true scenario. Separate is satisfied by true against false. No contrast is needed", prove: proveRun039Closes},
		"run040": runas,
		"run041": runas,
		"run042": {on: "first_stimulus_minted.json", reason: "Precondition on the minted id, with MintBySetup on the component's own create op. No seed exists to guess", prove: proveRun042Closes},
		"run043": {on: "ra_empty_list.json (emptyListKit)", reason: "The empty-list branch is legitimately zero; per-op Kill holds elsewhere. Arranging the read is legal", prove: proveRun043Closes},
		"run044": {on: "bus_longpoll_declared.json and the run044 fixture", reason: "No A1 attachment of Manager replies to Publish. ObserveEffect is discharged by the bus's non-blocking read; without it, OBS-E refuses the contract at design", prove: proveRun044Closes},
		"run047": {on: "the run047 fixture and ra_minted_scalar_id.json", reason: "RecordTodo mints its whole result (TodoId), so its step is expected as succeeds, never a literal id, and a later call refs the id. A minted id is never a literal (Check: VALUE/minted at an input or an expectation), so the witness states none; the step is killed by an effect probe, a differential, or one keyed by the id itself that states, at the member of the same identity, the fresh value the step wrote (k3′). A design with neither is DISC-E at design, and the witness states no minted id and no write-back at another member's place", prove: proveRun047Closes},
	}
}

// proveRun047Closes: RUN-047's stp halted because a step on RecordTodo, whose result is the bare TodoId it
// mints, could be expected only as returns (an id no design can know) or fails (a refusal on a success
// path), while Check and the witness admitted an invented id. On the halt fixture and the gate-1 kit built
// from its contract: the step's expect takes succeeds and names its minted result, the witness answers it
// with succeeds or fails and passes Check, RecordTodo is killed by its probe, and a literal id is
// VALUE/minted. On the kit with its reads keyed by the TodoId (the review's repro): the id input is a ref,
// k3′ kills through the own-result probe, and with no read that can carry what the step wrote the design
// is DISC-E at design.
func proveRun047Closes(t *testing.T) {
	t.Helper()
	TestMinted_WholeResultExpect(t)
	TestMinted_WitnessStatesNoMintedValue(t)
	TestMinted_SucceedsIsKilledByItsProbe(t)
	TestMinted_CheckRefusesALiteralId(t)
	TestMinted_IDInputIsARef(t)
	TestMinted_K3PrimeKillsThroughAnOwnResultProbe(t)
	TestMinted_NoHonestKillIsADesignFinding(t)
	TestK3Prime_TheWrittenValueAtItsOwnMember(t)
	TestK3Prime_OnlyFreshWrittenValues(t)
	TestMinted_NotFoundTakesALiteralID(t)
}

// proveRun042Closes: RUN-042's stp halted on an id its blind author had to seed. On first_stimulus_minted,
// listManager's first stimulus RenameList(listId) takes a ListId nothing earlier in the scenario mints: the
// obligation is a Precondition on that id, its one discharge is MintBySetup through listManager's own
// CreateList, every option of every precondition hole is such a mint (there is no seed to guess), no PRE-E
// is raised, and the witness fill that chooses the mint passes Check.
func proveRun042Closes(t *testing.T) {
	t.Helper()
	const key = "listManager"
	p := loadKit(t, "first_stimulus_minted.json")
	pre := Precondition{At: StepRef{Scenario: "rename-list-P1", Seq: 1}, Param: "listId", Def: "ListId"}
	if !slices.ContainsFunc(only[Precondition](obligationsOf(t, p, key)), func(o Precondition) bool { return reflect.DeepEqual(o, pre) }) {
		t.Fatalf("no Precondition %+v among %s's obligations", pre, key)
	}
	want := []Discharge{MintBySetup{Component: "list-manager", Op: "CreateList", Path: []PathSeg{}}}
	if got := Discharges(p, key, pre, DefaultCapabilities(p)); !reflect.DeepEqual(got, want) {
		t.Fatalf("Discharges(%+v) = %+v, want %+v", pre, got, want)
	}
	if !slices.ContainsFunc(p.ServiceContracts[key].Interface.Operations, func(o methodcheck.ContractOperation) bool { return o.Name == "CreateList" }) {
		t.Fatalf("CreateList is not an operation of %s's own contract", key)
	}
	f := formOf(t, p, key)
	for _, s := range f.Scenarios {
		for _, h := range s.Pre {
			for _, o := range h.Options {
				if _, mint := o.Discharge.(MintBySetup); !mint {
					t.Errorf("precondition hole %s offers %s, which is not a mint through a setup call", h.ID, o.ID)
				}
			}
		}
	}
	if fs := slices.DeleteFunc(Unsatisfiable(p, ContractScope{Contract: key}), func(f Finding) bool { return f.Family != PREE }); len(fs) != 0 {
		t.Fatalf("%s ContractScope PRE-E = %s, want none", key, renderFindings(fs))
	}
	r := witnessOf(t, p, key)
	hole := PreHole(pre.At.Scenario, pre.At.Seq, pre.Param)
	if c, ok := r.Holes[hole].(Choose); !ok || c.Option != "mint:list-manager.CreateList#/" {
		t.Fatalf("the witness fills %s with %+v, want the CreateList mint", hole, r.Holes[hole])
	}
	if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("the witness fill: %s, want no findings", renderFindings(fs))
	}
}

// proveRun043Closes: RUN-043's stp halted contriving a contrast for the empty list. On emptyListKit,
// show-list-P1 asserts the empty branch's own answer {active:0,total:0}, which is the null's answer and kills
// nothing; show-list-P2 arranges two todos and a read of the list in its setup and asserts {active:2,total:2},
// which kills RecallList. The plan passes Check with no finding, RecallList is killed, and it is killed by
// P2: with P2 zero too, nothing kills it.
func proveRun043Closes(t *testing.T) {
	t.Helper()
	const key, empty, items = "todoListAccess", "show-list-P1", "show-list-P2"
	p := emptyListKit(t, nil)
	if !slices.Contains(only[Kill](obligationsOf(t, p, key)), Kill{Op: "RecallList"}) {
		t.Fatal("RecallList owes no Kill")
	}
	r := witnessOf(t, p, key)
	r.Holes[ExpectHole(empty, 1)] = returnsOf(`{"active":0,"total":0}`)
	r.Holes[SetupHole(items)] = Setup{Calls: []SetupCall{
		{Op: "setup:todo-list-access.RecordTodo", Inputs: map[HoleID]Fill{"setup/in/title": lit(`"milk"`)}, Expect: Succeeds{}},
		{Op: "setup:todo-list-access.RecordTodo", Inputs: map[HoleID]Fill{"setup/in/title": lit(`"eggs"`)}, Expect: Succeeds{}},
		{Op: "setup:todo-list-access.RecallList", Inputs: map[HoleID]Fill{}, Expect: returnsOf(`{"active":2,"total":2}`)},
	}}
	r.Holes[ExpectHole(items, 1)] = returnsOf(`{"active":2,"total":2}`)
	if fs := checkRecord(t, p, key, r, CheckOptions{}); len(fs) != 0 {
		t.Fatalf("findings = %s, want none: the empty branch is zero, the read is arranged legally", renderFindings(fs))
	}
	f := formOf(t, p, key)
	if len(IncompleteScenarios(f, r)) != 0 {
		t.Fatalf("incomplete scenarios %v, want none", IncompleteScenarios(f, r))
	}
	// alone is the kill judged over one scenario: every other scenario is set aside as incomplete is.
	alone := func(keep string) map[string][]HoleID {
		out := map[string][]HoleID{}
		for _, sf := range f.Scenarios {
			if sf.ID != keep {
				out[sf.ID] = nil
			}
		}
		return out
	}
	if killed(f, r, alone(empty), "RecallList") {
		t.Fatalf("%s's empty answer kills RecallList, want not: it is the null's own answer", empty)
	}
	if !killed(f, r, alone(items), "RecallList") {
		t.Fatalf("%s does not kill RecallList, want it to: its answer is not the null's", items)
	}
	if !killed(f, r, map[string][]HoleID{}, "RecallList") {
		t.Fatal("the plan does not kill RecallList")
	}
}

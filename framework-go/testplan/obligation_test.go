package testplan

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

func obligationsOf(t *testing.T, p methodcheck.Project, contractKey string) []Obligation {
	t.Helper()
	obs, err := Obligations(p, contractKey)
	if err != nil {
		t.Fatalf("Obligations(%s): %v", contractKey, err)
	}
	return obs
}

// only keeps the obligations of one variant, in output order.
func only[T Obligation](obs []Obligation) []T {
	var out []T
	for _, o := range obs {
		if v, ok := o.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

func TestObligations_ObserveEffectOnWritesNotEngine(t *testing.T) {
	// A ResourceAccess is stateful: its Writes step is observed, its Reads steps are not.
	ra := only[ObserveEffect](obligationsOf(t, loadKit(t, "ra_empty_list.json"), "todoListAccess"))
	want := []ObserveEffect{{At: StepRef{Scenario: "add-todo-P1", Seq: 1}}}
	if !reflect.DeepEqual(ra, want) {
		t.Fatalf("RA ObserveEffect = %v, want %v", ra, want)
	}
	// A Manager's Writes step is observed too.
	mgr := only[ObserveEffect](obligationsOf(t, loadKit(t, "ra_empty_list.json"), "listManager"))
	if !reflect.DeepEqual(mgr, want) {
		t.Fatalf("Manager ObserveEffect = %v, want %v", mgr, want)
	}
	// An Engine holds no state: its Writes op Evaluate owes no ObserveEffect.
	eng := obligationsOf(t, loadKit(t, "engine_zero_refusal.json"), "policyEngine")
	if got := only[ObserveEffect](eng); len(got) != 0 {
		t.Fatalf("Engine ObserveEffect = %v, want none", got)
	}
	// A Client's obligation is ObserveReply, never ObserveEffect.
	web := obligationsOf(t, loadKit(t, "browser_surface.json"), "webApp")
	if got := only[ObserveEffect](web); len(got) != 0 {
		t.Fatalf("Client ObserveEffect = %v, want none", got)
	}
}

func TestObligations_ObserveReplyOnClientOnly(t *testing.T) {
	p := loadKit(t, "browser_surface.json")
	// The reply to the auditor (node n) is a LaterOutcome: it is not shown at the surface that asked.
	asked := scenario.Reply{Node: "r", To: "user", Lane: "User", Immediate: false, Stage: 1, Final: true} // one call node, then the reply ends the step
	web := only[ObserveReply](obligationsOf(t, p, "webApp"))
	want := []ObserveReply{
		{At: StepRef{Scenario: "request-P1", Seq: 1}, Reply: asked, Surface: Browser},
		{At: StepRef{Scenario: "request-P1", Seq: 2}, Reply: asked, Surface: Browser},
	}
	if !reflect.DeepEqual(web, want) {
		t.Fatalf("webApp ObserveReply = %+v, want %+v", web, want)
	}
	rest := only[ObserveReply](obligationsOf(t, p, "webApi"))
	shown := scenario.Reply{Node: "shown", To: "user", Lane: "User", Immediate: false, Stage: 1, Final: true}
	want = []ObserveReply{
		{At: StepRef{Scenario: "request-P1", Seq: 1}, Reply: asked, Surface: Machine},
		{At: StepRef{Scenario: "review-requests-P1", Seq: 1}, Reply: shown, Surface: Machine},
	}
	if !reflect.DeepEqual(rest, want) {
		t.Fatalf("webApi (REST) ObserveReply = %+v, want %+v", rest, want)
	}
	if got := only[ObserveReply](obligationsOf(t, p, "requestManager")); len(got) != 0 {
		t.Fatalf("Manager projection ObserveReply = %v, want none", got)
	}
}

func TestObligations_PreconditionOnUnmintedDef(t *testing.T) {
	pre := only[Precondition](obligationsOf(t, loadKit(t, "first_stimulus_minted.json"), "listManager"))
	want := Precondition{At: StepRef{Scenario: "rename-list-P1", Seq: 1}, Param: "listId", Def: "ListId"}
	if first := inScenario(pre, "rename-list-P1"); len(first) == 0 || !reflect.DeepEqual(first[0], want) {
		t.Fatalf("Precondition = %+v, want first %+v", pre, want)
	}
	// title is a plain string, not a Def: no Precondition names it.
	for _, p := range pre {
		if p.Param == "title" || p.Param == "name" {
			t.Fatalf("a non-Def parameter raised %+v", p)
		}
	}
	// create-and-rename: step 2 renames the list step 1 created, so only step 1's ownerId is owed.
	got := inScenario(pre, "create-and-rename-P1")
	want2 := []Precondition{{At: StepRef{Scenario: "create-and-rename-P1", Seq: 1}, Param: "ownerId", Def: "OwnerId"}}
	if !reflect.DeepEqual(got, want2) {
		t.Fatalf("create-and-rename Preconditions = %+v, want %+v", got, want2)
	}
}

func inScenario(pre []Precondition, id string) []Precondition {
	var out []Precondition
	for _, p := range pre {
		if p.At.Scenario == id {
			out = append(out, p)
		}
	}
	return out
}

func TestObligations_PreconditionNested(t *testing.T) {
	pre := inScenario(only[Precondition](obligationsOf(t, loadKit(t, "first_stimulus_minted.json"), "listManager")), "rename-list-P1")
	at := StepRef{Scenario: "rename-list-P1", Seq: 1}
	want := []Precondition{
		{At: at, Param: "listId", Def: "ListId"},
		// CreateList, the mint of ListId, takes an OwnerId that CreateOwner mints.
		{At: at, Nested: &SetupRef{Scenario: "rename-list-P1", Param: "listId", Via: OpRef{Component: "list-manager", Op: "CreateList"}}, Param: "ownerId", Def: "OwnerId"},
	}
	if !reflect.DeepEqual(pre, want) {
		t.Fatalf("Preconditions = %+v, want %+v", pre, want)
	}
}

// Nested Preconditions are derived per mint option: TagId has two (CreateTag, CopyTag), and each
// option's own id parameters are owed under that option alone.
func TestObligations_PreconditionNestedPerOption(t *testing.T) {
	p := loadKit(t, "mint_cycle.json")
	if got, want := MintOptions(p, "tagManager", "TagId"), []OpRef{{"tag-manager", "CreateTag"}, {"tag-manager", "CopyTag"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MintOptions(TagId) = %v, want %v", got, want)
	}
	seen := map[string]int{}
	for _, x := range only[Precondition](obligationsOf(t, p, "tagManager")) {
		if x.Nested == nil {
			continue
		}
		seen[x.Param]++
		switch x.Param {
		case "groupId":
			if x.Nested.Via.Op != "CreateTag" {
				t.Fatalf("groupId is CreateTag's parameter, got via %v", x.Nested.Via)
			}
		case "labelId":
			if x.Nested.Via.Op != "CopyTag" {
				t.Fatalf("labelId is CopyTag's parameter, got via %v", x.Nested.Via)
			}
		}
	}
	if seen["groupId"] == 0 || seen["labelId"] == 0 {
		t.Fatalf("want a nested groupId and a nested labelId Precondition, got %v", seen)
	}
}

// Only an id is minted into a parameter. List is an object Def and Status an enum Def; both are minted
// by a Writes op (RenameList, SetStatus), yet SaveList's list and status are values the engineer writes.
func TestObligations_PreconditionNotOnValueDefs(t *testing.T) {
	p := loadKit(t, "first_stimulus_minted.json")
	if len(Mints(p, "listManager")["List"]) == 0 || len(Mints(p, "listManager")["Status"]) == 0 {
		t.Fatal("kit: List and Status must be minted, or the case proves nothing")
	}
	if got := inScenario(only[Precondition](obligationsOf(t, p, "listManager")), "save-list-P1"); len(got) != 0 {
		t.Fatalf("value Defs raised Preconditions: %+v", got)
	}
}

// A Def a same-layer peer mints is still an id: the Precondition stands and the peer's create op is its
// mint option (SPEC §5.5 MintBySetup over Surface).
func TestObligations_PreconditionPeerMinted(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	pre := only[Precondition](obligationsOf(t, p, "approvalManager"))
	at := StepRef{Scenario: "approve-P1", Seq: 1}
	want := []Precondition{
		{At: at, Param: "requestId", Def: "RequestId"},
		{At: at, Param: "reportId", Def: "ReportId"},
	}
	if !reflect.DeepEqual(pre, want) {
		t.Fatalf("Preconditions = %+v, want %+v", pre, want)
	}
	if got, want := MintOptions(p, "approvalManager", "RequestId"), []OpRef{{"request-manager", "CreateRequest"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MintOptions(RequestId) = %v, want %v", got, want)
	}
}

// A Def only an unrelated component mints (reportManager shares no Resource with approvalManager) is an
// id all the same: the Precondition stands with no mint option, which PRE-E reports.
func TestObligations_PreconditionWithoutOption(t *testing.T) {
	p := loadKit(t, "cross_manager_precondition.json")
	if !slices.Contains(only[Precondition](obligationsOf(t, p, "approvalManager")), Precondition{At: StepRef{Scenario: "approve-P1", Seq: 1}, Param: "reportId", Def: "ReportId"}) {
		t.Fatal("reportId must raise a Precondition")
	}
	if got := MintOptions(p, "approvalManager", "ReportId"); len(got) != 0 {
		t.Fatalf("MintOptions(ReportId) = %v, want none", got)
	}
}

func TestObligations_CyclicMintTerminates(t *testing.T) {
	p := loadKit(t, "mint_cycle.json")
	pre := only[Precondition](obligationsOf(t, p, "tagManager"))
	at := StepRef{Scenario: "apply-tag-P1", Seq: 1}
	want := []Precondition{
		{At: at, Param: "tagId", Def: "TagId"},
		{At: at, Nested: &SetupRef{Scenario: "apply-tag-P1", Param: "tagId", Via: OpRef{Component: "tag-manager", Op: "CreateTag"}}, Param: "groupId", Def: "GroupId"},
		{At: at, Nested: &SetupRef{Scenario: "apply-tag-P1", Param: "tagId", Via: OpRef{Component: "tag-manager", Op: "CopyTag"}}, Param: "labelId", Def: "LabelId"},
	}
	if !reflect.DeepEqual(pre, want) {
		t.Fatalf("acyclic prefix = %+v, want %+v", pre, want)
	}
	// No Def repeats on one chain.
	defAt := map[string]string{}
	for _, x := range pre {
		defAt[chainOf(x)] = x.Def
	}
	for _, x := range pre {
		seen := map[string]bool{}
		for chain := chainOf(x); chain != ""; chain = parentChain(chain) {
			if seen[defAt[chain]] {
				t.Fatalf("Def %s repeats on chain %s", defAt[chain], chainOf(x))
			}
			seen[defAt[chain]] = true
		}
	}
	// The internal helper names the cycle; Task 5.2 (PRE-E) surfaces it.
	_, err := preconditions(newDesign(p), "tagManager")
	var cyc ErrMintCycle
	if !errors.As(err, &cyc) {
		t.Fatalf("preconditions err = %v, want ErrMintCycle", err)
	}
	if wantDefs := []Def{"TagId", "GroupId", "TagId"}; !reflect.DeepEqual(cyc.Defs, wantDefs) {
		t.Fatalf("cycle = %v, want %v", cyc.Defs, wantDefs)
	}
	// An acyclic chain has no error.
	if _, err := preconditions(newDesign(loadKit(t, "first_stimulus_minted.json")), "listManager"); err != nil {
		t.Fatalf("acyclic chain err = %v", err)
	}
}

// parentChain drops the last element of a chain.
func parentChain(chain string) string {
	i := strings.LastIndex(chain, "/")
	if i < 0 {
		return ""
	}
	return chain[:i]
}

// chainOf renders a Precondition's locus as param/param/… from the step down.
func chainOf(x Precondition) string {
	s := x.Param
	for r := x.Nested; r != nil; r = r.Parent {
		s = r.Param + "/" + s
	}
	return s
}

func TestObligations_RunAsAgent(t *testing.T) {
	p := loadKit(t, "agent_actor.json")
	got := only[RunAs](obligationsOf(t, p, "teamManager"))
	want := []RunAs{{Actor: "lead", Agent: false}, {Actor: "team-agent", Agent: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RunAs = %+v, want %+v", got, want)
	}
	// A ResourceAccess reads no principal.
	if got := only[RunAs](obligationsOf(t, p, "taskAccess")); len(got) != 0 {
		t.Fatalf("RA RunAs = %+v, want none", got)
	}
}

func TestObligations_KillPerStimulatedOp(t *testing.T) {
	// RecallList is stimulated by three steps over three scenarios: one Kill.
	got := only[Kill](obligationsOf(t, loadKit(t, "ra_empty_list.json"), "todoListAccess"))
	want := []Kill{{Op: "RecallList"}, {Op: "RecordTodo"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Kill = %+v, want %+v", got, want)
	}
}

func TestObligations_SeparatePairs(t *testing.T) {
	p := loadKit(t, "engine_zero_refusal.json")
	got := only[Separate](obligationsOf(t, p, "policyEngine"))
	want := []Separate{{A: "request-access-P1", B: "request-access-P2", Decision: "d1", From: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Separate = %+v, want %+v", got, want)
	}
	// An undecided decision separates too; scenarios of different use cases never pair.
	ra := only[Separate](obligationsOf(t, loadKit(t, "ra_empty_list.json"), "todoListAccess"))
	if want := []Separate{{A: "show-list-P1", B: "show-list-P2", Decision: "d1", From: 1}}; !reflect.DeepEqual(ra, want) {
		t.Fatalf("RA Separate = %+v, want %+v", ra, want)
	}
	// A decision an actor takes (review-task d2, decidedBy lead) is the test's input, not the
	// component's: its branches owe no separation.
	if got := only[Separate](obligationsOf(t, loadKit(t, "agent_actor.json"), "teamManager")); len(got) != 0 {
		t.Fatalf("actor-decided Separate = %+v, want none", got)
	}
}

func TestObligations_Families(t *testing.T) {
	cases := []struct {
		o    Obligation
		want Family
	}{
		{ObserveEffect{}, OBS}, {ObserveReply{}, OBS}, {Precondition{}, PRE},
		{RunAs{}, RUNAS}, {Kill{}, DISC}, {Separate{}, DISC},
	}
	for _, c := range cases {
		if got := c.o.Family(); got != c.want {
			t.Fatalf("%T.Family() = %s, want %s", c.o, got, c.want)
		}
	}
}

func TestObligations_UnknownContract(t *testing.T) {
	if _, err := Obligations(loadKit(t, "ra_empty_list.json"), "noSuchContract"); err == nil {
		t.Fatal("an unknown contract must be an error")
	}
}

// The full output is a pure function of the project: repeated derivations are identical.
func TestObligations_Deterministic(t *testing.T) {
	for _, kit := range []struct{ file, contract string }{
		{"ra_empty_list.json", "todoListAccess"},
		{"ra_empty_list.json", "listManager"},
		{"browser_surface.json", "webApp"},
		{"first_stimulus_minted.json", "listManager"},
		{"agent_actor.json", "teamManager"},
	} {
		p := loadKit(t, kit.file)
		first := obligationsOf(t, p, kit.contract)
		if len(first) == 0 {
			t.Fatalf("%s/%s: no obligations", kit.file, kit.contract)
		}
		for range 50 {
			if got := obligationsOf(t, loadKit(t, kit.file), kit.contract); !reflect.DeepEqual(got, first) {
				t.Fatalf("%s/%s: nondeterministic:\n%+v\n%+v", kit.file, kit.contract, got, first)
			}
		}
	}
}

func TestObligations_FullOutputOrder(t *testing.T) {
	got := obligationsOf(t, loadKit(t, "ra_empty_list.json"), "listManager")
	want := []Obligation{
		ObserveEffect{At: StepRef{Scenario: "add-todo-P1", Seq: 1}},
		RunAs{Actor: "owner"},
		Kill{Op: "AddTodo"},
		Kill{Op: "ShowList"},
		Separate{A: "show-list-P1", B: "show-list-P2", Decision: "d1", From: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Obligations = %+v, want %+v", got, want)
	}
}

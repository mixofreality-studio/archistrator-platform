package methodcheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// rules_uc_path_test.go covers the UC-PATH-OUTCOME / UC-OUTCOME-AT-ASKING-SURFACE /
// UC-START-NOT-ACTION family and the SCN-* mirror, over the RUN-021 reword-a-todo
// design (scenario/testdata/reword_abandon.json) projected onto the methodcheck
// mirror types.

// ucPathFixture loads the reword_abandon scenario input and projects it onto a
// System + CoreUseCases: one component per view endpoint that is not an actor, a
// Client when its contract says so.
func ucPathFixture(t *testing.T) (System, CoreUseCases) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "scenario", "testdata", "reword_abandon.json"))
	if err != nil {
		t.Fatal(err)
	}
	var in scenario.Input
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	var c CoreUseCases
	var s System
	for _, d := range in.Diagrams {
		uc := UseCase{ID: d.UseCaseID, Name: d.Title, Classification: classCore, Trigger: triggerClientAction, Activity: &ActivityDiagram{}}
		uc.Actors = append(uc.Actors, Actor{ID: "team-member", Role: "Team Member"})
		for _, n := range d.Nodes {
			uc.Activity.Nodes = append(uc.Activity.Nodes, ActivityNode{ID: n.ID, Kind: n.Kind, Label: n.Label, RoleName: n.RoleName, LinkedActorID: n.LinkedActorID, DecidedBy: n.DecidedBy})
		}
		for _, e := range d.Edges {
			uc.Activity.Edges = append(uc.Activity.Edges, ActivityEdge{From: e.From, To: e.To, Guard: e.Guard})
		}
		c.Decisions = append(c.Decisions, UseCaseDecision{UseCase: uc})
	}
	seen := map[string]bool{}
	for _, v := range in.Views {
		dv := DynamicView{UseCaseID: v.UseCaseID, Key: v.UseCaseID}
		for _, st := range v.Steps {
			cs := CallStep{ActivityNodeID: st.NodeID}
			for _, call := range st.Calls {
				cs.Calls = append(cs.Calls, TraceCall{From: call.From, To: call.To, Mode: call.Mode, Label: call.Label, Alt: call.Alt})
				for _, id := range []string{call.From, call.To} {
					if in.Actors[id] || seen[id] {
						continue
					}
					seen[id] = true
					kind := kindManager
					if ct, ok := in.Contracts[camel(id)]; ok && ct.Client {
						kind = kindClient
					}
					s.Components = append(s.Components, Component{ID: id, Name: id, Kind: kind})
				}
			}
			dv.Steps = append(dv.Steps, cs)
		}
		s.DynamicViews = append(s.DynamicViews, dv)
	}
	return s, c
}

// camel turns a kebab id into the camelCase contract key it is filed under.
func camel(id string) string {
	parts := strings.Split(id, "-")
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
	}
	return strings.Join(parts, "")
}

func messagesFor(fs []Finding, id RuleID) []string {
	var out []string
	for _, f := range fs {
		if f.RuleID == id {
			out = append(out, f.Message+" @ "+f.Location.Section)
		}
	}
	return out
}

func anyContains(msgs []string, sub string) bool {
	for _, m := range msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

// endWith inserts nodes, chained in order, between n9 and n10 of the reword fixture.
func endWith(c *CoreUseCases, nodes ...ActivityNode) {
	uc := &c.Decisions[0].UseCase
	prev := "n9"
	for _, node := range nodes {
		uc.Activity.Nodes = append(uc.Activity.Nodes, node)
		if prev == "n9" {
			for i, e := range uc.Activity.Edges {
				if e.From == "n9" && e.To == "n10" {
					uc.Activity.Edges[i] = ActivityEdge{From: "n9", To: node.ID}
				}
			}
		} else {
			uc.Activity.Edges = append(uc.Activity.Edges, ActivityEdge{From: prev, To: node.ID})
		}
		prev = node.ID
	}
	uc.Activity.Edges = append(uc.Activity.Edges, ActivityEdge{From: prev, To: "n10"})
}

// pathRules is every path rule of the family: the ones that run when the core use
// cases are recorded (ucSlotPathFindings) and the one that needs the System
// (ucPathFindings).
func pathRules(c CoreUseCases, s System) []Finding {
	return append(ucSlotPathFindings(c), ucPathFindings(c, s)...)
}

func TestUC_PathOutcome_FiresOnNoteOnlyPath(t *testing.T) {
	s, c := ucPathFixture(t)
	fs := pathRules(c, s)
	msgs := messagesFor(fs, ruleUCPathOutcome)
	if !anyContains(msgs, "reword-a-todo-P1") {
		t.Fatalf("the note-only abandon path must be named; got %v", msgs)
	}
	for _, f := range fs {
		if f.RuleID == ruleUCPathOutcome && f.Severity != SeverityError {
			t.Fatalf("UC-PATH-OUTCOME must be an Error: %+v", f)
		}
	}
}

func TestUC_PathOutcome_PassesWhenPathEndsInASignal(t *testing.T) {
	s, c := ucPathFixture(t)
	endWith(&c, ActivityNode{ID: "sig", Kind: kindSendSignal, Label: "title shown", LinkedActorID: "team-member"})
	fs := pathRules(c, s)
	if m := messagesFor(fs, ruleUCPathOutcome); len(m) != 0 {
		t.Fatalf("every path now ends in a sendSignal: %v", m)
	}
	if m := messagesFor(fs, ruleUCOutcomeAtAskingSurface); len(m) != 0 {
		t.Fatalf("the signal goes to the asking actor: %v", m)
	}
}

func TestUC_OutcomeAtAskingSurface_FiresWhenOnlyOtherSurfaces(t *testing.T) {
	s, c := ucPathFixture(t)
	uc := &c.Decisions[0].UseCase
	uc.Actors = append(uc.Actors, Actor{ID: "observer", Role: "Observer"})
	// the signal reaches ANOTHER actor; the asker's Client shows nothing.
	endWith(&c, ActivityNode{ID: "sig", Kind: kindSendSignal, Label: "told someone else", LinkedActorID: "observer"})
	fs := pathRules(c, s)
	if m := messagesFor(fs, ruleUCPathOutcome); len(m) != 0 {
		t.Fatalf("a signal is on every path, so UC-PATH-OUTCOME is satisfied: %v", m)
	}
	msgs := messagesFor(fs, ruleUCOutcomeAtAskingSurface)
	if !anyContains(msgs, "reword-a-todo-P2") || !anyContains(msgs, "todowebapp") {
		t.Fatalf("P2 must be reported against the asking Client todowebapp (normalized id); got %v", msgs)
	}
}

// An external party (an actor of kind "system", a webhook's sender) is told nothing through a surface,
// as UC-ACTOR-UNSERVED holds: its input owes no outcome on the Client it entered by.
func TestUC_OutcomeAtAskingSurface_SystemActorOwesNone(t *testing.T) {
	s, c := ucPathFixture(t)
	uc := &c.Decisions[0].UseCase
	uc.Actors = append(uc.Actors, Actor{ID: "observer", Role: "Observer"})
	endWith(&c, ActivityNode{ID: "sig", Kind: kindSendSignal, Label: "told someone else", LinkedActorID: "observer"})
	if m := messagesFor(pathRules(c, s), ruleUCOutcomeAtAskingSurface); len(m) == 0 {
		t.Fatal("vacuous: a human asker told nothing on its surface must fire")
	}
	uc.Actors[0].Kind = actorKindSystem
	if m := messagesFor(pathRules(c, s), ruleUCOutcomeAtAskingSurface); len(m) != 0 {
		t.Fatalf("a system actor is told nothing through a surface: %v", m)
	}
}

func TestUC_PathOutcome_NamesTheActorStimulusNotTheStart(t *testing.T) {
	_, c := ucPathFixture(t)
	msgs := messagesFor(ucSlotPathFindings(c), ruleUCPathOutcome)
	if !anyContains(msgs, `input at node "n2"`) || anyContains(msgs, `input at node "n1"`) {
		t.Fatalf("n1 is a structural start; the first actor input is n2: %v", msgs)
	}
}

func TestUC_PathRules_ReportDerivationError(t *testing.T) {
	_, c := ucPathFixture(t)
	uc := &c.Decisions[0].UseCase
	uc.Activity.Nodes = append(uc.Activity.Nodes, uc.Activity.Nodes[0]) // duplicate node id
	msgs := messagesFor(ucSlotPathFindings(c), ruleUCPathOutcome)
	if !anyContains(msgs, "derivation failed") || !anyContains(msgs, "duplicate node id") {
		t.Fatalf("a derivation error must be a finding, not silence: %v", msgs)
	}
}

func TestUC_StartNotAction_Fires(t *testing.T) {
	_, c := ucPathFixture(t)
	msgs := messagesFor(startNotActionFindings(c), ruleUCStartNotAction)
	if len(msgs) != 1 || !strings.Contains(msgs[0], `"n1"`) {
		t.Fatalf("n1 is a labelled start in the Team Member lane: %v", msgs)
	}
	// An unlabelled start, or one outside an actor lane, is fine.
	uc := &c.Decisions[0].UseCase
	uc.Activity.Nodes[0].Label = ""
	if m := messagesFor(startNotActionFindings(c), ruleUCStartNotAction); len(m) != 0 {
		t.Fatalf("unlabelled start: %v", m)
	}
	uc.Activity.Nodes[0].Label = "Activate"
	uc.Activity.Nodes[0].LinkedActorID = ""
	uc.Activity.Nodes[0].RoleName = "List Keeping"
	if m := messagesFor(startNotActionFindings(c), ruleUCStartNotAction); len(m) != 0 {
		t.Fatalf("start outside an actor lane: %v", m)
	}
}

func TestUC_StartNotAction_RoleResolvesToActor(t *testing.T) {
	_, c := ucPathFixture(t)
	uc := &c.Decisions[0].UseCase
	uc.Activity.Nodes[0].LinkedActorID = ""
	uc.Activity.Nodes[0].RoleName = "Team Member" // the actor's role
	if m := messagesFor(startNotActionFindings(c), ruleUCStartNotAction); len(m) != 1 {
		t.Fatalf("a lane whose role resolves to an actor is an actor lane: %v", m)
	}
}

func TestScenarioProblems_AreFindings(t *testing.T) {
	r := scenario.Report{Problems: []scenario.Problem{
		{UseCase: "uc", Scenario: "uc-P1", Node: "n2", Code: scenario.ProblemUnaddressed, Message: "m1"},
		{UseCase: "uc", Scenario: "uc-P2", Node: "n1", Code: scenario.ProblemActorPathClient, Message: "m2"},
	}}
	fs := scenarioProblemFindings(r)
	if len(fs) != 2 || fs[0].RuleID != ruleSCNUnaddressed || fs[1].RuleID != ruleSCNActorPathClient {
		t.Fatalf("%s", dumpFindings(fs))
	}
	for _, f := range fs {
		if f.Severity != SeverityError || !strings.Contains(f.Message, "uc-P") {
			t.Fatalf("%+v", f)
		}
	}
	if len(scenarioProblemFindings(scenario.Report{})) != 0 {
		t.Fatal("no problems, no findings")
	}
}

func TestUC_OutcomeAtAskingSurface_FiresWhenSignalIsOnAnotherClient(t *testing.T) {
	s, c := ucPathFixture(t)
	onlyWebApp(&s)
	// the signal reaches the asking actor, but drawn in ANOTHER surface's lane.
	endWith(&c, ActivityNode{ID: "sig", Kind: kindSendSignal, Label: "shown elsewhere", LinkedActorID: "team-member", RoleName: "todo-mcp-server"})
	fs := ucPathFindings(c, s)
	msgs := messagesFor(fs, ruleUCOutcomeAtAskingSurface)
	if !anyContains(msgs, "reword-a-todo-P2") || !anyContains(msgs, "todowebapp") {
		t.Fatalf("a signal in another component's lane must not satisfy the asking Client; got %v", msgs)
	}
	// the same signal in the asking Client's lane, or the actor's own, does.
	for _, lane := range []string{"todo-web-app", "Team Member"} {
		s2, c2 := ucPathFixture(t)
		onlyWebApp(&s2)
		endWith(&c2, ActivityNode{ID: "sig", Kind: kindSendSignal, Label: "shown here", LinkedActorID: "team-member", RoleName: lane})
		if m := messagesFor(ucPathFindings(c2, s2), ruleUCOutcomeAtAskingSurface); len(m) != 0 {
			t.Fatalf("lane %q is the asking surface: %v", lane, m)
		}
	}
}

// onlyWebApp restricts the actor's n4 input to the web app, so it is the one asking Client.
func onlyWebApp(s *System) {
	for i := range s.DynamicViews {
		for j := range s.DynamicViews[i].Steps {
			st := &s.DynamicViews[i].Steps[j]
			if st.ActivityNodeID != "n4" {
				continue
			}
			kept := st.Calls[:0:0]
			for _, call := range st.Calls {
				if call.To != "todo-mcp-server" {
					kept = append(kept, call)
				}
			}
			st.Calls = kept
		}
	}
}

func TestScenarioProblems_UnknownCodeIsNotMislabelled(t *testing.T) {
	r := scenario.Report{Problems: []scenario.Problem{
		{UseCase: "uc", Scenario: "uc-P1", Node: "n2", Code: "SCN-FUTURE", Message: "m"},
	}}
	fs := scenarioProblemFindings(r)
	if len(fs) != 1 || fs[0].RuleID == ruleSCNUnaddressed || fs[0].RuleID == ruleSCNActorPathClient {
		t.Fatalf("an unknown code must not be reported under a known rule: %s", dumpFindings(fs))
	}
	if !strings.Contains(fs[0].Message, "SCN-FUTURE") || fs[0].Severity != SeverityError {
		t.Fatalf("the unknown code must be named, as an Error: %+v", fs[0])
	}
}

// ---- UC-OUTCOME-TO-ASKER (RUN-030, ISS-030-1) ----

// askerUC is the RUN-030 shape: each actor's entry merges at "m", then an unlinked
// decision splits into one reply per actor.
func askerUC(split bool) CoreUseCases {
	uc := UseCase{
		ID: "shape", Name: "shape", Classification: classCore, Trigger: triggerClientAction,
		Actors:   []Actor{{ID: "member", Role: "Team Member"}, {ID: "agent", Role: "Team Agent"}},
		Activity: &ActivityDiagram{},
	}
	n := func(id, kind, lane, actor string) {
		uc.Activity.Nodes = append(uc.Activity.Nodes, ActivityNode{ID: id, Kind: kind, RoleName: lane, LinkedActorID: actor})
	}
	e := func(from, to, guard string) {
		uc.Activity.Edges = append(uc.Activity.Edges, ActivityEdge{From: from, To: to, Guard: guard})
	}
	n("s1", nodeStart, "", "")
	n("s2", nodeStart, "", "")
	n("ask-m", nodeAction, "Team Member", "member")
	n("ask-a", nodeAction, "Team Agent", "agent")
	n("end", nodeEnd, "", "")
	if split {
		n("m", nodeMerge, "", "")
		n("which", nodeDecision, "", "")
		n("tell-m", kindSendSignal, "Team Member", "member")
		n("tell-a", kindSendSignal, "Team Agent", "agent")
		e("s1", "ask-m", "")
		e("s2", "ask-a", "")
		e("ask-m", "m", "")
		e("ask-a", "m", "")
		e("m", "which", "")
		e("which", "tell-m", "to member")
		e("which", "tell-a", "to agent")
		e("tell-m", "end", "")
		e("tell-a", "end", "")
	} else {
		n("tell-m", kindSendSignal, "Team Member", "member")
		n("tell-a", kindSendSignal, "Team Agent", "agent")
		e("s1", "ask-m", "")
		e("s2", "ask-a", "")
		e("ask-m", "tell-m", "")
		e("ask-a", "tell-a", "")
		e("tell-m", "end", "")
		e("tell-a", "end", "")
	}
	return CoreUseCases{Decisions: []UseCaseDecision{{UseCase: uc}}}
}

func TestUC_OutcomeToAsker_FiresOnMergeThenSplitByAsker(t *testing.T) {
	m := messagesFor(ucSlotPathFindings(askerUC(true)), ruleUCOutcomeToAsker)
	if len(m) != 2 {
		t.Fatalf("2 actors merged then split: the 2 crossed paths fire, the 2 matched do not: %v", m)
	}
	if !anyContains(m, "actor member asks at node \"ask-m\"") || !anyContains(m, "(agent)") ||
		!anyContains(m, "actor agent asks at node \"ask-a\"") || !anyContains(m, "(member)") {
		t.Fatalf("each finding names asker, asking node and receiver: %v", m)
	}
	if !anyContains(m, "do not merge different actors' entries") {
		t.Fatalf("the finding must carry the fix: %v", m)
	}
}

func TestUC_OutcomeToAsker_PassesPerActorPaths(t *testing.T) {
	if m := messagesFor(ucSlotPathFindings(askerUC(false)), ruleUCOutcomeToAsker); len(m) != 0 {
		t.Fatalf("each entry has its own reply: %v", m)
	}
}

func TestUC_OutcomeToAsker_UnlinkedOutcomeInComponentLanePasses(t *testing.T) {
	c := askerUC(true)
	for i := range c.Decisions[0].UseCase.Activity.Nodes {
		nd := &c.Decisions[0].UseCase.Activity.Nodes[i]
		if nd.Kind == kindSendSignal {
			nd.LinkedActorID, nd.RoleName = "", "Todo list"
		}
	}
	if m := messagesFor(ucSlotPathFindings(c), ruleUCOutcomeToAsker); len(m) != 0 {
		t.Fatalf("a sendSignal addressed to no declared actor passes: %v", m)
	}
}

func TestUC_OutcomeToAsker_DecidedByAskerIsTheFirstActorNode(t *testing.T) {
	uc := UseCase{
		ID: "dec", Name: "dec", Classification: classCore, Trigger: triggerClientAction,
		Actors: []Actor{{ID: "member", Role: "Team Member"}, {ID: "agent", Role: "Team Agent"}},
		Activity: &ActivityDiagram{
			Nodes: []ActivityNode{
				{ID: "s", Kind: nodeStart},
				{ID: "d", Kind: nodeDecision, DecidedBy: "member"},
				{ID: "tell-a", Kind: kindSendSignal, RoleName: "Team Agent", LinkedActorID: "agent"},
				{ID: "tell-m", Kind: kindSendSignal, RoleName: "Team Member", LinkedActorID: "member"},
				{ID: "end", Kind: nodeEnd},
			},
			Edges: []ActivityEdge{
				{From: "s", To: "d"}, {From: "d", To: "tell-a", Guard: "a"}, {From: "d", To: "tell-m", Guard: "b"},
				{From: "tell-a", To: "end"}, {From: "tell-m", To: "end"},
			},
		},
	}
	m := messagesFor(ucSlotPathFindings(CoreUseCases{Decisions: []UseCaseDecision{{UseCase: uc}}}), ruleUCOutcomeToAsker)
	if len(m) != 1 || !anyContains(m, "actor member asks at node \"d\"") || !anyContains(m, "(agent)") {
		t.Fatalf("the decision decided by member is the asking node; only the reply to agent fails: %v", m)
	}
}

func TestUC_OutcomeToAsker_FiresOnRUN030(t *testing.T) {
	fs, err := ValidateProjectJSON(readFixture(t, "run030_todomvc_through_core_use_cases.json"), ValidateOptions{})
	if err != nil {
		t.Fatalf("ValidateProjectJSON: %v", err)
	}
	per := map[string]int{}
	for _, f := range fs {
		if f.RuleID == ruleUCOutcomeToAsker && f.Severity == SeverityError {
			for _, uc := range []string{"shape-the-list", "review-the-list"} {
				if f.Location != nil && strings.Contains(f.Location.Section, "useCase "+uc+" ") {
					per[uc]++
				}
			}
		}
	}
	if per["shape-the-list"] < 6 {
		t.Fatalf("shape-the-list must fail on >= 6 scenarios, got %v", per)
	}
	if per["review-the-list"] < 6 {
		t.Fatalf("review-the-list has the same shape and must fail on >= 6 scenarios, got %v", per)
	}
}

// ---- Task 3.4: the use-case rules read sequencing only ----

// replyTailUC is one clientAction use case: start, the member's act, then the given tail
// nodes in sequence, then end. It is the fixture of the "what ends the path" tests.
func replyTailUC(tail ...ActivityNode) CoreUseCases {
	nodes := append([]ActivityNode{
		{ID: "s", Kind: nodeStart},
		{ID: "ask", Kind: nodeAction, Label: "member asks", RoleName: "Team Member", LinkedActorID: "member"},
	}, tail...)
	nodes = append(nodes, ActivityNode{ID: "end", Kind: nodeEnd})
	var edges []ActivityEdge
	for i := 1; i < len(nodes); i++ {
		edges = append(edges, ActivityEdge{From: nodes[i-1].ID, To: nodes[i].ID})
	}
	return CoreUseCases{Decisions: []UseCaseDecision{{UseCase: UseCase{
		ID: "tail", Name: "tail", Classification: classCore, Trigger: triggerClientAction,
		Actors:   []Actor{{ID: "member", Role: "Team Member"}},
		Activity: &ActivityDiagram{Nodes: nodes, Edges: edges},
	}}}}
}

// UC-PATH-OUTCOME: the only outcome-like node is a reply (sendSignal). Every other node
// that could once read as an outcome (a note, an actor's own action, an accepted event,
// a system step) leaves the path without one.
func TestUC_PathOutcome_SendSignalOnly(t *testing.T) {
	notReplies := map[string]ActivityNode{
		"note":        {ID: "x", Kind: kindNote, Label: "title shown"},
		"actor lane":  {ID: "x", Kind: nodeAction, Label: "title shown", RoleName: "Team Member", LinkedActorID: "member"},
		"acceptEvent": {ID: "x", Kind: kindAcceptEvent, Label: "title shown", LinkedActorID: "member"},
		"system step": {ID: "x", Kind: nodeAction, Label: "title shown"},
	}
	for name, n := range notReplies {
		m := messagesFor(ucSlotPathFindings(replyTailUC(n)), ruleUCPathOutcome)
		if len(m) != 1 || !anyContains(m, `input at node "ask"`) {
			t.Errorf("%s is not a reply, so the path has no outcome (want exactly 1 finding naming the asking node): %v", name, m)
		}
	}
	if m := messagesFor(ucSlotPathFindings(replyTailUC()), ruleUCPathOutcome); len(m) != 1 {
		t.Errorf("a path with nothing after the actor's act has no reply: %v", m)
	}
	reply := ActivityNode{ID: "r", Kind: kindSendSignal, Label: "show title", LinkedActorID: "member"}
	for name, tail := range map[string][]ActivityNode{
		"reply alone":       {reply},
		"note then reply":   {{ID: "x", Kind: kindNote, Label: "n"}, reply},
		"reply then note":   {reply, {ID: "x", Kind: kindNote, Label: "n"}},
		"unaddressed reply": {{ID: "r", Kind: kindSendSignal, Label: "show title"}},
	} {
		if m := messagesFor(ucSlotPathFindings(replyTailUC(tail...)), ruleUCPathOutcome); len(m) != 0 {
			t.Errorf("%s: a sendSignal after the actor's act is the outcome: %v", name, m)
		}
	}
	// a reply BEFORE the first actor node does not count: the outcome follows the act.
	c := replyTailUC(ActivityNode{ID: "x", Kind: kindNote, Label: "n"})
	uc := &c.Decisions[0].UseCase
	uc.Activity.Nodes = append(uc.Activity.Nodes, ActivityNode{ID: "early", Kind: kindSendSignal, LinkedActorID: "member"})
	uc.Activity.Edges = []ActivityEdge{{From: "s", To: "early"}, {From: "early", To: "ask"}, {From: "ask", To: "x"}, {From: "x", To: "end"}}
	if m := messagesFor(ucSlotPathFindings(c), ruleUCPathOutcome); len(m) != 1 {
		t.Errorf("a reply drawn before the actor's act is not its outcome: %v", m)
	}
}

// The one-reply-per-branch rule (UC-PATH-OUTCOME plus a distinctness suffix) is gone from every registry: it judged distinctness by node
// identity as a proxy for value, which under the engineer-owned values is checked in the plan.
func TestUC_PathOutcomeDistinct_IsGone(t *testing.T) {
	id := RuleID("UC-PATH-OUTCOME" + "-DISTINCT")
	if IsCoreUseCaseRule(id) || slices.Contains(CoreUseCaseRules(), id) || slices.Contains(ucPathRuleIDs, id) {
		t.Errorf("%s must not be a core-use-case or path rule", id)
	}
	if emittedRuleIDs()[id] {
		t.Errorf("%s must not be registered as emitted", id)
	}
	if _, ok := rulePrerequisites[id]; ok {
		t.Errorf("%s must have no prerequisites entry", id)
	}
	// two guarded branches that rejoin before ONE reply (the shape it used to refuse) are clean.
	c := CoreUseCases{Decisions: []UseCaseDecision{{UseCase: UseCase{
		ID: "shared", Name: "shared", Classification: classCore, Trigger: triggerClientAction,
		Actors: []Actor{{ID: "member", Role: "Team Member"}},
		Activity: &ActivityDiagram{
			Nodes: []ActivityNode{
				{ID: "s", Kind: nodeStart},
				{ID: "ask", Kind: nodeAction, Label: "asks", RoleName: "Team Member", LinkedActorID: "member"},
				{ID: "d", Kind: nodeDecision, Label: "which", DecidedBy: "member"},
				{ID: "a", Kind: nodeAction, Label: "does A"},
				{ID: "b", Kind: nodeAction, Label: "does B"},
				{ID: "m", Kind: nodeMerge},
				{ID: "r", Kind: kindSendSignal, Label: "show result", LinkedActorID: "member"},
				{ID: "end", Kind: nodeEnd},
			},
			Edges: []ActivityEdge{
				{From: "s", To: "ask"}, {From: "ask", To: "d"}, {From: "d", To: "a", Guard: "[a]"}, {From: "d", To: "b", Guard: "[else]"},
				{From: "a", To: "m"}, {From: "b", To: "m"}, {From: "m", To: "r"}, {From: "r", To: "end"},
			},
		},
	}}}}
	if fs := ucSlotPathFindings(c); len(fs) != 0 {
		t.Errorf("a reply shared across guarded branches must be clean:\n%s", dumpFindings(fs))
	}
}

// UC-OUTCOME-AT-ASKING-SURFACE reads the reply clause only: a sendSignal linked to the
// asking actor, unlaned or in the asking Client's or the actor's lane. Nothing else
// (not an action, not an unlinked signal) shows the outcome at the surface.
func TestUC_OutcomeAtAskingSurface_ReplyClauseOnly(t *testing.T) {
	run := func(n ActivityNode) []string {
		s, c := ucPathFixture(t)
		onlyWebApp(&s)
		endWith(&c, n)
		return messagesFor(ucPathFindings(c, s), ruleUCOutcomeAtAskingSurface)
	}
	for _, lane := range []string{"", "todo-web-app", "Team Member"} {
		if m := run(ActivityNode{ID: "sig", Kind: kindSendSignal, Label: "shown", LinkedActorID: "team-member", RoleName: lane}); len(m) != 0 {
			t.Errorf("a reply to the asker in lane %q shows it at the surface: %v", lane, m)
		}
	}
	for name, n := range map[string]ActivityNode{
		"reply in another component's lane": {ID: "sig", Kind: kindSendSignal, Label: "x", LinkedActorID: "team-member", RoleName: "todo-mcp-server"},
		"unlinked reply":                    {ID: "sig", Kind: kindSendSignal, Label: "x", RoleName: "todo-web-app"},
		"action linked to the asker":        {ID: "sig", Kind: nodeAction, Label: "x", LinkedActorID: "team-member", RoleName: "todo-web-app"},
		"note in the Client lane":           {ID: "sig", Kind: kindNote, Label: "x", RoleName: "todo-web-app"},
	} {
		if m := run(n); !anyContains(m, "reword-a-todo-P2") || !anyContains(m, "todowebapp") {
			t.Errorf("%s does not show the outcome at the asking surface: %v", name, m)
		}
	}
}

// addressee's lane-by-role branch: a sendSignal linked to no declared actor that is drawn in
// another actor's lane is told to that actor, so a path whose only reply sits there replies to
// someone who did not ask (the lane-by-role half of UC-OUTCOME-TO-ASKER).
func TestUC_OutcomeToAsker_UnlinkedReplyInAnotherActorsLaneFails(t *testing.T) {
	c := askerUC(true)
	for i := range c.Decisions[0].UseCase.Activity.Nodes {
		nd := &c.Decisions[0].UseCase.Activity.Nodes[i]
		if nd.Kind == kindSendSignal {
			nd.LinkedActorID = ""
		}
	}
	m := messagesFor(ucSlotPathFindings(c), ruleUCOutcomeToAsker)
	// merged entries, then one lane-addressed reply per actor: the 2 crossed paths fail, the 2 matched pass.
	if len(m) != 2 || !anyContains(m, `actor member asks at node "ask-m"`) || !anyContains(m, "(agent)") ||
		!anyContains(m, `actor agent asks at node "ask-a"`) || !anyContains(m, "(member)") {
		t.Fatalf("an unlinked reply in the other actor's lane is addressed to that actor (want exactly 2 findings): %v", m)
	}
	// the same replies in an unrelated component's lane address nobody and pass.
	for i := range c.Decisions[0].UseCase.Activity.Nodes {
		nd := &c.Decisions[0].UseCase.Activity.Nodes[i]
		if nd.Kind == kindSendSignal {
			nd.RoleName = "Todo list"
		}
	}
	if m := messagesFor(ucSlotPathFindings(c), ruleUCOutcomeToAsker); len(m) != 0 {
		t.Fatalf("a reply in a component lane addresses nobody: %v", m)
	}
}

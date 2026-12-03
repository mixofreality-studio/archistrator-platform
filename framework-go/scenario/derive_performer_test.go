package scenario

import (
	"slices"
	"testing"
)

// The performer rule (Amendment A1): an observation attaches to the latest opened stimulus whose
// callee is, or reaches, the component that performs the node. The two diagrams are the todomvc
// use cases agent-captures-a-todo and return-visit of RUN-044.

func todomvcInput(d Diagram, steps []Step) Input {
	contracts := map[string]Contract{}
	for id, ops := range map[string][]string{
		"web-app":          nil,
		"mcp-app":          nil,
		"rest-api":         nil,
		"mcp-tools":        nil,
		"list-manager":     {"addTodo", "listTodos"},
		"vetting-engine":   {"mayWorkList", "judgeTitle"},
		"todo-list-access": {"recordTodo", "recallList"},
		"message-bus":      {"publish", "subscribe"},
	} {
		c := Contract{Component: id}
		for _, op := range ops {
			c.Ops = append(c.Ops, Op{Name: op})
		}
		contracts[id] = c
	}
	return Input{
		Diagrams:  []Diagram{d},
		Views:     []View{{UseCaseID: d.UseCaseID, Steps: steps}},
		Actors:    map[string]bool{"team-member": true, "team-agent": true},
		Contracts: contracts,
	}
}

func step(node string, calls ...Call) Step { return Step{NodeID: node, Calls: calls} }

func agentCaptures() Input {
	told := func(id string) Node { return Node{ID: id, Kind: "sendSignal", Label: id, LinkedActorID: "team-agent"} }
	return todomvcInput(Diagram{UseCaseID: "agent-captures-a-todo", Title: "Agent captures a todo",
		Nodes: []Node{
			{ID: "start", Kind: "start"},
			{ID: "submit-request", Kind: "action", LinkedActorID: "team-agent"},
			{ID: "check-access", Kind: "action"},
			{ID: "access-permitted", Kind: "decision"},
			{ID: "validate-title", Kind: "action"},
			{ID: "title-usable", Kind: "decision"},
			{ID: "record-todo", Kind: "action"},
			{ID: "refresh-count", Kind: "action"},
			{ID: "announce-change", Kind: "action"},
			told("told-added"), told("told-blank"),
			{ID: "capture-settled", Kind: "merge"},
			told("told-refused"),
			{ID: "request-settled", Kind: "merge"},
			{ID: "end", Kind: "end"},
		},
		Edges: []Edge{
			{From: "start", To: "submit-request"},
			{From: "submit-request", To: "check-access"},
			{From: "check-access", To: "access-permitted"},
			{From: "access-permitted", To: "validate-title", Guard: "[permitted]"},
			{From: "access-permitted", To: "told-refused", Guard: "[else]"},
			{From: "validate-title", To: "title-usable"},
			{From: "title-usable", To: "record-todo", Guard: "[usable]"},
			{From: "title-usable", To: "told-blank", Guard: "[else]"},
			{From: "record-todo", To: "refresh-count"},
			{From: "refresh-count", To: "announce-change"},
			{From: "announce-change", To: "told-added"},
			{From: "told-added", To: "capture-settled"},
			{From: "told-blank", To: "capture-settled"},
			{From: "capture-settled", To: "request-settled"},
			{From: "told-refused", To: "request-settled"},
			{From: "request-settled", To: "end"},
		},
	}, []Step{
		step("submit-request",
			Call{From: "team-agent", To: "rest-api", Alt: "s1", Label: "AddTodo — submits wording"},
			Call{From: "team-agent", To: "mcp-tools", Alt: "s1", Label: "AddTodo — submits wording"},
			Call{From: "rest-api", To: "list-manager", Alt: "s2", Label: "addTodo(owner, title) → added todo"},
			Call{From: "mcp-tools", To: "list-manager", Alt: "s2", Label: "addTodo(owner, title) → added todo"}),
		step("check-access", Call{From: "list-manager", To: "vetting-engine", Label: "mayWorkList(principal, owner)"}),
		step("validate-title", Call{From: "list-manager", To: "vetting-engine", Label: "judgeTitle(wording)"}),
		step("record-todo",
			Call{From: "list-manager", To: "todo-list-access", Label: "recordTodo(owner, title)"},
			Call{From: "todo-list-access", To: "todo-store", Label: "append"}),
		step("refresh-count",
			Call{From: "list-manager", To: "todo-list-access", Label: "recallList(owner)"},
			Call{From: "todo-list-access", To: "todo-store", Label: "read"}),
		step("announce-change", Call{From: "list-manager", To: "message-bus", Label: "publish(ListChanged(owner))"}),
	})
}

func returnVisit() Input {
	told := func(id string) Node { return Node{ID: id, Kind: "sendSignal", Label: id, LinkedActorID: "team-member"} }
	return todomvcInput(Diagram{UseCaseID: "return-visit", Title: "Return visit",
		Nodes: []Node{
			{ID: "start", Kind: "start"},
			{ID: "submit-request", Kind: "action", LinkedActorID: "team-member"},
			{ID: "check-access", Kind: "action"},
			{ID: "access-permitted", Kind: "decision"},
			{ID: "recall-view", Kind: "action"},
			told("shows-list"), told("told-refused"),
			{ID: "request-settled", Kind: "merge"},
			{ID: "end", Kind: "end"},
		},
		Edges: []Edge{
			{From: "start", To: "submit-request"},
			{From: "submit-request", To: "check-access"},
			{From: "check-access", To: "access-permitted"},
			{From: "access-permitted", To: "recall-view", Guard: "[permitted]"},
			{From: "access-permitted", To: "told-refused", Guard: "[else]"},
			{From: "recall-view", To: "shows-list"},
			{From: "shows-list", To: "request-settled"},
			{From: "told-refused", To: "request-settled"},
			{From: "request-settled", To: "end"},
		},
	}, []Step{
		step("submit-request",
			Call{From: "team-member", To: "web-app", Alt: "s1", Label: "ListTodos"},
			Call{From: "team-member", To: "mcp-app", Alt: "s1", Label: "ListTodos"},
			Call{From: "web-app", To: "list-manager", Alt: "s2", Label: "listTodos(owner, view)"},
			Call{From: "mcp-app", To: "list-manager", Alt: "s2", Label: "listTodos(owner, view)"},
			Call{From: "web-app", To: "message-bus", Alt: "s3", Label: "subscribe(ListChanged(owner))"},
			Call{From: "mcp-app", To: "message-bus", Alt: "s3", Label: "subscribe(ListChanged(owner))"}),
		step("check-access", Call{From: "list-manager", To: "vetting-engine", Label: "mayWorkList(principal, owner)"}),
		step("recall-view",
			Call{From: "list-manager", To: "todo-list-access", Label: "recallList(owner, view)"},
			Call{From: "todo-list-access", To: "todo-store", Label: "read"}),
	})
}

func outputNodes(o Outcome) []string {
	var ns []string
	for _, e := range o.ExpectedOutputs {
		ns = append(ns, e.Node)
	}
	return ns
}

// scenarioThrough is the first scenario whose path visits node.
func scenarioThrough(t *testing.T, all []Scenario, node string) Scenario {
	t.Helper()
	for _, s := range all {
		if slices.Contains(s.Path, node) {
			return s
		}
	}
	t.Fatalf("no scenario visits %s", node)
	return Scenario{}
}

// stimulusOf is the one stimulus of s with target "component.op".
func stimulusOf(t *testing.T, s Scenario, want string) Stimulus {
	t.Helper()
	for _, st := range s.Stimuli {
		if target(st) == want {
			return st
		}
	}
	t.Fatalf("%s has no stimulus %s: %+v", s.ID, want, s.Stimuli)
	return Stimulus{}
}

// T1: a trailing publish with no result takes nothing; the Manager's reply stays on addTodo.
func TestDerive_PerformerTrailingPublishTakesNoOutputs(t *testing.T) {
	all := must(Derive(agentCaptures()))
	s := scenarioThrough(t, all, "told-added")
	if pub := stimulusOf(t, s, "messagebus.publish"); len(pub.ExpectedOutputs)+len(pub.ExpectedStates) != 0 {
		t.Errorf("publish owes nothing, got %+v", pub.Outcome)
	}
	if got := outputNodes(stimulusOf(t, s, "listmanager.addTodo").Outcome); !slices.Equal(got, []string{"told-added"}) {
		t.Errorf("addTodo outputs = %v, want [told-added]", got)
	}
	bus := ForComponent(all, "messageBus")
	if len(bus) == 0 {
		t.Fatal("message-bus receives no scenario")
	}
	for _, p := range bus {
		for _, st := range p.Stimuli {
			if len(st.ExpectedOutputs)+len(st.ExpectedStates) != 0 {
				t.Errorf("%s: bus stimulus carries %+v", p.ID, st.Outcome)
			}
		}
	}
}

// T2: the parallel subscribe of the entry step does not inherit the Manager's decision outputs.
func TestDerive_PerformerParallelSubscribeInheritsNothing(t *testing.T) {
	all := must(Derive(returnVisit()))
	for node, want := range map[string]string{"told-refused": "told-refused", "shows-list": "shows-list"} {
		s := scenarioThrough(t, all, node)
		if sub := stimulusOf(t, s, "messagebus.subscribe"); len(sub.ExpectedOutputs)+len(sub.ExpectedStates) != 0 {
			t.Errorf("%s: subscribe carries %+v", s.ID, sub.Outcome)
		}
		if got := outputNodes(stimulusOf(t, s, "listmanager.listTodos").Outcome); !slices.Contains(got, want) {
			t.Errorf("%s: listTodos outputs = %v, want %s", s.ID, got, want)
		}
	}
}

// T2 for check-access: observed (here as an anchored hint) it is the list-manager's, not the bus's.
func TestDerive_PerformerHintFollowsTheNodesCaller(t *testing.T) {
	in := returnVisit()
	in.Diagrams[0].Nodes = append(in.Diagrams[0].Nodes, Node{ID: "n", Kind: "note", Label: "owner or agent", Anchor: "check-access"})
	s := scenarioThrough(t, must(Derive(in)), "told-refused")
	if h := stimulusOf(t, s, "messagebus.subscribe").Hints; len(h) != 0 {
		t.Errorf("subscribe hints = %v, want none", h)
	}
	if h := stimulusOf(t, s, "listmanager.listTodos").Hints; !slices.Equal(h, []string{"owner or agent"}) {
		t.Errorf("listTodos hints = %v", h)
	}
}

// T3: the performer (todo-store-gate, from the node's lane) has no stimulus of its own, so the
// observation attaches to the latest stimulus whose callee reaches it over the call graph of all
// views, not to the publish opened after it.
func TestDerive_PerformerReachedThroughTheCallGraph(t *testing.T) {
	in := chainInput(Node{ID: "kept", Kind: "objectNode", Label: "Todo", InState: "[kept]", RoleName: "todo-store-gate"})
	in.Contracts["todo-store-gate"] = Contract{Component: "todo-store-gate"}
	// the only edge to the performer is in another use case's view
	in.Views = append(in.Views, View{UseCaseID: "other", Steps: []Step{step("x", Call{From: "todo-list-access", To: "todo-store-gate"})}})
	s := must(Derive(in))[0]
	if st := stimulusOf(t, s, "todolistaccess.recordTodo"); len(st.ExpectedStates) != 1 {
		t.Errorf("recordTodo states = %+v, want kept (todo-list-access -> todo-store-gate)", st.Outcome)
	}
	if st := stimulusOf(t, s, "messagebus.publish"); len(st.ExpectedStates) != 0 {
		t.Errorf("publish states = %+v", st.ExpectedStates)
	}
}

// T3 fallback: no performer, or a performer no opened stimulus reaches, keeps the last-open rule.
func TestDerive_PerformerFallsBackToLastOpen(t *testing.T) {
	t.Run("no performer", func(t *testing.T) {
		in := chainInput(Node{ID: "kept", Kind: "objectNode", Label: "Todo", InState: "[kept]"})
		// the preceding node has no component caller either, so nothing is inherited
		in.Views[0].Steps = []Step{step("submit",
			Call{From: "team-agent", To: "list-manager", Label: "addTodo"},
			Call{From: "team-agent", To: "message-bus", Label: "publish"})}
		s := must(Derive(in))[0]
		if st := stimulusOf(t, s, "messagebus.publish"); len(st.ExpectedStates) != 1 {
			t.Errorf("publish states = %+v, want the last-open rule", st.Outcome)
		}
	})
	t.Run("unreachable performer", func(t *testing.T) {
		in := chainInput(Node{ID: "kept", Kind: "objectNode", Label: "Todo", InState: "[kept]", RoleName: "island"})
		in.Contracts["island"] = Contract{Component: "island"}
		s := must(Derive(in))[0]
		if st := stimulusOf(t, s, "messagebus.publish"); len(st.ExpectedStates) != 1 {
			t.Errorf("publish states = %+v, want the last-open rule", st.Outcome)
		}
	})
}

// chainInput is start -> submit -> last -> end: submit calls addTodo into list-manager, which
// calls todo-list-access and then publishes.
func chainInput(last Node) Input {
	in := todomvcInput(Diagram{UseCaseID: "uc", Title: "t",
		Nodes: []Node{{ID: "start", Kind: "start"}, {ID: "submit", Kind: "action", LinkedActorID: "team-agent"}, last, {ID: "end", Kind: "end"}},
		Edges: []Edge{{From: "start", To: "submit"}, {From: "submit", To: last.ID}, {From: last.ID, To: "end"}},
	}, []Step{step("submit",
		Call{From: "team-agent", To: "list-manager", Label: "addTodo"},
		Call{From: "list-manager", To: "todo-list-access", Label: "recordTodo"},
		Call{From: "list-manager", To: "message-bus", Label: "publish"})})
	return in
}

// A node's own observations may sit on the nested callee that performs it; a later node with no
// performer does not inherit the ResourceAccess that only touched its resource.
func TestDerive_PerformerOwnNestedCallerKeepsItsOwnObservation(t *testing.T) {
	in := returnVisit()
	in.Diagrams[0].Nodes = append(in.Diagrams[0].Nodes, Node{ID: "n", Kind: "note", Label: "read in order", Anchor: "recall-view"})
	s := scenarioThrough(t, must(Derive(in)), "shows-list")
	if h := stimulusOf(t, s, "todolistaccess.recallList").Hints; !slices.Equal(h, []string{"read in order"}) {
		t.Errorf("recallList hints = %v", h)
	}
	// recall-view is itself an inferred output (its step reaches the store); shows-list is not on it
	if got := outputNodes(stimulusOf(t, s, "todolistaccess.recallList").Outcome); !slices.Equal(got, []string{"recall-view"}) {
		t.Errorf("recallList outputs = %v, want [recall-view]", got)
	}
}

// onlyContracts keeps just the named contracts: bottom-up construction builds the
// component under test before its Manager's (and the others') contract exists.
func onlyContracts(in Input, keep ...string) Input {
	kept := map[string]Contract{}
	for _, k := range keep {
		kept[k] = in.Contracts[k]
	}
	in.Contracts = kept
	return in
}

// T1/T2 as RUN-044 built them: only message-bus has a contract, so list-manager is known
// only from the calls it makes. Its replies must not land on the bus's stimuli.
func TestDerive_PerformerUncontractedManagerOwnsItsReplies(t *testing.T) {
	for name, in := range map[string]Input{
		"agent-captures-a-todo": onlyContracts(agentCaptures(), "message-bus"),
		"return-visit":          onlyContracts(returnVisit(), "message-bus"),
	} {
		t.Run(name, func(t *testing.T) {
			bus := ForComponent(must(Derive(in)), "messageBus")
			if len(bus) == 0 {
				t.Fatal("message-bus receives no scenario")
			}
			for _, p := range bus {
				for _, st := range p.Stimuli {
					if len(st.ExpectedOutputs)+len(st.ExpectedStates)+len(st.Hints) != 0 {
						t.Errorf("%s: bus stimulus %s carries %+v", p.ID, target(st), st.Outcome)
					}
				}
			}
		})
	}
}

// With the front-door clients contracted too, the Manager's reply attaches to the client
// stimulus that reaches it (through the uncontracted Manager), not to the bus.
func TestDerive_PerformerUncontractedManagerReplyReachesFrontDoor(t *testing.T) {
	in := onlyContracts(returnVisit(), "message-bus", "web-app", "mcp-app")
	s := scenarioThrough(t, must(Derive(in)), "told-refused")
	if sub := stimulusOf(t, s, "messagebus.subscribe"); len(sub.ExpectedOutputs) != 0 {
		t.Errorf("subscribe carries %+v", sub.Outcome)
	}
	// the latest front door that reaches the Manager takes it (the alt group's last client)
	if got := outputNodes(stimulusOf(t, s, "mcpapp.").Outcome); !slices.Contains(got, "told-refused") {
		t.Errorf("mcp-app outputs = %v, want told-refused", got)
	}
}

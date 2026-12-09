package scenario

import (
	"reflect"
	"slices"
	"testing"
)

// altClientsInput is one act of team-member through two alternative Clients (alt s1) into one Manager
// (alt s2), then a reply to the member: todomvc's n1a/n2 shape. webFirst draws the web app's calls first
// in each group. Every component has a contract; a test deletes the one it wants missing.
func altClientsInput(webFirst bool) Input {
	nodes := []Node{
		{ID: "start", Kind: "start"},
		{ID: "n1a", Kind: "action", LinkedActorID: "team-member"},
		{ID: "n2", Kind: "action", RoleName: "list-manager"},
		{ID: "n3", Kind: "sendSignal", LinkedActorID: "team-member", RoleName: "team-member"},
		{ID: "end", Kind: "end"},
	}
	var edges []Edge
	for i := 1; i < len(nodes); i++ {
		edges = append(edges, Edge{From: nodes[i-1].ID, To: nodes[i].ID})
	}
	acts := []Call{
		{From: "team-member", To: "web-app", Alt: "s1", Label: "AddTodo | DiscardTodo — performs one list action"},
		{From: "team-member", To: "mcp-app", Alt: "s1", Label: "AddTodo | DiscardTodo — performs one list action"},
	}
	calls := []Call{
		{From: "web-app", To: "list-manager", Alt: "s2", Label: "addTodo | discardTodo — one list change"},
		{From: "mcp-app", To: "list-manager", Alt: "s2", Label: "addTodo | discardTodo — one list change"},
	}
	if !webFirst {
		slices.Reverse(acts)
		slices.Reverse(calls)
	}
	ops := []Op{{Name: "AddTodo"}, {Name: "DiscardTodo"}}
	return Input{
		Diagrams: []Diagram{{UseCaseID: "uc", Title: "t", Nodes: nodes, Edges: edges}},
		Views:    []View{{UseCaseID: "uc", Steps: []Step{{NodeID: "n1a", Calls: acts}, {NodeID: "n2", Calls: calls}}}},
		Actors:   map[string]bool{"team-member": true},
		Contracts: map[string]Contract{
			"webApp":      {Component: "webApp", Client: true, Ops: ops},
			"mcpApp":      {Component: "mcpApp", Client: true, Ops: ops},
			"listManager": {Component: "listManager", Interface: "IListManager", Ops: ops},
		},
	}
}

// A Client in an alternative group stays the stimulus target at its own node whether or not it has a
// contract, its op read from the drawn label; the Manager call behind it stays a component call, so the
// reply is the alternative Clients' to observe, and the contracted Client's projection does not depend on
// whether its sibling has a contract yet.
func TestDerive_AltClientWithoutContractStaysItsOwnTarget(t *testing.T) {
	for _, webFirst := range []bool{true, false} {
		full := must(Derive(altClientsInput(webFirst)))
		partial := altClientsInput(webFirst)
		delete(partial.Contracts, "webApp")
		got := must(Derive(partial))
		if len(got) != 1 {
			t.Fatalf("webFirst=%v: want one scenario, got %+v", webFirst, got)
		}
		var mgr, web []Stimulus
		for _, st := range got[0].Stimuli {
			switch st.Input.To {
			case "listmanager":
				mgr = append(mgr, st)
			case "webapp":
				web = append(web, st)
			}
		}
		if len(web) != 2 || web[0].Node != "n1a" || web[0].Input.Kind != "action" || web[0].Input.Op != "AddTodo" || web[1].Input.Op != "DiscardTodo" {
			t.Errorf("webFirst=%v: the uncontracted web app must keep one action stimulus per drawn op at n1a, got %+v", webFirst, web)
		}
		for _, st := range web {
			if len(st.Replies) != 1 || st.Replies[0].Node != "n3" || !st.Replies[0].Final {
				t.Errorf("webFirst=%v: web app stimulus %+v must be told n3", webFirst, st)
			}
		}
		if len(mgr) != 2 {
			t.Fatalf("webFirst=%v: want two manager stimuli, got %+v", webFirst, mgr)
		}
		for _, st := range mgr {
			if st.Input.Kind != "call" || len(st.Replies) != 0 || st.Input.Actor != "team-member" || !slices.Equal(st.Input.ViaActors, []string{"team-member"}) {
				t.Errorf("webFirst=%v: the manager stimulus must stay a component call of team-member's chain with no replies, got %+v", webFirst, st)
			}
		}
		for _, comp := range []string{"mcpApp", "listManager"} {
			client := comp == "mcpApp"
			if a, b := ForComponentAs(full, comp, client), ForComponentAs(got, comp, client); !reflect.DeepEqual(a, b) {
				t.Errorf("webFirst=%v: %s's projection moves with the web app's contract:\nwith    %+v\nwithout %+v", webFirst, comp, a, b)
			}
		}
	}
}

// A view's alternative Client is its own target at every actor call into it, not only the alternative
// group's: after the alt group at n1a, a plain act through the web app at n4 still opens the web app's
// stimulus, told n6, and its Manager call at n5 stays a component call, with or without the web app's
// contract.
func TestDerive_AltClientIsItsOwnTargetAtAPlainCallToo(t *testing.T) {
	in := altClientsInput(true)
	d := &in.Diagrams[0]
	d.Nodes = append(d.Nodes[:4],
		Node{ID: "n4", Kind: "action", LinkedActorID: "team-member"},
		Node{ID: "n5", Kind: "action", RoleName: "list-manager"},
		Node{ID: "n6", Kind: "sendSignal", LinkedActorID: "team-member", RoleName: "team-member"},
		Node{ID: "end", Kind: "end"},
	)
	d.Edges = nil
	for i := 1; i < len(d.Nodes); i++ {
		d.Edges = append(d.Edges, Edge{From: d.Nodes[i-1].ID, To: d.Nodes[i].ID})
	}
	in.Views[0].Steps = append(in.Views[0].Steps,
		Step{NodeID: "n4", Calls: []Call{{From: "team-member", To: "web-app", Label: "AddTodo — again"}}},
		Step{NodeID: "n5", Calls: []Call{{From: "web-app", To: "list-manager", Label: "addTodo — again"}}},
	)
	later := func(in Input) []Stimulus {
		got := must(Derive(in))
		if len(got) != 1 {
			t.Fatalf("want one scenario, got %+v", got)
		}
		var out []Stimulus
		for _, st := range got[0].Stimuli {
			if st.Node == "n4" || st.Node == "n5" {
				st.Seq = 0
				out = append(out, st)
			}
		}
		return out
	}
	full := later(in)
	delete(in.Contracts, "webApp")
	partial := later(in)
	if len(partial) != 2 || partial[0].Input.To != "webapp" || partial[0].Input.Kind != "action" || partial[0].Input.Op != "AddTodo" ||
		len(partial[0].Replies) != 1 || partial[0].Replies[0].Node != "n6" {
		t.Fatalf("the uncontracted web app must be the act's target at n4, told n6, got %+v", partial)
	}
	if partial[1].Input.To != "listmanager" || partial[1].Input.Kind != "call" || len(partial[1].Replies) != 0 {
		t.Errorf("the Manager call at n5 must stay a component call, got %+v", partial[1])
	}
	if !reflect.DeepEqual(full, partial) {
		t.Errorf("n4/n5 move with the web app's contract:\nwith    %+v\nwithout %+v", full, partial)
	}
}

// An uncontracted alternative Client whose label is prose draws no op: it keeps one stimulus with Op "",
// still told the reply, so the reply is not handed to the Manager call behind it.
func TestDerive_UncontractedAltClientWithProseLabel(t *testing.T) {
	in := altClientsInput(true)
	in.Views[0].Steps[0].Calls[0].Label = "performs one list action"
	delete(in.Contracts, "webApp")
	got := must(Derive(in))
	var web []Stimulus
	for _, st := range got[0].Stimuli {
		if st.Input.To == "webapp" {
			web = append(web, st)
		}
		if st.Input.To == "listmanager" && (st.Input.Kind != "call" || len(st.Replies) != 0) {
			t.Errorf("the Manager stimulus must stay a component call with no replies, got %+v", st)
		}
	}
	if len(web) != 1 || web[0].Input.Op != "" || web[0].Input.Kind != "action" || len(web[0].Replies) != 1 || web[0].Replies[0].Node != "n3" {
		t.Errorf("want one op-less web app stimulus at n1a told n3, got %+v", web)
	}
}

// The uncontracted alternative Client's stimuli are unaddressed until it has a contract: one
// SCN-UNADDRESSED per (scenario, target), at the first node reaching it, naming the target. A further
// call into it on the same path (here a plain act at n4) restates that defect, word for word.
func TestDerive_UncontractedAltClientIsOneUnaddressedProblem(t *testing.T) {
	in := altClientsInput(true)
	delete(in.Contracts, "webApp")
	want := Problem{UseCase: "uc", Scenario: "uc-P1", Node: "n1a", Code: ProblemUnaddressed,
		Message: "input stimuli into webapp name a component with no contract; no component test receives them"}
	if r := must2(DeriveReport(in)); !reflect.DeepEqual(r.Problems, []Problem{want}) {
		t.Errorf("got %+v, want only %+v", r.Problems, want)
	}
	d := &in.Diagrams[0]
	d.Nodes = append(d.Nodes[:4], Node{ID: "n4", Kind: "action", LinkedActorID: "team-member"}, Node{ID: "end", Kind: "end"})
	d.Edges = append(d.Edges[:3], Edge{From: "n3", To: "n4"}, Edge{From: "n4", To: "end"})
	in.Views[0].Steps = append(in.Views[0].Steps, Step{NodeID: "n4", Calls: []Call{{From: "team-member", To: "web-app", Label: "ReadList"}}})
	if r := must2(DeriveReport(in)); !reflect.DeepEqual(r.Problems, []Problem{want}) {
		t.Errorf("with a further call into the web app: got %+v, want only %+v", r.Problems, want)
	}
}

// An uncontracted Client no actor calls in an alternative group still passes through (RUN-040): the Manager call
// it makes is the actor's stimulus, so the reply is not lost.
func TestDerive_UncontractedClientOutsideAltGroupPassesThrough(t *testing.T) {
	in := altClientsInput(true)
	in.Views[0].Steps[0].Calls = in.Views[0].Steps[0].Calls[:1]
	in.Views[0].Steps[1].Calls = in.Views[0].Steps[1].Calls[:1]
	in.Views[0].Steps[0].Calls[0].Alt = ""
	in.Views[0].Steps[1].Calls[0].Alt = ""
	delete(in.Contracts, "webApp")
	got := must(Derive(in))
	if len(got) != 1 || len(got[0].Stimuli) != 3 || got[0].Stimuli[0].Input.To != "" {
		t.Fatalf("want one scenario: the act's unaddressed input, then two manager stimuli, got %+v", got)
	}
	for _, st := range got[0].Stimuli[1:] {
		if st.Input.To != "listmanager" || st.Input.Kind != "action" || len(st.Replies) != 1 {
			t.Errorf("the manager stimulus must be the actor's, told n3, got %+v", st)
		}
	}
}

// Two uncontracted alternative Clients are two defects, one per target: with both the web app's and the
// MCP app's contracts deleted, the scenario's SCN-UNADDRESSED problems name each target once, at the node
// first reaching it, in stimulus order (the collapse is per (scenario, target), never per scenario).
func TestDerive_TwoUncontractedAltClientsAreTwoUnaddressedProblems(t *testing.T) {
	for _, webFirst := range []bool{true, false} {
		in := altClientsInput(webFirst)
		delete(in.Contracts, "webApp")
		delete(in.Contracts, "mcpApp")
		problem := func(target string) Problem {
			return Problem{UseCase: "uc", Scenario: "uc-P1", Node: "n1a", Code: ProblemUnaddressed,
				Message: "input stimuli into " + target + " name a component with no contract; no component test receives them"}
		}
		want := []Problem{problem("webapp"), problem("mcpapp")}
		if !webFirst {
			slices.Reverse(want)
		}
		var got []Problem
		for _, p := range must2(DeriveReport(in)).Problems {
			if p.Code == ProblemUnaddressed {
				got = append(got, p)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("webFirst=%v: got %+v, want %+v", webFirst, got, want)
		}
	}
}

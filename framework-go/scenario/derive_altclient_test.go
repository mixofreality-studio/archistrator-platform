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

// Outside an alternative group an uncontracted Client still passes through (RUN-040): the Manager call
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

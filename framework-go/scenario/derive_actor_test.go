package scenario

import (
	"slices"
	"testing"
)

// actorInput is one diagram, start -> nodes... -> end, over two clients, a manager and an engine.
func actorInput(nodes []Node, steps []Step) Input {
	all := append(append([]Node{{ID: "start", Kind: "start"}}, nodes...), Node{ID: "end", Kind: "end"})
	var edges []Edge
	for i := 1; i < len(all); i++ {
		edges = append(edges, Edge{From: all[i-1].ID, To: all[i].ID})
	}
	contracts := map[string]Contract{}
	for _, id := range []string{"webApp", "hostedToolApp", "todoListManager", "permittingEngine"} {
		contracts[id] = Contract{Component: id}
	}
	return Input{
		Diagrams:  []Diagram{{UseCaseID: "uc", Title: "t", Nodes: all, Edges: edges}},
		Views:     []View{{UseCaseID: "uc", Steps: steps}},
		Actors:    map[string]bool{"team-member": true, "agent": true},
		Contracts: contracts,
	}
}

type wantActor struct {
	to    string
	actor string
	via   []string
}

func assertActors(t *testing.T, in Input, want []wantActor) {
	t.Helper()
	all := must(Derive(in))
	if len(all) != 1 || len(all[0].Stimuli) != len(want) {
		t.Fatalf("want one scenario of %d stimuli, got %+v", len(want), all)
	}
	for i, w := range want {
		got := all[0].Stimuli[i].Input
		if got.To != w.to || got.Actor != w.actor || !slices.Equal(got.ViaActors, w.via) {
			t.Errorf("stimulus %d: to=%s actor=%q viaActors=%q, want to=%s actor=%q viaActors=%q", i+1, got.To, got.Actor, got.ViaActors, w.to, w.actor, w.via)
		}
	}
}

var submit = Node{ID: "submit", Kind: "action", LinkedActorID: "team-member"}

// A manager stimulus reached through a client action carries the actor, whether the client was
// called on the same node or an earlier one, and a later Engine call inherits it.
func TestDerive_ActorThroughClient(t *testing.T) {
	want := []wantActor{
		{to: "webapp", actor: "team-member"},
		{to: "todolistmanager", actor: "team-member"},
		{to: "permittingengine", actor: "team-member"},
	}
	record := Node{ID: "record", Kind: "action"}
	engine := Call{From: "todo-list-manager", To: "permitting-engine"}
	assertActors(t, actorInput([]Node{submit, record}, []Step{
		{NodeID: "submit", Calls: []Call{{From: "team-member", To: "web-app"}, {From: "web-app", To: "todo-list-manager"}}},
		{NodeID: "record", Calls: []Call{engine}},
	}), want)
	assertActors(t, actorInput([]Node{submit, record}, []Step{
		{NodeID: "submit", Calls: []Call{{From: "team-member", To: "web-app"}}},
		{NodeID: "record", Calls: []Call{{From: "web-app", To: "todo-list-manager"}, engine}},
	}), want)
}

// RUN-041: one actor, alternative clients, one collapsed manager stimulus.
func TestDerive_ActorThroughAlternativeClients(t *testing.T) {
	assertActors(t, actorInput([]Node{submit}, []Step{{NodeID: "submit", Calls: []Call{
		{From: "team-member", To: "web-app", Alt: "s1"},
		{From: "team-member", To: "hosted-tool-app", Alt: "s1"},
		{From: "web-app", To: "todo-list-manager", Alt: "s2"},
		{From: "hosted-tool-app", To: "todo-list-manager", Alt: "s2"},
	}}}), []wantActor{
		{to: "webapp", actor: "team-member"},
		{to: "hostedtoolapp", actor: "team-member"},
		{to: "todolistmanager", actor: "team-member", via: []string{"team-member"}},
	})
}

// Two actors through two clients collapsed give both, and a later Engine call inherits both.
func TestDerive_TwoActorsThroughAlternativeClients(t *testing.T) {
	assertActors(t, actorInput([]Node{submit}, []Step{{NodeID: "submit", Calls: []Call{
		{From: "team-member", To: "web-app", Alt: "s1"},
		{From: "agent", To: "hosted-tool-app", Alt: "s1"},
		{From: "web-app", To: "todo-list-manager", Alt: "s2"},
		{From: "hosted-tool-app", To: "todo-list-manager", Alt: "s2"},
		{From: "todo-list-manager", To: "permitting-engine"},
	}}}), []wantActor{
		{to: "webapp", actor: "team-member"},
		{to: "hostedtoolapp", actor: "agent"},
		{to: "todolistmanager", actor: "team-member", via: []string{"team-member", "agent"}},
		{to: "permittingengine", actor: "team-member", via: []string{"team-member", "agent"}},
	})
}

// A chain a time event opens, with no call into its first component, has no actor.
func TestDerive_TimeEventChainHasNoActor(t *testing.T) {
	assertActors(t, actorInput([]Node{{ID: "tick", Kind: "timeEvent", RoleName: "todo-list-manager"}, {ID: "work", Kind: "action"}}, []Step{
		{NodeID: "work", Calls: []Call{{From: "todo-list-manager", To: "permitting-engine"}}},
	}), []wantActor{{to: "todolistmanager"}, {to: "permittingengine"}})
}

// RUN-040: the clients have no service contract, so the actor's call into web-app opens no
// stimulus; the manager stimulus still carries the actor, from the node's lane.
func TestDerive_ActorFromLaneWhenClientHasNoContract(t *testing.T) {
	in := actorInput([]Node{submit}, []Step{{NodeID: "submit", Calls: []Call{
		{From: "team-member", To: "web-app"}, {From: "web-app", To: "todo-list-manager"}}}})
	delete(in.Contracts, "webApp")
	delete(in.Contracts, "hostedToolApp")
	assertActors(t, in, []wantActor{{to: "todolistmanager", actor: "team-member"}})
}

// RUN-040: a decision node that records no actor and calls a manager through a contract-less
// client takes the actor of the nearest preceding actor-originated stimulus.
func TestDerive_ActorFromEarlierStimulusAtActorlessDecision(t *testing.T) {
	in := actorInput([]Node{submit, {ID: "blank", Kind: "decision"}}, []Step{
		{NodeID: "submit", Calls: []Call{{From: "team-member", To: "web-app"}}},
		{NodeID: "blank", Calls: []Call{{From: "web-app", To: "todo-list-manager"}}},
	})
	delete(in.Contracts, "webApp")
	delete(in.Contracts, "hostedToolApp")
	assertActors(t, in, []wantActor{{to: "", actor: "team-member"}, {to: "todolistmanager", actor: "team-member"}})
}

// A reply belongs to the visit that reached it. A loop that revisits an actor stimulus
// (ask -> told -> decide -> ask ...) tells the actor again at the second visit; that
// reply attaches to the second visit's stimulus only, never to the first's.
func TestDerive_ReplyAttachesToItsOwnVisit(t *testing.T) {
	nodes := []Node{
		{ID: "start", Kind: "start"},
		{ID: "ask", Kind: "action", LinkedActorID: "team-member"},
		{ID: "told", Kind: "sendSignal", LinkedActorID: "team-member", RoleName: "Member"},
		{ID: "decide", Kind: "decision"},
		{ID: "end", Kind: "end"},
	}
	edges := []Edge{
		{From: "start", To: "ask"}, {From: "ask", To: "told"}, {From: "told", To: "decide"},
		{From: "decide", To: "ask", Guard: "again"}, {From: "decide", To: "end", Guard: "done"},
	}
	in := Input{
		Diagrams:  []Diagram{{UseCaseID: "uc", Title: "t", Nodes: nodes, Edges: edges}},
		Views:     []View{{UseCaseID: "uc", Steps: []Step{{NodeID: "ask", Calls: []Call{{From: "team-member", To: "web-app"}}}}}},
		Actors:    map[string]bool{"team-member": true},
		Contracts: map[string]Contract{"webApp": {Component: "webApp"}},
	}
	var looped *Scenario
	all := must(Derive(in))
	for i := range all {
		if slices.Equal(all[i].Path, []string{"start", "ask", "told", "decide", "ask", "told", "decide", "end"}) {
			looped = &all[i]
		}
	}
	if looped == nil {
		t.Fatalf("no looping scenario among %+v", all)
	}
	if len(looped.Stimuli) != 2 {
		t.Fatalf("want 2 stimuli (one per visit of ask), got %+v", looped.Stimuli)
	}
	for i, st := range looped.Stimuli {
		if len(st.Replies) != 1 || st.Replies[0].Node != "told" {
			t.Errorf("visit %d stimulus Replies = %+v, want exactly one reply at told", i+1, st.Replies)
		}
	}
}

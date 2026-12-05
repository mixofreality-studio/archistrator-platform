package methodcheck

import "testing"

// ISSUE-PLAT-UC-EACH-ACTOR-DOOR: UC-ACTOR-DOOR passed a use case whose declared actors were
// not all served, as long as any one of them was. UC-ACTOR-UNSERVED asks it of each.

func servedByTeamMember(t *testing.T) (*UseCase, CoreUseCases) {
	t.Helper()
	c := run024CoreUseCases(t)
	uc := useCaseByID(t, &c, "remove-a-todo")
	linkActorNodes(uc, "team-member", "Team member", "a1")
	return uc, c
}

// asHuman makes the use case's second actor a human (an agent is asked only for an outcome).
func asHuman(uc *UseCase) {
	for i := range uc.Actors {
		if uc.Actors[i].ID == "team-agent" {
			uc.Actors[i].Role, uc.Actors[i].Kind = "Reviewer", ""
		}
	}
}

func TestUCActorUnserved_FiresForADeclaredHumanActorWithNoDoor(t *testing.T) {
	uc, c := servedByTeamMember(t)
	asHuman(uc)
	m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved)
	if !anyContains(m, "remove-a-todo declares actor team-agent but no node is linked to it") {
		t.Fatalf("team-agent has no door: %v", m)
	}
	if anyContains(m, "declares actor team-member") {
		t.Fatalf("team-member acts and must not be named a no-door actor: %v", m)
	}
}

func TestUCActorUnserved_FiresForAnActorWithADoorButNoOutcome(t *testing.T) {
	uc, c := servedByTeamMember(t)
	asHuman(uc)
	linkActorNodes(uc, "team-agent", "Reviewer", "a2")
	m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved)
	if !anyContains(m, "actor team-agent is shown no outcome") {
		t.Fatalf("team-agent acts and is told nothing: %v", m)
	}
}

func TestUCActorUnserved_PassesWhenEveryActorHasDoorAndOutcome(t *testing.T) {
	uc, c := servedByTeamMember(t)
	linkActorNodes(uc, "team-agent", "Team agent", "a2")
	uc.Activity.Nodes = append(uc.Activity.Nodes,
		ActivityNode{ID: "sigm", Kind: kindSendSignal, Label: "member told", LinkedActorID: "team-member"},
		ActivityNode{ID: "siga", Kind: kindSendSignal, Label: "agent told", LinkedActorID: "team-agent"})
	if m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved); len(m) != 0 {
		t.Fatalf("both actors have a door and an outcome: %v", m)
	}
}

func TestUCActorUnserved_SkipsUseCasesNobodyInitiates(t *testing.T) {
	uc, c := servedByTeamMember(t)
	uc.Trigger = triggerTimer
	if m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved); anyContains(m, "remove-a-todo") {
		t.Fatalf("a timer use case is exempt: %v", m)
	}
}

func TestUCActorUnserved_LeavesAnActorlessDiagramToActorDoor(t *testing.T) {
	c := run024CoreUseCases(t)
	if m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved); anyContains(m, "remove-a-todo") {
		t.Fatalf("UC-ACTOR-DOOR owns the no-actor-node case: %v", m)
	}
}

func TestUCActorUnserved_ExemptsASystemActorAndStillOwesAnAgentAnOutcome(t *testing.T) {
	uc, c := servedByTeamMember(t)
	uc.Activity.Nodes = append(uc.Activity.Nodes,
		ActivityNode{ID: "sigm", Kind: kindSendSignal, Label: "member told", LinkedActorID: "team-member"})
	for i := range uc.Actors {
		if uc.Actors[i].ID == "team-agent" {
			uc.Actors[i].Kind = actorKindSystem
		}
	}
	if m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved); anyContains(m, "remove-a-todo") {
		t.Fatalf("a system actor is a lane, not a participant: %v", m)
	}
	for i := range uc.Actors {
		if uc.Actors[i].ID == "team-agent" {
			uc.Actors[i].Kind = "agent"
		}
	}
	if m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved); !anyContains(m, "actor team-agent is shown no outcome") {
		t.Fatalf("an agent actor is still owed an outcome: %v", m)
	}
}

func TestUCActorUnserved_AnAgentIsAskedOnlyForItsOutcome(t *testing.T) {
	uc, c := servedByTeamMember(t)
	m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved)
	if anyContains(m, "no node is linked") || !anyContains(m, "actor team-agent is shown no outcome") {
		t.Fatalf("an agent enters through its principal's act, so only its outcome is missing: %v", m)
	}
	uc.Activity.Nodes = append(uc.Activity.Nodes,
		ActivityNode{ID: "sigm", Kind: kindSendSignal, LinkedActorID: "team-member"},
		ActivityNode{ID: "siga", Kind: kindSendSignal, LinkedActorID: "team-agent"})
	if m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved); len(m) != 0 {
		t.Fatalf("the agent is told its outcome: %v", m)
	}
}

// UC-ACTOR-UNSERVED's outcome half is a reply: a sendSignal linked to the actor. An
// action, an accepted event or a note linked to it, or a reply linked to another actor,
// leaves the actor unserved.
func TestUC_ActorUnserved_ReplyToActor(t *testing.T) {
	notReplies := map[string]ActivityNode{
		"action in its lane":     {ID: "x", Kind: nodeAction, Label: "shown", RoleName: "Team agent", LinkedActorID: "team-agent"},
		"acceptEvent":            {ID: "x", Kind: kindAcceptEvent, Label: "shown", LinkedActorID: "team-agent"},
		"note in its lane":       {ID: "x", Kind: kindNote, Label: "shown", RoleName: "Team agent", LinkedActorID: "team-agent"},
		"reply to another actor": {ID: "x", Kind: kindSendSignal, Label: "shown", LinkedActorID: "team-member"},
		"unlinked reply in lane": {ID: "x", Kind: kindSendSignal, Label: "shown", RoleName: "Team agent"},
	}
	for name, n := range notReplies {
		uc, c := servedByTeamMember(t)
		uc.Activity.Nodes = append(uc.Activity.Nodes, ActivityNode{ID: "sigm", Kind: kindSendSignal, LinkedActorID: "team-member"}, n)
		m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved)
		if len(m) != 1 || !anyContains(m, "actor team-agent is shown no outcome") {
			t.Errorf("%s is not a reply to team-agent (want exactly 1 finding): %v", name, m)
		}
	}
	uc, c := servedByTeamMember(t)
	uc.Activity.Nodes = append(uc.Activity.Nodes,
		ActivityNode{ID: "sigm", Kind: kindSendSignal, LinkedActorID: "team-member"},
		ActivityNode{ID: "siga", Kind: kindSendSignal, Label: "agent told", RoleName: "Elsewhere", LinkedActorID: "team-agent"})
	if m := messagesFor(ucSlotPathFindings(c), ruleUCActorUnserved); len(m) != 0 {
		t.Fatalf("a sendSignal linked to the actor serves it, in whatever lane: %v", m)
	}
}

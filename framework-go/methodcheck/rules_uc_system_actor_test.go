package methodcheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// webhookDesign is a use case a partner system enters by a webhook into the machine Client api, with a
// browser Client web the person uses beside it.
func webhookDesign(partnerKind, partnerCallsInto string, linkPartner bool) (CoreUseCases, System) {
	linked := ""
	if linkPartner {
		linked = "partner"
	}
	uc := UseCase{ID: "hook", Trigger: triggerClientAction, Actors: []Actor{
		{ID: "member", Role: "Member"}, {ID: "partner", Role: "Partner", Kind: partnerKind},
	}, Activity: &ActivityDiagram{Nodes: []ActivityNode{
		{ID: "s", Kind: "start"},
		{ID: "e", Kind: "acceptEvent", Label: "partner posts", RoleName: "Partner", LinkedActorID: linked},
		{ID: "x", Kind: "end"},
	}}}
	s := System{
		Components: []Component{
			{ID: "web", Kind: kindClient, Surface: SurfaceWeb},
			{ID: "api", Kind: kindClient, Surface: SurfaceREST},
			{ID: "mgr", Kind: kindManager},
		},
		DynamicViews: []DynamicView{{UseCaseID: "hook", Key: "hook", Steps: []CallStep{{ActivityNodeID: "e", Calls: []TraceCall{
			{From: "partner", To: partnerCallsInto, Mode: "sync", Label: "Post"},
			{From: partnerCallsInto, To: "mgr", Mode: "sync", Label: "Post"},
		}}}}},
	}
	return CoreUseCases{Decisions: []UseCaseDecision{{UseCase: uc}}}, s
}

func TestUCSystemActor(t *testing.T) {
	for _, tc := range []struct {
		name, kind, into string
		linked           bool
		want             int
		says             string
	}{
		{"a webhook into a machine Client is a system", actorKindSystem, "api", false, 0, ""},
		{"a linked system actor", actorKindSystem, "api", true, 1, `links node "e"`},
		{"a system actor calling a browser", actorKindSystem, "web", false, 1, "browser surface web"},
		{"both faults", actorKindSystem, "web", true, 2, ""},
		{"a person may be linked and use a browser", "", "web", true, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s := webhookDesign(tc.kind, tc.into, tc.linked)
			m := messagesFor(systemActorFindings(c, s), ruleUCSystemActor)
			if len(m) != tc.want || (tc.says != "" && !anyContains(m, tc.says)) {
				t.Fatalf("UC-SYSTEM-ACTOR = %v, want %d saying %q", m, tc.want, tc.says)
			}
		})
	}
}

// A reply addressed to a system actor (a sendSignal linked to it) is an outbound notification, not a lane
// link: it passes; an act linked to it still fires.
func TestUCSystemActor_ReplyMayAddressASystem(t *testing.T) {
	c, s := webhookDesign(actorKindSystem, "api", false)
	uc := &c.Decisions[0].UseCase
	uc.Activity.Nodes = append(uc.Activity.Nodes, ActivityNode{ID: "told", Kind: kindSendSignal, Label: "partner notified", LinkedActorID: "partner"})
	if m := messagesFor(systemActorFindings(c, s), ruleUCSystemActor); len(m) != 0 {
		t.Fatalf("a reply addressed to a system: UC-SYSTEM-ACTOR = %v, want none", m)
	}
	uc.Activity.Nodes = append(uc.Activity.Nodes, ActivityNode{ID: "act", Kind: "action", Label: "partner acts", LinkedActorID: "partner"})
	if m := messagesFor(systemActorFindings(c, s), ruleUCSystemActor); len(m) != 1 || !anyContains(m, `links node "act"`) {
		t.Fatalf("an act linked to a system: UC-SYSTEM-ACTOR = %v, want one naming act", m)
	}
}

// The reviewer's flip: todomvc's Team Member declared kind "system" escapes UC-ACTOR-UNSERVED and
// UC-OUTCOME-AT-ASKING-SURFACE, and UC-SYSTEM-ACTOR refuses it (a linked node, a browser Client).
func TestUCSystemActor_TodomvcTeamMemberMarkedSystem(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "framework-go-conformance", "testdata", "todomvc", "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := DecodeProject(raw)
	if err != nil {
		t.Fatal(err)
	}
	if fs, err := ValidateProject(p, ValidateOptions{SupportedSurfaces: Surfaces()}); err != nil || len(messagesFor(fs, ruleUCSystemActor)) != 0 {
		t.Fatalf("todomvc as recorded: err %v, UC-SYSTEM-ACTOR %v", err, messagesFor(fs, ruleUCSystemActor))
	}
	for k, s := range p.Slots {
		if s.Kind != 4 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(s.Model, &m); err != nil {
			t.Fatal(err)
		}
		for _, d := range m["decisions"].([]any) {
			for _, a := range d.(map[string]any)["useCase"].(map[string]any)["actors"].([]any) {
				if a := a.(map[string]any); a["id"] == "team-member" {
					a["kind"] = actorKindSystem
				}
			}
		}
		if s.Model, err = json.Marshal(m); err != nil {
			t.Fatal(err)
		}
		p.Slots[k] = s
	}
	fs, err := ValidateProject(p, ValidateOptions{SupportedSurfaces: Surfaces()})
	if err != nil {
		t.Fatal(err)
	}
	m := messagesFor(fs, ruleUCSystemActor)
	if !anyContains(m, "team-member") || !anyContains(m, "links node") || !anyContains(m, "browser surface") {
		t.Fatalf("UC-SYSTEM-ACTOR = %v, want team-member refused for a linked node and a browser surface", m)
	}
}

package testplan

import (
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// UITargets judges UI fills as Check's VALUE/ui-target does: elements of the surface's design, with a role
// the action acts on, a count only of a repeating element; an acceptance step's own surface by contract.
func TestUITargets_JudgesAsTheValuePhase(t *testing.T) {
	p := loadProjectFile(t, todomvcPath)
	action := func(raw string) Fill {
		a, err := methodcheck.UnmarshalUIAction([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return UIActions{Items: []methodcheck.UIAction{a}}
	}
	shown := func(raw string) Fill {
		o, err := methodcheck.UnmarshalUIObservable([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return UIObservations{Items: []methodcheck.UIObservable{o}}
	}
	web := UITargets(p, "todoWebApp")
	acceptance := UITargets(p, AcceptanceKey)
	cases := []struct {
		name     string
		judge    UIJudge
		contract string
		fill     Fill
		ok       bool
	}{
		{"a fill of the design's text box", web, "", action(`{"kind":"fill","model":{"target":{"element":"new-todo-input"},"value":"x"}}`), true},
		{"an element the design lacks", web, "", action(`{"kind":"click","model":{"target":{"element":"nope"}}}`), false},
		{"a fill of an element that is no text box", web, "", action(`{"kind":"fill","model":{"target":{"element":"items-left"},"value":"x"}}`), false},
		{"a text the design shows", web, "", shown(`{"kind":"text","model":{"target":{"element":"items-left"},"text":"1 item left"}}`), true},
		{"a count of an element that does not repeat", web, "", shown(`{"kind":"count","model":{"target":{"element":"page-title"},"n":1}}`), false},
		{"no action", web, "", UIActions{}, false},
		{"no UI fill", web, "", Succeeds{}, false},
		{"an acceptance step on the web app", acceptance, "todoWebApp", shown(`{"kind":"text","model":{"target":{"element":"items-left"},"text":"1 item left"}}`), true},
		{"an acceptance step on a surface with no design", acceptance, "todoApi", shown(`{"kind":"text","model":{"target":{"element":"items-left"},"text":"1 item left"}}`), false},
	}
	for _, c := range cases {
		if err := c.judge(c.contract, c.fill); (err == nil) != c.ok {
			t.Errorf("%s: %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

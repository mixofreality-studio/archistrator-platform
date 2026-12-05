package methodcheck

import (
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// OperationReadOnly classifies an op as a read by its layer and name, and LabelOpNames reads the ops a
// dynamic-view label names.

func TestOperationReadOnly(t *testing.T) {
	verbs := []string{"Get", "Read", "List", "Query", "Observe", "Retrieve", "Fetch", "Describe"}
	for _, layer := range []string{"resourceaccess", "utility", "manager", "client", "ResourceAccess", "engine"} {
		for _, v := range verbs {
			if !OperationReadOnly(layer, v+"Thing") {
				t.Errorf("%s %sThing want read-only", layer, v)
			}
		}
	}
	cases := []struct {
		layer, op string
		want      bool
	}{
		{"resourceaccess", "RecallList", true},
		{"ResourceAccess", "RecallList", true},
		{"utility", "RecallList", false},
		{"utility", "SubscribeFeed", true},
		{"resourceaccess", "SubscribeFeed", false},
		{"resourceaccess", "OpenActivity", false},
		{"manager", "OpenList", true},
		{"client", "OpenList", true},
		{"engine", "Anything", true},
		{"ENGINE", "Anything", true},
		{"resourceaccess", "FindThing", false},
		{"resourceaccess", "PickUpThing", false},
		{"resourceaccess", "LoadThing", false},
		{"resourceaccess", "getThing", false},
	}
	for _, tc := range cases {
		if got := OperationReadOnly(tc.layer, tc.op); got != tc.want {
			t.Errorf("OperationReadOnly(%q, %q) = %v, want %v", tc.layer, tc.op, got, tc.want)
		}
	}
}

func TestLabelOpNames(t *testing.T) {
	cases := []struct {
		label string
		want  []string
	}{
		{"getTodo(owner) → y", []string{"GetTodo"}},
		{"GetTodo(owner)", []string{"GetTodo"}},
		{"markTodo(owner) | listTodos(owner) → y", []string{"MarkTodo", "ListTodos"}},
		{"requests one list action", nil},
		{"", nil},
	}
	for _, tc := range cases {
		if got := scenario.LabelOpNames(tc.label); !slices.Equal(got, tc.want) {
			t.Errorf("LabelOpNames(%q) = %v, want %v", tc.label, got, tc.want)
		}
	}
}

package methodcheck

import (
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// LabelOpNames reads the ops a dynamic-view label names.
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

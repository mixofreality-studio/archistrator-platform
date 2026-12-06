package errorcode

import (
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
)

// The table names every Manager error kind but the zero one, in manager.Kinds() order, each with a
// distinct wire code.
func TestKinds_CoverEveryManagerKind(t *testing.T) {
	var want []string
	for _, k := range manager.Kinds() {
		if k != manager.Unknown {
			want = append(want, k.String())
		}
	}
	got := Kinds()
	if len(got) != len(want) {
		t.Fatalf("table has %d kinds, manager has %d (%v)", len(got), len(want), want)
	}
	seen := map[string]bool{}
	for i, k := range got {
		if k.Name != want[i] {
			t.Errorf("kind %d = %q, want %q", i, k.Name, want[i])
		}
		if k.Wire == "" || k.Wire == Internal || seen[k.Wire] {
			t.Errorf("kind %s: wire code %q is empty, internal or repeated", k.Name, k.Wire)
		}
		seen[k.Wire] = true
		if w, ok := Wire(k.Name); !ok || w != k.Wire {
			t.Errorf("Wire(%q) = %q, %v", k.Name, w, ok)
		}
	}
	if _, ok := Wire("Unknown"); ok {
		t.Error("Unknown has no wire code of its own")
	}
}

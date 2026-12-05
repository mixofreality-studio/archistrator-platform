package methodcheck_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Until Task 6.7 deletes mintedDefs, it and testplan.Mints are two minting predicates; they must agree on
// every contract of every kit, including one whose schemas carry nullable type arrays.
func TestMintsAgreesWithMintedDefs(t *testing.T) {
	kits, err := filepath.Glob(filepath.Join("..", "testplan", "testdata", "*.json"))
	if err != nil || len(kits) == 0 {
		t.Fatalf("no kits: %v", err)
	}
	for _, kit := range kits {
		raw, err := os.ReadFile(kit)
		if err != nil {
			t.Fatal(err)
		}
		p, ok, err := methodcheck.DecodeProject(raw)
		if err != nil || !ok {
			t.Fatalf("%s: ok=%v err=%v", kit, ok, err)
		}
		for key, sc := range p.ServiceContracts {
			want := methodcheck.MintedDefsForTest(sc)
			got := map[string]bool{}
			for d := range testplan.Mints(p, key) {
				got[string(d)] = true
			}
			wantSet := []string{}
			for d, minted := range want {
				if minted {
					wantSet = append(wantSet, d)
				}
			}
			gotSet := []string{}
			for d := range got {
				gotSet = append(gotSet, d)
			}
			slices.Sort(wantSet)
			slices.Sort(gotSet)
			if !slices.Equal(wantSet, gotSet) {
				t.Errorf("%s %s: Mints = %v, mintedDefs = %v", filepath.Base(kit), key, gotSet, wantSet)
			}
		}
	}
}

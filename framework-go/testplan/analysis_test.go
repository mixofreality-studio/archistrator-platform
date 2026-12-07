package testplan

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// analysisFixtures is every kit, every halted run, todomvc and greenfield, by name, and the browser surface
// without its UI design (its replies have no entry route: UI-design findings).
func analysisFixtures(t *testing.T) map[string]methodcheck.Project {
	t.Helper()
	out := fixtures(t)
	noDesign := loadKit(t, "browser_surface.json")
	noDesign.PhaseArtifacts.UIDesign = nil
	out["browser_surface without a UI design"] = noDesign
	out["greenfield"] = loadProjectFile(t, "../../framework-go-conformance/testdata/greenfield/project.json")
	halts, err := filepath.Glob(filepath.Join("testdata", "halts", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range halts {
		out["halts/"+filepath.Base(h)] = loadKit(t, filepath.Join("halts", filepath.Base(h)))
	}
	return out
}

// TestAnalysis_SharesNothingThatChangesAFinding: one Analysis judging every scope of a project in turn
// (the derivation shared) finds exactly what a fresh Unsatisfiable per scope finds.
func TestAnalysis_SharesNothingThatChangesAFinding(t *testing.T) {
	for name, p := range analysisFixtures(t) {
		a := NewAnalysis(p)
		scopes := []Scope{ArchitectureScope{}}
		for _, k := range sortedKeys(p.ServiceContracts) {
			scopes = append(scopes, ContractScope{Contract: k}, UIDesignScope{Surface: k})
		}
		for _, s := range scopes {
			if got, want := a.Unsatisfiable(s), Unsatisfiable(p, s); !reflect.DeepEqual(got, want) {
				t.Errorf("%s %#v: shared analysis = %v; fresh = %v", name, s, got, want)
			}
		}
	}
}

// TestUIDesignScope_OnlyABrowserSurfaceHasFindings: a contract that is no browser surface has only
// machine replies, so its UI-design scope finds nothing its contract scope does not (at most the same
// underivable finding): the whole-document gate skips it. Some fixture has a browser surface with a
// UI-design finding, so the skip is not vacuous.
func TestUIDesignScope_OnlyABrowserSurfaceHasFindings(t *testing.T) {
	browserFindings := 0
	for name, p := range analysisFixtures(t) {
		a := NewAnalysis(p)
		for _, k := range sortedKeys(p.ServiceContracts) {
			ui := a.Unsatisfiable(UIDesignScope{Surface: k})
			if a.BrowserSurface(k) {
				browserFindings += len(ui)
				continue
			}
			contract := a.Unsatisfiable(ContractScope{Contract: k})
			if !reflect.DeepEqual(Merge(append(slices.Clone(contract), ui...)), Merge(contract)) {
				t.Errorf("%s/%s is no browser surface, yet its UI-design scope adds findings: %v", name, k, ui)
			}
			for _, f := range ui {
				if f.Code != CodeUnderivable {
					t.Errorf("%s/%s is no browser surface, yet its UI-design scope finds %s", name, k, f.Code)
				}
			}
		}
	}
	if browserFindings == 0 {
		t.Fatal("no fixture's browser surface has a UI-design finding: the skip is untested")
	}
}

// TestAnalysis_FormIsForm: one Analysis forming every plan of a project in turn (the derivation shared,
// the acceptance plan's included) gives exactly the form a fresh Form gives, or the same error.
func TestAnalysis_FormIsForm(t *testing.T) {
	formed := 0
	for name, p := range analysisFixtures(t) {
		a := NewAnalysis(p)
		for _, k := range append(sortedKeys(p.ServiceContracts), AcceptanceKey) {
			got, gerr := a.Form(k)
			want, werr := Form(p, k)
			if (gerr == nil) != (werr == nil) || (gerr != nil && gerr.Error() != werr.Error()) {
				t.Errorf("%s/%s: shared analysis error = %v; fresh = %v", name, k, gerr, werr)
				continue
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s/%s: shared analysis form (digest %s) differs from the fresh form (digest %s)", name, k, got.Digest, want.Digest)
			}
			if gerr == nil {
				formed++
			}
		}
	}
	if formed == 0 {
		t.Fatal("no fixture formed a plan: the comparison is vacuous")
	}
}

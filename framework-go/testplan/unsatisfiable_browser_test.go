package testplan

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// At design, too, a browser op is killed and a browser pair separated only through what the page shows:
// an op's error never makes it killable or separable, since its step states no outcome of its own. A
// design whose UI admits no killing observation (no element) leaves the op unkillable whatever its
// contract says, with the UI-design remedy (AddEntryRoute: a route and an element); one whose replies
// cannot be observed (no UI design) leaves a Separate pair inseparable even with an error.
func TestDiscE_BrowserOpOnlyThroughThePage(t *testing.T) {
	p := loadKitJSON(t, "browser_surface.json", func(doc map[string]any) {
		ui := doc["phaseArtifacts"].(map[string]any)["uiDesign"].(map[string]any)["webApp"].(map[string]any)
		ui["screens"].([]any)[0].(map[string]any)["elements"] = []any{}
	})
	if op, _ := contractOp(p.ServiceContracts["webApp"], "AddRequest"); !op.Error {
		t.Fatal("fixture: webApp.AddRequest has no error; the test proves nothing")
	}
	got := withCode(Unsatisfiable(p, ContractScope{Contract: "webApp"}), CodeDiscNoKill)
	if !slices.ContainsFunc(got, func(f Finding) bool {
		return f.At() == ContractLocus{Contract: "webApp", Op: "AddRequest"} && slices.Contains(f.Remedies(), Remedy(AmendContract{Contract: "webApp", Op: "AddRequest", Change: AddEntryRoute{}}))
	}) {
		t.Errorf("an op with an error but no killing observation = %s, want DISC-E/no-kill with AddEntryRoute", renderFindings(got))
	}

	q := loadProjectFile(t, todomvcPath)
	delete(q.PhaseArtifacts.UIDesign, "todo-web-app")
	sc := q.ServiceContracts["todoWebApp"]
	sc.Interface.Operations = slices.Clone(sc.Interface.Operations)
	for i := range sc.Interface.Operations {
		sc.Interface.Operations[i].Error = true
	}
	q.ServiceContracts["todoWebApp"] = sc
	_, err := Witness(q, "todoWebApp")
	var u ErrUnsatisfiable
	if !errors.As(err, &u) || len(withCode(u.Findings, CodeDiscSeparate)) == 0 {
		t.Errorf("a browser pair with errors but no observable reply: Witness = %v, want DISC-E/separate", err)
	}

	// The remedy gives the design a status element named and described as the outcome of the last
	// operation (the server's answer), which makes the op killable.
	r := AmendContract{Contract: "webApp", Op: "AddRequest", Change: AddEntryRoute{}}
	fixed, err := ApplyRemedy(p, ContractLocus{Contract: "webApp", Op: "AddRequest"}, r)
	if err != nil {
		t.Fatal(err)
	}
	d := fixed.PhaseArtifacts.UIDesign["webApp"]
	el, _, ok := d.Element(methodcheck.Slug("webApp") + "-status")
	if !ok || el.Name != outcomeStatusName || el.Role != methodcheck.UIRoleStatus || !strings.Contains(d.Content, outcomeStatusMeaning) {
		t.Errorf("AddEntryRoute's element = %+v (found %v), content %q; want the status element of the last operation's outcome", el, ok, d.Content)
	}
	if gaps := withCode(Unsatisfiable(fixed, ContractScope{Contract: "webApp"}), CodeDiscNoKill); len(gaps) != 0 {
		t.Errorf("after AddEntryRoute: %s, want the op killable", renderFindings(gaps))
	}
}

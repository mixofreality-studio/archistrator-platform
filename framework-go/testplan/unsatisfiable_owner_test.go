package testplan

import (
	"testing"
)

// A machine Client's finding whose remedy amend redirected to the Manager op the Client's op mirrors is
// that Manager's detailed design's to make (ledger 433): the owner follows the redirected remedy. On
// reads_without_writer.json, catalog-api's PRE-E no-writer at CatalogGetCatalog offers AddWriterOp, which
// declares an op and so amends catalog-manager's GetCatalog: the finding is catalogManager's, at the
// Client's op where it was found.
func TestUnsatisfiable_RedirectedRemedyOwnsTheFinding(t *testing.T) {
	p := loadKit(t, "reads_without_writer.json")
	var got *Finding
	for _, f := range designFindings(p) {
		if f.Code == CodePreNoWriter && f.At() == Locus(ContractLocus{Contract: "catalogApi", Op: "CatalogGetCatalog"}) {
			got = &f
		}
	}
	if got == nil {
		t.Fatalf("no PRE-E/no-writer at catalogApi.CatalogGetCatalog: %s", renderFindings(designFindings(p)))
	}
	if r := got.Remedies()[0].(AmendContract); r.Contract != "catalogManager" || r.Op != "GetCatalog" {
		t.Fatalf("remedy amends %s.%s, want the fronted catalogManager.GetCatalog", r.Contract, r.Op)
	}
	if got.Owner() != Owner(DetailedDesign{Component: "catalogManager"}) {
		t.Errorf("owner = %v, want the detailed design of catalogManager, whose op the remedy amends", got.Owner())
	}
}

// When only some of a finding's remedies were redirected, it splits by contract: the Client's own
// remedies stay the Client's, the redirected ones are the Manager's, both at the Client's op.
func TestUnsatisfiable_PartlyRedirectedFindingSplits(t *testing.T) {
	u, err := newUnsat(newDesign(loadKit(t, "reads_without_writer.json")), "catalogApi", true)
	if err != nil {
		t.Fatal(err)
	}
	const op = "CatalogGetCatalog"
	rs := append(u.amend(op, AddWriterOp{Over: "Catalog"}), u.amend(op, MarkReadOnly{Op: op})...)
	fs := u.ownedFindings(PREE, CodePreNoWriter, op, "split", rs)
	if len(fs) != 2 {
		t.Fatalf("findings = %s, want two: the Client's and the Manager's", renderFindings(fs))
	}
	at := Locus(ContractLocus{Contract: "catalogApi", Op: op})
	for i, want := range []struct {
		owner    string
		contract string
		change   ContractChange
	}{{"catalogApi", "catalogApi", MarkReadOnly{Op: op}}, {"catalogManager", "catalogManager", AddWriterOp{Over: "Catalog"}}} {
		f := fs[i]
		if f.At() != at || f.Owner() != Owner(DetailedDesign{Component: want.owner}) || len(f.Remedies()) != 1 {
			t.Fatalf("finding %d = %s owned by %v, want one remedy owned by %s at %v", i, renderFindings([]Finding{f}), f.Owner(), want.owner, at)
		}
		if r := f.Remedies()[0].(AmendContract); r.Contract != want.contract || r.Change != want.change {
			t.Errorf("finding %d remedy = %+v, want %T on %s", i, r, want.change, want.contract)
		}
	}
}

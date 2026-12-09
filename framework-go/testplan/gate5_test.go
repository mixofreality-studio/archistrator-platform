package testplan

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"
)

// sharedFacets is the facets two specs both judge.
func sharedFacets(a, b RuleSpec) []Facet {
	var out []Facet
	for _, f := range a.Facets {
		if slices.Contains(b.Facets, f) {
			out = append(out, f)
		}
	}
	return out
}

func hasInteraction(a, b Family) bool {
	return slices.ContainsFunc(Interactions, func(i Interaction) bool {
		return (i.A == a && i.B == b) || (i.A == b && i.B == a)
	})
}

// TestGate5_FacetPairsHaveInteractionRows is SPEC §12 gate 5 (facet matrix): two families judging one
// facet appear together in the interaction table gate 2 replays, so a new family on a facet fails until
// its rows exist. Every row names Registry families and a catalog mutation.
func TestGate5_FacetPairsHaveInteractionRows(t *testing.T) {
	for i, a := range Registry {
		for _, f := range a.Facets {
			if !slices.Contains(Facets, f) {
				t.Errorf("%s: facet %q is not in the closed set", a.ID, f)
			}
		}
		for _, b := range Registry[i+1:] {
			if shared := sharedFacets(a, b); len(shared) > 0 && !hasInteraction(a.ID, b.ID) {
				t.Errorf("%s and %s both judge %v, and no Interactions row replays them together", a.ID, b.ID, shared)
			}
		}
	}
	for _, row := range Interactions {
		_, okA := Spec(row.A)
		_, okB := Spec(row.B)
		if !okA || !okB || row.A == row.B {
			t.Errorf("interaction %+v: names no pair of Registry families", row)
		}
		sa, _ := Spec(row.A)
		sb, _ := Spec(row.B)
		bothDesign := sa.Tier == DesignExists && sb.Tier == DesignExists
		switch {
		case row.Mutation == MutationDesignRemedies && !bothDesign:
			t.Errorf("interaction %+v: only a row of two DesignExists families is replayed under design remedies (gate 3)", row)
		case row.Mutation != MutationDesignRemedies && bothDesign:
			t.Errorf("interaction %+v: two DesignExists families: no plan mutation reaches them; mark the row %q", row, MutationDesignRemedies)
		case row.Mutation != MutationDesignRemedies && !slices.Contains(Mutations, row.Mutation):
			t.Errorf("interaction %+v: mutation %q is not in the gate-2 catalog", row, row.Mutation)
		}
	}
	ids := map[Family]bool{}
	for _, s := range Registry {
		if ids[s.ID] {
			t.Errorf("family %s has two RuleSpecs", s.ID)
		}
		ids[s.ID] = true
	}
	for _, f := range []Family{OBS, PRE, RUNAS, DISC, VALUE, STALE, OBSE, PREE, RUNASE, DISCE} {
		if !ids[f] {
			t.Errorf("family %s has no RuleSpec", f)
		}
	}
}

// ownerKind is an owner's variant, without its payload.
func ownerKind(o Owner) reflect.Type { return reflect.TypeOf(o) }

// emittedFindings is every finding the fixtures and kits produce: the design gates over every scope, and
// Check over each contract's witness, the witness with its principals removed and every choice renamed to
// no option, an empty record, and a record of no contract; and the platform's emit finding.
func emittedFindings(t *testing.T) map[string][]Finding {
	t.Helper()
	out := map[string][]Finding{"testgen": {EmitFinding("s1", "an emit failure")}}
	subjects := gate3Subjects(t)
	for _, name := range sortedKeys(subjects) {
		p := subjects[name]
		a := NewAnalysis(p)
		fs := append(a.Unsatisfiable(ArchitectureScope{}), a.Acceptance()...)
		fs = append(fs, Check(p, "no-such-contract", json.RawMessage(`{}`), CheckOptions{})...)
		for _, key := range sortedKeys(p.ServiceContracts) {
			fs = append(fs, a.Unsatisfiable(ContractScope{Contract: key})...)
			if a.BrowserSurface(key) {
				fs = append(fs, a.Unsatisfiable(UIDesignScope{Surface: key})...)
			}
			fs = append(fs, Check(p, key, json.RawMessage(`{}`), CheckOptions{})...)
			r, err := Witness(p, key)
			if err != nil {
				continue
			}
			for _, rec := range []TestPlanRecord{r, withoutPrincipals(r), withUnknownChoices(r), withoutDelegation(r)} {
				raw, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				fs = append(fs, Check(p, key, raw, CheckOptions{})...)
			}
		}
		out[name] = fs
	}
	return out
}

func withoutPrincipals(r TestPlanRecord) TestPlanRecord {
	r.Principals = map[string]Principal{}
	return r
}

// withoutDelegation drops every principal's OnBehalfOf: an agent actor's principal (agent_actor.json) then
// names no delegator, which is RUNAS/delegation, the plan's own.
func withoutDelegation(r TestPlanRecord) TestPlanRecord {
	ps := maps.Clone(r.Principals)
	for k, p := range ps {
		p.OnBehalfOf = ""
		ps[k] = p
	}
	r.Principals = ps
	return r
}

func withUnknownChoices(r TestPlanRecord) TestPlanRecord {
	holes := maps.Clone(r.Holes)
	for id, f := range holes {
		if ch, ok := f.(Choose); ok {
			ch.Option = "no-such-option"
			holes[id] = ch
		}
	}
	r.Holes = holes
	return r
}

// TestRegistry_OwnersCoverEmittedFindings: every finding the fixtures and kits produce names an owner of
// a kind its family's RuleSpec lists (preflight F-30b).
func TestRegistry_OwnersCoverEmittedFindings(t *testing.T) {
	seen := map[Family]map[reflect.Type]bool{}
	n := 0
	for name, fs := range emittedFindings(t) {
		for _, f := range fs {
			n++
			spec, ok := Spec(f.Family)
			if !ok {
				t.Errorf("%s: finding %s of family %q, which has no RuleSpec", name, f.Code, f.Family)
				continue
			}
			k := ownerKind(f.Owner())
			if seen[f.Family] == nil {
				seen[f.Family] = map[reflect.Type]bool{}
			}
			if !seen[f.Family][k] && !slices.ContainsFunc(spec.Owners, func(o Owner) bool { return ownerKind(o) == k }) {
				t.Errorf("%s: %s (%s) is owned by %s, which %s's Owners do not list", name, f.Code, f.Message(), k.Name(), f.Family)
			}
			seen[f.Family][k] = true
		}
	}
	if n == 0 {
		t.Fatal("the fixtures produced no finding: vacuous")
	}
	for _, s := range Registry {
		if len(seen[s.ID]) == 0 {
			t.Errorf("%s: no fixture or mutation produced a finding of the family, so its Owners go unchecked", s.ID)
		}
	}
	for _, f := range slices.Sorted(maps.Keys(seen)) {
		var kinds []string
		for k := range seen[f] {
			kinds = append(kinds, k.Name())
		}
		slices.Sort(kinds)
		t.Logf("%s: owners seen %v", f, kinds)
	}
}

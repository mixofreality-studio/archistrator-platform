package conformance

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/testgen"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// The todomvc fixture's plans are fills of their plan forms (the test-plan redesign, Task 6.10): the 9
// contract plans and the acceptance plan were converted by migrate.ConvertPlan and completed by hand, and
// every setup goes through the component's own layer.

// todomvcPlans decodes the fixture and returns it, its raw bytes and every recorded fill by key (the
// acceptance plan under testplan.AcceptanceKey).
func todomvcPlans(t *testing.T) (methodcheck.Project, []byte, map[string]testplan.TestPlanRecord) {
	t.Helper()
	raw, err := Fixture("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil || !ok || p.PhaseArtifacts == nil {
		t.Fatalf("DecodeProject: ok=%v err=%v", ok, err)
	}
	fills := map[string]testplan.TestPlanRecord{}
	decode := func(key string, rec json.RawMessage) {
		r, err := testplan.DecodePlan(rec)
		if err != nil {
			t.Fatalf("plan %s is not a fill: %v", key, err)
		}
		fills[key] = r
	}
	for key, rec := range p.PhaseArtifacts.TestPlan {
		decode(key, rec)
	}
	if len(p.PhaseArtifacts.AcceptancePlan) == 0 {
		t.Fatal("the fixture records no acceptancePlan")
	}
	decode(testplan.AcceptanceKey, p.PhaseArtifacts.AcceptancePlan)
	return p, raw, fills
}

// todomvcContracts is how many contract plans the fixture records: one per service contract.
const todomvcContracts = 9

// expectedPlatformWarning is the one finding a clean todomvc acceptance plan carries: the platform's
// Warning that the MCP App variants are not run (no MCP App acceptance host, a platform gap the plan
// cannot cure). It is owned by the Platform, never by the plan.
func expectedPlatformWarning(key string, f testplan.Finding) bool {
	_, platform := f.Owner().(testplan.Platform)
	return key == testplan.AcceptanceKey && platform && f.Code == testplan.CodeObsNoHost &&
		f.ToMethodcheck().Severity == methodcheck.SeverityWarning
}

// Each of the 9 contract plans and the acceptance plan passes testplan.Check with phase 7 (Tier 1:
// lower, emit and typecheck the generated tests) injected: no finding at all, but for the platform's
// MCP App no-host Warning on the acceptance plan.
func TestTodomvcFill_CheckClean(t *testing.T) {
	p, raw, fills := todomvcPlans(t)
	if n := len(fills) - 1; n != todomvcContracts {
		t.Fatalf("the fixture records %d contract plans, want %d", n, todomvcContracts)
	}
	tier1 := testgen.Tier1(raw)
	keys := make([]string, 0, len(fills))
	for k := range fills {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		var rec json.RawMessage
		if key == testplan.AcceptanceKey {
			rec = p.PhaseArtifacts.AcceptancePlan
		} else {
			rec = p.PhaseArtifacts.TestPlan[key]
		}
		ran := false
		judge := func(f testplan.PlanForm, r testplan.TestPlanRecord) []testplan.Finding {
			ran = true
			return tier1(f, r)
		}
		for _, f := range testplan.Check(p, key, rec, testplan.CheckOptions{Tier1: judge, Plans: fills}) {
			if expectedPlatformWarning(key, f) {
				continue
			}
			t.Errorf("%s: %s %s at %v: %s", key, f.Family, f.Code, f.At(), f.Message())
		}
		if !ran {
			t.Errorf("%s: phase 7 (Tier 1) did not run", key)
		}
	}
}

// Every setup call and every Precondition mint of every plan calls a component of the plan's Surface:
// the component's own layer (a Manager through Managers, a Client through Clients), never a lower one.
// An acceptance variant "<scenario>@<client>" is judged against its client's Surface.
func TestTodomvcFill_NoLowerLayerSetup(t *testing.T) {
	p, _, fills := todomvcPlans(t)
	surfaces := map[string][]string{}
	surfaceOf := func(key string) []string {
		if s, ok := surfaces[key]; ok {
			return s
		}
		var comps []string
		for _, op := range testplan.Surface(p, key) {
			if !slices.Contains(comps, op.Component) {
				comps = append(comps, op.Component)
			}
		}
		surfaces[key] = comps
		return comps
	}
	calls := 0
	for key, r := range fills {
		for id, f := range r.Holes {
			contract := key
			if key == testplan.AcceptanceKey {
				_, client, ok := strings.Cut(strings.SplitN(string(id), "/", 2)[0], "@")
				if !ok {
					t.Errorf("acceptance hole %s names no variant", id)
					continue
				}
				contract = client
			}
			for _, option := range setupOptions(f) {
				calls++
				component, ok := optionComponent(option)
				if !ok {
					t.Errorf("%s: hole %s: option %q names no component", key, id, option)
					continue
				}
				if !slices.Contains(surfaceOf(contract), component) {
					t.Errorf("%s: hole %s calls %s, which is not in the Surface of %s %v", key, id, option, contract, surfaceOf(contract))
				}
			}
		}
	}
	if calls == 0 {
		t.Fatal("no setup call or mint in any todomvc plan: nothing was judged")
	}
}

// setupOptions is every call a fill makes before the first step: each setup call's op, and each
// Precondition mint's option, nested mints included.
func setupOptions(f testplan.Fill) []testplan.OptionID {
	var out []testplan.OptionID
	if s, ok := f.(testplan.Setup); ok {
		for _, c := range s.Calls {
			out = append(out, c.Op)
		}
	}
	if c, ok := f.(testplan.Choose); ok && strings.HasPrefix(string(c.Option), "mint:") {
		out = append(out, c.Option)
		for _, h := range c.Holes {
			out = append(out, setupOptions(h)...)
		}
	}
	return out
}

// optionComponent is the component a "setup:<component>.<Op>" or "mint:<component>.<Op>#<path>" option
// calls.
func optionComponent(id testplan.OptionID) (string, bool) {
	s := string(id)
	for _, prefix := range []string{"setup:", "mint:"} {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			rest, _, _ = strings.Cut(rest, "#")
			i := strings.LastIndex(rest, ".")
			if i <= 0 {
				return "", false
			}
			return rest[:i], true
		}
	}
	return "", false
}

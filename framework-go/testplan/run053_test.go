package testplan

import (
	"slices"
	"strings"
	"testing"
)

// RUN-053: keep-the-list-current draws one call, web-app → list-manager, naming six alternative list
// actions (addTodo | rewordTodo | removeTodo | markTodo | markAllTodos | clearCompleted): the member asks
// for one. The derivation lays them out as six stimuli in a row on every path (A2), and the first five
// each open a Manager segment the next alternative closes at once: no drawn call, so no write the path
// makes is theirs. Owing each an effect forced the plan to invent outcomes for requests the path never
// takes and to probe an observation that cannot change (the generated vacuity guard failed eight
// scenarios at integration).
const run053Kit, run053Key = "recorded/run053.json", "listManager"

// TestAlternation_SiblingClosedSegmentOwesNoEffect (Cause A, the ruled minimum): a stimulus of a
// multi-op call whose segment the next alternative closes owes no effect; the last alternative, whose
// segment holds the path's drawn calls, still does.
func TestAlternation_SiblingClosedSegmentOwesNoEffect(t *testing.T) {
	obs, err := Obligations(loadKit(t, run053Kit), run053Key)
	if err != nil {
		t.Fatal(err)
	}
	for _, scn := range []string{"keep-the-list-current-P8", "agent-changes-a-list-P1"} {
		owed := map[int]bool{}
		for _, o := range obs {
			if oe, ok := o.(ObserveEffect); ok && oe.At.Scenario == scn {
				owed[oe.At.Seq] = true
			}
		}
		for seq := 1; seq <= 5; seq++ {
			if owed[seq] {
				t.Errorf("%s s%d owes an effect: its segment is closed by the next alternative of the same call", scn, seq)
			}
		}
		if !owed[6] {
			t.Errorf("%s s6 owes no effect: the path's drawn calls are its segment's", scn)
		}
	}
}

// sameProbeAs makes step to's effect choose the probe step from chose, with the same inputs and the same
// stated answer (its holes re-keyed under to's effect).
func sameProbeAs(t *testing.T, r TestPlanRecord, scn string, from, to int) {
	t.Helper()
	ch, ok := r.Holes[EffectHole(scn, from)].(Choose)
	if !ok {
		t.Fatalf("%s s%d chose no probe", scn, from)
	}
	src, dst := string(EffectHole(scn, from)), string(EffectHole(scn, to))
	holes := map[HoleID]Fill{}
	for id, f := range ch.Holes {
		holes[HoleID(dst+strings.TrimPrefix(string(id), src))] = f
	}
	r.Holes[EffectHole(scn, to)] = Choose{Option: ch.Option, Holes: holes}
}

// TestStaticDifferential_PlanFinding (RUN-053): a probe stating, after a step, the answer the same probe
// already stated after an earlier step with no write between proves nothing (the generated differential
// guard fails it at runtime). Where the hole offers another probe it is the plan's finding, remedied by
// picking another or stating the changed answer; it is no kill (k3 needs a probe that can change).
func TestStaticDifferential_PlanFinding(t *testing.T) {
	p := loadKit(t, "first_stimulus_minted.json")
	const key, scn = "listManager", "set-up-list-P1"
	r := witnessOf(t, p, key)
	sameProbeAs(t, r, scn, 1, 2)
	fs := withCode(checkRecord(t, p, key, r, CheckOptions{}), CodeObsUnchanged)
	if len(fs) != 1 {
		t.Fatalf("OBS/unchanged findings = %s, want one at s2", renderFindings(fs))
	}
	assertPlanFinding(t, fs[0], CodeObsUnchanged, EffectHole(scn, 2))
	if !slices.ContainsFunc(fs[0].Remedies(), func(rm Remedy) bool {
		po, ok := rm.(PickOption)
		return ok && slices.Contains(po.Options, OptionID("probe:list-manager.GetList"))
	}) {
		t.Errorf("remedies %v: want PickOption of the other probe", fs[0].Remedies())
	}
	f := formOf(t, p, key)
	sf, _ := scenarioFormOf(f, scn)
	if !probeVacuous(f, r, sf.Steps[1]) {
		t.Error("probeVacuous(s2) = false")
	}
}

// TestStaticDifferential_OnlyProbeIsADesignGap (RUN-053): the same with the hole offering no other probe:
// the plan cannot pick one that changes, so the finding is the detailed design's (OBS-E/no-reader, add a
// read this write changes), a blocker the plan can report, not a dead end.
func TestStaticDifferential_OnlyProbeIsADesignGap(t *testing.T) {
	// first_stimulus_minted with GetList blocking: an effect hole offers CountLists alone.
	p := loadKitJSON(t, "first_stimulus_minted.json", func(doc map[string]any) {
		opOf(t, doc, "listManager", "GetList")["blocking"] = true
	})
	const key, scn = "listManager", "set-up-list-P1"
	r := witnessOf(t, p, key)
	sameProbeAs(t, r, scn, 2, 3)
	fs := checkRecord(t, p, key, r, CheckOptions{})
	i := slices.IndexFunc(fs, func(f Finding) bool { return f.Code == CodeObsNoReader && strings.Contains(f.Message(), "step 3") })
	if i < 0 {
		t.Fatalf("findings = %s, want OBS-E/no-reader on step 3's only probe", renderFindings(fs))
	}
	if _, design := fs[i].Owner().(DetailedDesign); !design {
		t.Errorf("owner %T, want the detailed design", fs[i].Owner())
	}
	if !slices.ContainsFunc(fs[i].Remedies(), func(rm Remedy) bool {
		ac, ok := rm.(AmendContract)
		_, read := ac.Change.(AddReadOp)
		return ok && read
	}) {
		t.Errorf("remedies %v: want AddReadOp", fs[i].Remedies())
	}
}

// TestProbeCanChange_DesignGateCountsOnlyProbesThatCan (RUN-053, the static kill rules at design): a probe
// counts for an effect (OBS-E's usable probes, DISC-E's k3) only where it can show what the step writes on
// that path. The own snapshot's billingManager bills a cycle (its segment writes billing state); the
// operationsManager's queries read operations state only, so they cannot change there, and the billing
// cycle's own read stays the reader.
func TestProbeCanChange_DesignGateCountsOnlyProbesThatCan(t *testing.T) {
	u, err := newUnsat(newDesign(loadProjectFile(t, ownSnapshotPath)), "billingManager", true)
	if err != nil {
		t.Fatal(err)
	}
	at := StepRef{Scenario: "bill-the-user-for-usage-P1", Seq: 1}
	for _, c := range []struct {
		probe ProbeVia
		can   bool
	}{
		{ProbeVia{Component: "billing-manager", Op: "GetBillingCycle"}, true},
		{ProbeVia{Component: "operations-manager", Op: "QueryCostProjection"}, false},
		{ProbeVia{Component: "operations-manager", Op: "QueryDeploymentHealth"}, false},
	} {
		if got := u.s.probeCanChange(at, c.probe); got != c.can {
			t.Errorf("probeCanChange(%s, %s.%s) = %v, want %v", at.Scenario, c.probe.Component, c.probe.Op, got, c.can)
		}
	}
	got := u.usableProbes(ObserveEffect{At: at})
	if len(got) != 1 || got[0].Op != "GetBillingCycle" {
		t.Errorf("usable probes = %v, want GetBillingCycle alone", got)
	}
}

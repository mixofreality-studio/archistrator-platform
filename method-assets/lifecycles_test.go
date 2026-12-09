package methodassets

import (
	"slices"
	"strings"
	"testing"
)

// wantLifecycleTypes is the closed, ordered set of activity-type keys. The keys
// are the app's own wire names (ActivityType.String(), and "testing:" +
// TestingVariant.String() for testing), so neither side needs a mapping table.
var wantLifecycleTypes = []string{
	"requirements", "architecture", "projectDesign",
	"service", "frontend",
	"testing:harness", "testing:perf", "testing:qaProcess", "testing:acceptancePlan",
	"deployment", "documentation", "uiDesign", "integration", "machineClient",
	"milestone:acceptance",
}

// figureA1TaskIDs are the ten non-conditional Figure A-1 task keys the app's
// append-only attempt ledger already uses (projectstate.MethodTask). The
// construction-family lifecycles may use no other id; someConstruction and
// testClient are conditional sub-attempts and are never nodes.
var figureA1TaskIDs = []string{
	"srs", "srsReview", "stp", "stpReview", "detailedDesign", "designReview",
	"construction", "codeReview", "integration", "testing",
}

var designActivityTypes = []string{"requirements", "architecture", "projectDesign"}

func TestLifecycles_ClosedOrderedTypeSet(t *testing.T) {
	var got []string
	for _, l := range Lifecycles() {
		got = append(got, l.Type)
	}
	if !slices.Equal(got, wantLifecycleTypes) {
		t.Fatalf("lifecycle types = %v, want %v", got, wantLifecycleTypes)
	}
	for _, key := range wantLifecycleTypes {
		if _, ok := LifecycleFor(key); !ok {
			t.Errorf("LifecycleFor(%q) not found", key)
		}
	}
	if _, ok := LifecycleFor("nope"); ok {
		t.Error("LifecycleFor must report false for an unknown type key")
	}
}

// The acceptance test plan (Amendment C) is one dispatch and its gate: the plan binds the
// residual use-case variants and the stpReview gate holds the acceptance plan check.
func TestLifecycles_AcceptancePlanIsOneDispatchAndOneGate(t *testing.T) {
	l, ok := LifecycleFor("testing:acceptancePlan")
	if !ok {
		t.Fatal("no testing:acceptancePlan lifecycle")
	}
	if len(l.Tasks) != 2 {
		t.Fatalf("tasks = %+v, want stp then stpReview", l.Tasks)
	}
	stp, review := l.Tasks[0], l.Tasks[1]
	if stp.ID != "stp" || stp.Kind != LifecycleTaskDispatch || stp.Command != "acceptance-test-plan" || stp.WorkerClass != "test-engineer" || stp.ArtifactKind != "ATP" || len(stp.DependsOn) != 0 {
		t.Errorf("stp = %+v", stp)
	}
	if review.ID != "stpReview" || review.Kind != LifecycleTaskReview || review.Reviews != "stp" || !slices.Equal(review.DependsOn, []string{"stp"}) {
		t.Errorf("stpReview = %+v", review)
	}
	if len(l.Phases) != 1 || l.Phases[0].ID != "acceptance_plan" || l.Phases[0].Gate != "stpReview" || l.Phases[0].Weight != 100 {
		t.Errorf("phases = %+v", l.Phases)
	}
	if problems := ValidateLifecycles(Lifecycles()); len(problems) != 0 {
		t.Errorf("ValidateLifecycles: %v", problems)
	}
}

// The acceptance milestone (Amendment C) is one venue job (no agent, no prompt, no workerClass)
// and the testing review that judges its recorded run. The task ids are Figure A-1 ledger keys.
func TestLifecycles_AcceptanceIsAJobAndItsReview(t *testing.T) {
	l, ok := LifecycleFor("milestone:acceptance")
	if !ok {
		t.Fatal("no milestone:acceptance lifecycle")
	}
	if len(l.Tasks) != 2 {
		t.Fatalf("tasks = %+v, want integration then testing", l.Tasks)
	}
	job, review := l.Tasks[0], l.Tasks[1]
	if job.ID != "integration" || job.Kind != LifecycleTaskJob || job.Command != "acceptance-run" || job.ArtifactKind != "AcceptanceRun" || job.WorkerClass != "" || len(job.DependsOn) != 0 {
		t.Errorf("integration = %+v", job)
	}
	if review.ID != "testing" || review.Kind != LifecycleTaskReview || review.Reviews != "integration" || !slices.Equal(review.DependsOn, []string{"integration"}) {
		t.Errorf("testing = %+v", review)
	}
	if len(l.Phases) != 1 || l.Phases[0].ID != "acceptance" || l.Phases[0].Gate != "testing" || l.Phases[0].Weight != 100 {
		t.Errorf("phases = %+v", l.Phases)
	}
	if problems := ValidateLifecycles(Lifecycles()); len(problems) != 0 {
		t.Errorf("ValidateLifecycles: %v", problems)
	}
	for name, mutate := range map[string]func(*LifecycleTask){
		"a workerClass":   func(j *LifecycleTask) { j.WorkerClass = "test-engineer" },
		"no artifactKind": func(j *LifecycleTask) { j.ArtifactKind = "" },
		"no command":      func(j *LifecycleTask) { j.Command = "" },
	} {
		bad := l
		bad.Tasks = slices.Clone(l.Tasks)
		mutate(&bad.Tasks[0])
		if len(ValidateLifecycle(bad)) == 0 {
			t.Errorf("a job with %s must be a ValidateLifecycle defect", name)
		}
	}
}

func TestLifecycles_EveryShippedLifecycleIsValid(t *testing.T) {
	for _, problem := range ValidateLifecycles(Lifecycles()) {
		t.Error(problem)
	}
}

// The architecture draft is the one task that may report a defect in another activity's
// artifact, and only in the core use cases: if a chain will not draw because a node has no
// call to make, the use-case model is what is wrong. A decomposition that will not draw is
// the draft's own to fix, so nothing else is a route (system-architect ruling on FIX-044).
func TestLifecycles_OnlyTheArchitectureDraftSendsUpstream(t *testing.T) {
	for _, l := range lifecycles {
		for _, task := range l.Tasks {
			var want []UpstreamRoute
			if l.Type == "architecture" && task.ID == "architectureDraft" {
				want = []UpstreamRoute{{ActivityType: "requirements", Gate: "coreUseCasesReview"}}
			}
			if !slices.Equal(task.SendsUpstreamTo, want) {
				t.Errorf("%s.%s sendsUpstreamTo = %+v, want %+v", l.Type, task.ID, task.SendsUpstreamTo, want)
			}
		}
	}
}

func TestValidateLifecycles_ChecksUpstreamRoutes(t *testing.T) {
	catalog := func(mutate func(up, down *Lifecycle)) []string {
		up := validFixture()
		down := Lifecycle{
			Type:   "downstream",
			Phases: []LifecyclePhase{{ID: "d", Label: "D", Weight: 100, Gate: "dReview", ExitCriterion: "D passes review"}},
			Tasks: []LifecycleTask{
				{ID: "dDraft", Kind: LifecycleTaskDispatch, Title: "Draft D", Phase: "d", DependsOn: []string{}, Command: "system-draft", WorkerClass: "system-architect", ArtifactKind: "D",
					SendsUpstreamTo: []UpstreamRoute{{ActivityType: "fixture", Gate: "bReview"}}},
				{ID: "dReview", Kind: LifecycleTaskReview, Title: "Review D", Phase: "d", DependsOn: []string{"dDraft"}, Reviews: "dDraft"},
			},
		}
		mutate(&up, &down)
		return ValidateLifecycles([]Lifecycle{up, down})
	}
	if got := catalog(func(*Lifecycle, *Lifecycle) {}); len(got) != 0 {
		t.Errorf("a sound upstream route was refused: %v", got)
	}
	for name, tc := range map[string]struct {
		mutate func(up, down *Lifecycle)
		want   string
	}{
		"to an unknown type": {func(_, d *Lifecycle) { d.Tasks[0].SendsUpstreamTo[0].ActivityType = "ghost" }, "which no lifecycle has"},
		"to a dispatch task": {func(_, d *Lifecycle) { d.Tasks[0].SendsUpstreamTo[0].Gate = "bDraft" }, "not a review with a reviews target"},
		"to an unknown gate": {func(_, d *Lifecycle) { d.Tasks[0].SendsUpstreamTo[0].Gate = "ghost" }, "not a review with a reviews target"},
		"to its own type":    {func(_, d *Lifecycle) { d.Tasks[0].SendsUpstreamTo[0].ActivityType = "downstream" }, "its own type"},
		"with no gate":       {func(_, d *Lifecycle) { d.Tasks[0].SendsUpstreamTo[0].Gate = "" }, "no activityType or gate"},
		"named twice": {func(_, d *Lifecycle) {
			d.Tasks[0].SendsUpstreamTo = append(d.Tasks[0].SendsUpstreamTo, d.Tasks[0].SendsUpstreamTo[0])
		}, "twice"},
		"on a review":          {func(_, d *Lifecycle) { d.Tasks[1].SendsUpstreamTo = d.Tasks[0].SendsUpstreamTo }, "only a dispatch task may"},
		"a duplicate type key": {func(u, d *Lifecycle) { d.Type = u.Type; d.Tasks[0].SendsUpstreamTo = nil }, "not unique"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := catalog(tc.mutate); !strings.Contains(strings.Join(got, "; "), tc.want) {
				t.Errorf("got %v, want a problem naming %q", got, tc.want)
			}
		})
	}
}

// An independent cycle check: ValidateLifecycle proves acyclicity through its
// authored-order rule; this DFS proves it without relying on that rule.
func TestLifecycles_Acyclic(t *testing.T) {
	const visiting, done = 1, 2
	for _, l := range Lifecycles() {
		deps := map[string][]string{}
		for _, task := range l.Tasks {
			deps[task.ID] = task.DependsOn
		}
		state := map[string]int{}
		var visit func(id string) bool
		visit = func(id string) bool {
			if state[id] == visiting {
				return false
			}
			if state[id] == done {
				return true
			}
			state[id] = visiting
			for _, d := range deps[id] {
				if !visit(d) {
					return false
				}
			}
			state[id] = done
			return true
		}
		for id := range deps {
			if !visit(id) {
				t.Errorf("%s: dependency cycle through %q", l.Type, id)
			}
		}
	}
}

// Figure A-1's fork (spec §12 B12, which supersedes §8's serialization): after
// the design review the Test Plan runs first and the Construction trunk waits
// on its review (task 5.5 ruling: stp can reopen the design) and they join at the integration phase's `testing` gate, which judges
// the run the integration task made of the reviewed plan's black-box tests
// against the integrated component.
func TestLifecycles_ServiceAndFrontendForkPerFigureA1(t *testing.T) {
	want := map[string][]string{
		"srs":            {},
		"srsReview":      {"srs"},
		"detailedDesign": {"srsReview"},
		"designReview":   {"detailedDesign"},
		"construction":   {"designReview"}, // its ordering wait on stpReview is waitsOn (task 5.5 ruling), not an input
		"codeReview":     {"construction"},
		"stp":            {"designReview"},
		"stpReview":      {"stp"},
		"integration":    {"codeReview", "stpReview"},
		"testing":        {"integration", "stpReview"},
	}
	for _, key := range []string{"service", "frontend"} {
		l, _ := LifecycleFor(key)
		if len(l.Tasks) != len(want) {
			t.Fatalf("%s: %d tasks, want %d", key, len(l.Tasks), len(want))
		}
		for _, task := range l.Tasks {
			deps, ok := want[task.ID]
			if !ok {
				t.Errorf("%s: unexpected task %q (someConstruction and testClient are conditional sub-attempts, never nodes)", key, task.ID)
				continue
			}
			if !slices.Equal(task.DependsOn, deps) {
				t.Errorf("%s: %s dependsOn = %v, want %v", key, task.ID, task.DependsOn, deps)
			}
		}
		// Tasks may depend only on earlier-authored tasks, and construction waits on the
		// reviewed plan (task 5.5 ruling), so the order is: the Test Plan (stp, stpReview),
		// then the Construction trunk (construction, codeReview), then the joins (integration, testing).
		if l.Tasks[2].ID != "detailedDesign" || l.Tasks[4].ID != "stp" || l.Tasks[5].ID != "stpReview" || l.Tasks[6].ID != "construction" || l.Tasks[8].ID != "integration" || l.Tasks[9].ID != "testing" {
			t.Errorf("%s: the order must be stp, stpReview, construction, codeReview, then the integration and testing joins", key)
		}
	}
}

// Neither branch of the fork waits for the other: construction never depends,
// even transitively, on the test plan, and the test plan never on construction.
// Only the joins, integration and testing, have both upstream: integration's scenario
// checks are generated from the reviewed plan, so it cannot start before that review.
// Ruling (task 5.5): stp sends back to designReview, so construction must wait (waitsOn, an
// ordering-only edge) on the reviewed test plan; built in parallel it would stand on a design stp can reopen. The plan still never
// waits on construction.
func TestLifecycles_ConstructionWaitsOnTestPlanReview(t *testing.T) {
	for _, key := range []string{"service", "frontend"} {
		l, _ := LifecycleFor(key)
		deps := map[string][]string{}
		for _, task := range l.Tasks {
			deps[task.ID] = slices.Concat(task.DependsOn, task.WaitsOn) // waitsOn schedules like dependsOn
		}
		var upstream func(id string, seen map[string]bool) map[string]bool
		upstream = func(id string, seen map[string]bool) map[string]bool {
			for _, d := range deps[id] {
				if !seen[d] {
					seen[d] = true
					upstream(d, seen)
				}
			}
			return seen
		}
		for _, branch := range []struct{ task, mustWaitFor string }{
			{"construction", "stpReview"}, {"codeReview", "stpReview"},
		} {
			if !upstream(branch.task, map[string]bool{})[branch.mustWaitFor] {
				t.Errorf("%s: %s does not wait for %s", key, branch.task, branch.mustWaitFor)
			}
		}
		for _, branch := range []struct{ task, mustNotWaitFor string }{
			{"stp", "construction"}, {"stpReview", "codeReview"},
		} {
			if upstream(branch.task, map[string]bool{})[branch.mustNotWaitFor] {
				t.Errorf("%s: %s waits for %s", key, branch.task, branch.mustNotWaitFor)
			}
		}
		join := upstream("testing", map[string]bool{})
		if !join["integration"] || !join["stpReview"] {
			t.Errorf("%s: testing must join the integration and the reviewed test plan, upstream = %v", key, join)
		}
		integ := upstream("integration", map[string]bool{})
		if !integ["codeReview"] || !integ["stpReview"] {
			t.Errorf("%s: integration must join the reviewed code and the reviewed test plan, upstream = %v", key, integ)
		}
	}
}

// Bindings need the frozen contract's types, so the test plan follows the
// design review — and nothing later.
func TestServiceAndFrontendTestPlanDependsOnDesignReview(t *testing.T) {
	for _, typ := range []string{"service", "frontend"} {
		lc, ok := LifecycleFor(typ)
		if !ok {
			t.Fatal(typ)
		}
		var stp LifecycleTask
		for _, tk := range lc.Tasks {
			if tk.ID == "stp" {
				stp = tk
			}
		}
		if len(stp.DependsOn) != 1 || stp.DependsOn[0] != "designReview" {
			t.Fatalf("%s stp dependsOn %v", typ, stp.DependsOn)
		}
	}
}

// There is no system test plan and no system testing activity: each component
// carries its own scenario plan, so the two lifecycles that staffed them are gone.
func TestRetiredTestingLifecyclesAreGone(t *testing.T) {
	for _, typ := range []string{"testing:plan", "testing:systemTest"} {
		if _, ok := LifecycleFor(typ); ok {
			t.Fatalf("%s must be removed", typ)
		}
	}
}

func TestLifecycles_LinearTypesAreOneDispatchAndOneGatePerPhase(t *testing.T) {
	for _, l := range Lifecycles() {
		if l.Type == "service" || l.Type == "frontend" || l.Type == "projectDesign" {
			continue
		}
		if len(l.Tasks) != 2*len(l.Phases) {
			t.Errorf("%s: %d tasks for %d phases, want exactly a dispatch and a review gate per phase", l.Type, len(l.Tasks), len(l.Phases))
			continue
		}
		for i, task := range l.Tasks {
			wantKind, wantDeps := LifecycleTaskDispatch, []string{}
			if l.Type == "milestone:acceptance" && i == 0 {
				wantKind = LifecycleTaskJob // a milestone's work is a venue job, not an agent dispatch
			}
			if i%2 == 1 {
				wantKind = LifecycleTaskReview
			}
			if i > 0 {
				wantDeps = []string{l.Tasks[i-1].ID}
			}
			if task.Kind != wantKind || task.Phase != l.Phases[i/2].ID || !slices.Equal(task.DependsOn, wantDeps) {
				t.Errorf("%s: task %d = %+v, want kind %s in phase %s depending on %v", l.Type, i, task, wantKind, l.Phases[i/2].ID, wantDeps)
			}
		}
	}
}

func TestLifecycles_ConstructionFamilyReusesTheLedgerTaskIDs(t *testing.T) {
	for _, l := range Lifecycles() {
		if slices.Contains(designActivityTypes, l.Type) {
			continue
		}
		for _, task := range l.Tasks {
			if !slices.Contains(figureA1TaskIDs, task.ID) {
				t.Errorf("%s: task id %q is not a Figure A-1 ledger key", l.Type, task.ID)
			}
		}
	}
}

func TestLifecycles_DesignActivities(t *testing.T) {
	req, _ := LifecycleFor("requirements")
	var ids []string
	var weights []int
	for _, p := range req.Phases {
		ids = append(ids, p.ID)
		weights = append(weights, p.Weight)
	}
	if !slices.Equal(ids, []string{"mission", "glossary", "volatilities", "coreUseCases"}) {
		t.Errorf("requirements phases = %v", ids)
	}
	if !slices.Equal(weights, []int{15, 20, 35, 30}) {
		t.Errorf("requirements weights = %v, want 15/20/35/30", weights)
	}

	arch, _ := LifecycleFor("architecture")
	if len(arch.Phases) != 1 || arch.Phases[0].Weight != 100 || len(arch.Tasks) != 2 {
		t.Errorf("architecture must be one draft/review pair weighing 100, got %+v", arch)
	}

	pd, _ := LifecycleFor("projectDesign")
	if len(pd.Tasks) != 1 {
		t.Fatalf("projectDesign must be ONE task, got %d", len(pd.Tasks))
	}
	gate := pd.Tasks[0]
	if gate.Kind != LifecycleTaskReview || gate.Command != "" || gate.Reviews != "" || len(gate.DependsOn) != 0 || gate.ArtifactKind != "SdpReview" {
		t.Errorf("projectDesign's only task must be a command-less review of the computed SdpReview, got %+v", gate)
	}
}

// A review that names no dispatch task is legal only where there is none to
// name — and projectDesign is the only such lifecycle.
func TestLifecycles_OnlyProjectDesignReviewsNothing(t *testing.T) {
	for _, l := range Lifecycles() {
		for _, task := range l.Tasks {
			if task.Kind == LifecycleTaskReview && task.Reviews == "" && l.Type != "projectDesign" {
				t.Errorf("%s: review task %q names no dispatch task", l.Type, task.ID)
			}
		}
	}
}

// workerClass is not free text: it is the charter the task's command adopts.
func TestLifecycles_CommandsAreDispatchableAndNameTheirAgent(t *testing.T) {
	for _, l := range Lifecycles() {
		for _, task := range l.Tasks {
			if task.Kind == LifecycleTaskJob {
				continue // a job's command is the venue's routing slug, not a slash command
			}
			if task.Command == "" {
				if task.WorkerClass != "" {
					t.Errorf("%s: task %q has a workerClass but no command", l.Type, task.ID)
				}
				continue
			}
			m, ok := ManifestFor(task.Command)
			if !ok {
				t.Errorf("%s: task %q names command %q, which has no step manifest", l.Type, task.ID, task.Command)
				continue
			}
			if m.Agent != task.WorkerClass {
				t.Errorf("%s: task %q workerClass = %q, but /%s adopts %q", l.Type, task.ID, task.WorkerClass, task.Command, m.Agent)
			}
		}
	}
}

func TestLifecycles_ResultsAreCopies(t *testing.T) {
	a, _ := LifecycleFor("service")
	a.Phases[0].Weight = 99
	a.Tasks[1].DependsOn[0] = "mutated"
	b, _ := LifecycleFor("service")
	if b.Phases[0].Weight != 15 || b.Tasks[1].DependsOn[0] != "srs" {
		t.Errorf("a caller's mutation leaked into the package data: %+v", b)
	}
	c, _ := LifecycleFor("architecture")
	c.Tasks[0].SendsUpstreamTo[0].Gate = "mutated"
	if d, _ := LifecycleFor("architecture"); d.Tasks[0].SendsUpstreamTo[0].Gate != "coreUseCasesReview" {
		t.Errorf("a caller's mutation of an upstream route leaked into the package data: %+v", d.Tasks[0])
	}
}

func TestParseLifecycles_RejectsUnknownFields(t *testing.T) {
	if _, err := parseLifecycles([]byte(`{"lifecycles":[{"type":"x","phases":[],"tasks":[],"wieght":1}]}`)); err == nil {
		t.Error("an unknown field must be a parse error, so a typo cannot ship as a silently dropped value")
	}
}

func validFixture() Lifecycle {
	return Lifecycle{
		Type: "fixture",
		Phases: []LifecyclePhase{
			{ID: "a", Label: "A", Weight: 60, Gate: "aReview", ExitCriterion: "A passes review"},
			{ID: "b", Label: "B", Weight: 40, Gate: "bReview", ExitCriterion: "B passes review"},
		},
		Tasks: []LifecycleTask{
			{ID: "aDraft", Kind: LifecycleTaskDispatch, Title: "Draft A", Phase: "a", DependsOn: []string{}, Command: "mission-draft", WorkerClass: "system-architect", ArtifactKind: "A"},
			{ID: "aReview", Kind: LifecycleTaskReview, Title: "Review A", Phase: "a", DependsOn: []string{"aDraft"}, Reviews: "aDraft"},
			{ID: "bDraft", Kind: LifecycleTaskDispatch, Title: "Draft B", Phase: "b", DependsOn: []string{"aReview"}, Command: "glossary-draft", WorkerClass: "system-architect", ArtifactKind: "B"},
			{ID: "bReview", Kind: LifecycleTaskReview, Title: "Review B", Phase: "b", DependsOn: []string{"bDraft"}, Reviews: "bDraft"},
		},
	}
}

func TestValidateLifecycle_AcceptsTheFixtureAndAGateOnlyLifecycle(t *testing.T) {
	if problems := ValidateLifecycle(validFixture()); len(problems) != 0 {
		t.Fatalf("the valid fixture was rejected: %v", problems)
	}
	gateOnly := Lifecycle{
		Type:   "gateOnly",
		Phases: []LifecyclePhase{{ID: "g", Label: "G", Weight: 100, Gate: "gReview", ExitCriterion: "G is approved"}},
		Tasks:  []LifecycleTask{{ID: "gReview", Kind: LifecycleTaskReview, Title: "Review G", Phase: "g", DependsOn: []string{}, ArtifactKind: "G"}},
	}
	if problems := ValidateLifecycle(gateOnly); len(problems) != 0 {
		t.Fatalf("a lifecycle with no dispatch task may have a review that names none: %v", problems)
	}
}

// The route from integration back to the plan (and from the plan back to design review) exists on exactly the lifecycles that bind a
// plan; the integration lifecycle shares the command but has no stp to send back to.
func TestLifecycles_StpSendsBackToDesignReview(t *testing.T) {
	for _, typ := range []string{"service", "frontend"} {
		l, ok := LifecycleFor(typ)
		if !ok {
			t.Fatalf("no %s lifecycle", typ)
		}
		for _, task := range l.Tasks {
			switch task.ID {
			case "stp":
				if task.SendsBackTo != "designReview" {
					t.Errorf("%s.stp sendsBackTo = %q, want designReview", typ, task.SendsBackTo)
				}
			case "integration":
				if task.SendsBackTo != "stpReview" {
					t.Errorf("%s.integration sendsBackTo = %q, want stpReview", typ, task.SendsBackTo)
				}
			}
		}
	}
}

func TestLifecycles_OnlyPlanBindingIntegrationsSendBack(t *testing.T) {
	for _, l := range lifecycles {
		for _, task := range l.Tasks {
			want := ""
			if task.ID == "integration" && (l.Type == "service" || l.Type == "frontend" || l.Type == "machineClient") {
				want = "stpReview"
			}
			if task.ID == "stp" && (l.Type == "service" || l.Type == "frontend") {
				want = "designReview"
			}
			if task.SendsBackTo != want {
				t.Errorf("%s.%s sendsBackTo = %q, want %q", l.Type, task.ID, task.SendsBackTo, want)
			}
		}
	}
}

func TestValidateLifecycle_ChecksSendBackRoutes(t *testing.T) {
	route := func(mutate func(*Lifecycle)) []string {
		l := validFixture()
		// The legal shape: bDraft sends back to aReview, and nothing else follows aReview
		// without following bDraft.
		l.Tasks[2].DependsOn = []string{"aReview"}
		l.Tasks[2].SendsBackTo = "aReview"
		mutate(&l)
		return ValidateLifecycle(l)
	}
	if got := route(func(*Lifecycle) {}); len(got) != 0 {
		t.Errorf("a safe route was refused: %v", got)
	}
	for name, tc := range map[string]struct {
		mutate func(*Lifecycle)
		want   string
	}{
		"on a review":        {func(l *Lifecycle) { l.Tasks[3].SendsBackTo = "aReview" }, "only a dispatch task"},
		"to no review":       {func(l *Lifecycle) { l.Tasks[2].SendsBackTo = "aDraft" }, "not a review with a reviews target"},
		"to an unknown task": {func(l *Lifecycle) { l.Tasks[2].SendsBackTo = "ghost" }, "not a review with a reviews target"},
		"to a review it does not wait on": {func(l *Lifecycle) {
			l.Tasks = append(l.Tasks, LifecycleTask{ID: "cDraft", Kind: LifecycleTaskDispatch, Title: "Draft C", Phase: "b", DependsOn: []string{"aDraft"}, Command: "glossary-draft", WorkerClass: "system-architect", ArtifactKind: "C", SendsBackTo: "aReview"})
		}, "which it does not wait on"},
		"to its own review":           {func(l *Lifecycle) { l.Tasks[2].SendsBackTo = "bReview" }, "which waits on it"},
		"a waitsOn on a missing task": {func(l *Lifecycle) { l.Tasks[2].WaitsOn = []string{"ghost"} }, "not an earlier task"},
		"consuming the reopened dispatch": {func(l *Lifecycle) {
			l.Tasks = append(l.Tasks, LifecycleTask{ID: "consumer", Kind: LifecycleTaskDispatch, Title: "Consumer", Phase: "b", DependsOn: []string{"aDraft"}, Command: "glossary-draft", WorkerClass: "system-architect", ArtifactKind: "K"})
			l.Tasks[2].SendsBackTo = "aReview"
		}, "passes behind that review"},
		"leaving a stale pass": {func(l *Lifecycle) {
			l.Tasks = append(l.Tasks, LifecycleTask{ID: "other", Kind: LifecycleTaskReview, Title: "Other", Phase: "b", DependsOn: []string{"aReview"}, Reviews: "aDraft"})
		}, "passes behind that review"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := route(tc.mutate); !strings.Contains(strings.Join(got, "; "), tc.want) {
				t.Errorf("got %v, want a problem naming %q", got, tc.want)
			}
		})
	}
}

func TestValidateLifecycle_RejectsEachDefect(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(l *Lifecycle)
		want   string
	}{
		{"cycle", func(l *Lifecycle) { l.Tasks[0].DependsOn = []string{"bReview"} }, "not an earlier task"},
		{"self dependency", func(l *Lifecycle) { l.Tasks[1].DependsOn = []string{"aReview"} }, "not an earlier task"},
		{"unknown dependency", func(l *Lifecycle) { l.Tasks[1].DependsOn = []string{"ghost"} }, "not an earlier task"},
		{"duplicate task id", func(l *Lifecycle) { l.Tasks[2].ID = "aDraft" }, "empty or not unique"},
		{"unknown kind", func(l *Lifecycle) { l.Tasks[0].Kind = "spike" }, "unknown kind"},
		{"unknown phase", func(l *Lifecycle) { l.Tasks[0].Phase = "zzz" }, "unknown phase"},
		{"dispatch without a command", func(l *Lifecycle) { l.Tasks[0].Command = "" }, "needs a command"},
		{"two roots", func(l *Lifecycle) { l.Tasks[2].DependsOn = []string{} }, "root tasks"},
		{"weights do not sum to 100", func(l *Lifecycle) { l.Phases[0].Weight = 50 }, "sum to 90"},
		{"duplicate phase id", func(l *Lifecycle) { l.Phases[1].ID = "a" }, "phase id"},
		{"gate is a dispatch task", func(l *Lifecycle) { l.Phases[0].Gate = "aDraft" }, "must be a review task in that phase"},
		{"gate lives in another phase", func(l *Lifecycle) { l.Phases[0].Gate = "bReview" }, "must be a review task in that phase"},
		{"no gate", func(l *Lifecycle) { l.Phases[0].Gate = "" }, "must be a review task in that phase"},
		{"a phase task its gate does not wait for", func(l *Lifecycle) { l.Tasks[2].Phase = "a" }, "not upstream of its phase gate"},
		{"reviews a non-ancestor", func(l *Lifecycle) { l.Tasks[1].Reviews = "bDraft" }, "not an ancestor dispatch task"},
		{"reviews a review", func(l *Lifecycle) { l.Tasks[3].Reviews = "aReview" }, "not an ancestor dispatch task"},
		{"review names nothing", func(l *Lifecycle) { l.Tasks[1].Reviews = "" }, "must name the dispatch task"},
		{"dispatch claims to review", func(l *Lifecycle) { l.Tasks[2].Reviews = "aDraft" }, "only a review task"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := validFixture()
			c.mutate(&l)
			problems := ValidateLifecycle(l)
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, c.want) }) {
				t.Fatalf("problems = %v, want one containing %q", problems, c.want)
			}
		})
	}
}

// planFixture is a lifecycle with an STP dispatch and its review and an Integration dispatch
// whose dependencies are the argument: integration's scenario checks are generated from the
// reviewed plan, so it must transitively wait on that review.
func planFixture(integrationDependsOn ...string) Lifecycle {
	return Lifecycle{
		Type: "planFixture",
		Phases: []LifecyclePhase{
			{ID: "plan", Label: "Plan", Weight: 40, Gate: "stpReview", ExitCriterion: "The plan passes review"},
			{ID: "run", Label: "Run", Weight: 60, Gate: "testing", ExitCriterion: "The run passes"},
		},
		Tasks: []LifecycleTask{
			{ID: "stp", Kind: LifecycleTaskDispatch, Title: "Plan", Phase: "plan", DependsOn: []string{}, Command: "service-test-plan", WorkerClass: "test-engineer", ArtifactKind: artifactKindSTP},
			{ID: "stpReview", Kind: LifecycleTaskReview, Title: "Plan Review", Phase: "plan", DependsOn: []string{"stp"}, Reviews: "stp"},
			{ID: "integration", Kind: LifecycleTaskDispatch, Title: "Integration", Phase: "run", DependsOn: integrationDependsOn, Command: "service-integration", WorkerClass: "system-architect", ArtifactKind: artifactKindIntegration},
			{ID: "testing", Kind: LifecycleTaskReview, Title: "Testing", Phase: "run", DependsOn: []string{"integration"}, Reviews: "integration"},
		},
	}
}

func TestValidateLifecycle_IntegrationWaitsOnTheTestPlanReview(t *testing.T) {
	if got := ValidateLifecycle(planFixture("stpReview")); len(got) != 0 {
		t.Errorf("integration waiting on the plan review was refused: %v", got)
	}
	got := strings.Join(ValidateLifecycle(planFixture("stp")), "; ")
	if !strings.Contains(got, `task "integration" integrates before the test plan review "stpReview" has passed`) {
		t.Errorf("got %q, want integration refused for not waiting on stpReview", got)
	}
}

// An ordering-only edge schedules but consumes nothing, so a task that merely waits on the
// reopened review is not stale and the route stays valid; the same task depending on it is
// refused unless it also waits on the source (the stale-pass case above), and a waitsOn on the
// source satisfies the rule.
func TestValidateLifecycle_WaitsOnOrdersButIsNotAnInput(t *testing.T) {
	base := func(mutate func(*Lifecycle)) []string {
		l := Lifecycle{Type: "x", Phases: []LifecyclePhase{{ID: "p", Label: "P", Weight: 100, Gate: "rev", ExitCriterion: "ok"}}, Tasks: []LifecycleTask{
			{ID: "design", Kind: LifecycleTaskDispatch, Title: "D", Phase: "p", Command: "glossary-draft", WorkerClass: "system-architect", ArtifactKind: "D"},
			{ID: "designRev", Kind: LifecycleTaskReview, Title: "DR", Phase: "p", DependsOn: []string{"design"}, Reviews: "design"},
			{ID: "plan", Kind: LifecycleTaskDispatch, Title: "Plan", Phase: "p", DependsOn: []string{"designRev"}, Command: "glossary-draft", WorkerClass: "system-architect", ArtifactKind: "P", SendsBackTo: "designRev"},
			{ID: "planRev", Kind: LifecycleTaskReview, Title: "PR", Phase: "p", DependsOn: []string{"plan"}, Reviews: "plan"},
			{ID: "build", Kind: LifecycleTaskDispatch, Title: "B", Phase: "p", DependsOn: []string{"designRev"}, WaitsOn: []string{"planRev"}, Command: "glossary-draft", WorkerClass: "system-architect", ArtifactKind: "B"},
			{ID: "rev", Kind: LifecycleTaskReview, Title: "R", Phase: "p", DependsOn: []string{"build", "planRev"}, Reviews: "build"},
		}}
		mutate(&l)
		return ValidateLifecycle(l)
	}
	if got := base(func(*Lifecycle) {}); len(got) != 0 {
		t.Errorf("build consumes the design and waits on the plan review, yet was refused: %v", got)
	}
	// A parallel sibling that consumes the design and does not wait on the source is refused.
	if got := base(func(l *Lifecycle) { l.Tasks[4].WaitsOn = nil }); !strings.Contains(strings.Join(got, ";"), "passes behind that review") {
		t.Errorf("a parallel sibling was accepted: %v", got)
	}
	if got := base(func(l *Lifecycle) { l.Tasks[4].WaitsOn = []string{"plan"} }); len(got) != 0 {
		t.Errorf("a waitsOn on the source itself was refused: %v", got)
	}
	// Depending on the reopened dispatch itself consumes it, whatever else the task waits on.
	if got := base(func(l *Lifecycle) {
		l.Tasks[4].DependsOn = []string{"design"}
		l.Tasks[4].WaitsOn = []string{"designRev"}
	}); !strings.Contains(strings.Join(got, ";"), "passes behind that review") {
		t.Errorf("a task consuming the reopened dispatch was accepted: %v", got)
	}
}

// An integration or a review needs its subject as an INPUT; an ordering-only waitsOn is not one.
func TestValidateLifecycle_OrderingEdgeDoesNotSatisfyAnInputRequirement(t *testing.T) {
	for _, key := range []string{"service", "frontend"} {
		l, _ := LifecycleFor(key)
		integ := slices.IndexFunc(l.Tasks, func(x LifecycleTask) bool { return x.ID == "integration" })
		l.Tasks[integ].DependsOn = []string{"codeReview"}
		l.Tasks[integ].WaitsOn = []string{"stpReview"}
		if got := strings.Join(ValidateLifecycle(l), ";"); !strings.Contains(got, "integrates before the test plan review") {
			t.Errorf("%s: an integration that only waitsOn stpReview was accepted: %s", key, got)
		}
		l, _ = LifecycleFor(key)
		rv := slices.IndexFunc(l.Tasks, func(x LifecycleTask) bool { return x.ID == "stpReview" })
		l.Tasks[rv].DependsOn = []string{"designReview"}
		l.Tasks[rv].WaitsOn = []string{"stp"}
		if got := strings.Join(ValidateLifecycle(l), ";"); !strings.Contains(got, "not an ancestor dispatch task") {
			t.Errorf("%s: a review that only waitsOn its dispatch was accepted: %s", key, got)
		}
	}
	l, _ := LifecycleFor("service")
	c := slices.IndexFunc(l.Tasks, func(x LifecycleTask) bool { return x.ID == "construction" })
	l.Tasks[c].WaitsOn = []string{"ghost"}
	if got := strings.Join(ValidateLifecycle(l), ";"); !strings.Contains(got, `waits on "ghost"`) {
		t.Errorf("a bad waitsOn reference must name its edge kind: %s", got)
	}
}

// Chained send-backs (integration -> stpReview, then stp -> designReview) are accepted because
// the engine restages every passed task input-downstream of a reopened review (checkSendBackRoutes
// doc, task 5.7); the shipped service and frontend lifecycles hold exactly this shape.
func TestLifecycles_ChainedSendBacksAreAcceptedBecauseTheEngineRestages(t *testing.T) {
	for _, key := range []string{"service", "frontend"} {
		l, _ := LifecycleFor(key)
		got := map[string]string{}
		for _, task := range l.Tasks {
			if task.SendsBackTo != "" {
				got[task.ID] = task.SendsBackTo
			}
		}
		if got["integration"] != "stpReview" || got["stp"] != "designReview" {
			t.Fatalf("%s: send-backs = %v, want the chain integration->stpReview, stp->designReview", key, got)
		}
		if problems := ValidateLifecycle(l); len(problems) != 0 {
			t.Errorf("%s: the chained send-backs were refused: %v", key, problems)
		}
	}
}

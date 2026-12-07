package testplan

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// acceptanceFormOf is AcceptanceForm(p), which must derive.
func acceptanceFormOf(t *testing.T, p methodcheck.Project) PlanForm {
	t.Helper()
	f, err := AcceptanceForm(p)
	if err != nil {
		t.Fatalf("AcceptanceForm: %v", err)
	}
	return f
}

// residualVariants is every residual acceptance variant of p (scenario.AcceptanceResidual over every
// client contract), once each, by id.
func residualVariants(t *testing.T, p methodcheck.Project) map[string]scenario.Scenario {
	t.Helper()
	in, r, err := newDesign(p).derived()
	if err != nil {
		t.Fatal(err)
	}
	var clients []string
	for key, c := range in.Contracts {
		if c.Client {
			clients = append(clients, key)
		}
	}
	residual := map[string]bool{}
	for _, rs := range scenario.AcceptanceResidual(r.Scenarios, clients) {
		residual[rs.Scenario] = true
	}
	out := map[string]scenario.Scenario{}
	for _, v := range scenario.ForAcceptance(r.Scenarios, clients) {
		if residual[v.ID] {
			out[v.ID] = v
		}
	}
	return out
}

func scenarioFormNamed(t *testing.T, f PlanForm, id string) ScenarioForm {
	t.Helper()
	i := slices.IndexFunc(f.Scenarios, func(sf ScenarioForm) bool { return sf.ID == id })
	if i < 0 {
		t.Fatalf("the form has no scenario %s", id)
	}
	return f.Scenarios[i]
}

func holeNamed(t *testing.T, hs []Hole, id HoleID) Hole {
	t.Helper()
	i := slices.IndexFunc(hs, func(h Hole) bool { return h.ID == id })
	if i < 0 {
		ids := make([]string, 0, len(hs))
		for _, h := range hs {
			ids = append(ids, string(h.ID))
		}
		t.Fatalf("no hole %s among %s", id, strings.Join(ids, ", "))
	}
	return hs[i]
}

const (
	accWorkAPI  = "work-the-list-P1@todoApi"      // the agent works the list through the REST client; the member is told
	accResumeWA = "resume-the-list-P2@todoWebApp" // the member opens the list in the browser; the agent is told
	accSource   = "work-the-list-P1"              // accWorkAPI's source scenario, as todoApi's own plan projects it
)

// The acceptance form is the plan form keyed "acceptance": one ScenarioForm per residual acceptance
// variant ("<scenario>@<client>", scenario.AcceptanceResidual), once each, in id order, and nothing else.
// Each step keeps the variant's seq and op and names the contract its stimulus lands on, which a step of a
// cross-client variant changes from step to step.
func TestAcceptanceForm_OneFormPerResidualVariant(t *testing.T) {
	p := todomvc(t)
	f := acceptanceFormOf(t, p)
	if f.Contract != AcceptanceKey || AcceptanceKey != "acceptance" {
		t.Fatalf("form contract = %q, want %q", f.Contract, "acceptance")
	}
	variants := residualVariants(t, p)
	want := sortedKeys(variants)
	var got []string
	for _, sf := range f.Scenarios {
		got = append(got, sf.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("scenario forms = %v, want one per residual variant, in id order: %v", got, want)
	}
	contractOf := map[string]string{}
	for key := range p.ServiceContracts {
		contractOf[scenario.Normalize(key)] = key
	}
	targets := map[string]bool{}
	for _, sf := range f.Scenarios {
		v := variants[sf.ID]
		if len(sf.Steps) != len(v.Stimuli) {
			t.Fatalf("%s: %d steps, want the variant's %d", sf.ID, len(sf.Steps), len(v.Stimuli))
		}
		for i, st := range sf.Steps {
			stim := v.Stimuli[i]
			if st.Seq != stim.Seq || st.Op != stim.Input.Op {
				t.Errorf("%s step %d = s%d %s, want s%d %s", sf.ID, i, st.Seq, st.Op, stim.Seq, stim.Input.Op)
			}
			if want := contractOf[stim.Input.To]; st.Contract != want {
				t.Errorf("%s s%d lands on %q, want contract %q", sf.ID, st.Seq, st.Contract, want)
			}
			targets[st.Contract] = true
		}
	}
	// The cross-client variant walks the browser and then the MCP server: one plan, several contracts.
	cross := scenarioFormNamed(t, f, "reword-a-todo-P2@todoMcpServer")
	if cross.Steps[0].Contract != "todoWebApp" || cross.Steps[2].Contract != "todoMcpServer" {
		t.Errorf("reword-a-todo-P2@todoMcpServer steps land on %q then %q, want todoWebApp then todoMcpServer", cross.Steps[0].Contract, cross.Steps[2].Contract)
	}
	if len(targets) < 3 {
		t.Errorf("the variants land on %v: want the form to span the clients", targets)
	}
	// A browser step is a gesture (one act hole) and states no outcome of its own.
	web := scenarioFormNamed(t, f, accResumeWA)
	if st := web.Steps[0]; len(st.Inputs) != 1 || st.Inputs[0].Kind != HoleKindAct || len(st.Expect.Accepts) != 0 {
		t.Errorf("%s s1 = inputs %+v, expect accepts %v: want one act hole and an expect that accepts nothing", accResumeWA, st.Inputs, st.Expect.Accepts)
	}
	if web.Entry == "" {
		t.Errorf("%s drives the browser, so it opens the surface's entry screen first (ScenarioForm.Entry)", accResumeWA)
	}
	// The reply addressed to another actor (the residual's reason) is observed through a probe, read as
	// whoever the engineer names: the step has an effect choice.
	if st := scenarioFormNamed(t, f, accWorkAPI).Steps[0]; st.Effect == nil || len(st.Effect.Options) == 0 {
		t.Errorf("%s s1's outcome is told to another actor: want an effect hole with probe options, got %+v", accWorkAPI, st.Effect)
	}
}

// A step the acceptance variant shares with a client plan (the same stimulus of the same source scenario,
// in the plan of the contract it lands on) offers, on each input hole, a PlanLiteral ref target naming
// that plan's input hole: the acceptance plan reuses the client plan's literal instead of restating it
// (it replaces planRef and ATP-REF). Check resolves it against the recorded plans: a ref to a hole the
// client plan answers with a Literal is clean; to a hole it does not answer, a VALUE/ref-target finding.
func TestAcceptanceForm_SharedStepOffersPlanLiteral(t *testing.T) {
	p := todomvc(t)
	f := acceptanceFormOf(t, p)
	sf := scenarioFormNamed(t, f, accWorkAPI)
	step := sf.Steps[0]
	clientHole := InputHole(accSource, 1, "wording")
	want := refTargetID(PlanLiteral{Component: "todoApi", Scenario: accSource, Hole: clientHole}, nil)
	in := holeNamed(t, step.Inputs, InputHole(accWorkAPI, 1, "wording"))
	if !slices.Contains(in.RefTargets, want) {
		t.Fatalf("input hole %s offers %v, want the PlanLiteral %s", in.ID, in.RefTargets, want)
	}
	i := slices.IndexFunc(sf.Targets, func(rt RefTarget) bool { return rt.ID == want })
	if i < 0 {
		t.Fatalf("scenario targets %v lack %s", sf.Targets, want)
	}
	if got, want := string(f.Schemas[sf.Targets[i].Schema]), string(f.Schemas[in.Schema]); got != want {
		t.Errorf("the PlanLiteral's schema %s is not the input's %s: a shared input is the same parameter", got, want)
	}
	// The target is the client plan's own input hole: todoApi's form has it.
	client := formOf(t, p, "todoApi")
	cs := scenarioFormNamed(t, client, accSource)
	holeNamed(t, cs.Steps[0].Inputs, clientHole)

	// Check resolves the ref against the recorded client plan.
	r := witnessOf(t, p, AcceptanceKey)
	r.Holes[in.ID] = Ref{Target: want}
	todoAPI := witnessOf(t, p, "todoApi")
	if fs := checkRecord(t, p, AcceptanceKey, r, CheckOptions{Plans: map[string]TestPlanRecord{"todoApi": todoAPI}}); len(fs) > 0 {
		t.Fatalf("a PlanLiteral to a literal of the recorded todoApi plan: Check = %s, want none", renderFindings(fs))
	}
	unanswered := todoAPI
	unanswered.Holes = map[HoleID]Fill{}
	for id, fl := range todoAPI.Holes {
		if id != clientHole {
			unanswered.Holes[id] = fl
		}
	}
	if f := onlyFinding(t, checkRecord(t, p, AcceptanceKey, r, CheckOptions{Plans: map[string]TestPlanRecord{"todoApi": unanswered}}), CodeValueRefTarget, in.ID); !strings.Contains(f.Message(), "does not answer with a literal") {
		t.Errorf("an unanswered client hole: message %q, want it to say the plan does not answer it with a literal", f.Message())
	}
	if f := onlyFinding(t, checkRecord(t, p, AcceptanceKey, r, CheckOptions{}), CodeValueRefTarget, in.ID); !strings.Contains(f.Message(), "is not recorded") {
		t.Errorf("an unrecorded client plan: message %q, want it to say the plan is not recorded", f.Message())
	}
}

// The browser serves one identity per launch: which principal it runs as is a RunAs choice hole,
// principal/browser, over the form's principals (it replaces browserActor and ATP-BROWSER). A probe's "as"
// is a principal-key choice too (it replaces ATP-PROBE-AS). Check judges both as any principal choice.
func TestAcceptanceForm_BrowserActorIsAChoice(t *testing.T) {
	p := todomvc(t)
	f := acceptanceFormOf(t, p)
	if f.Browser == nil {
		t.Fatal("the todomvc variants drive the browser, so the form has a browser hole")
	}
	b := *f.Browser
	var principals []OptionID
	for _, h := range f.Principals {
		actor, _ := principalActor(h.ID)
		principals = append(principals, principalOption(actor))
	}
	if b.ID != "principal/browser" || b.Kind != HoleKindPrincipal || !slices.Equal(b.Accepts, []FillKind{FillChoose}) || !slices.Equal(b.Catalog, principals) {
		t.Fatalf("browser hole = %+v, want principal/browser, a principal choice over %v", b, principals)
	}
	// A probe's as: a principal choice over the same catalog.
	st := scenarioFormNamed(t, f, accWorkAPI).Steps[0]
	var as *Hole
	for _, o := range st.Effect.Options {
		for _, oh := range o.Holes {
			if oh.Kind == HoleKindPrincipal {
				as = &oh
			}
		}
	}
	if as == nil || !slices.Equal(as.Accepts, []FillKind{FillChoose}) || !slices.Equal(as.Catalog, principals) {
		t.Fatalf("a probe's as hole = %+v, want a principal choice over %v", as, principals)
	}

	r := witnessOf(t, p, AcceptanceKey)
	if _, ok := r.Holes[b.ID].(Choose); !ok {
		t.Fatalf("the witness answers %s with %T, want a choice", b.ID, r.Holes[b.ID])
	}
	r.Holes[b.ID] = Choose{Option: "principal:nobody", Holes: map[HoleID]Fill{}}
	onlyFinding(t, checkRecord(t, p, AcceptanceKey, r, CheckOptions{}), CodeRunAsMissing, b.ID)
	delete(r.Holes, b.ID)
	onlyFinding(t, checkRecord(t, p, AcceptanceKey, r, CheckOptions{}), CodeValueShape, b.ID)
}

// The soundness anchor of the acceptance plan: the witness of its form checks clean.
func TestAcceptance_WitnessChecksClean(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, AcceptanceKey)
	f := acceptanceFormOf(t, p)
	if r.Contract != AcceptanceKey || r.FormDigest != f.Digest {
		t.Fatalf("witness = contract %q digest %q, want %q %q", r.Contract, r.FormDigest, AcceptanceKey, f.Digest)
	}
	if fs := checkRecord(t, p, AcceptanceKey, r, CheckOptions{}); len(fs) > 0 {
		t.Fatalf("Check(acceptance witness) = %s, want none", renderFindings(fs))
	}
	if len(r.Principals) == 0 || len(r.Holes) == 0 {
		t.Fatalf("the witness fills nothing: %+v", r)
	}
}

// The key "acceptance" routes in one place: Form dispatches it to AcceptanceForm, and Check, Witness and
// STALE reach the acceptance plan through Form, with no special case of their own.
func TestForm_AcceptanceKeyDispatches(t *testing.T) {
	p := todomvc(t)
	viaForm := formOf(t, p, AcceptanceKey)
	if direct := acceptanceFormOf(t, p); !reflect.DeepEqual(viaForm, direct) {
		t.Fatalf("Form(p, %q) differs from AcceptanceForm(p)", AcceptanceKey)
	}
	r := witnessOf(t, p, AcceptanceKey)
	if r.FormDigest != viaForm.Digest {
		t.Fatalf("the witness answers digest %s, Form's is %s", r.FormDigest, viaForm.Digest)
	}
	// STALE through Form: a fill of an older form missing a hole of this one.
	hole := scenarioFormNamed(t, viaForm, accWorkAPI).Steps[0].Expect.ID
	stale := r
	stale.FormDigest = "an-older-form"
	stale.Holes = map[HoleID]Fill{}
	for id, fl := range r.Holes {
		if id != hole {
			stale.Holes[id] = fl
		}
	}
	onlyFinding(t, checkRecord(t, p, AcceptanceKey, stale, CheckOptions{}), CodeStaleMissing, hole)
	// A key that is neither a contract nor the acceptance plan's is still refused.
	fs := checkRecord(t, p, "acceptanceX", r, CheckOptions{})
	if len(fs) == 0 || fs[len(fs)-1].Code != CodeValueUnknownContract {
		t.Fatalf("Check under an unknown key = %s, want VALUE/unknown-contract", renderFindings(fs))
	}
	// Obligations follow the same key.
	obs, err := Obligations(p, AcceptanceKey)
	if err != nil || len(obs) == 0 {
		t.Fatalf("Obligations(p, %q) = %d, %v", AcceptanceKey, len(obs), err)
	}
}

// A probe that re-reads an acceptance step (the step's own op, on the contract the step lands on, with
// the step's own inputs) is OBS/probe-self, judged against that contract, not the acceptance plan's key.
func TestAcceptance_ProbeSelfJudgedOnTheStepsContract(t *testing.T) {
	p := todomvc(t)
	const variant = "resume-the-list-P1@todoApi"
	st := scenarioFormNamed(t, acceptanceFormOf(t, p), variant).Steps[0]
	if st.Op != "ListOpenList" || st.Effect == nil {
		t.Fatalf("fixture drift: %s s1 is %s with effect %v", variant, st.Op, st.Effect)
	}
	r := witnessOf(t, p, AcceptanceKey)
	self := OptionID("probe:todo-api.ListOpenList")
	o, ok := optionIn(st.Effect.Options, self)
	if !ok {
		t.Fatalf("%s s1 offers no %s", variant, self)
	}
	holes := map[HoleID]Fill{}
	for _, oh := range o.Holes {
		switch oh.Kind {
		case HoleKindInput:
			holes[oh.ID] = r.Holes[InputHole(variant, 1, lastSegment(oh.ID))]
		case HoleKindExpect:
			holes[oh.ID] = Fails{Code: "Refused"}
		case HoleKindPrincipal:
			holes[oh.ID] = Choose{Option: oh.Catalog[0], Holes: map[HoleID]Fill{}}
		default:
			t.Fatalf("unexpected probe hole %s", oh.ID)
		}
	}
	r.Holes[st.Effect.ID] = Choose{Option: self, Holes: holes}
	onlyFinding(t, checkRecord(t, p, AcceptanceKey, r, CheckOptions{}), CodeObsProbeSelf, st.Effect.ID)
}

// A browser surface is reached only through its page, by a gesture, never by a call: no effect hole
// offers a probe of one, though a Client's Surface lists its reads (todoApi's lists todo-web-app.OpenList).
// A machine client's read is offered.
func TestAcceptanceForm_NoProbeOfABrowserSurface(t *testing.T) {
	p := todomvc(t)
	if !slices.ContainsFunc(Surface(p, "todoApi"), func(so SurfaceOp) bool { return so.Component == "todo-web-app" && so.Op == "OpenList" }) {
		t.Fatal("fixture drift: todoApi's Surface no longer lists todo-web-app.OpenList")
	}
	f := acceptanceFormOf(t, p)
	offered := map[OptionID]bool{}
	for _, sf := range f.Scenarios {
		for _, st := range sf.Steps {
			if st.Effect == nil {
				continue
			}
			for _, o := range st.Effect.Options {
				offered[o.ID] = true
				if strings.HasPrefix(string(o.ID), "probe:todo-web-app.") || strings.HasPrefix(string(o.ID), "probe:todo-mcp-app.") {
					t.Errorf("%s s%d offers %s, a probe of a browser surface", sf.ID, st.Seq, o.ID)
				}
			}
		}
	}
	if !offered["probe:todo-api.ListOpenList"] {
		t.Errorf("the effect holes offer %v, want a machine client's read among them", slices.Sorted(maps.Keys(offered)))
	}
}

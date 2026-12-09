package testplan

import (
	"encoding/json"
	"maps"
	"os"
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

// checkAcceptance is Check of the acceptance record r, without the platform's OBS/no-host warning about
// the variants it skips (TestAcceptance_McpAppVariantsWaitOnTheHost judges that one).
func checkAcceptance(t *testing.T, p methodcheck.Project, r TestPlanRecord, o CheckOptions) []Finding {
	t.Helper()
	return slices.DeleteFunc(checkRecord(t, p, AcceptanceKey, r, o), func(f Finding) bool { return f.Code == CodeObsNoHost })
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
		if sf.Skip != nil {
			continue // the platform does not run it: no steps (TestAcceptance_McpAppVariantsWaitOnTheHost)
		}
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
// (it replaces the binding model's planRef). Check resolves it against the recorded plans: a ref to a hole the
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
	if fs := checkAcceptance(t, p, r, CheckOptions{Plans: map[string]TestPlanRecord{"todoApi": todoAPI}}); len(fs) > 0 {
		t.Fatalf("a PlanLiteral to a literal of the recorded todoApi plan: Check = %s, want none", renderFindings(fs))
	}
	unanswered := todoAPI
	unanswered.Holes = map[HoleID]Fill{}
	for id, fl := range todoAPI.Holes {
		if id != clientHole {
			unanswered.Holes[id] = fl
		}
	}
	if f := onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{Plans: map[string]TestPlanRecord{"todoApi": unanswered}}), CodeValueRefTarget, in.ID); !strings.Contains(f.Message(), "does not answer with a literal") {
		t.Errorf("an unanswered client hole: message %q, want it to say the plan does not answer it with a literal", f.Message())
	}
	if f := onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{}), CodeValueRefTarget, in.ID); !strings.Contains(f.Message(), "is not recorded") {
		t.Errorf("an unrecorded client plan: message %q, want it to say the plan is not recorded", f.Message())
	}
}

// A variant's browser serves one identity per launch: which principal it runs as is the variant's RunAs
// choice hole, <variant>/principal/browser, over exactly the principals of the actors its browser steps are
// made by (RUNAS). Running the member's browser as the agent is refused. A probe's "as" is a principal-key
// choice over the form's principals.
func TestAcceptanceForm_BrowserActorIsAChoice(t *testing.T) {
	p := todomvc(t)
	f := acceptanceFormOf(t, p)
	web := scenarioFormNamed(t, f, accResumeWA)
	if web.Browser == nil {
		t.Fatalf("%s drives the browser, so it has a browser hole", accResumeWA)
	}
	b := *web.Browser
	if b.ID != BrowserHole(accResumeWA) || b.ID != HoleID(accResumeWA+"/principal/browser") || b.Kind != HoleKindPrincipal ||
		!slices.Equal(b.Accepts, []FillKind{FillChoose}) || !slices.Equal(b.Catalog, []OptionID{"principal:team-member"}) {
		t.Fatalf("browser hole = %+v, want %s, a choice of exactly the member who makes its browser steps", b, BrowserHole(accResumeWA))
	}
	if scn, ok := BrowserHoleScenario(b.ID); !ok || scn != accResumeWA {
		t.Fatalf("BrowserHoleScenario(%s) = %q, %v", b.ID, scn, ok)
	}
	if api := scenarioFormNamed(t, f, accWorkAPI); api.Browser != nil {
		t.Errorf("%s has no browser step, yet a browser hole %+v", accWorkAPI, api.Browser)
	}
	// A probe's as: a principal choice over the form's principals.
	var principals []OptionID
	for _, h := range f.Principals {
		actor, _ := principalActor(h.ID)
		principals = append(principals, principalOption(actor))
	}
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
	if got, ok := r.Holes[b.ID].(Choose); !ok || got.Option != "principal:team-member" {
		t.Fatalf("the witness answers %s with %+v, want the member", b.ID, r.Holes[b.ID])
	}
	// Judged here: the hole's own options (one identity across variants is TestAcceptance_OneBrowserIdentity).
	own := func(fs []Finding) []Finding {
		return slices.DeleteFunc(fs, func(f Finding) bool { return f.Code == CodeRunAsBrowserIdentity })
	}
	r.Holes[b.ID] = Choose{Option: "principal:team-agent", Holes: map[HoleID]Fill{}}
	onlyFinding(t, own(checkAcceptance(t, p, r, CheckOptions{})), CodeRunAsMissing, b.ID)
	// Nor as another identity of the agent.
	r.Subjects = map[string]ExtraSubject{"agent-2": {Actor: "team-agent", Subject: "agent-2", Roles: []string{"agent"}}}
	r.Holes[b.ID] = Choose{Option: "subject:agent-2", Holes: map[HoleID]Fill{}}
	onlyFinding(t, own(checkAcceptance(t, p, r, CheckOptions{})), CodeRunAsMissing, b.ID)
	// Another identity of the member is one the hole admits.
	r.Subjects = map[string]ExtraSubject{"member-2": {Actor: "team-member", Subject: "bob", Roles: []string{"member"}}}
	r.Holes[b.ID] = Choose{Option: "subject:member-2", Holes: map[HoleID]Fill{}}
	if fs := own(checkAcceptance(t, p, r, CheckOptions{})); len(fs) > 0 {
		t.Fatalf("the browser as another identity of the member: %s, want none", renderFindings(fs))
	}
	r.Subjects = map[string]ExtraSubject{}
	delete(r.Holes, b.ID)
	onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{}), CodeValueShape, b.ID)
}

// todomvcEdited is the todomvc fixture with edit applied to its decoded JSON.
func todomvcEdited(t *testing.T, edit func(doc map[string]any)) methodcheck.Project {
	t.Helper()
	raw, err := os.ReadFile(todomvcPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := methodcheck.DecodeProject(out)
	if err != nil || !ok {
		t.Fatalf("decode: ok=%v err=%v", ok, err)
	}
	return p
}

// A variant whose browser steps two actors make cannot run under one browser identity: the use case must
// draw them by one actor (RUNAS-E/browser-actors, owned by the use cases, at the node of the step the other
// actor makes). Here reword-a-todo's decision is redrawn as the agent's.
func TestAcceptance_BrowserStepsOfTwoActorsAreTheUseCases(t *testing.T) {
	p := todomvcEdited(t, func(doc map[string]any) {
		uc := doc["slots"].(map[string]any)["4"].(map[string]any)["model"].(map[string]any)["decisions"].([]any)[3].(map[string]any)["useCase"].(map[string]any)
		uc["actors"] = append(uc["actors"].([]any), map[string]any{"id": "team-agent", "role": "Team Agent"})
		for _, n := range uc["activity"].(map[string]any)["nodes"].([]any) {
			if node := n.(map[string]any); node["id"] == "n2" {
				node["decidedBy"] = "team-agent"
			}
		}
		view := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)["dynamicViews"].([]any)[3].(map[string]any)
		for _, st := range view["steps"].([]any) {
			if step := st.(map[string]any); step["activityNodeId"] == "n2" {
				step["calls"].([]any)[0].(map[string]any)["from"] = "team-agent"
			}
		}
	})
	const variant = "reword-a-todo-P2@todoMcpServer"
	sf := scenarioFormNamed(t, acceptanceFormOf(t, p), variant)
	if sf.Browser == nil || !slices.Equal(sf.Browser.Catalog, []OptionID{"principal:team-member", "principal:team-agent"}) {
		t.Fatalf("%s browser hole = %+v, want a choice of the member and the agent", variant, sf.Browser)
	}
	fs := checkAcceptance(t, p, witnessOf(t, p, AcceptanceKey), CheckOptions{})
	i := slices.IndexFunc(fs, func(f Finding) bool { return strings.Contains(f.Message(), variant+" ") })
	if i < 0 || slices.ContainsFunc(fs, func(f Finding) bool { return f.Code != CodeRunAsBrowserActors || f.Family != RUNASE }) {
		t.Fatalf("Check = %s, want RUNAS-E/browser-actors only, one of them %s's", renderFindings(fs), variant)
	}
	f := fs[i]
	if f.Owner() != Owner(UseCases{}) || f.At() != Locus(UseCaseLocus{UseCase: "reword-a-todo", Node: "n2"}) {
		t.Fatalf("finding owned by %T at %+v, want the use cases at reword-a-todo n2", f.Owner(), f.At())
	}
	if r, ok := f.Remedies()[0].(AmendUseCase); !ok || r.Change != UseCaseChange(LinkActor{Actor: "team-member"}) {
		t.Fatalf("remedies %+v, want linking the member at the node", f.Remedies())
	}
}

// A variant through an MCP App runs only when the harness has an MCP host to drive one
// (MCPAppAcceptanceHost). Without it (today) the platform skips the variant (NoHost): it has no holes to
// fill, and Check warns once, owned by the platform, naming the variants. With it, the variants come back
// with their holes required.
func TestAcceptance_McpAppVariantsWaitOnTheHost(t *testing.T) {
	p := todomvc(t)
	const variant = "resume-the-list-P1@todoMcpApp"
	f := acceptanceFormOf(t, p)
	sf := scenarioFormNamed(t, f, variant)
	want := NoHost{Capability: CapabilityMCPAppAcceptanceHost, Surface: "todoMcpApp"}
	if sf.Skip != DerivedSkip(want) || len(sf.Steps) != 0 || sf.Browser != nil || len(sf.Setup.Accepts) != 0 || len(sf.Env.Accepts) != 0 {
		t.Fatalf("%s = skip %+v, %d steps, setup accepts %v: want %+v and no hole to fill", variant, sf.Skip, len(sf.Steps), sf.Setup.Accepts, want)
	}
	r := witnessOf(t, p, AcceptanceKey)
	for id := range r.Holes {
		if strings.HasPrefix(string(id), variant+"/") {
			t.Errorf("the witness fills %s of a variant the platform skips", id)
		}
	}
	fs := checkRecord(t, p, AcceptanceKey, r, CheckOptions{})
	if len(fs) != 1 || fs[0].Code != CodeObsNoHost || fs[0].ToMethodcheck().Severity != methodcheck.SeverityWarning ||
		fs[0].Owner() != Owner(Platform{Capability: CapabilityMCPAppAcceptanceHost}) || !strings.Contains(fs[0].Message(), variant) {
		t.Fatalf("Check(witness) = %s, want one platform Warning OBS/no-host naming %s", renderFindings(fs), variant)
	}

	d := newDesign(p)
	h := d.capabilities()
	h.MCPAppAcceptanceHost = true
	hosted, err := acceptanceFormWith(d, h)
	if err != nil {
		t.Fatal(err)
	}
	sf = scenarioFormNamed(t, hosted, variant)
	if sf.Skip != nil || len(sf.Steps) == 0 || sf.Browser == nil || len(sf.Setup.Accepts) == 0 {
		t.Fatalf("with an MCP host %s = skip %+v, %d steps: want it laid out, its holes required", variant, sf.Skip, len(sf.Steps))
	}
	if hosted.Digest == f.Digest {
		t.Errorf("the host coming moves the form's digest: a fill of the skipping form is stale")
	}
}

// A told-elsewhere outcome no non-blocking read of the step's surface can observe is the design's to cure,
// not an unfillable hole: the effect hole accepts nothing and Check raises OBS-E/no-reader, owned by the
// detailed design of the contract the step lands on. Here every client's read of the list is struck.
func TestAcceptance_UnobservableOutcomeIsTheDesigns(t *testing.T) {
	p := todomvc(t)
	for _, key := range []string{"todoApi", "todoMcpServer"} {
		sc := p.ServiceContracts[key]
		sc.Interface.Operations = slices.DeleteFunc(slices.Clone(sc.Interface.Operations), func(o methodcheck.ContractOperation) bool { return o.Name == "ListOpenList" })
		p.ServiceContracts[key] = sc
	}
	st := scenarioFormNamed(t, acceptanceFormOf(t, p), accWorkAPI).Steps[0]
	if st.Effect == nil || len(st.Effect.Options) != 0 || len(st.Effect.Accepts) != 0 {
		t.Fatalf("%s s1 effect = %+v, want a hole that accepts nothing: no probe to offer", accWorkAPI, st.Effect)
	}
	fs := checkAcceptance(t, p, witnessOf(t, p, AcceptanceKey), CheckOptions{})
	i := slices.IndexFunc(fs, func(f Finding) bool { return f.At() == Locus(ContractLocus{Contract: "todoApi", Op: "ListAddTodo"}) })
	if i < 0 {
		t.Fatalf("Check = %s, want OBS-E/no-reader at todoApi ListAddTodo", renderFindings(fs))
	}
	f := fs[i]
	if f.Code != CodeObsNoReader || f.Owner() != Owner(DetailedDesign{Component: "todo-api"}) {
		t.Fatalf("finding %s owned by %+v, want OBS-E/no-reader owned by todo-api's detailed design", renderFindings([]Finding{f}), f.Owner())
	}
	if r, ok := f.Remedies()[0].(AmendContract); !ok || r.Contract != "todoApi" {
		t.Fatalf("remedies %+v, want a change to todoApi", f.Remedies())
	}
	for _, f := range fs {
		if f.Owner() == Owner(ThisPlan{}) {
			t.Errorf("the plan cannot cure an unobservable outcome, yet: %s", renderFindings([]Finding{f}))
		}
	}
}

// A PlanLiteral escapes no VALUE judgment: the client plan's literal is judged against this hole's schema
// as a literal written here is, and a client plan that fills an older form of its contract is refused.
func TestAcceptance_PlanLiteralIsJudgedAsALiteral(t *testing.T) {
	p := todomvc(t)
	f := acceptanceFormOf(t, p)
	in := holeNamed(t, scenarioFormNamed(t, f, accWorkAPI).Steps[0].Inputs, InputHole(accWorkAPI, 1, "wording"))
	clientHole := InputHole(accSource, 1, "wording")
	r := witnessOf(t, p, AcceptanceKey)
	r.Holes[in.ID] = Ref{Target: refTargetID(PlanLiteral{Component: "todoApi", Scenario: accSource, Hole: clientHole}, nil)}

	bad := witnessOf(t, p, "todoApi")
	bad.Holes[clientHole] = lit(`42`)
	onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{Plans: map[string]TestPlanRecord{"todoApi": bad}}), CodeValueSchema, in.ID)

	stale := witnessOf(t, p, "todoApi")
	stale.FormDigest = "an-older-form"
	if f := onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{Plans: map[string]TestPlanRecord{"todoApi": stale}}), CodeValueRefTarget, in.ID); !strings.Contains(f.Message(), "older form") {
		t.Errorf("message %q, want it to name the older form", f.Message())
	}
}

// Each acceptance step names the System component its contract answers for, which a derived skip is keyed
// by (a facet's contract waits on its component's activity).
func TestAcceptanceForm_StepNamesItsComponent(t *testing.T) {
	st := scenarioFormNamed(t, acceptanceFormOf(t, todomvc(t)), accWorkAPI).Steps[0]
	if st.Contract != "todoApi" || st.Component != "todo-api" {
		t.Fatalf("step lands on contract %q component %q, want todoApi and its component todo-api", st.Contract, st.Component)
	}
}

// The soundness anchor of the acceptance plan: the witness of its form checks clean.
func TestAcceptance_WitnessChecksClean(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, AcceptanceKey)
	f := acceptanceFormOf(t, p)
	if r.Contract != AcceptanceKey || r.FormDigest != f.Digest {
		t.Fatalf("witness = contract %q digest %q, want %q %q", r.Contract, r.FormDigest, AcceptanceKey, f.Digest)
	}
	if fs := checkAcceptance(t, p, r, CheckOptions{}); len(fs) > 0 {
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
	onlyFinding(t, checkAcceptance(t, p, stale, CheckOptions{}), CodeStaleMissing, hole)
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
	onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{}), CodeObsProbeSelf, st.Effect.ID)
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

// The harness launches the app once per run, with one browser identity, so every browser variant runs its
// browser as one: a plan whose browser holes choose two identities (the member, and another identity of
// the member) is refused at the hole that departs from the choice most variants make (RUNAS/browser-identity,
// the plan's), naming the identities and offering those every variant can run as.
func TestAcceptance_OneBrowserIdentity(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, AcceptanceKey)
	r.Subjects = map[string]ExtraSubject{"member-2": {Actor: "team-member", Subject: "bob", Roles: []string{"member"}}}
	hole := BrowserHole(accResumeWA)
	r.Holes[hole] = Choose{Option: "subject:member-2", Holes: map[HoleID]Fill{}}
	f := onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{}), CodeRunAsBrowserIdentity, hole)
	if !strings.Contains(f.Message(), "choose one identity for every browser variant") || !strings.Contains(f.Message(), "subject:member-2") || !strings.Contains(f.Message(), "principal:team-member") {
		t.Errorf("message %q, want it to name both identities and ask for one", f.Message())
	}
	if pick, ok := f.Remedies()[0].(PickOption); !ok || !slices.Equal(pick.Options, []OptionID{"principal:team-member"}) {
		t.Errorf("remedies %+v, want a pick of the member, whom every browser variant can run as", f.Remedies())
	}
}

// The identity the browser variants are held to is the one most of them choose among those every variant
// can run as, not the first answered: a single outlier is one finding, at its own hole, even when it is
// the first browser variant of the form.
func TestAcceptance_BrowserIdentityAnchorsOnTheMajority(t *testing.T) {
	p := todomvc(t)
	r := witnessOf(t, p, AcceptanceKey)
	holes := browserHoles(acceptanceFormOf(t, p))
	if len(holes) < 3 {
		t.Fatalf("%d browser holes, want 3 or more so a majority exists", len(holes))
	}
	first := holes[0].ID
	r.Subjects = map[string]ExtraSubject{"member-2": {Actor: "team-member", Subject: "bob", Roles: []string{"member"}}}
	r.Holes[first] = Choose{Option: "subject:member-2", Holes: map[HoleID]Fill{}}
	f := onlyFinding(t, checkAcceptance(t, p, r, CheckOptions{}), CodeRunAsBrowserIdentity, first)
	if !strings.Contains(f.Message(), "here principal:team-member") {
		t.Errorf("message %q, want it to hold the outlier to the member, whom most variants choose", f.Message())
	}
}

// When the design leaves the browser variants no identity in common (reword-a-todo redrawn as the agent's,
// every other browser variant the member's), no plan can satisfy one launch: the variants that cannot run as
// the identity most of them share are skipped by the platform (NoHost one-browser-identity-per-launch),
// warned of, and take no fill.
func TestAcceptance_DivergentBrowserActorsWaitOnThePlatform(t *testing.T) {
	p := todomvcEdited(t, func(doc map[string]any) {
		uc := doc["slots"].(map[string]any)["4"].(map[string]any)["model"].(map[string]any)["decisions"].([]any)[3].(map[string]any)["useCase"].(map[string]any)
		uc["actors"] = append(uc["actors"].([]any), map[string]any{"id": "team-agent", "role": "Team Agent"})
		for _, n := range uc["activity"].(map[string]any)["nodes"].([]any) {
			switch node := n.(map[string]any); node["id"] {
			case "n1a":
				node["linkedActorId"] = "team-agent"
			case "n2":
				node["decidedBy"] = "team-agent"
			}
		}
		view := doc["slots"].(map[string]any)["5"].(map[string]any)["model"].(map[string]any)["dynamicViews"].([]any)[3].(map[string]any)
		for _, st := range view["steps"].([]any) {
			if step := st.(map[string]any); step["activityNodeId"] == "n1a" || step["activityNodeId"] == "n2" {
				step["calls"].([]any)[0].(map[string]any)["from"] = "team-agent"
			}
		}
	})
	const variant = "reword-a-todo-P2@todoMcpServer"
	sf := scenarioFormNamed(t, acceptanceFormOf(t, p), variant)
	if want := DerivedSkip(NoHost{Capability: CapabilityOneBrowserIdentity, Surface: "todoWebApp"}); sf.Skip != want || len(sf.Steps) != 0 {
		t.Fatalf("%s = skip %+v, %d steps; want %+v and no hole", variant, sf.Skip, len(sf.Steps), want)
	}
	if web := scenarioFormNamed(t, acceptanceFormOf(t, p), accResumeWA); web.Skip != nil {
		t.Fatalf("%s, the member's like most, runs: skip %+v", accResumeWA, web.Skip)
	}
	fs := checkRecord(t, p, AcceptanceKey, witnessOf(t, p, AcceptanceKey), CheckOptions{})
	i := slices.IndexFunc(fs, func(f Finding) bool { return f.Owner() == Owner(Platform{Capability: CapabilityOneBrowserIdentity}) })
	if i < 0 || fs[i].Code != CodeObsNoHost || fs[i].ToMethodcheck().Severity != methodcheck.SeverityWarning || !strings.Contains(fs[i].Message(), variant) {
		t.Fatalf("Check(witness) = %s, want a platform Warning for %s naming %s", renderFindings(fs), CapabilityOneBrowserIdentity, variant)
	}
	for _, f := range fs {
		if f.ToMethodcheck().Severity == methodcheck.SeverityError {
			t.Errorf("no Error, the plan has nothing to fix: %s", renderFindings([]Finding{f}))
		}
	}
}

// A DerivedSkip round-trips through its strict envelope; an unknown kind, an unknown field or an empty
// field is refused (GC-2).
func TestDerivedSkip_RoundTripsStrictly(t *testing.T) {
	for _, sk := range []DerivedSkip{
		WaitsOn{Blocking: "C-todo-api", Component: "todo-api"},
		NoHost{Capability: CapabilityMCPAppAcceptanceHost, Surface: "todoMcpApp"},
		Incomplete{Holes: []HoleID{"principal/team-agent", "add-a-todo-P1/s1/expect"}},
	} {
		raw := mustJSON(t, sk)
		got, err := UnmarshalDerivedSkip(raw)
		if err != nil || !reflect.DeepEqual(got, sk) {
			t.Errorf("round trip of %s = %+v, %v; want %+v", raw, got, err, sk)
		}
	}
	for _, bad := range []string{
		`{"kind":"later","model":{"blocking":"a","component":"b"}}`,
		`{"kind":"waitsOn","model":{"blocking":"a","component":"b","extra":1}}`,
		`{"kind":"noHost","model":{"capability":"","surface":"s"}}`,
		`{"kind":"waitsOn"}`,
		`{"kind":"incomplete","model":{"holes":[]}}`,
		`{"kind":"incomplete","model":{}}`,
		`{"kind":"incomplete","model":{"holes":[""]}}`,
		`{"kind":"incomplete","model":{"holes":["a"],"count":1}}`,
	} {
		if sk, err := UnmarshalDerivedSkip([]byte(bad)); err == nil {
			t.Errorf("%s decoded as %+v, want a refusal", bad, sk)
		}
	}
}

// The identities every browser variant can run as are those every browser hole offers, in the first's order.
func TestAcceptance_CommonBrowserCatalog(t *testing.T) {
	holes := []Hole{{Catalog: []OptionID{"principal:a", "principal:b"}}, {Catalog: []OptionID{"principal:b", "principal:c"}}}
	if got := commonCatalog(holes); !slices.Equal(got, []OptionID{"principal:b"}) {
		t.Fatalf("commonCatalog = %v, want [principal:b]", got)
	}
	if got := commonCatalog(nil); got != nil {
		t.Fatalf("commonCatalog(nil) = %v, want none", got)
	}
}

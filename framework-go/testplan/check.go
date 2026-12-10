package testplan

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/errorcode"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/scenario"
)

// The sub-codes of the findings Check reports (SPEC §5.8 phases 1–5). STALE/extra is the one Warning
// (CodeStaleExtra, finding.go); every other is an Error.
const (
	CodeStaleMissing         = "STALE/missing"          // a hole of the current form the fill (of an older form) lacks
	CodeStaleNoForm          = "STALE/no-form"          // a known contract whose form cannot be derived: nothing to judge the fill against
	CodeValueUnknownContract = "VALUE/unknown-contract" // the plan is checked against a key that names no contract
	CodeValueShape           = "VALUE/shape"            // a fill that does not decode, a missing or extra hole, a kind the hole does not accept
	CodeValueSchema          = "VALUE/schema"           // a Literal or Returns its schema refuses
	CodeValueEmptyReturns    = "VALUE/empty-returns"    // a Returns that asserts nothing
	CodeValueMinted          = "VALUE/minted"           // a Returns that states a value the call mints (Hole.Minted)
	CodeValueRefTarget       = "VALUE/ref-target"       // a Ref to no legal earlier result
	CodeValueUITarget        = "VALUE/ui-target"        // a UI action or observable on nothing the UI design has
	CodeValueFailsCode       = "VALUE/fails-code"       // a Fails outside the op's error model
	CodeValueNoClock         = "VALUE/no-clock"         // an advanceClock on a form whose subject does not run on the harness clock
	CodeObsProbeSelf         = "OBS/probe-self"         // an effect probe that re-reads the step with the step's own inputs
	CodeObsIllegalOption     = "OBS/illegal-option"     // an effect choice the hole does not offer
	CodeObsUnchanged         = "OBS/unchanged"          // a probe stating the answer it already gave before the step, no write between (vacuity.go)
	CodePreIllegalOption     = "PRE/illegal-option"     // a Precondition choice the hole does not offer
	CodeRunAsMissing         = "RUNAS/missing"          // a call run as a principal key the plan does not have
	CodeRunAsDelegation      = "RUNAS/delegation"       // an agent without its delegator, or a delegator on a non-agent
	CodeRunAsBrowserIdentity = "RUNAS/browser-identity" // browser variants run as two identities; one launch has one
	CodeValueEmit            = "VALUE/emit"             // a fill phases 1–6 admit that the generator cannot lower, emit or typecheck (phase 7)
)

// CapabilityTestgenEmit is the platform capability a phase-7 finding names: the test generator's.
const CapabilityTestgenEmit = "testgen-emit"

// EmitFinding is a phase-7 (Tier 1) finding at hole h: the generator could not lower, emit or typecheck a
// fill the earlier phases admitted. Everything the plan can get wrong is refused before phase 7, so it is
// the platform's: owned by Platform{testgen-emit}, with only that gap as its remedy. The plan cannot fix
// a generator, so no attempt is consumed.
func EmitFinding(h HoleID, message string) Finding {
	return platformFinding(VALUE, CodeValueEmit, HoleLocus{Hole: h}, message, PlatformGap{Capability: CapabilityTestgenEmit})
}

// RecordHole locates a finding on the record's own fields (its contract, its digest, a field the record
// does not have), which are no hole of the form.
const RecordHole HoleID = "record"

// CheckOptions tunes Check.
type CheckOptions struct {
	// Partial collapses every STALE/missing and every missing-hole VALUE/shape finding into one finding
	// that counts them, so a large form can be filled scenario by scenario.
	Partial bool
	// Tier1 is phase 7, injected (Task 6.5): it runs on a fill phases 1–5 find no Error in (Warnings do
	// not stop it), and its findings are appended.
	Tier1 func(f PlanForm, r TestPlanRecord) []Finding
	// Plans are the recorded plans of the contracts, by contract key: what a PlanLiteral ref of the
	// acceptance plan resolves against (a Literal the named plan answers its hole with). A PlanLiteral
	// naming a plan absent here does not resolve.
	Plans map[string]TestPlanRecord
}

// Check judges a filled plan form, raw (the wire form of .phaseArtifacts.testPlan[contract], or of
// .phaseArtifacts.acceptancePlan under AcceptanceKey), against the plan's current form (Form). It is
// checkTestPlan and the recordPhaseArtifact gate alike (SPEC §5.8). It runs the phases in order and
// every phase reports all of its findings, so one call shows the engineer
// everything to fix:
//  1. Decode: the strict codec (DecodePlan); a part that does not decode is VALUE/shape at its hole, and
//     every other part is still judged.
//  2. STALE: when the fill's digest is not the form's, a hole of the form the fill lacks is STALE/missing
//     and a hole the form no longer has is STALE/extra (a Warning).
//  3. Shape: every hole present (unless Partial), none extra, each fill of a kind the hole accepts, each
//     setup call and environment step from the hole's catalog with its inputs, expect and principal.
//  4. VALUE: every Literal and Returns valid against its schema (Returns as a subset, and non-empty); a Ref
//     names a target of the hole, a probe result whose option the step chose, or an earlier setup call's
//     result that fits; UI targets resolve in the surface's UI design; a Fails is in the error model.
//  5. OBS, PRE, RUNAS: each chosen option is one the hole offers, and its own holes pass 3–4; a probe never
//     re-reads the step's own op with the step's own inputs; every call runs as a principal of the form or
//     a declared extra subject; an agent's principal names its delegator, and only an agent's does.
//  6. DISC: every op the plan stimulates is killed by some assertion of the plan under its null (killed),
//     and every Separate pair asserts differently at or after its step (separated), judged over the
//     assertions phases 1–5 admit (disc.go).
func Check(p methodcheck.Project, contract string, raw json.RawMessage, o CheckOptions) []Finding {
	fs, _ := check(p, contract, raw, o, false)
	return fs
}

// check is Check, and the DISC findings it holds against the fill with their identities (heldDisc). With
// liftIncomplete, phase 6 judges every scenario as if it ran (IncompleteScenarios treated as empty): what
// DISC would say once the incomplete scenarios are completed as they stand. It is a test-and-tooling
// view (gate 2 reads it to tell a DISC finding a completing remedy unmasks from one it causes), never an
// agent's: Check, and so checkTestPlan and the record gate, always judge with the exclusion.
func check(p methodcheck.Project, contract string, raw json.RawMessage, o CheckOptions, liftIncomplete bool) ([]Finding, []heldDisc) {
	r, dec := decodeForCheck(raw)
	d := newDesign(p)
	if !planKey(d, contract) { // checkTestPlan takes the contract from its caller
		keys := slices.Sorted(maps.Keys(p.ServiceContracts))
		return append(dec.findings, planFinding(VALUE, CodeValueUnknownContract, RecordHole,
			fmt.Sprintf("%q is no contract of the project; a plan is checked against one of: %s (or %s, the acceptance plan)", contract, strings.Join(keys, ", "), AcceptanceKey),
			FillHole{Hole: RecordHole, Constraint: "the plan of a contract key of the project"})), nil
	}
	f, err := planFormWith(d, contract, d.capabilities())
	if err != nil { // a known contract whose form the design cannot derive: the design's to cure, not the plan's
		return append(dec.findings, platformFinding(STALE, CodeStaleNoForm, ContractLocus{Contract: contract},
			fmt.Sprintf("the plan form of %s cannot be derived (%v), so no fill can be judged against it", contract, err),
			PlatformGap{Capability: "plan-form"})), nil
	}
	if dec.unreadable {
		return dec.findings, nil
	}
	obs, err := planObligations(d, contract)
	if err != nil { // Form derived the same obligations; a failure here is a programming error
		panic(fmt.Sprintf("testplan: obligations of %s after its form: %v", contract, err))
	}
	c := newChecker(d, contract, f, r, dec, obs)
	c.plans, c.liftIncomplete = o.Plans, liftIncomplete
	c.run()
	fs := append(dec.findings, c.result(o.Partial)...)
	if o.Tier1 != nil && !slices.ContainsFunc(fs, isError) {
		fs = append(fs, o.Tier1(f, r)...)
	}
	return fs, c.held
}

// isError: the finding fails the gate (every finding but a STALE/extra Warning).
func isError(f Finding) bool { return f.ToMethodcheck().Severity == methodcheck.SeverityError }

// ---- phase 1: decode ----

// decoded is what phase 1 found: its findings, and the parts that did not decode (present, already
// reported, so never also missing).
type decoded struct {
	findings      []Finding
	badHoles      map[HoleID]bool
	badPrincipals map[string]bool
	badSubjects   map[string]bool // declared, but not decodable: a call may still name them
	unreadable    bool            // the record is not even an object: nothing else can be judged
}

// The constraints a refused part must meet, by part.
const (
	recordConstraint    = "a record with exactly contract, formDigest, principals, subjects and holes (principals, subjects and holes objects, empty when there are none), and optionally authoredAt"
	principalConstraint = "a principal: subject and roles, and onBehalfOf and intents for an agent only"
	subjectConstraint   = "an extra subject: actor, subject and roles"
	fillConstraint      = "a fill in the {\"kind\",\"model\"} envelope, with exactly the fields of its kind"
)

func (d *decoded) refuse(h HoleID, what string, err error, constraint string) {
	d.findings = append(d.findings, planFinding(VALUE, CodeValueShape, h,
		fmt.Sprintf("%s does not decode: %v", what, err), FillHole{Hole: h, Constraint: constraint}))
}

// decodeForCheck decodes raw strictly (DecodePlan). When that fails it decodes the record part by part
// with the same codec, so every part that does not decode is located and reported, and the parts that do
// decode are still judged by the later phases.
func decodeForCheck(raw json.RawMessage) (TestPlanRecord, decoded) {
	r, whole := DecodePlan(raw)
	if whole == nil {
		return r, decoded{}
	}
	d := decoded{badHoles: map[HoleID]bool{}, badPrincipals: map[string]bool{}, badSubjects: map[string]bool{}}
	r = TestPlanRecord{Principals: map[string]Principal{}, Subjects: map[string]ExtraSubject{}, Holes: map[HoleID]Fill{}}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		d.unreadable = true
		d.refuse(RecordHole, "the record", whole, recordConstraint)
		return r, d
	}
	decodeRecordFields(top, &r, &d)
	decodeParts(top, "principals", &d, func(k string, v json.RawMessage) {
		pr, err := decodePrincipalValue(v)
		if err != nil {
			d.badPrincipals[k] = true
			d.refuse(PrincipalHole(k), "the principal of "+k, err, principalConstraint)
			return
		}
		r.Principals[k] = pr
	})
	decodeParts(top, "subjects", &d, func(k string, v json.RawMessage) {
		es, err := decodeExtraSubject(v)
		if err != nil {
			d.badSubjects[k] = true
			d.refuse(SubjectsHole, "extra subject "+k, err, subjectConstraint)
			return
		}
		r.Subjects[k] = es
	})
	decodeParts(top, "holes", &d, func(k string, v json.RawMessage) {
		f, err := UnmarshalFill(v)
		if err != nil {
			d.badHoles[HoleID(k)] = true
			d.refuse(HoleID(k), "the fill of hole "+k, err, fillConstraint)
			return
		}
		r.Holes[HoleID(k)] = f
	})
	if len(d.findings) == 0 { // a defect the parts alone do not show (a key written twice at the top)
		d.refuse(RecordHole, "the record", whole, recordConstraint)
	}
	return r, d
}

// decodeRecordFields decodes the record with its maps emptied, so the codec judges its own fields
// (contract, formDigest, an unknown field) once; the maps are decoded part by part.
func decodeRecordFields(top map[string]json.RawMessage, r *TestPlanRecord, d *decoded) {
	skeleton := maps.Clone(top)
	for _, k := range []string{"principals", "subjects", "holes"} {
		if _, ok := skeleton[k]; ok {
			skeleton[k] = json.RawMessage(`{}`)
		}
	}
	raw, err := json.Marshal(skeleton)
	if err == nil {
		var rec TestPlanRecord
		if rec, err = DecodePlan(raw); err == nil {
			r.Contract, r.FormDigest, r.AuthoredAt = rec.Contract, rec.FormDigest, rec.AuthoredAt
			return
		}
	}
	d.refuse(RecordHole, "the record", err, recordConstraint)
	_ = json.Unmarshal(top["contract"], &r.Contract)     // best effort: the later phases still judge the holes
	_ = json.Unmarshal(top["formDigest"], &r.FormDigest) // a wrong digest only makes missing holes STALE
}

// decodeParts decodes each entry of the record's map field, in key order, through part.
func decodeParts(top map[string]json.RawMessage, field string, d *decoded, part func(string, json.RawMessage)) {
	raw, ok := top[field]
	if !ok || !present(raw) {
		return // the record's own decode reported it missing
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		d.refuse(RecordHole, "the record's "+field, err, recordConstraint)
		return
	}
	for _, k := range slices.Sorted(maps.Keys(entries)) {
		part(k, entries[k])
	}
}

// ---- the checker: phases 2–5 over one decoded fill ----

// phase is a SPEC §5.8 phase; findings are reported in phase order.
type phase int

const (
	phaseStale phase = iota
	phaseShape
	phaseValue
	phaseRules // OBS, PRE, RUNAS
	phaseDisc  // DISC (disc.go)
	phaseCount
)

// entry is one finding of a phase. A missing hole, which Partial collapses, carries its fix (and whether
// it is STALE).
type entry struct {
	f     Finding
	fix   *FillHole
	stale bool
}

type checker struct {
	d         design
	key       string
	f         PlanForm
	r         TestPlanRecord
	dec       decoded
	stale     bool // the fill answers another form than the current one
	catalog   map[OptionID]Option
	actors    map[string]bool // the form's RunAs actors: its principal keys
	agents    map[string]bool
	component string // the subject's System component id
	designs   []methodcheck.UIDesignRecord
	obs       []Obligation
	plans     map[string]TestPlanRecord // CheckOptions.Plans
	digests   map[string]string         // formDigest's memo
	unsats    map[string]*unsat         // failAt's design views, by contract key (nil: none)
	// incomplete is IncompleteScenarios of the fill, set by phase 6 (disc): the scenarios that never run.
	incomplete map[string][]HoleID
	// liftIncomplete makes phase 6 judge with incomplete empty (check's test-and-tooling view).
	liftIncomplete bool
	// held is phase 6's findings, by identity (heldDisc).
	held []heldDisc
	out  [phaseCount][]entry
}

func newChecker(d design, key string, f PlanForm, r TestPlanRecord, dec decoded, obs []Obligation) *checker {
	c := &checker{
		d: d, key: key, f: f, r: r, dec: dec, stale: r.FormDigest != f.Digest, digests: map[string]string{}, unsats: map[string]*unsat{},
		catalog: map[OptionID]Option{}, actors: map[string]bool{}, agents: map[string]bool{},
		component: subjectComponentID(d, key), designs: surfaceDesigns(d, key), obs: obs,
	}
	for _, o := range f.Catalog {
		c.catalog[o.ID] = o
	}
	for _, h := range f.Principals {
		if actor, ok := principalActor(h.ID); ok {
			c.actors[actor] = true
		}
	}
	for _, o := range obs {
		if ra, ok := o.(RunAs); ok && ra.Agent {
			c.agents[ra.Actor] = true
		}
	}
	return c
}

// site is where a fill sits: its scenario, how many setup calls its refs may name, and, inside a setup
// list (whose calls are no holes of their own), the setup hole its findings sit at and a label naming the
// call and part.
type site struct {
	scn     *scenarioState
	setups  int // a ref may name setup<j> for j <= setups
	inSetup bool
	loc     HoleID
	label   string
	// contract is the contract the step a hole belongs to lands on (StepForm.Contract), "" for the plan's
	// own: its UI targets resolve in that contract's UI design.
	contract string
	// callee is the component the call whose outcome an expect hole states is made into: the step's
	// component for a step's holes, the probed component inside a probe option. A Fails names one of its
	// codes (failsCodes).
	callee string
}

// at is where a finding about hole h sits.
func (s site) at(h HoleID) HoleID {
	if s.loc != "" {
		return s.loc
	}
	return h
}

func (s site) with(label string) site {
	s.label += label
	return s
}

// scenarioState is what the fills of one scenario may reference: its setup calls and each step's effect.
type scenarioState struct {
	calls   []SetupCall
	steps   map[HoleID]StepForm // by effect hole
	effects map[int]effectState // by step seq
}

type effectState struct {
	options []Option
	chosen  OptionID
}

func (c *checker) scenarioState(sf ScenarioForm) *scenarioState {
	st := &scenarioState{steps: map[HoleID]StepForm{}, effects: map[int]effectState{}}
	if s, ok := c.r.Holes[sf.Setup.ID].(Setup); ok {
		st.calls = s.Calls
	}
	for _, step := range sf.Steps {
		if step.Effect == nil {
			continue
		}
		st.steps[step.Effect.ID] = step
		e := effectState{options: step.Effect.Options}
		if ch, ok := c.r.Holes[step.Effect.ID].(Choose); ok {
			e.chosen = ch.Option
		}
		st.effects[step.Seq] = e
	}
	return st
}

// add records a plan finding in phase ph.
func (c *checker) add(ph phase, fam Family, code string, s site, h HoleID, msg string, r PlanRemedy, more ...PlanRemedy) {
	c.out[ph] = append(c.out[ph], entry{f: planFinding(fam, code, s.at(h), s.label+msg, r, more...)})
}

func (c *checker) shape(s site, h HoleID, msg string, r PlanRemedy, more ...PlanRemedy) {
	c.add(phaseShape, VALUE, CodeValueShape, s, h, msg, r, more...)
}

func (c *checker) value(code string, s site, h HoleID, msg string, r PlanRemedy, more ...PlanRemedy) {
	c.add(phaseValue, VALUE, code, s, h, msg, r, more...)
}

func (c *checker) run() {
	if c.r.Contract != "" && c.r.Contract != c.key {
		c.shape(site{}, RecordHole, fmt.Sprintf("the record names contract %q, but it is the plan of %q", c.r.Contract, c.key),
			FillHole{Hole: RecordHole, Constraint: "contract " + c.key})
	}
	c.principals()
	c.subjects()
	inForm := map[HoleID]bool{}
	for _, sf := range c.f.Scenarios {
		c.scenario(sf, inForm)
	}
	c.browserIdentity()
	c.designOnly()
	for _, id := range slices.Sorted(maps.Keys(c.r.Holes)) {
		if !inForm[id] {
			c.extraTop(id)
		}
	}
	c.disc()
}

// scenario judges every top-level hole of one scenario, marking each in inForm.
func (c *checker) scenario(sf ScenarioForm, inForm map[HoleID]bool) {
	st := c.scenarioState(sf)
	on := map[HoleID]string{}     // a step's holes, by the contract the step lands on
	callee := map[HoleID]string{} // a step's holes, by the component the step calls
	for _, step := range sf.Steps {
		for _, h := range stepHoles(step) {
			on[h.ID], callee[h.ID] = step.Contract, c.componentOf(step)
		}
	}
	for _, h := range ScenarioHoles(sf) {
		inForm[h.ID] = true
		c.top(site{scn: st, setups: len(st.calls), contract: on[h.ID], callee: callee[h.ID]}, h)
	}
	for _, step := range sf.Steps {
		c.finalPageIsOnePage(site{scn: st, setups: len(st.calls)}, sf, step)
	}
}

// designOnly is every finding of the form alone, whatever the fill: the design's (an acceptance variant's
// browser steps made by two actors, an outcome no read observes) and the platform's (variants it skips).
// Check reports them beside the plan's; the whole-document gate reports them at design time
// (Analysis.Acceptance), plan or no plan.
func (c *checker) designOnly() {
	for _, sf := range c.f.Scenarios {
		for _, step := range sf.Steps {
			c.unobservable(step)
		}
		c.browserActors(sf)
	}
	c.hostless()
}

// browserIdentity is RUNAS/browser-identity at every browser hole that chooses another identity than the
// one most browser variants choose among those every variant can run as: the harness launches the app once
// per run, with one browser identity, so every browser variant of the plan runs its browser as one
// identity. Anchoring on that majority, not on the first answered hole, makes a single outlier one finding.
// The form guarantees a common identity exists (a design that leaves none skips the variants that cannot
// share it: NoHost one-browser-identity-per-launch); when no hole chooses one, every answered hole is off.
func (c *checker) browserIdentity() {
	holes := browserHoles(c.f)
	counts := c.browserChoices(holes)
	if len(counts) < 2 {
		return
	}
	common := commonCatalog(holes)
	anchor := majority(counts, common)
	held := fmt.Sprintf("here %s, as most do", anchor)
	if anchor == "" {
		held = "one of " + joinOptions(common)
	}
	ids := slices.Sorted(maps.Keys(counts))
	for _, h := range holes {
		if ch, ok := c.r.Holes[h.ID].(Choose); ok && ch.Option != anchor {
			c.add(phaseRules, RUNAS, CodeRunAsBrowserIdentity, site{}, h.ID,
				fmt.Sprintf("the browser variants run as %s, but the app is launched once per run, with one browser identity: choose one identity for every browser variant (%s)", joinOptions(ids), held),
				PickOption{Hole: h.ID, Options: common})
		}
	}
}

// majority is the identity of common the most browser holes choose (the earliest in common's order on a
// tie), or "" when no hole chooses one of common.
func majority(counts map[OptionID]int, common []OptionID) OptionID {
	best := OptionID("")
	for _, o := range common {
		if counts[o] > counts[best] {
			best = o
		}
	}
	return best
}

// browserHoles is every browser hole of the form, in scenario order.
func browserHoles(f PlanForm) []Hole {
	var holes []Hole
	for _, sf := range f.Scenarios {
		if sf.Browser != nil {
			holes = append(holes, *sf.Browser)
		}
	}
	return holes
}

// browserChoices is how many answered browser holes choose each identity.
func (c *checker) browserChoices(holes []Hole) map[OptionID]int {
	counts := map[OptionID]int{}
	for _, h := range holes {
		if ch, ok := c.r.Holes[h.ID].(Choose); ok {
			counts[ch.Option]++
		}
	}
	return counts
}

// commonCatalog is the principal options every hole offers, in the first hole's order.
func commonCatalog(holes []Hole) []OptionID {
	if len(holes) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(holes[0].Catalog), func(o OptionID) bool {
		return slices.ContainsFunc(holes[1:], func(h Hole) bool { return !slices.Contains(h.Catalog, o) })
	})
}

func joinOptions(ids []OptionID) string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(id))
	}
	return strings.Join(out, " and ")
}

// design records a finding some design owner, never the plan, must cure.
func (c *checker) design(f Finding) {
	c.out[phaseRules] = append(c.out[phaseRules], entry{f: f})
}

// hostless warns of the acceptance variants the platform skips because the harness cannot run them
// (NoHost), once, naming them: the platform owns the gap and they come back when the capability lands.
func (c *checker) hostless() {
	byCap := map[string][]string{}
	for _, sf := range c.f.Scenarios {
		if nh, ok := sf.Skip.(NoHost); ok {
			byCap[nh.Capability] = append(byCap[nh.Capability], sf.ID+" (through "+nh.Surface+")")
		}
	}
	for _, capability := range slices.Sorted(maps.Keys(byCap)) {
		c.design(platformFinding(OBS, CodeObsNoHost, ContractLocus{Contract: c.key},
			fmt.Sprintf("the platform does not run %d variant(s) of the %s plan, for want of %s: %s; they take no fill until it lands",
				len(byCap[capability]), c.key, capability, strings.Join(byCap[capability], ", ")),
			PlatformGap{Capability: capability}))
	}
}

// unobservable is OBS-E/no-reader at a step whose effect hole offers no probe (it accepts nothing): the
// outcome it owes is observed by no non-blocking read of the surface of the contract it lands on, which
// that contract's detailed design must add.
func (c *checker) unobservable(step StepForm) {
	if step.Effect == nil || len(step.Effect.Options) > 0 || len(step.Effect.Accepts) > 0 {
		return
	}
	key, component := cmp.Or(step.Contract, c.key), cmp.Or(step.Component, c.component)
	sc := c.d.ServiceContracts[key]
	c.design(contractFinding(OBSE, CodeObsNoReader, ContractLocus{Contract: key, Op: step.Op}, DetailedDesign{Component: component},
		fmt.Sprintf("no non-blocking read on the surface of %s observes the outcome of %s (hole %s): add one", key, step.Op, step.Effect.ID),
		AmendContract{Contract: key, Op: step.Op, Change: AddReadOp{Over: stateOf(key, sc, step.Op)}}))
}

// browserActors is RUNAS-E/browser-actors at an acceptance variant whose browser steps are made by more
// than one actor (its browser hole offers several): the app serves one browser identity per launch, so
// the use case must draw them by one actor. It sits at the first browser step made by another actor.
func (c *checker) browserActors(sf ScenarioForm) {
	if sf.Browser == nil || len(sf.Browser.Catalog) < 2 {
		return
	}
	first := principalKey(sf.Browser.Catalog[0])
	for _, st := range sf.Steps {
		if !browserStep(st) || st.Principal == "" || st.Principal == first {
			continue
		}
		node := stepNode(sf, st.Seq)
		c.design(useCaseFinding(RUNASE, CodeRunAsBrowserActors, UseCaseLocus{UseCase: sf.UseCase, Node: node},
			fmt.Sprintf("variant %s drives the browser as %s and as %s (step s%d, node %s): one browser identity is used per launch, so draw its browser steps by one actor",
				sf.ID, first, st.Principal, st.Seq, node),
			AmendUseCase{UseCase: sf.UseCase, Node: node, Change: LinkActor{Actor: first}}))
		return
	}
}

// browserStep: the step is a browser gesture (its input is an act hole).
func browserStep(st StepForm) bool {
	return slices.ContainsFunc(st.Inputs, func(h Hole) bool { return h.Kind == HoleKindAct })
}

// stepNode is the path node step seq is made at.
func stepNode(sf ScenarioForm, seq int) string {
	for _, v := range sf.Path {
		if v.Step != nil && *v.Step == seq {
			return v.Node
		}
	}
	return ""
}

// top judges one top-level hole: its fill, or its absence.
func (c *checker) top(s site, h Hole) {
	fill, ok := c.r.Holes[h.ID]
	switch {
	case ok:
		c.hole(s, h, fill)
	case !c.dec.badHoles[h.ID] && len(h.Accepts) > 0: // a hole that accepts nothing takes no answer
		c.missingTop(h)
	}
}

// stepHoles is a step's top-level holes: its inputs, expect, effect and replies.
func stepHoles(st StepForm) []Hole {
	out := append(slices.Clone(st.Inputs), st.Expect)
	if st.Effect != nil {
		out = append(out, *st.Effect)
	}
	return append(out, st.Replies...)
}

// finalPageIsOnePage refuses a step whose final page (its replies the scenario marks Final, re-asserted
// together once the step's calls have completed) pins one facet of an element to two states: they are
// asserted at once, so they can never all hold. Each final reply is judged against itself and the final
// replies before it; the finding is at the reply that contradicts. A reply before the last call is one
// moment of a run, asserted with retries: two states of one element there are sequential, not refused.
func (c *checker) finalPageIsOnePage(s site, sf ScenarioForm, step StepForm) {
	var shown []methodcheck.UIObservable
	for _, h := range step.Replies {
		obs, ok := c.r.Holes[h.ID].(UIObservations)
		if !ok || !replyFinal(sf, h.ID) {
			continue
		}
		if observationsConflict(obs.Items, obs.Items) || observationsConflict(shown, obs.Items) {
			c.value(CodeValueShape, s, h.ID, fmt.Sprintf("hole %s: its observations contradict the step's final page, which is asserted at once", h.ID),
				FillHole{Hole: s.at(h.ID), Constraint: "observations that can hold at once with the step's other final replies (those after its last component call)"})
		}
		shown = append(shown, obs.Items...)
	}
}

// missingTop is a hole of the form the fill lacks: STALE/missing when the fill answers an older form,
// else the shape phase's.
func (c *checker) missingTop(h Hole) {
	ph, fam, code := phaseShape, VALUE, CodeValueShape
	if c.stale {
		ph, fam, code = phaseStale, STALE, CodeStaleMissing
	}
	msg := fmt.Sprintf("hole %s is not filled; it takes %s", h.ID, acceptsText(h))
	fix := FillHole{Hole: h.ID, Constraint: acceptsText(h)}
	c.out[ph] = append(c.out[ph], entry{f: planFinding(fam, code, h.ID, msg, fix), fix: &fix, stale: c.stale})
}

// missingIn is a hole of a chosen option, or a part of a setup call (named by the site's label), the fill
// lacks.
func (c *checker) missingIn(s site, h Hole, of string) {
	msg := fmt.Sprintf("hole %s of %s is not filled; it takes %s", h.ID, of, acceptsText(h))
	if s.loc != "" { // a part of a setup call the engineer wrote: always its own finding, never collapsed
		c.shape(s, h.ID, "not filled; it takes "+acceptsText(h), FillHole{Hole: s.loc, Constraint: acceptsText(h)})
		return
	}
	fix := FillHole{Hole: s.at(h.ID), Constraint: acceptsText(h)}
	c.out[phaseShape] = append(c.out[phaseShape], entry{f: planFinding(VALUE, CodeValueShape, s.at(h.ID), s.label+msg, fix), fix: &fix})
}

// extraTop is a hole the form does not have: STALE/extra (a Warning, dropped on the next record) when the
// fill answers an older form, else the shape phase's.
func (c *checker) extraTop(id HoleID) {
	remove := FillHole{Hole: id, Constraint: "nothing: the form has no such hole; remove it"}
	if c.stale {
		c.out[phaseStale] = append(c.out[phaseStale], entry{f: planFinding(STALE, CodeStaleExtra, id,
			fmt.Sprintf("hole %s is not in the current form; it is dropped on the next record", id), remove)})
		return
	}
	c.shape(site{}, id, fmt.Sprintf("hole %s is not a hole of this form", id), remove)
}

func acceptsText(h Hole) string {
	if len(h.Accepts) == 0 {
		return "nothing (the hole accepts no fill)"
	}
	ks := make([]string, 0, len(h.Accepts))
	for _, k := range h.Accepts {
		ks = append(ks, string(k))
	}
	return "one of: " + strings.Join(ks, " | ")
}

// result is the findings in phase order; with partial, the missing holes collapse into one finding.
func (c *checker) result(partial bool) []Finding {
	var all []entry
	for ph := range phaseCount {
		all = append(all, c.out[ph]...)
	}
	out := make([]Finding, 0, len(all))
	var missing []entry
	at := -1
	for _, e := range all {
		if !partial || e.fix == nil {
			out = append(out, e.f)
			continue
		}
		if at < 0 {
			at = len(out)
		}
		missing = append(missing, e)
	}
	if at < 0 {
		return out
	}
	return slices.Insert(out, at, missingSummary(missing))
}

// missingSummary is the one finding a partial check makes of its missing holes: their count, and a
// FillHole per hole. It is STALE/missing when any of them is. Only holes of the form collapse (a setup
// call's parts never do), and each is missing once, so the count is the list's.
func missingSummary(missing []entry) Finding {
	rs := make([]PlanRemedy, 0, len(missing))
	ids := make([]string, 0, len(missing))
	stale := false
	for _, e := range missing {
		stale = stale || e.stale
		ids = append(ids, string(e.fix.Hole))
		rs = append(rs, *e.fix)
	}
	shown := ids[:min(5, len(ids))]
	if len(ids) > len(shown) {
		shown = append(slices.Clone(shown), "…")
	}
	noun := "holes are"
	if len(ids) == 1 {
		noun = "hole is"
	}
	msg := fmt.Sprintf("%d %s not filled yet (a partial check counts them): %s", len(ids), noun, strings.Join(shown, ", "))
	fam, code := VALUE, CodeValueShape
	if stale {
		fam, code = STALE, CodeStaleMissing
	}
	return planFinding(fam, code, missing[0].fix.Hole, msg, rs[0], rs[1:]...)
}

// ---- principals and subjects ----

// principals judges each RunAs principal of the record against the form's actors.
func (c *checker) principals() {
	for _, h := range c.f.Principals {
		actor, _ := principalActor(h.ID)
		pr, ok := c.r.Principals[actor]
		switch {
		case ok:
			c.principal(h.ID, actor, pr)
		case !c.dec.badPrincipals[actor]:
			c.missingTop(h)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(c.r.Principals)) {
		if !c.actors[k] {
			c.extraTop(PrincipalHole(k))
		}
	}
}

// principal: the record's schema (VALUE), then the delegation rule (RUNAS): OnBehalfOf iff the actor is
// an agent, and intents only with it.
func (c *checker) principal(h HoleID, actor string, pr Principal) {
	raw, err := json.Marshal(pr)
	if err == nil {
		if v, bad := validateValue(principalSchema(false), raw, false); bad {
			c.value(CodeValueSchema, site{}, h, v.text(), FillHole{Hole: h, Constraint: "a subject and its roles, each non-empty"})
		}
	}
	fix := func(msg, constraint string) {
		c.add(phaseRules, RUNAS, CodeRunAsDelegation, site{}, h, msg, FillHole{Hole: h, Constraint: constraint})
	}
	switch {
	case c.agents[actor] && pr.OnBehalfOf == "":
		fix(fmt.Sprintf("%s is an agent: its principal must name, in onBehalfOf, the subject it acts for", actor),
			"onBehalfOf: the subject of the principal the agent acts for")
	case !c.agents[actor] && pr.OnBehalfOf != "":
		fix(fmt.Sprintf("%s is not an agent: it acts for itself, so its principal takes no onBehalfOf (%q)", actor, pr.OnBehalfOf),
			"no onBehalfOf and no intents")
	case pr.OnBehalfOf == "" && len(pr.Intents) > 0:
		fix(fmt.Sprintf("the principal of %s names intents but no onBehalfOf: intents are a delegation's", actor),
			"no intents without onBehalfOf")
	}
}

var subjectKeyRE = regexp.MustCompile(`^` + subjectKeyFrag + `$`)

// subjects judges the extra subjects: each key is a well-formed key no actor has, and each names an actor
// of the form.
func (c *checker) subjects() {
	for _, k := range slices.Sorted(maps.Keys(c.r.Subjects)) {
		es := c.r.Subjects[k]
		fix := FillHole{Hole: SubjectsHole, Constraint: "a key that is no actor's, for an identity of one of the form's actors"}
		switch {
		case !subjectKeyRE.MatchString(k):
			c.shape(site{}, SubjectsHole, fmt.Sprintf("extra subject key %q is not a key (%s)", k, subjectKeyFrag), fix)
		case c.actors[k] || c.hasPrincipal(k):
			c.shape(site{}, SubjectsHole, fmt.Sprintf("extra subject key %q is also the actor %q: a call run as %q would name both; rename the subject", k, k, k), fix)
		case !c.actors[es.Actor]:
			c.shape(site{}, SubjectsHole, fmt.Sprintf("extra subject %q is an identity of %q, which is no actor of this form (%s)", k, es.Actor, strings.Join(slices.Sorted(maps.Keys(c.actors)), ", ")), fix)
		}
	}
}

func (c *checker) hasPrincipal(k string) bool {
	_, ok := c.r.Principals[k]
	return ok
}

// ---- one hole ----

// hole judges one fill: its kind (shape), then its value (VALUE) and its choice (OBS, PRE, RUNAS).
func (c *checker) hole(s site, h Hole, fill Fill) {
	if k := fill.kind(); !slices.Contains(h.Accepts, k) {
		c.wrongKind(s, h, k)
		return
	}
	switch v := fill.(type) {
	case Literal, Ref, Returns, Fails:
		c.valueFill(s, h, fill)
	case Choose:
		c.choose(s, h, v)
	case UIActions:
		c.uiActions(s, h, v)
	case UIObservations:
		c.uiObservations(s, h, v)
	case Setup:
		c.setup(s, h, v)
	case Env:
		c.env(s, h, v)
	case Omit, Succeeds, Principal, Subjects:
	}
}

// valueFill judges a value or an outcome (VALUE).
func (c *checker) valueFill(s site, h Hole, fill Fill) {
	switch v := fill.(type) {
	case Literal:
		c.literal(s, h, v)
	case Ref:
		c.ref(s, h, v)
	case Returns:
		c.returns(s, h, v)
	case Fails:
		c.failsCode(s, h, v)
	case Omit, Succeeds, Choose, Principal, UIActions, UIObservations, Setup, Env, Subjects:
	}
}

// failsCode judges a Fails's code (VALUE): non-empty, and one of the codes the callee fails with
// (failsCodes), spelled as the generated code match reads it (codeIn). A call answered with a code of
// no error model the callee declares is no outcome any implementation can produce.
func (c *checker) failsCode(s site, h Hole, v Fails) {
	if strings.TrimSpace(v.Code) == "" {
		c.value(CodeValueFailsCode, s, h.ID, "a Fails must name the error code the call fails with",
			FillHole{Hole: s.at(h.ID), Constraint: "a non-empty error code"})
		return
	}
	if s.callee == "" {
		return
	}
	codes := failsCodes(c.d, s.callee)
	if len(codes) == 0 {
		return
	}
	spellings := codeSpellingsAt(codes, restSurface(c.d, s.callee))
	if slices.Contains(spellings, v.Code) {
		return
	}
	c.value(CodeValueFailsCode, s, h.ID, fmt.Sprintf("%s fails with no code %q: a code is matched exactly, case and all, and the codes its calls can answer with are %s", s.callee, v.Code, strings.Join(spellings, ", ")),
		FillHole{Hole: s.at(h.ID), Constraint: "exactly one of " + strings.Join(spellings, ", ")})
}

// codeSpellingsAt is every spelling the generated code match accepts for codes, exactly as written: each
// code itself (every dialect matches it as a case-sensitive substring of the error text, or as the layer
// error's kind), and, on a REST surface only, each error kind's wire code (restErrorHasCode reads the
// wire code of a kind; the Go and MCP matches never see one). Sorted, without repeats.
func codeSpellingsAt(codes []string, rest bool) []string {
	out := slices.Clone(codes)
	if rest {
		for _, c := range codes {
			if wire, ok := errorcode.Wire(c); ok {
				out = append(out, wire)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// restSurface: component is a REST machine Client, whose generated scenarios match a code through its
// error kind's wire code too.
func restSurface(d design, component string) bool {
	c, ok := systemComponent(d, component)
	return ok && c.Kind == "client" && c.Surface == methodcheck.SurfaceREST
}

// wrongKind is a fill of a kind the hole does not accept. A Fails on a step's or probe's expect of an op
// that declares no error is outside the op's error model: the contracts declare no error codes, so the
// model of an op is "it can fail" (error: true) or nothing.
func (c *checker) wrongKind(s site, h Hole, k FillKind) {
	fix := FillHole{Hole: s.at(h.ID), Constraint: acceptsText(h)}
	if k == FillFails && h.Kind == HoleKindExpect && !s.inSetup {
		c.value(CodeValueFailsCode, s, h.ID, "the op declares no error (error: false), so no call of it fails; state its outcome as "+acceptsText(h), fix)
		return
	}
	if c.mintedKind(s, h, k) {
		return
	}
	msg := fmt.Sprintf("hole %s takes %s, not %s", h.ID, acceptsText(h), k)
	if s.loc != "" { // a part of a setup call, named by the label
		msg = fmt.Sprintf("takes %s, not %s", acceptsText(h), k)
	}
	if k == FillFails && s.inSetup {
		msg += " (a setup call that fails sets nothing up)"
	}
	c.shape(s, h.ID, msg, fix)
}

func (c *checker) literal(s site, h Hole, v Literal) {
	if vi, bad := validateValue(c.f.Schemas[h.Schema], v.JSON, false); bad {
		c.value(CodeValueSchema, s, h.ID, vi.text(), FillHole{Hole: s.at(h.ID), Constraint: "a value valid against " + c.schemaText(h.Schema)})
	}
	if slices.Contains(h.Minted, mintedValue) && !c.reachesNotFound(h) {
		c.value(CodeValueMinted, s, h.ID, "the parameter is an id a call mints, and no design can know a minted value before the call: a value an earlier call mints is a ref, never a literal (a literal id, one no step minted, only on a step expected to fail, to reach a not-found refusal)",
			FillHole{Hole: s.at(h.ID), Constraint: refConstraint(h)})
	}
}

// reachesNotFound: input hole h is a step's own (<scenario>/s<seq>/in/<param>), and the step is expected to
// fail: its literal id is one no step minted, which the not-found refusal reads.
func (c *checker) reachesNotFound(h Hole) bool {
	step, _, ok := strings.Cut(string(h.ID), "/in/")
	if !ok || strings.Count(step, "/") != 1 {
		return false
	}
	_, fails := c.r.Holes[HoleID(step+"/expect")].(Fails)
	return fails
}

// schemaText names a schema of the form for a constraint: its key, and the schema itself when short.
func (c *checker) schemaText(key SchemaKey) string {
	if key == "" {
		return "the hole's schema (any value)"
	}
	if raw := c.f.Schemas[key]; len(raw) <= 160 {
		return fmt.Sprintf("schema %s %s", key, raw)
	}
	return fmt.Sprintf("schema %s (the form's schemas)", key)
}

func (c *checker) returns(s site, h Hole, v Returns) {
	fix := FillHole{Hole: s.at(h.ID), Constraint: "a non-empty subset of the result, valid against " + c.schemaText(h.Schema)}
	if emptyValue(v.Value) {
		c.value(CodeValueEmptyReturns, s, h.ID, fmt.Sprintf("Returns %s asserts nothing: state a part of the result the call must answer", v.Value), fix)
		return
	}
	if vi, bad := validateValue(c.f.Schemas[h.Schema], v.Value, true); bad {
		c.value(CodeValueSchema, s, h.ID, vi.text(), fix)
	}
	val, err := decodeJSON(v.Value)
	if err != nil {
		return
	}
	var stated []string
	for _, m := range h.Minted {
		if path, ok := mintedPath(m); ok && statesPart(val, path) {
			stated = append(stated, m)
		}
	}
	if len(stated) > 0 {
		c.minted(s, h, stated...)
	}
}

// mintedKind reports VALUE/minted for a fill of a kind a minted hole refuses: a Returns where the whole
// result is a minted id, a Literal where the parameter is one. ok is false for any other kind.
func (c *checker) mintedKind(s site, h Hole, k FillKind) bool {
	switch {
	case k == FillReturns && slices.Contains(h.Minted, mintedText(nil)):
		c.minted(s, h, mintedText(nil))
	case k == FillLiteral && slices.Contains(h.Minted, mintedValue):
		c.value(CodeValueMinted, s, h.ID, "the parameter is an id a call mints, and no design can know a minted value before the call: a value an earlier call mints is a ref, never a literal",
			FillHole{Hole: s.at(h.ID), Constraint: refConstraint(h)})
	default:
		return false
	}
	return true
}

// minted is VALUE/minted: an expectation that states parts the call mints (Hole.Minted), which no design
// can know before the call. A call that mints its result whole is expected as succeeds; any other states
// the rest of its result. Either way a later call refs the minted value.
func (c *checker) minted(s site, h Hole, parts ...string) {
	msg := fmt.Sprintf("%s is a minted id: no design can know a minted value before the call, so an expectation never states it", strings.Join(parts, ", "))
	var constraint string
	switch {
	case !slices.Contains(h.Minted, mintedText(nil)):
		constraint = "a returns that leaves out " + strings.Join(h.Minted, ", ") + " (an array matches element by element, its length exact), and a ref to the minted value where a later call takes it"
	case s.inSetup:
		constraint = "succeeds, and a ref to its result (setup<i>.result…) where a later setup call takes it"
	case strings.Contains(string(h.ID), "/effect/"):
		constraint = "succeeds"
	default:
		constraint = "succeeds (the step's effect probe proves the write), and a ref to the minted result in later steps"
	}
	c.value(CodeValueMinted, s, h.ID, msg, FillHole{Hole: s.at(h.ID), Constraint: constraint})
}

// ---- refs ----

// ref judges a Ref: its id is canonical, and it names a target of the hole (a probe result only when the
// step's effect chose that probe) or the result of an earlier setup call of the scenario, which fits.
func (c *checker) ref(s site, h Hole, v Ref) {
	fix := FillHole{Hole: s.at(h.ID), Constraint: refConstraint(h)}
	from, path, err := ParseRefTargetID(v.Target)
	if err != nil {
		msg := err.Error()
		if canonical, ok := canonicalRef(v.Target); ok {
			msg = fmt.Sprintf("%s is not the canonical spelling of a ref target; write %s", v.Target, canonical)
		}
		c.value(CodeValueRefTarget, s, h.ID, msg, fix)
		return
	}
	switch src := from.(type) {
	case SetupResult:
		c.setupRef(s, h, v.Target, src, path, fix)
	case ProbeResult:
		if c.listedRef(s, h, v.Target, fix) {
			c.probeRef(s, h, v.Target, src, fix)
		}
	case PlanLiteral:
		if c.listedRef(s, h, v.Target, fix) {
			c.planLiteralRef(s, h, v.Target, src, fix)
		}
	case StepResult:
		c.listedRef(s, h, v.Target, fix)
	}
}

// planLiteralRef: the plan a PlanLiteral names is recorded (CheckOptions.Plans), fills that contract's
// current form (its digest is the form's: a literal of an older form may answer a parameter the contract
// no longer has), and answers the hole it names with a Literal, which is then judged against this hole's
// schema exactly as a Literal written here is (VALUE/schema).
func (c *checker) planLiteralRef(s site, h Hole, id RefTargetID, src PlanLiteral, fix FillHole) {
	plan, ok := c.plans[src.Component]
	if !ok {
		c.value(CodeValueRefTarget, s, h.ID, fmt.Sprintf("%s names the plan of %s, which is not recorded: record it first, or write the value", id, src.Component), fix)
		return
	}
	if digest := c.formDigest(src.Component); plan.FormDigest != digest {
		c.value(CodeValueRefTarget, s, h.ID, fmt.Sprintf("%s names the plan of %s, which fills an older form of it (digest %s, the current form's is %s): re-record that plan first, or write the value", id, src.Component, plan.FormDigest, digest), fix)
		return
	}
	lit, ok := plan.Holes[src.Hole].(Literal)
	if !ok {
		c.value(CodeValueRefTarget, s, h.ID, fmt.Sprintf("%s names hole %s of the plan of %s, which it does not answer with a literal: write the value", id, src.Hole, src.Component), fix)
		return
	}
	c.literal(s, h, lit)
}

// formDigest is the digest of contract key's current plan form, "" when it cannot be derived; each built
// once per check.
func (c *checker) formDigest(key string) string {
	if d, ok := c.digests[key]; ok {
		return d
	}
	f, err := planFormWith(c.d, key, c.d.capabilities())
	if err != nil {
		f.Digest = ""
	}
	c.digests[key] = f.Digest
	return f.Digest
}

// quotedIdent is a bracketed, quoted member whose name is an ident: the one non-canonical spelling the
// setup-ref pattern admits that the parser refuses.
var quotedIdent = regexp.MustCompile(`\["(` + identFrag + `)"\]`)

// canonicalRef is the canonical spelling of a ref written with ident members in brackets, when that
// spelling parses.
func canonicalRef(id RefTargetID) (RefTargetID, bool) {
	canonical := RefTargetID(quotedIdent.ReplaceAllString(string(id), ".$1"))
	if canonical == id {
		return "", false
	}
	_, _, err := ParseRefTargetID(canonical)
	return canonical, err == nil
}

func refConstraint(h Hole) string {
	if len(h.RefTargets) == 0 {
		return "setup<i>.result… of an earlier setup call whose result fits"
	}
	ts := make([]string, 0, len(h.RefTargets))
	for _, t := range h.RefTargets {
		ts = append(ts, string(t))
	}
	return "one of " + strings.Join(ts, ", ") + ", or setup<i>.result… of a setup call whose result fits"
}

// listedRef: the target is one of the hole's ref targets.
func (c *checker) listedRef(s site, h Hole, id RefTargetID, fix FillHole) bool {
	if slices.Contains(h.RefTargets, id) {
		return true
	}
	c.value(CodeValueRefTarget, s, h.ID, fmt.Sprintf("%s is not a result this input may reference (an earlier result whose schema fits)", id), fix)
	return false
}

// probeRef: probe<k>.<n> exists only when step s<k>'s effect chose its n-th option.
func (c *checker) probeRef(s site, h Hole, id RefTargetID, pr ProbeResult, fix FillHole) {
	e := s.scn.effects[pr.Seq]
	if pr.N > len(e.options) {
		c.value(CodeValueRefTarget, s, h.ID, fmt.Sprintf("%s: step s%d's effect has %d options", id, pr.Seq, len(e.options)), fix)
		return
	}
	want := e.options[pr.N-1].ID
	switch e.chosen {
	case want:
	case "":
		c.value(CodeValueRefTarget, s, h.ID, fmt.Sprintf("%s is the result of probe %s, but step s%d's effect is not filled with a choice", id, want, pr.Seq), fix)
	default:
		c.value(CodeValueRefTarget, s, h.ID, fmt.Sprintf("%s is the result of probe %s, which step s%d's effect does not choose (it chooses %q)", id, want, pr.Seq, e.chosen), fix)
	}
}

// setupRef: setup<j>.result… names the j-th call of the scenario's own setup list, earlier than the call
// the ref sits in, whose op has a result that has the path, and whose schema there fits the hole.
func (c *checker) setupRef(s site, h Hole, id RefTargetID, src SetupResult, path []PathSeg, fix FillHole) {
	fail := func(format string, args ...any) {
		c.value(CodeValueRefTarget, s, h.ID, string(id)+": "+fmt.Sprintf(format, args...), fix)
	}
	switch {
	case src.Index > len(s.scn.calls):
		fail("the scenario's setup list has %d calls", len(s.scn.calls))
		return
	case src.Index > s.setups && s.setups == 0:
		fail("the first setup call has no earlier call whose result it may reference")
		return
	case src.Index > s.setups:
		fail("a setup call may reference only an earlier call's result (setup1…setup%d)", s.setups)
		return
	}
	call := s.scn.calls[src.Index-1]
	o, ok := c.catalog[call.Op]
	if !ok {
		fail("setup%d calls %s, which is no setup op of this form", src.Index, call.Op)
		return
	}
	expect, ok := optionExpect(o)
	if !ok || !slices.Contains(expect.Accepts, FillReturns) {
		fail("setup%d calls %s, which has no result", src.Index, call.Op)
		return
	}
	target, ok := schemaAt(c.f.Schemas[expect.Schema], path)
	if !ok {
		fail("the result of %s has no %s", call.Op, renderPath(path))
		return
	}
	if !schemaFits(c.f.Schemas[h.Schema], target) {
		fail("its schema %s does not fit the input's %s", target, c.f.Schemas[h.Schema])
	}
}

// optionExpect is the expect hole of a call option.
func optionExpect(o Option) (Hole, bool) {
	i := slices.IndexFunc(o.Holes, func(h Hole) bool { return h.Kind == HoleKindExpect })
	if i < 0 {
		return Hole{}, false
	}
	return o.Holes[i], true
}

// schemaAt is the schema at path in an inlined schema: a member through properties, an index through
// items.
func schemaAt(schema json.RawMessage, path []PathSeg) (json.RawMessage, bool) {
	n := decodeOrEmpty(schema)
	for _, seg := range path {
		var ok bool
		if n, ok = schemaStep(n, seg); !ok {
			return nil, false
		}
	}
	raw, err := json.Marshal(n)
	return raw, err == nil
}

// schemaStep is the sub-schema one path segment names.
func schemaStep(n any, seg PathSeg) (any, bool) {
	m, ok := n.(map[string]any)
	if !ok {
		return nil, false
	}
	var sub any
	switch sg := seg.(type) {
	case Member:
		props, _ := m["properties"].(map[string]any)
		sub, ok = props[sg.Name]
	case Index:
		sub, ok = m["items"]
	}
	return sub, ok
}

// ---- choices ----

// choose judges a Choose by the hole it answers: the principal a call runs as (RUNAS), an effect probe
// (OBS), a Precondition mint (PRE).
func (c *checker) choose(s site, h Hole, v Choose) {
	switch h.Kind {
	case HoleKindPrincipal:
		c.as(s, h, v)
	case HoleKindEffect:
		c.effect(s, h, v)
	case HoleKindPre:
		if o, ok := optionIn(h.Options, v.Option); ok {
			c.optionHoles(s, o, v.Holes)
			return
		}
		c.add(phaseRules, PRE, CodePreIllegalOption, s, h.ID, fmt.Sprintf("%s is not a mint option of hole %s", v.Option, h.ID),
			PickOption{Hole: s.at(h.ID), Options: optionIDs(h.Options)})
	default:
		c.shape(s, h.ID, fmt.Sprintf("hole %s is no choice", h.ID), FillHole{Hole: s.at(h.ID), Constraint: acceptsText(h)})
	}
}

func optionIn(os []Option, id OptionID) (Option, bool) {
	i := slices.IndexFunc(os, func(o Option) bool { return o.ID == id })
	if i < 0 {
		return Option{}, false
	}
	return os[i], true
}

func optionIDs(os []Option) []OptionID {
	out := make([]OptionID, 0, len(os))
	for _, o := range os {
		out = append(out, o.ID)
	}
	return out
}

// optionHoles judges the chosen option's own holes: all present, none extra, each by hole.
func (c *checker) optionHoles(s site, o Option, fills map[HoleID]Fill) {
	own := map[HoleID]bool{}
	for _, oh := range o.Holes {
		own[oh.ID] = true
		if f, ok := fills[oh.ID]; ok {
			c.hole(s, oh, f)
		} else {
			c.missingIn(s, oh, "option "+string(o.ID))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(fills)) {
		if !own[id] {
			c.shape(s, id, fmt.Sprintf("option %s has no hole %s", o.ID, id),
				FillHole{Hole: s.at(id), Constraint: "nothing: the option has no such hole; remove it"})
		}
	}
}

// effect: a probe that re-reads the step (its own op on its own inputs) is OBS/probe-self; any other
// option the hole does not offer is OBS/illegal-option.
func (c *checker) effect(s site, h Hole, v Choose) {
	pick := PickOption{Hole: s.at(h.ID), Options: optionIDs(h.Options)}
	if step, ok := s.scn.steps[h.ID]; ok && c.probesSelf(step, h.ID, v) {
		c.add(phaseRules, OBS, CodeObsProbeSelf, s, h.ID, fmt.Sprintf("probe %s calls the step's own op with the step's own inputs, so it re-reads the step's result and cannot disagree with it; probe a read that shows the step's effect", v.Option), pick)
		return
	}
	o, ok := optionIn(h.Options, v.Option)
	if !ok {
		c.add(phaseRules, OBS, CodeObsIllegalOption, s, h.ID, fmt.Sprintf("%s is not a probe option of hole %s", v.Option, h.ID), pick)
		return
	}
	if pv, ok := o.Discharge.(ProbeVia); ok {
		s.callee = pv.Component
	}
	c.optionHoles(s, o, v.Holes)
}

// probesSelf: the probe is the step's own op on the subject, with the step's inputs, parameter by
// parameter.
func (c *checker) probesSelf(step StepForm, effect HoleID, v Choose) bool {
	if v.Option != probeOption(c.componentOf(step), step.Op) {
		return false
	}
	stepIn := map[string]Fill{}
	for _, h := range step.Inputs {
		param, ok := inputParam(h.ID)
		if !ok {
			return false // a browser step's act: no inputs to repeat
		}
		stepIn[param] = c.r.Holes[h.ID]
	}
	probeIn := map[string]Fill{}
	for id, f := range v.Holes {
		if param, ok := strings.CutPrefix(string(id), string(effect)+"/in/"); ok {
			probeIn[param] = f
		}
	}
	return maps.EqualFunc(stepIn, probeIn, sameFill)
}

// componentOf is the System component id of the contract a step lands on: the plan's own subject, or the
// step's Contract on the acceptance form.
func (c *checker) componentOf(step StepForm) string {
	if step.Contract == "" || step.Contract == c.key {
		return c.component
	}
	return subjectComponentID(c.d, step.Contract)
}

// designsAt is the UI designs the UI targets of a hole at s resolve in: the plan's own surface's, or those
// of the contract the hole's step lands on (site.contract).
func (c *checker) designsAt(s site) []methodcheck.UIDesignRecord {
	if s.contract == "" || s.contract == c.key {
		return c.designs
	}
	return surfaceDesigns(c.d, s.contract)
}

// sameFill: two fills with the same wire form, compared as JSON documents.
func sameFill(a, b Fill) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ra, errA := MarshalFill(a)
	rb, errB := MarshalFill(b)
	if errA != nil || errB != nil {
		return false
	}
	x, errX := decodeJSON(ra)
	y, errY := decodeJSON(rb)
	return errX == nil && errY == nil && jsonEqual(x, y)
}

// as judges the principal a probe or a mint runs as: a principal option of the form, or subject:<key> of
// a declared extra subject. The option has no holes.
func (c *checker) as(s site, h Hole, v Choose) {
	key, isSubject := strings.CutPrefix(string(v.Option), "subject:")
	legalSubject := isSubject && c.hasSubject(key)
	if _, browser := BrowserHoleScenario(h.ID); browser && legalSubject {
		// a variant's browser runs as one of its browser steps' actors, or another identity of one
		legalSubject = slices.Contains(h.Catalog, principalOption(c.r.Subjects[key].Actor))
	}
	if !slices.Contains(h.Catalog, v.Option) && !legalSubject {
		c.runAsMissing(s, h, string(v.Option), false)
	}
	for _, id := range slices.Sorted(maps.Keys(v.Holes)) {
		c.shape(s, id, fmt.Sprintf("principal %s has no hole %s", v.Option, id), FillHole{Hole: s.at(id), Constraint: "nothing: remove it"})
	}
}

// hasSubject: the fill declares extra subject k (one that did not decode is declared too, and reported
// once, by phase 1).
func (c *checker) hasSubject(k string) bool {
	_, ok := c.r.Subjects[k]
	return ok || c.dec.badSubjects[k]
}

// asKey judges a setup call's "as": a principal key of the form or a declared extra subject's key.
func (c *checker) asKey(s site, h Hole, key string) {
	if slices.Contains(h.Catalog, principalOption(key)) || c.hasSubject(key) {
		return
	}
	c.runAsMissing(s, h, key, true)
}

// runAsMissing is a call run as no principal of the plan. The message lists the legal names as the call
// spells them: a setup call's bare key, a probe's or mint's principal:<key> or subject:<key>.
func (c *checker) runAsMissing(s site, h Hole, named string, bare bool) {
	declare := FillHole{Hole: SubjectsHole, Constraint: "declare the extra subject the call runs as"}
	msg := fmt.Sprintf("%s is no principal of this plan (it may run as: %s); declare an extra subject in subjects to run as another identity", named, strings.Join(c.runAsNames(h, bare), ", "))
	if len(h.Catalog) == 0 {
		c.add(phaseRules, RUNAS, CodeRunAsMissing, s, h.ID, msg, declare)
		return
	}
	c.add(phaseRules, RUNAS, CodeRunAsMissing, s, h.ID, msg, PickOption{Hole: s.at(h.ID), Options: h.Catalog}, declare)
}

// runAsNames is every name a call at principal hole h may run as, spelled as the call spells it: a setup
// call's bare key, a probe's or mint's principal:<key> or subject:<key>.
func (c *checker) runAsNames(h Hole, bare bool) []string {
	var legal []string
	for _, id := range h.Catalog {
		if bare {
			legal = append(legal, principalKey(id))
		} else {
			legal = append(legal, string(id))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(c.r.Subjects)) {
		if bare {
			legal = append(legal, k)
		} else {
			legal = append(legal, "subject:"+k)
		}
	}
	return legal
}

// ---- the setup and environment lists ----

// setup judges each call of a scenario's setup list against its catalog option: its inputs (keyed by the
// option's input hole ids, setup/in/<param>), its expect (Succeeds or Returns, never Fails) and the principal
// it runs as (exactly when the callee authorizes). A call may reference only earlier calls' results.
func (c *checker) setup(s site, h Hole, v Setup) {
	for i, call := range v.Calls {
		cs := site{scn: s.scn, setups: i, inSetup: true, loc: h.ID, label: fmt.Sprintf("setup call %d (%s): ", i+1, call.Op)}
		o, ok := c.catalog[call.Op]
		if !ok || !slices.Contains(h.Catalog, call.Op) {
			c.shape(cs, h.ID, "not a setup op of this form", PickOption{Hole: h.ID, Options: h.Catalog})
			continue
		}
		c.setupCall(cs, o, call)
	}
}

func (c *checker) setupCall(s site, o Option, call SetupCall) {
	inputs := map[HoleID]bool{}
	var asHole *Hole
	for _, oh := range o.Holes {
		switch oh.Kind {
		case HoleKindInput:
			inputs[oh.ID] = true
			c.setupInput(s.with("input "+string(oh.ID)+": "), oh, call.Inputs[oh.ID])
		case HoleKindExpect:
			c.hole(s.with("expect: "), oh, call.Expect)
		case HoleKindPrincipal:
			asHole = &oh
		}
	}
	var ids []string
	for id := range inputs {
		ids = append(ids, string(id))
	}
	slices.Sort(ids)
	keys := strings.Join(ids, ", ")
	for _, k := range slices.Sorted(maps.Keys(call.Inputs)) {
		if inputs[k] {
			continue
		}
		msg := fmt.Sprintf("%s has no input %s; its inputs are keyed by the option's input hole ids (%s)", o.ID, k, keys)
		if inputs[SetupInputHole(string(k))] {
			msg = fmt.Sprintf("%s keys input %s by its hole id: write %s", o.ID, k, SetupInputHole(string(k)))
		}
		c.shape(s, s.loc, msg, FillHole{Hole: s.loc, Constraint: "inputs keyed by " + keys})
	}
	c.setupAs(s, asHole, call.As)
}

// setupInput judges one input of a setup call; nil is a missing one.
func (c *checker) setupInput(s site, h Hole, f Fill) {
	if f == nil {
		c.missingIn(s, h, "")
		return
	}
	c.hole(s, h, f)
}

// setupAsMissing is a setup call with no as whose callee authorizes: it names the keys the call may run
// as, or says none is declared.
func (c *checker) setupAsMissing(s site, asHole Hole) {
	names := c.runAsNames(asHole, true)
	if len(names) == 0 {
		c.shape(s, asHole.ID, "not filled, and no principal is declared that the call may run as: declare an extra subject in subjects and run the call as its key",
			FillHole{Hole: SubjectsHole, Constraint: "declare the extra subject the call runs as"})
		return
	}
	keys := strings.Join(names, ", ")
	c.shape(s, asHole.ID, "not filled; the call runs as one of: "+keys, FillHole{Hole: s.loc, Constraint: "as: one of " + keys})
}

// setupAs judges the principal a setup call runs as: required, and a principal of the plan, exactly when
// the callee authorizes (asHole).
func (c *checker) setupAs(s site, asHole *Hole, as string) {
	switch {
	case asHole != nil && as == "":
		c.setupAsMissing(s.with("as: "), *asHole)
	case asHole != nil:
		c.asKey(s, *asHole, as)
	case as != "":
		c.shape(s, s.loc, fmt.Sprintf("the callee does not authorize its caller, so the call runs as no principal (as %q)", as), FillHole{Hole: s.loc, Constraint: "no as"})
	}
}

// env judges each environment step against the hole's catalog: a FailNext of a seamed callee's op with
// an error, named with a code; an AdvanceClock only where the harness controls the clock.
func (c *checker) env(s site, h Hole, v Env) {
	pick := PickOption{Hole: h.ID, Options: h.Catalog}
	for i, step := range v.Steps {
		es := s.with(fmt.Sprintf("env step %d: ", i+1))
		switch e := step.(type) {
		case AdvanceClock:
			c.advanceClock(es, h, e, pick)
		case FailNext:
			switch {
			case !slices.Contains(h.Catalog, failNextOption(e.Component, e.Op)):
				c.shape(es, h.ID, fmt.Sprintf("%s.%s is no call the subject makes into a component with a fault seam on an op with an error", e.Component, e.Op), pick)
			case strings.TrimSpace(e.Code) == "":
				c.value(CodeValueFailsCode, es, h.ID, "a FailNext must name the error code the call fails with", FillHole{Hole: h.ID, Constraint: "a non-empty error code"})
			default:
				if codes := failNextCodes(c.d, e.Component); !slices.Contains(codes, e.Code) {
					c.value(CodeValueFailsCode, es, h.ID, fmt.Sprintf("%s fails with no code %q: its error model's codes are %s", e.Component, e.Code, strings.Join(codes, ", ")),
						FillHole{Hole: h.ID, Constraint: "one of " + strings.Join(codes, ", ")})
				}
			}
		}
	}
}

// failNextCodes is the codes a FailNext into component may name, by the layer of each of its contracts
// (methodcheck.LayerErrorKinds): the codes of the contract's error model when it declares one
// (methodcheck.ErrorCodes, each of which reaches the wire as its layer's kind, CONTRACT-ERROR-KIND),
// else its layer's own error kinds. A contract of a layer with no fault seam (an Engine) offers none,
// so a FailNext into it is refused.
func failNextCodes(d design, component string) []string {
	return contractCodes(d, component, true, false)
}

// failsCodes is the codes a step's or a probe's Fails into component may name: every code its
// contracts' error models declare (methodcheck.ErrorCodes) and every error kind of their layers
// (methodcheck.LayerErrorKinds, which the errorKinds of a modelled code map onto), seam or no seam; a
// machine Client adds the codes of every Manager it fronts (scenario.ManagerOpsThrough), whose errors
// its REST message and MCP text carry. The generated code-carrying error (the contract's error
// constructors) answers each with its kind and its code in the text, so each is an outcome a call can have.
func failsCodes(d design, component string) []string {
	codes := contractCodes(d, component, false, true)
	c, ok := systemComponent(d, component)
	if !ok || !isMachineSurface(c) {
		return codes
	}
	in, err := d.scenarioInput()
	if err != nil {
		return codes
	}
	for _, key := range slices.Sorted(maps.Keys(scenario.ManagerOpsThrough(in, c.ID))) {
		codes = append(codes, contractCodes(d, key, false, true)...)
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// contractCodes is the codes of component's contracts, sorted and without repeats: a contract's error
// model's codes when it declares one, else its layer's kinds; with kinds, its layer's kinds as well. With
// seamOnly, a contract of a layer with no fault seam (an Engine, a Client) offers none.
func contractCodes(d design, component string, seamOnly, kinds bool) []string {
	var codes []string
	for _, sc := range contractsOf(d, component) {
		layerKinds, seam := methodcheck.LayerErrorKinds(methodcheck.ContractLayer(sc))
		if seamOnly && !seam {
			continue
		}
		switch {
		case sc.ErrorModel == nil:
			codes = append(codes, layerKinds...)
		case kinds:
			codes = append(codes, methodcheck.ErrorCodes(sc)...)
			codes = append(codes, layerKinds...)
		default:
			codes = append(codes, methodcheck.ErrorCodes(sc)...)
		}
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}

// codeIn: code is one of codes exactly, case and all, as the generated code match reads a declared code.
func codeIn(code string, codes []string) bool {
	return slices.Contains(codes, code)
}

// noClockReason is why the form of key offers no advanceClock under harness h: the harness controls no
// clock, or the subject runs in the launched app, whose clock the harness does not control (the
// acceptance plan, a browser surface, a machine client: formBuilder.onHostClock and the acceptance form).
func noClockReason(d design, key string, h HarnessCapabilities) string {
	const launched = ", which runs in the launched app, whose clock the harness does not control"
	switch {
	case !h.Clock:
		return "the harness controls no clock"
	case key == AcceptanceKey:
		return "the acceptance plan drives the launched app, whose clock the harness does not control"
	case d.browserSurface(key):
		return "the subject is a browser surface" + launched
	}
	return "the subject is a machine client" + launched
}

// advanceClock: offered only where the harness controls the clock the subject runs on, by a positive Go
// duration. Elsewhere (a browser surface, a machine client, the acceptance plan: the launched app keeps its
// own clock) the step moves nothing the subject reads, so it is the plan's to remove (VALUE/no-clock).
func (c *checker) advanceClock(s site, h Hole, e AdvanceClock, _ PickOption) {
	if !slices.Contains(h.Catalog, advanceClockOption) {
		c.value(CodeValueNoClock, s, h.ID, "advanceClock moves the harness clock, but "+noClockReason(c.d, c.key, c.d.capabilities())+": the step changes nothing it reads",
			FillHole{Hole: h.ID, Constraint: "the same env steps without the advanceClock step: remove it, and arrange the state another way (setup, failNext)"})
		return
	}
	if d, err := time.ParseDuration(e.Duration); err != nil || d <= 0 {
		c.value(CodeValueSchema, s, h.ID, fmt.Sprintf("duration %q is not a positive duration", e.Duration),
			FillHole{Hole: h.ID, Constraint: "a positive Go duration, such as 90s, 15m or 2h"})
	}
}

// ---- UI targets ----

func (c *checker) uiActions(s site, h Hole, v UIActions) {
	if len(v.Items) == 0 {
		c.shape(s, h.ID, "a browser step needs at least one action", FillHole{Hole: s.at(h.ID), Constraint: "at least one UI action"})
		return
	}
	for i, a := range v.Items {
		if why, bad := actionTarget(c.designsAt(s), a); bad {
			c.uiTarget(s, h, fmt.Sprintf("action %d (%s): %s", i+1, a.Kind(), why))
		}
	}
}

func (c *checker) uiObservations(s site, h Hole, v UIObservations) {
	if len(v.Items) == 0 {
		c.shape(s, h.ID, "a reply needs at least one observation", FillHole{Hole: s.at(h.ID), Constraint: "at least one UI observable"})
		return
	}
	for i, o := range v.Items {
		if why, bad := observableTarget(c.designsAt(s), o); bad {
			c.uiTarget(s, h, fmt.Sprintf("observation %d (%s): %s", i+1, o.Kind(), why))
		}
	}
}

func (c *checker) uiTarget(s site, h Hole, msg string) {
	c.value(CodeValueUITarget, s, h.ID, msg, FillHole{Hole: s.at(h.ID), Constraint: "targets that are elements (or routes) of the surface's UI design: " + designElements(c.designsAt(s))})
}

// actionTarget: a navigate names a screen route; any other action names an element of the design whose
// role the action can act on (methodcheck.ActionRoles).
func actionTarget(designs []methodcheck.UIDesignRecord, a methodcheck.UIAction) (string, bool) {
	if nav, ok := a.(methodcheck.UINavigate); ok {
		return route(designs, nav.Route)
	}
	t, ok := methodcheck.ActionTarget(a)
	if !ok {
		return "", false
	}
	el, why, bad := element(designs, t.Element)
	if bad {
		return why, true
	}
	if roles := methodcheck.ActionRoles(a.Kind()); roles != nil && !slices.Contains(roles, el.Role) {
		return fmt.Sprintf("element %q is a %s; %s acts on %s", t.Element, el.Role, a.Kind(), joinRoles(roles)), true
	}
	return "", false
}

// observableTarget: a url names a screen route; any other observable names an element of the design, and
// a count a repeating one.
func observableTarget(designs []methodcheck.UIDesignRecord, o methodcheck.UIObservable) (string, bool) {
	if u, ok := o.(methodcheck.UIURL); ok {
		return route(designs, u.Route)
	}
	t, ok := methodcheck.ObservableTarget(o)
	if !ok {
		return "", false
	}
	el, why, bad := element(designs, t.Element)
	if bad {
		return why, true
	}
	if _, isCount := o.(methodcheck.UICount); isCount && !el.Repeats {
		return fmt.Sprintf("count observes element %q, which does not repeat", t.Element), true
	}
	return "", false
}

func route(designs []methodcheck.UIDesignRecord, route string) (string, bool) {
	if len(designs) == 0 {
		return "the surface has no UI design", true
	}
	for _, d := range designs {
		if d.HasRoute(route) {
			return "", false
		}
	}
	return fmt.Sprintf("%q is no screen route of the surface's UI design", route), true
}

func element(designs []methodcheck.UIDesignRecord, id string) (methodcheck.UIElement, string, bool) {
	if len(designs) == 0 {
		return methodcheck.UIElement{}, "the surface has no UI design", true
	}
	for _, d := range designs {
		if el, _, ok := d.Element(id); ok {
			return el, "", false
		}
	}
	return methodcheck.UIElement{}, fmt.Sprintf("element %q is not in the surface's UI design", id), true
}

// designElements lists the design's routes and element ids (with their roles).
func designElements(designs []methodcheck.UIDesignRecord) string {
	var out []string
	for _, d := range designs {
		for _, s := range d.Screens {
			out = append(out, "route "+s.Route)
			for _, e := range s.Elements {
				out = append(out, fmt.Sprintf("%s (%s)", e.ID, e.Role))
			}
		}
	}
	if len(out) == 0 {
		return "none: the surface has no UI design"
	}
	return strings.Join(out, ", ")
}

func joinRoles(rs []methodcheck.UIRole) string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, string(r))
	}
	return strings.Join(out, " or ")
}

// ---- schema validation (github.com/google/jsonschema-go) ----

// violation is where a value breaks its schema: the JSON pointer of the deepest failing part, the part,
// and why.
type violation struct {
	pointer string
	value   any
	reason  string
}

// text renders the violation for the engineer; a string holding a JSON object or array is named as a
// JSON-in-a-string, with the members it would have had.
func (v violation) text() string {
	where := "the value"
	if v.pointer != "" {
		where = fmt.Sprintf("the value at %q", v.pointer)
	}
	msg := fmt.Sprintf("%s breaks the hole's schema: %s", where, v.reason)
	s, ok := v.value.(string)
	if !ok {
		return msg
	}
	var inner any
	if json.Unmarshal([]byte(s), &inner) != nil {
		return msg
	}
	switch x := inner.(type) {
	case map[string]any:
		members := make([]string, 0, len(x))
		for _, k := range slices.Sorted(maps.Keys(x)) {
			members = append(members, v.pointer+"/"+pointerToken(k))
		}
		return msg + fmt.Sprintf("; it is a string holding a JSON object (members %s): write the object itself, not a JSON-in-a-string", strings.Join(members, ", "))
	case []any:
		return msg + "; it is a string holding a JSON array: write the array itself, not a JSON-in-a-string"
	}
	return msg
}

// violations are every place a value breaks its schema, in pointer order (a node before its parts).
type violations []violation

// text renders them all, so the engineer sees every defect of the value in one finding.
func (vs violations) text() string {
	if len(vs) == 1 {
		return vs[0].text()
	}
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		parts = append(parts, v.text())
	}
	return fmt.Sprintf("%d parts of the value break the hole's schema: %s", len(vs), strings.Join(parts, "; "))
}

// validateValue validates value against a hole's schema, closed as FormSchema closes it (and with its
// required members dropped for a subset: a Returns), and locates every failing part.
func validateValue(schema, value json.RawMessage, subset bool) (violations, bool) {
	s := decodeOrEmpty(schema)
	if subset {
		s = stripRequired(s)
	}
	var inst any
	if err := json.Unmarshal(value, &inst); err != nil {
		return violations{{reason: err.Error()}}, true
	}
	vs := locate(closeSchema(s), inst, "")
	return vs, len(vs) > 0
}

// locate is every failing part of inst: each member or item its own sub-schema refuses, at its deepest
// failing parts, and inst itself when the schema refuses it for a reason of its own (a missing required
// member, a member the schema does not have, a bound on its size), judged with its parts' schemas
// relaxed. A refused value with no failing part is itself the violation.
func locate(schema, inst any, pointer string) violations {
	err := validateOne(schema, inst)
	if err == nil {
		return nil
	}
	var parts violations
	for _, ch := range children(schema, inst, pointer) {
		parts = append(parts, locate(ch.schema, ch.inst, ch.pointer)...)
	}
	if len(parts) == 0 {
		return violations{{pointer: pointer, value: inst, reason: boundReason(schema, inst, innermost(err))}}
	}
	if own := validateOne(relaxParts(schema), inst); own != nil {
		return append(violations{{pointer: pointer, value: inst, reason: boundReason(schema, inst, innermost(own))}}, parts...)
	}
	return parts
}

// boundRelations are the numeric keywords whose violation the validator prints with the instance as a
// rational (-1/1) and the bound with %f (0.000000), by the relation each reports.
var boundRelations = map[string]string{
	"minimum":          "is less than",
	"maximum":          "is greater than",
	"exclusiveMinimum": "is less than or equal to",
	"exclusiveMaximum": "is greater than or equal to",
	"multipleOf":       "is not a multiple of",
}

// boundReason is reason with a numeric bound's violation re-rendered from the instance and the schema's
// bound as JSON ("minimum: -1 is less than 0"); any other reason is unchanged.
func boundReason(schema, inst any, reason string) string {
	kw, _, ok := strings.Cut(reason, ":")
	rel, isBound := boundRelations[kw]
	m, isObj := schema.(map[string]any)
	if !ok || !isBound || !isObj {
		return reason
	}
	bound, has := m[kw]
	got, errG := json.Marshal(inst)
	want, errW := json.Marshal(bound)
	if !has || errG != nil || errW != nil {
		return reason
	}
	return fmt.Sprintf("%s: %s %s %s", kw, got, rel, want)
}

// relaxParts is schema with every property's and the items' schema replaced by true: what the node
// demands of itself, its parts aside.
func relaxParts(schema any) any {
	m, ok := schema.(map[string]any)
	if !ok {
		return schema
	}
	out := maps.Clone(m)
	if props, ok := m["properties"].(map[string]any); ok {
		relaxed := make(map[string]any, len(props))
		for k := range props {
			relaxed[k] = true
		}
		out["properties"] = relaxed
	}
	if _, ok := m["items"]; ok {
		out["items"] = true
	}
	return out
}

// child is a member or item of a value with its own sub-schema.
type child struct {
	schema, inst any
	pointer      string
}

// children is each member of an object value that the schema's properties describe (by name), or each
// item of an array value when the schema has items.
func children(schema, inst any, pointer string) []child {
	m, _ := schema.(map[string]any)
	switch v := inst.(type) {
	case map[string]any:
		return memberChildren(m, v, pointer)
	case []any:
		items, ok := m["items"]
		if !ok {
			return nil
		}
		out := make([]child, 0, len(v))
		for i, x := range v {
			out = append(out, child{schema: items, inst: x, pointer: fmt.Sprintf("%s/%d", pointer, i)})
		}
		return out
	}
	return nil
}

// memberChildren is each member of an object value the schema's properties describe, by name.
func memberChildren(m, v map[string]any, pointer string) []child {
	props, _ := m["properties"].(map[string]any)
	var out []child
	for _, k := range slices.Sorted(maps.Keys(v)) {
		if sub, ok := props[k]; ok {
			out = append(out, child{schema: sub, inst: v[k], pointer: pointer + "/" + pointerToken(k)})
		}
	}
	return out
}

// validateOne validates inst against one (inlined, $ref-free) schema.
func validateOne(schema, inst any) error {
	raw, err := json.Marshal(schema)
	if err != nil {
		return err
	}
	var js jsonschema.Schema
	if err := json.Unmarshal(raw, &js); err != nil {
		return fmt.Errorf("the hole's schema does not load: %w", err)
	}
	rs, err := js.Resolve(nil)
	if err != nil {
		return fmt.Errorf("the hole's schema does not resolve: %w", err)
	}
	return rs.Validate(inst)
}

// innermost is the message of the innermost wrapped error: the validator wraps its reason in the schema
// locations it passed through.
func innermost(err error) string {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err.Error()
		}
		err = next
	}
}

package testplan

import (
	"encoding/json"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// Fill is one answer to one hole (SPEC §5.6). Its wire form is the house envelope
// {"kind": <FillKind>, "model": {...}}, decoded strictly with an unknown kind refused (the codec is
// Task 6.1's fillwire.go). Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type Fill interface {
	fill()
	// kind is the variant's FillKind (its wire kind).
	kind() FillKind
	// wire writes the variant's {"kind","model"} envelope (MarshalFill).
	wire() ([]byte, error)
}

// Literal is a value written out, {"json": the value}, valid against the hole's schema (full JSON
// Schema) and taken from the contract, the SRS, the glossary or the use case, never from an
// implementation, and never a minted id (an input whose hole's minted is value takes a ref), except to
// reach a not-found refusal: a step expected to fail states an id no step minted, such as "absent-1".
type Literal struct {
	JSON json.RawMessage `json:"json"`
}

// Ref is an earlier result, {"target": a target id}: one of the hole's targets, the first refTargetCount
// ids of its scenario's refTargetLists under the hole's schema then its own refTargets (a probeK.N target
// only when step K's effect chose option N), or setupI.result… naming the I-th call of the scenario's own
// setup list, an earlier one whose result fits; a value an earlier call mints is a ref, never a literal.
type Ref struct {
	Target RefTargetID `json:"target"`
}

// Omit, {}, leaves out an optional (pointer) parameter.
type Omit struct{}

// Returns asserts the call answers with a result containing {"value": the expected JSON}: a non-empty subset of
// the result, valid against its schema, written as raw JSON and never as JSON in a string, and never stating a
// minted id (the hole's minted): an object states the members it names, and an array matches element by
// element, its length exact, so each element leaves the minted id out.
type Returns struct {
	Value json.RawMessage `json:"value"`
}

// Fails asserts the call fails with an error carrying {"code": the code}: one of the hole's codes (the
// callee's declared error codes) or a kind of its layer, for that refusal; accepted only on an operation
// that declares an error, and asserted only where the step can fail: on the refusing side of a decision on
// its path, given an id no step minted, or under a failNext the env offers, never on a path that succeeds.
type Fails struct {
	Code string `json:"code"`
}

// Succeeds, {}, asserts the call returns without error: on an operation with no result (never as a
// machine client's reply, which is its response), on one that mints its whole result (its hole's minted
// names result: an id no design knows before the call, so a later call refs it and its effect probe proves
// the write), or on a setup call.
type Succeeds struct{}

// Choose picks one option, {"option": an option id, "holes": {hole id: fill, …}}, of the hole's options or
// of the form's catalog the hole names, and fills every one of that option's own holes.
type Choose struct {
	Option OptionID        `json:"option"`
	Holes  map[HoleID]Fill `json:"holes"`
}

// Principal is the identity an actor's calls run as, {"subject", "roles", "onBehalfOf", "intents"},
// written in the plan's principals under the actor: onBehalfOf, the delegating human's subject, is
// required for an agent actor and refused for any other, and intents are allowed only with it.
type Principal struct {
	Subject    string   `json:"subject"`
	Roles      []string `json:"roles"`
	OnBehalfOf string   `json:"onBehalfOf,omitempty"`
	Intents    []string `json:"intents,omitempty"`
}

// UIActions are a browser step's gesture, {"items": [action, …]}: at least one UI action, performed
// in order, each itself an envelope {"kind": …, "model": …} (a click is
// {"kind":"click","model":{"target":{"element":"add"}}}) on a UI-design element (or a route) of the
// step's screen.
type UIActions struct {
	Items []methodcheck.UIAction `json:"items"`
}

// UIObservations are what the user is shown, {"items": [observable, …]}: at least one UI observable,
// each itself an envelope {"kind": …, "model": …} (a text is
// {"kind":"text","model":{"target":{"element":"count"},"text":"1 item left"}}) on a UI-design element
// (or a route) of the asking screen.
type UIObservations struct {
	Items []methodcheck.UIObservable `json:"items"`
}

// Setup is the scenario's free setup list, {"calls": [{"op", "as", "inputs", "expect"}, …]}: real
// contract calls from the setup catalog, made in order before the precondition mints, the environment
// and the first step, each with its inputs keyed by the catalog option's input hole ids (setup/in/<param>)
// and expecting returns or succeeds, never fails.
//
// It is SPEC §5.7's setup model.
type Setup struct {
	Calls []SetupCall `json:"calls"`
}

// Env is the scenario's environment list, {"steps": [env step, …]}: failNext steps (with "every": true
// for a code the component decides, once for a transient kind) and advanceClock steps from the env
// catalog, taken after every setup call and before the first step, which change the test's environment
// and never its stored state.
type Env struct {
	Steps []EnvStep `json:"steps"`
}

// Subjects are other identities of an actor role the plan uses (another member, say), written in the
// plan's subjects as {key: {"actor", "subject", "roles"}}, and a call may run as one by its key.
type Subjects struct {
	Extra map[string]ExtraSubject `json:"extra"`
}

func (Literal) fill()        {}
func (Ref) fill()            {}
func (Omit) fill()           {}
func (Returns) fill()        {}
func (Fails) fill()          {}
func (Succeeds) fill()       {}
func (Choose) fill()         {}
func (Principal) fill()      {}
func (UIActions) fill()      {}
func (UIObservations) fill() {}
func (Setup) fill()          {}
func (Env) fill()            {}
func (Subjects) fill()       {}

func (Literal) kind() FillKind        { return FillLiteral }
func (Ref) kind() FillKind            { return FillRef }
func (Omit) kind() FillKind           { return FillOmit }
func (Returns) kind() FillKind        { return FillReturns }
func (Fails) kind() FillKind          { return FillFails }
func (Succeeds) kind() FillKind       { return FillSucceeds }
func (Choose) kind() FillKind         { return FillChoose }
func (Principal) kind() FillKind      { return FillPrincipal }
func (UIActions) kind() FillKind      { return FillUIActions }
func (UIObservations) kind() FillKind { return FillUIObservations }
func (Setup) kind() FillKind          { return FillSetup }
func (Env) kind() FillKind            { return FillEnv }
func (Subjects) kind() FillKind       { return FillSubjects }

// ExtraSubject is one other identity of an actor role.
type ExtraSubject struct {
	Actor   string   `json:"actor"`
	Subject string   `json:"subject"`
	Roles   []string `json:"roles"`
}

// SetupCall is one real contract call made before the first step, through Surface(c). Free setup calls
// run first, in order; then the Precondition mints run in obligation order. A mint's inputs may Ref a
// free setup result; a free setup call may Ref only an earlier free setup result.
type SetupCall struct {
	// Op is "setup:<component>.<Op>", one of the setup hole's options.
	Op OptionID `json:"op"`
	// As is a principal key or an extra-subject key; required iff the callee authorizes, else empty.
	As string `json:"as,omitempty"`
	// Inputs are Literal | Ref | Omit, one per input hole of the catalog option, keyed by that hole's id
	// (setup/in/<param>, SetupInputHole): the spelling the form shows, all present.
	Inputs map[HoleID]Fill `json:"inputs"`
	// Expect is Succeeds | Returns. Never Fails: a setup call that fails sets nothing up.
	Expect Fill `json:"expect"`
}

// EnvStep changes the test's environment, never its stored state. Every switch over it is exhaustive
// (gochecksumtype).
//
//sumtype:decl
type EnvStep interface{ envStep() }

// AdvanceClock moves the harness clock forward by {"duration": a positive Go duration}, after the
// setup has run, and is offered only when the harness controls the clock the subject runs on (never on a
// browser surface, a machine client or the acceptance plan, which drive the launched app).
type AdvanceClock struct {
	Duration string `json:"duration"`
}

// FailNext, {"component", "op", "code", "every"}, makes a call the subject makes (drawn) into a component
// with a fault seam, on an op that can fail, fail with a code of the callee's error model: with
// "every": true for a code the component decides (a refusal), which every call of the op then meets for
// the rest of the scenario, and without it, once, for a transient kind such as Infrastructure.
//
// It is offered only where HarnessCapabilities has a fault seam; never on the subject itself, never on
// an Engine. It is how a component-decided error branch is reached without touching state. Setup calls
// and probes never take it: they run on the real components outside the fault scope.
//
// Every makes the fault sticky: every call of the op fails with Code for the rest of the scenario, not
// just the next. The two modes answer two kinds of failure. A decision-type code (a refusal, a missing
// todo: the component would answer every call the same way, since the world that decided it does not
// change) uses Every, so a client that retries or calls again (an edit committed on Enter and again on
// blur) meets the same answer, as it would in the real system. A transient kind (Infrastructure, an
// outage that a retry may get past) uses the one-shot. Either way a fault no call takes fails the
// scenario: it was aimed at a call the path never made.
type FailNext struct {
	Component string `json:"component"`
	Op        string `json:"op"`
	Code      string `json:"code"`
	Every     bool   `json:"every,omitempty"`
}

func (AdvanceClock) envStep() {}
func (FailNext) envStep()     {}

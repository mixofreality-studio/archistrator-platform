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

// Literal is a value written out, validated against the hole's schema with full JSON Schema.
type Literal struct {
	JSON json.RawMessage `json:"json"`
}

// Ref is an earlier result; Target must be one of the hole's ref targets.
type Ref struct {
	Target RefTargetID `json:"target"`
}

// Omit leaves out an optional (pointer) parameter.
type Omit struct{}

// Returns asserts the call's result contains Value: a non-empty, schema-valid subset of the result.
// Raw JSON, never a JSON-in-a-string.
type Returns struct {
	Value json.RawMessage `json:"value"`
}

// Fails asserts the call fails with Code, from the contract's error model when it declares one; only
// on an operation with Error.
type Fails struct {
	Code string `json:"code"`
}

// Succeeds asserts the call returns without error; only on an operation with no result, or on a setup
// call.
type Succeeds struct{}

// Choose picks one of the hole's options and fills every one of the option's own holes.
type Choose struct {
	Option OptionID        `json:"option"`
	Holes  map[HoleID]Fill `json:"holes"`
}

// Principal is the identity an actor's calls run as. OnBehalfOf is required iff the actor is an agent,
// and Intents are allowed only with it.
type Principal struct {
	Subject    string   `json:"subject"`
	Roles      []string `json:"roles"`
	OnBehalfOf string   `json:"onBehalfOf,omitempty"`
	Intents    []string `json:"intents,omitempty"`
}

// UIActions are a browser step's actions (at least one), on UI-design elements of the step's screen.
type UIActions struct {
	Items []methodcheck.UIAction `json:"items"`
}

// UIObservations are what the user is shown (at least one), on UI-design elements of the asking screen.
type UIObservations struct {
	Items []methodcheck.UIObservable `json:"items"`
}

// Setup is the free setup list: real contract calls made before the first step (SPEC §5.7).
type Setup struct {
	Calls []SetupCall `json:"calls"`
}

// Env is the environment list: steps that change the test's environment, never its stored state.
type Env struct {
	Steps []EnvStep `json:"steps"`
}

// Subjects are other identities of an actor role the plan uses (e.g. "another member"), by key.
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
	// Inputs are Literal | Ref | Omit, per parameter, all present.
	Inputs map[string]Fill `json:"inputs"`
	// Expect is Succeeds | Returns. Never Fails: a setup call that fails sets nothing up.
	Expect Fill `json:"expect"`
}

// EnvStep changes the test's environment, never its stored state. Every switch over it is exhaustive
// (gochecksumtype).
//
//sumtype:decl
type EnvStep interface{ envStep() }

// AdvanceClock moves the harness clock forward by Duration. Offered only when HarnessCapabilities.Clock.
type AdvanceClock struct {
	Duration string `json:"duration"`
}

// FailNext makes the next call of a component the subject calls (drawn), on an op with Error, fail with
// Code. Offered only where HarnessCapabilities has a fault seam; never on the subject itself, never on
// an Engine. It is how a component-decided error branch is reached without touching state.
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

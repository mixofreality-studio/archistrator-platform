package testplan

import (
	"encoding/json"
	"strconv"
	"strings"
)

// HoleID names one hole of a plan form. It is canonical and derived; its grammar is fixed and rendered
// only by the constructors below (SPEC §5.6):
//
//	<scenario>/s<seq>/in/<param>        a step input
//	<scenario>/s<seq>/expect            a step's own outcome
//	<scenario>/s<seq>/effect            an ObserveEffect choice
//	<scenario>/s<seq>/reply/<node>      an ObserveReply
//	<scenario>/s<seq>/act               a browser step's UI actions
//	<scenario>/pre/s<seq>/<param>       a Precondition choice (nested mints append /pre/<param>)
//	<scenario>/setup                    the free setup list
//	<scenario>/env                      the environment list
//	principal/<actor>                   a RunAs
//	subjects                            the extra-subjects map
//
// An option's own holes extend the hole that offers it: /in/<param>, /expect and /as for the call the
// option makes, and /pre/<param> for a nested mint. They are scoped to their option: two options of one
// hole may carry the same child id, and only the chosen option's holes are filled (Choose.Holes).
// A form-level catalog option (PlanForm.Catalog) extends the scenario-free parent "setup": its holes are
// setup/in/<param>, setup/expect and setup/as.
type HoleID string

// catalogSetupParent is the parent of the setup catalog options' holes.
const catalogSetupParent HoleID = "setup"

// HoleKind is what a hole asks for. It is a closed enum and mirrors the Fill variants the hole accepts.
type HoleKind string

// The hole kinds.
const (
	HoleKindInput     HoleKind = "input"
	HoleKindExpect    HoleKind = "expect"
	HoleKindEffect    HoleKind = "effect"
	HoleKindReply     HoleKind = "reply"
	HoleKindAct       HoleKind = "act"
	HoleKindPre       HoleKind = "pre"
	HoleKindSetup     HoleKind = "setup"
	HoleKindEnv       HoleKind = "env"
	HoleKindPrincipal HoleKind = "principal"
	HoleKindSubjects  HoleKind = "subjects"
)

// FillKind names one Fill variant. The names are also the wire kinds of the fill envelope.
type FillKind string

// The fill kinds, one per Fill variant.
const (
	FillLiteral        FillKind = "literal"
	FillRef            FillKind = "ref"
	FillOmit           FillKind = "omit"
	FillReturns        FillKind = "returns"
	FillFails          FillKind = "fails"
	FillSucceeds       FillKind = "succeeds"
	FillChoose         FillKind = "choose"
	FillPrincipal      FillKind = "principal"
	FillUIActions      FillKind = "uiActions"
	FillUIObservations FillKind = "uiObservations"
	FillSetup          FillKind = "setup"
	FillEnv            FillKind = "env"
	FillSubjects       FillKind = "subjects"
)

// OptionID names one option of a hole. Its grammar is rendered only by the option constructors below:
//
//	probe:<component>.<Op>               a ProbeVia (effect hole)
//	mint:<component>.<Op>#/<path>        a MintBySetup (pre hole); <path> is the JSON-pointer tokens of the
//	                                     minted id in the result, "" for the result itself
//	setup:<component>.<Op>               a free setup call (setup hole)
//	principal:<key>                      the principal a call runs as (an option's "as" hole)
//	failNext:<component>.<Op>            a FailNext environment step (env hole)
//	advanceClock                         an AdvanceClock environment step (env hole)
type OptionID string

// RefTargetID names one earlier result an input may reference: "s<seq>.result<path>",
// "setup<i>.result<path>" or "probe<seq>.<n>.result<path>", where <path> is rendered ".name" per
// member and "[n]" per index.
type RefTargetID string

// Hole is one required value or choice of a plan. The engineer answers it with exactly one Fill.
type Hole struct {
	ID   HoleID   `json:"id"`
	Kind HoleKind `json:"kind"`
	// Accepts is the closed set of Fill variants that may answer the hole, in a fixed order.
	Accepts []FillKind `json:"accepts"`
	// Schema is, for a value hole, the key in PlanForm.Schemas of the parameter or result schema with its
	// $defs inlined; for a principal hole, of the principal record's schema.
	Schema SchemaKey `json:"schema,omitempty"`
	// Options is, for a choice hole whose options belong to it alone (an effect's probes, a
	// Precondition's mints), its closed and ordered options.
	Options []Option `json:"options,omitempty"`
	// Catalog is, for a hole whose options are the same wherever it appears (the setup list, the
	// environment list, the principal a call runs as), its closed and ordered options by id; each is
	// defined once in PlanForm.Catalog.
	Catalog []OptionID `json:"catalog,omitempty"`
	// RefTargets is, for an input hole, the closed catalog of earlier results whose schema fits.
	RefTargets []RefTarget `json:"refTargets,omitempty"`
	// Teach is one line of teaching for the accepted fills.
	Teach string `json:"teach"`
}

// Option is one legal answer to a choice hole, or one entry of a list hole's catalog.
type Option struct {
	ID OptionID `json:"id"`
	// Discharge is the obligation discharge the option is: a ProbeVia, a MintBySetup or a PrincipalFor.
	// The catalog entries of the setup and env lists discharge no obligation; theirs is nil.
	Discharge Discharge `json:"discharge"`
	// Holes are the option's own holes: the probe's inputs, expect and principal; the mint call's
	// inputs, principal and nested mints; the setup call's inputs, expect and principal.
	Holes []Hole `json:"holes,omitempty"`
}

// RefTarget is one earlier result, or a part of it, an input may reference.
type RefTarget struct {
	ID   RefTargetID `json:"id"`
	From RefSource   `json:"from"`
	Path []PathSeg   `json:"path"`
	// Schema is the key in PlanForm.Schemas of the target's schema.
	Schema SchemaKey `json:"schema"`
}

// SchemaKey names one schema of PlanForm.Schemas. It is derived from the schema's content: the $def name
// when the schema is exactly a contract $def, else "sha256:" and the first 12 hex digits of the sha256 of
// its canonical bytes.
type SchemaKey string

// RefSource is the call whose result a RefTarget names. Every switch over it is exhaustive
// (gochecksumtype).
//
//sumtype:decl
type RefSource interface{ refSource() }

// StepResult is the result of the step with seq Seq.
type StepResult struct {
	Seq int `json:"seq"`
}

// SetupResult is the result of the Index-th setup call (1-based).
type SetupResult struct {
	Index int `json:"index"`
}

// ProbeResult is the result of the N-th probe option (1-based) of the step with seq Seq.
type ProbeResult struct {
	Seq int `json:"seq"`
	N   int `json:"n"`
}

// PlanLiteral is a literal of another component's plan; the acceptance plan only.
type PlanLiteral struct {
	Component string `json:"component"`
	Scenario  string `json:"scenario"`
	Hole      HoleID `json:"hole"`
}

func (StepResult) refSource()  {}
func (SetupResult) refSource() {}
func (ProbeResult) refSource() {}
func (PlanLiteral) refSource() {}

// MarshalJSON writes the {"kind","model"} envelope.
func (v StepResult) MarshalJSON() ([]byte, error) {
	type w StepResult
	return marshalEnvelope("stepResult", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v SetupResult) MarshalJSON() ([]byte, error) {
	type w SetupResult
	return marshalEnvelope("setupResult", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v ProbeResult) MarshalJSON() ([]byte, error) {
	type w ProbeResult
	return marshalEnvelope("probeResult", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v PlanLiteral) MarshalJSON() ([]byte, error) {
	type w PlanLiteral
	return marshalEnvelope("planLiteral", w(v))
}

// marshalEnvelope writes the house sum envelope {"kind": <kind>, "model": <model>}.
func marshalEnvelope(kind string, model any) ([]byte, error) {
	m, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Kind  string          `json:"kind"`
		Model json.RawMessage `json:"model"`
	}{kind, m})
}

// ---- the HoleID grammar: the one renderer ----

func stepPrefix(scn string, seq int) string { return scn + "/s" + strconv.Itoa(seq) }

// InputHole is a step input: <scenario>/s<seq>/in/<param>.
func InputHole(scn string, seq int, param string) HoleID {
	return HoleID(stepPrefix(scn, seq) + "/in/" + param)
}

// ExpectHole is a step's own outcome: <scenario>/s<seq>/expect.
func ExpectHole(scn string, seq int) HoleID { return HoleID(stepPrefix(scn, seq) + "/expect") }

// EffectHole is an ObserveEffect choice: <scenario>/s<seq>/effect.
func EffectHole(scn string, seq int) HoleID { return HoleID(stepPrefix(scn, seq) + "/effect") }

// ReplyHole is an ObserveReply: <scenario>/s<seq>/reply/<node>.
func ReplyHole(scn string, seq int, node string) HoleID {
	return HoleID(stepPrefix(scn, seq) + "/reply/" + node)
}

// ActHole is a browser step's UI actions: <scenario>/s<seq>/act.
func ActHole(scn string, seq int) HoleID { return HoleID(stepPrefix(scn, seq) + "/act") }

// PreHole is a Precondition choice: <scenario>/pre/s<seq>/<param>, and /pre/<param> per nested mint.
func PreHole(scn string, seq int, param string, nested ...string) HoleID {
	id := HoleID(scn + "/pre/s" + strconv.Itoa(seq) + "/" + param)
	for _, n := range nested {
		id = id.pre(n)
	}
	return id
}

// SetupHole is the free setup list: <scenario>/setup.
func SetupHole(scn string) HoleID { return HoleID(scn + "/setup") }

// EnvHole is the environment list: <scenario>/env.
func EnvHole(scn string) HoleID { return HoleID(scn + "/env") }

// PrincipalHole is a RunAs: principal/<actor>.
func PrincipalHole(actor string) HoleID { return HoleID("principal/" + actor) }

// SubjectsHole is the extra-subjects map.
const SubjectsHole HoleID = "subjects"

// The option-hole children of a hole.
func (h HoleID) in(param string) HoleID { return h + HoleID("/in/"+param) }
func (h HoleID) expect() HoleID         { return h + "/expect" }
func (h HoleID) as() HoleID             { return h + "/as" }
func (h HoleID) pre(param string) HoleID {
	return h + HoleID("/pre/"+param)
}

// ---- the OptionID grammar ----
//
// Every OptionID names a component by its System component id (e.g. "list-manager"), the identity
// Surface, MintOptions and FailNext share. SPEC §5.6's examples write the contract key instead
// ("probe:todoListAccess.RecallList"); that is an accepted spec erratum (ruling at Task 4.4/4.5).

func probeOption(component, op string) OptionID { return OptionID("probe:" + component + "." + op) }

func mintOption(component, op string, path []PathSeg) OptionID {
	tokens := make([]string, 0, len(path))
	for _, seg := range path {
		switch s := seg.(type) {
		case Member:
			tokens = append(tokens, strings.NewReplacer("~", "~0", "/", "~1").Replace(s.Name))
		case Index:
			tokens = append(tokens, strconv.Itoa(s.N))
		}
	}
	return OptionID("mint:" + component + "." + op + "#/" + strings.Join(tokens, "/"))
}

func setupOption(component, op string) OptionID { return OptionID("setup:" + component + "." + op) }

func principalOption(actor string) OptionID { return OptionID("principal:" + actor) }

// principalKey is the principal key a principal option names.
func principalKey(id OptionID) string { return strings.TrimPrefix(string(id), "principal:") }

func failNextOption(component, op string) OptionID {
	return OptionID("failNext:" + component + "." + op)
}

const advanceClockOption OptionID = "advanceClock"

// failNextTarget is the component and op a failNext option names (the op follows the last ".").
func failNextTarget(id OptionID) (component, op string, ok bool) {
	rest, found := strings.CutPrefix(string(id), "failNext:")
	if !found {
		return "", "", false
	}
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return "", "", false
	}
	return rest[:i], rest[i+1:], true
}

// ---- RefTargetID rendering ----

func renderPath(path []PathSeg) string {
	var b strings.Builder
	for _, seg := range path {
		switch s := seg.(type) {
		case Member:
			b.WriteString("." + s.Name)
		case Index:
			b.WriteString("[" + strconv.Itoa(s.N) + "]")
		}
	}
	return b.String()
}

// refTargetID renders the target's canonical id from its source and path.
func refTargetID(from RefSource, path []PathSeg) RefTargetID {
	var head string
	switch s := from.(type) {
	case StepResult:
		head = "s" + strconv.Itoa(s.Seq)
	case SetupResult:
		head = "setup" + strconv.Itoa(s.Index)
	case ProbeResult:
		head = "probe" + strconv.Itoa(s.Seq) + "." + strconv.Itoa(s.N)
	case PlanLiteral:
		head = "plan:" + s.Component + ":" + string(s.Hole)
	}
	return RefTargetID(head + ".result" + renderPath(path))
}

// ---- teaching ----

// teachPlaceholder is one placeholder line per FillKind. [preflight F-08] Task 6.13's generator
// (gen-teach) replaces it with lines generated from each variant's doc comment and deletes this map in
// its own commit.
var teachPlaceholder = map[FillKind]string{
	FillLiteral:        "literal: a JSON value valid against the hole's schema",
	FillRef:            "ref: one of the hole's ref targets, an earlier result whose schema fits",
	FillOmit:           "omit: leave the optional parameter out",
	FillReturns:        "returns: a non-empty subset of the result the call must answer",
	FillFails:          "fails: the error code the call must fail with",
	FillSucceeds:       "succeeds: the call returns without error and without a result",
	FillChoose:         "choose: one of the hole's options, with every one of its own holes filled",
	FillPrincipal:      "principal: the subject and roles the actor's calls run as",
	FillUIActions:      "uiActions: the browser actions of the step, on UI-design elements of its screen",
	FillUIObservations: "uiObservations: what the user is shown, on UI-design elements of the asking screen",
	FillSetup:          "setup: the contract calls, from the hole's options, made before the first step",
	FillEnv:            "env: the environment steps, from the hole's options, taken before the first step",
	FillSubjects:       "subjects: other identities of an actor role the plan uses",
}

// teach is the hole's teaching line: the placeholder of each accepted fill, in Accepts order.
func teach(accepts []FillKind) string {
	lines := make([]string, 0, len(accepts))
	for _, k := range accepts {
		lines = append(lines, teachPlaceholder[k])
	}
	return strings.Join(lines, "; ")
}

// newHole is a hole with its teaching line. A hole that accepts nothing (an unresolved op's expect, a
// reply the harness cannot observe) carries an empty Accepts, never a missing one.
func newHole(id HoleID, kind HoleKind, accepts []FillKind) Hole {
	if accepts == nil {
		accepts = []FillKind{}
	}
	return Hole{ID: id, Kind: kind, Accepts: accepts, Teach: teach(accepts)}
}

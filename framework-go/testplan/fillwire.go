package testplan

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/sumwire"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// The fill wire codec (SPEC §5.6). A Fill is the house envelope {"kind": <FillKind>, "model": {...}}
// at every level it nests (a Choose's holes, a SetupCall's inputs and expect), decoded strictly:
// DisallowUnknownFields at every level, an unknown kind refused with the list of all of them, and a
// model's required fields refused when absent. What the codec cannot know (which kinds a hole accepts,
// whether a Fails sits on an op with Error, whether a setup call's expect is Succeeds or Returns) is
// Check's (Task 6.2), against the form.

// fillKinds is every FillKind, in the order the spec lists them.
var fillKinds = []FillKind{
	FillLiteral, FillRef, FillOmit, FillReturns, FillFails, FillSucceeds, FillChoose,
	FillPrincipal, FillUIActions, FillUIObservations, FillSetup, FillEnv, FillSubjects,
}

func fillKindList() string {
	names := make([]string, len(fillKinds))
	for i, k := range fillKinds {
		names[i] = string(k)
	}
	return strings.Join(names, "|")
}

// present reports whether a required field was written (a null counts as absent).
func present(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

// ---- what a value must carry, for decode and marshal alike ----

func checkPrincipal(v Principal) error {
	if v.Subject == "" {
		return fmt.Errorf("missing subject")
	}
	if v.Roles == nil {
		return fmt.Errorf("missing roles")
	}
	return nil
}

func checkExtraSubject(v ExtraSubject) error {
	if v.Actor == "" || v.Subject == "" || v.Roles == nil {
		return fmt.Errorf("actor, subject and roles are required")
	}
	return nil
}

func checkAdvanceClock(v AdvanceClock) error {
	if v.Duration == "" {
		return fmt.Errorf("missing duration")
	}
	return nil
}

func checkFailNext(v FailNext) error {
	if v.Component == "" || v.Op == "" {
		return fmt.Errorf("component, op and code are required")
	}
	return nil
}

// decodePrincipalValue decodes a Principal model (a fill's, or a record's principals entry).
func decodePrincipalValue(model json.RawMessage) (Principal, error) {
	var v struct {
		Subject    string   `json:"subject"`
		Roles      []string `json:"roles"`
		OnBehalfOf string   `json:"onBehalfOf"`
		Intents    []string `json:"intents"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return Principal{}, err
	}
	p := Principal{Subject: v.Subject, Roles: v.Roles, OnBehalfOf: v.OnBehalfOf, Intents: v.Intents}
	return p, checkPrincipal(p)
}

// decodeExtraSubject decodes one extra subject.
func decodeExtraSubject(raw json.RawMessage) (ExtraSubject, error) {
	var v ExtraSubject
	if err := sumwire.StrictDecode(raw, &v); err != nil {
		return ExtraSubject{}, err
	}
	return v, checkExtraSubject(v)
}

// decodeMapOf decodes a map whose values each go through decode, naming the key that fails.
func decodeMapOf[T any](raws map[string]json.RawMessage, decode func(json.RawMessage) (T, error)) (map[string]T, error) {
	keys := make([]string, 0, len(raws))
	for k := range raws {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make(map[string]T, len(raws))
	for _, k := range keys {
		v, err := decode(raws[k])
		if err != nil {
			return nil, fmt.Errorf("%q: %w", k, err)
		}
		out[k] = v
	}
	return out, nil
}

// ---- marshal: one exhaustive switch writes the envelope ----

// MarshalFill writes one Fill as its {"kind","model"} envelope, nested fills included. It is a function
// and not a MarshalJSON on each variant because Principal is also the plain record shape of a RunAs
// (TestPlanRecord.Principals), which must not be enveloped.
func MarshalFill(f Fill) ([]byte, error) {
	if f == nil {
		return nil, fmt.Errorf("testplan: cannot marshal a nil fill")
	}
	return f.wire()
}

func marshalModel(k FillKind, model any) ([]byte, error) {
	return sumwire.MarshalEnvelope(string(k), model)
}

// nonNil is s, or an empty slice for nil: a list is always written as an array.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (v Literal) wire() ([]byte, error) {
	if len(v.JSON) == 0 {
		return nil, fmt.Errorf("testplan: literal fill has no json")
	}
	return marshalModel(FillLiteral, struct {
		JSON json.RawMessage `json:"json"`
	}{v.JSON})
}

func (v Ref) wire() ([]byte, error) {
	if v.Target == "" {
		return nil, fmt.Errorf("testplan: ref fill has no target")
	}
	return marshalModel(FillRef, struct {
		Target RefTargetID `json:"target"`
	}{v.Target})
}

func (Omit) wire() ([]byte, error) { return marshalModel(FillOmit, struct{}{}) }

func (v Returns) wire() ([]byte, error) {
	if len(v.Value) == 0 {
		return nil, fmt.Errorf("testplan: returns fill has no value")
	}
	return marshalModel(FillReturns, struct {
		Value json.RawMessage `json:"value"`
	}{v.Value})
}

func (v Fails) wire() ([]byte, error) {
	return marshalModel(FillFails, struct {
		Code string `json:"code"`
	}{v.Code})
}

func (Succeeds) wire() ([]byte, error) { return marshalModel(FillSucceeds, struct{}{}) }

func (v Choose) wire() ([]byte, error) {
	if v.Option == "" {
		return nil, fmt.Errorf("testplan: choose fill has no option")
	}
	holes, err := marshalFillMap(v.Holes)
	if err != nil {
		return nil, err
	}
	return marshalModel(FillChoose, struct {
		Option OptionID                   `json:"option"`
		Holes  map[HoleID]json.RawMessage `json:"holes"`
	}{v.Option, holes})
}

func (v Principal) wire() ([]byte, error) {
	v.Roles = nonNil(v.Roles)
	if err := checkPrincipal(v); err != nil {
		return nil, fmt.Errorf("testplan: principal fill: %w", err)
	}
	return marshalModel(FillPrincipal, v)
}

func (v UIActions) wire() ([]byte, error) {
	return marshalModel(FillUIActions, struct {
		Items []methodcheck.UIAction `json:"items"`
	}{nonNil(v.Items)})
}

func (v UIObservations) wire() ([]byte, error) {
	return marshalModel(FillUIObservations, struct {
		Items []methodcheck.UIObservable `json:"items"`
	}{nonNil(v.Items)})
}

func (v Setup) wire() ([]byte, error) {
	calls := make([]json.RawMessage, 0, len(v.Calls))
	for i, c := range v.Calls {
		raw, err := marshalSetupCall(c)
		if err != nil {
			return nil, fmt.Errorf("calls[%d]: %w", i, err)
		}
		calls = append(calls, raw)
	}
	return marshalModel(FillSetup, struct {
		Calls []json.RawMessage `json:"calls"`
	}{calls})
}

func (v Env) wire() ([]byte, error) {
	return marshalModel(FillEnv, struct {
		Steps []EnvStep `json:"steps"`
	}{nonNil(v.Steps)})
}

func (v Subjects) wire() ([]byte, error) {
	extra, err := normalizedSubjects(v.Extra)
	if err != nil {
		return nil, fmt.Errorf("testplan: subjects fill: %w", err)
	}
	return marshalModel(FillSubjects, struct {
		Extra map[string]ExtraSubject `json:"extra"`
	}{extra})
}

// MarshalJSON writes the variant's envelope, so a plain json.Marshal of a Fill (alone, in a map or in a
// container) never drops it. Principal alone has none: it is also the plain record shape of a RunAs.
func (v Literal) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Ref) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Omit) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Returns) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Fails) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Succeeds) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Choose) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v UIActions) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v UIObservations) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Setup) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Env) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the variant's envelope.
func (v Subjects) MarshalJSON() ([]byte, error) { return v.wire() }

// MarshalJSON writes the call with its inputs and expect enveloped.
func (c SetupCall) MarshalJSON() ([]byte, error) { return marshalSetupCall(c) }

func marshalFillMap[K ~string](fills map[K]Fill) (map[K]json.RawMessage, error) {
	out := make(map[K]json.RawMessage, len(fills))
	for k, f := range fills {
		raw, err := MarshalFill(f)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", string(k), err)
		}
		out[k] = raw
	}
	return out, nil
}

func marshalSetupCall(c SetupCall) (json.RawMessage, error) {
	if c.Op == "" {
		return nil, fmt.Errorf("setup call has no op")
	}
	if c.Expect == nil {
		return nil, fmt.Errorf("setup call %s has no expect", c.Op)
	}
	inputs, err := marshalFillMap(c.Inputs)
	if err != nil {
		return nil, fmt.Errorf("inputs: %w", err)
	}
	expect, err := MarshalFill(c.Expect)
	if err != nil {
		return nil, fmt.Errorf("expect: %w", err)
	}
	return json.Marshal(struct {
		Op     OptionID                   `json:"op"`
		As     string                     `json:"as,omitempty"`
		Inputs map[HoleID]json.RawMessage `json:"inputs"`
		Expect json.RawMessage            `json:"expect"`
	}{c.Op, c.As, inputs, expect})
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v AdvanceClock) MarshalJSON() ([]byte, error) {
	if err := checkAdvanceClock(v); err != nil {
		return nil, fmt.Errorf("testplan: advanceClock: %w", err)
	}
	type w AdvanceClock
	return sumwire.MarshalEnvelope("advanceClock", w(v))
}

// MarshalJSON writes the {"kind","model"} envelope.
func (v FailNext) MarshalJSON() ([]byte, error) {
	if err := checkFailNext(v); err != nil {
		return nil, fmt.Errorf("testplan: failNext: %w", err)
	}
	type w FailNext
	return sumwire.MarshalEnvelope("failNext", w(v))
}

// MarshalJSON writes the record with every hole's fill as its envelope.
func (r TestPlanRecord) MarshalJSON() ([]byte, error) {
	holes, err := marshalFillMap(r.Holes)
	if err != nil {
		return nil, fmt.Errorf("testplan: record holes: %w", err)
	}
	principals := map[string]Principal{}
	for k, p := range r.Principals {
		p.Roles = nonNil(p.Roles)
		if err := checkPrincipal(p); err != nil {
			return nil, fmt.Errorf("testplan: record principals: %q: %w", k, err)
		}
		principals[k] = p
	}
	subjects, err := normalizedSubjects(r.Subjects)
	if err != nil {
		return nil, fmt.Errorf("testplan: record subjects: %w", err)
	}
	return json.Marshal(struct {
		Contract   string                     `json:"contract"`
		FormDigest string                     `json:"formDigest"`
		Principals map[string]Principal       `json:"principals"`
		Subjects   map[string]ExtraSubject    `json:"subjects"`
		Holes      map[HoleID]json.RawMessage `json:"holes"`
		AuthoredAt string                     `json:"authoredAt,omitempty"`
	}{r.Contract, r.FormDigest, principals, subjects, holes, r.AuthoredAt})
}

// normalizedSubjects is the extra subjects with nil roles written as [], each checked as decode checks it.
func normalizedSubjects(in map[string]ExtraSubject) (map[string]ExtraSubject, error) {
	out := make(map[string]ExtraSubject, len(in))
	for k, e := range in {
		e.Roles = nonNil(e.Roles)
		if err := checkExtraSubject(e); err != nil {
			return nil, fmt.Errorf("%q: %w", k, err)
		}
		out[k] = e
	}
	return out, nil
}

// ---- unmarshal ----

// UnmarshalFill decodes the {"kind","model"} envelope of one Fill, strictly. An unknown kind is refused
// with the list of the thirteen; a required field the model omits is refused.
func UnmarshalFill(raw []byte) (Fill, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, fmt.Errorf("testplan: fill: %w", err)
	}
	f, err := decodeFillModel(FillKind(kind), model)
	if err != nil {
		return nil, fmt.Errorf("testplan: fill %s: %w", kind, err)
	}
	return f, nil
}

func decodeFillModel(k FillKind, model json.RawMessage) (Fill, error) {
	switch k {
	case FillLiteral, FillRef, FillOmit, FillReturns, FillFails, FillSucceeds:
		return decodeValueFill(k, model)
	case FillChoose, FillPrincipal, FillSubjects:
		return decodeChoiceFill(k, model)
	case FillUIActions, FillUIObservations, FillSetup, FillEnv:
		return decodeListFill(k, model)
	}
	return nil, fmt.Errorf("unknown kind %q (want %s)", k, fillKindList())
}

// decodeValueFill decodes a value or an outcome.
func decodeValueFill(k FillKind, model json.RawMessage) (Fill, error) {
	switch k {
	case FillLiteral:
		return decodeLiteral(model)
	case FillRef:
		return decodeRef(model)
	case FillOmit:
		return decodeEmpty(model, Omit{})
	case FillReturns:
		return decodeReturns(model)
	case FillFails:
		return decodeFails(model)
	case FillSucceeds:
		return decodeEmpty(model, Succeeds{})
	case FillChoose, FillPrincipal, FillSubjects, FillUIActions, FillUIObservations, FillSetup, FillEnv:
	}
	panic(unknownFillKind(k))
}

// decodeChoiceFill decodes an option choice, a principal or the extra subjects.
func decodeChoiceFill(k FillKind, model json.RawMessage) (Fill, error) {
	switch k {
	case FillChoose:
		return decodeChoose(model)
	case FillPrincipal:
		return decodePrincipal(model)
	case FillSubjects:
		return decodeSubjects(model)
	case FillLiteral, FillRef, FillOmit, FillReturns, FillFails, FillSucceeds, FillUIActions, FillUIObservations, FillSetup, FillEnv:
	}
	panic(unknownFillKind(k))
}

// decodeListFill decodes a list: UI actions or observations, setup calls or environment steps.
func decodeListFill(k FillKind, model json.RawMessage) (Fill, error) {
	switch k {
	case FillUIActions:
		items, err := decodeList(model, "items", methodcheck.UnmarshalUIAction)
		return UIActions{Items: items}, err
	case FillUIObservations:
		items, err := decodeList(model, "items", methodcheck.UnmarshalUIObservable)
		return UIObservations{Items: items}, err
	case FillSetup:
		calls, err := decodeList(model, "calls", decodeSetupCall)
		return Setup{Calls: calls}, err
	case FillEnv:
		steps, err := decodeList(model, "steps", UnmarshalEnvStep)
		return Env{Steps: steps}, err
	case FillLiteral, FillRef, FillOmit, FillReturns, FillFails, FillSucceeds, FillChoose, FillPrincipal, FillSubjects:
	}
	panic(unknownFillKind(k))
}

// decodeEmpty decodes the model of a variant with no field: only {} is admitted.
func decodeEmpty(model json.RawMessage, f Fill) (Fill, error) {
	var v struct{}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	return f, nil
}

func decodeLiteral(model json.RawMessage) (Fill, error) {
	var v struct {
		JSON json.RawMessage `json:"json"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	if len(v.JSON) == 0 {
		return nil, fmt.Errorf("missing json")
	}
	return Literal{JSON: v.JSON}, nil
}

func decodeRef(model json.RawMessage) (Fill, error) {
	var v struct {
		Target RefTargetID `json:"target"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	if v.Target == "" {
		return nil, fmt.Errorf("missing target")
	}
	return Ref{Target: v.Target}, nil
}

func decodeReturns(model json.RawMessage) (Fill, error) {
	var v struct {
		Value json.RawMessage `json:"value"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	if len(v.Value) == 0 {
		return nil, fmt.Errorf("missing value")
	}
	return Returns{Value: v.Value}, nil
}

func decodeFails(model json.RawMessage) (Fill, error) {
	var v struct {
		Code *string `json:"code"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	if v.Code == nil {
		return nil, fmt.Errorf("missing code")
	}
	return Fails{Code: *v.Code}, nil
}

func decodePrincipal(model json.RawMessage) (Fill, error) {
	p, err := decodePrincipalValue(model)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func decodeSubjects(model json.RawMessage) (Fill, error) {
	var v struct {
		Extra map[string]json.RawMessage `json:"extra"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	if v.Extra == nil {
		return nil, fmt.Errorf("missing extra")
	}
	extra, err := decodeMapOf(v.Extra, decodeExtraSubject)
	if err != nil {
		return nil, fmt.Errorf("extra: %w", err)
	}
	return Subjects{Extra: extra}, nil
}

// decodeList decodes {"<field>": [item, ...]} with each item through decode; the field is required and
// no other field is allowed.
func decodeList[T any](model json.RawMessage, field string, decode func([]byte) (T, error)) ([]T, error) {
	var m map[string]json.RawMessage
	if err := sumwire.StrictDecode(model, &m); err != nil {
		return nil, err
	}
	for name := range m {
		if name != field {
			return nil, fmt.Errorf("json: unknown field %q", name)
		}
	}
	if !present(m[field]) {
		return nil, fmt.Errorf("missing %s", field)
	}
	var raws []json.RawMessage
	if err := sumwire.StrictDecode(m[field], &raws); err != nil {
		return nil, fmt.Errorf("%s: %w", field, err)
	}
	out := make([]T, 0, len(raws))
	for i, r := range raws {
		v, err := decode(r)
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %w", field, i, err)
		}
		out = append(out, v)
	}
	return out, nil
}

func decodeChoose(model json.RawMessage) (Fill, error) {
	var v struct {
		Option OptionID                   `json:"option"`
		Holes  map[HoleID]json.RawMessage `json:"holes"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	if v.Option == "" {
		return nil, fmt.Errorf("missing option")
	}
	if v.Holes == nil {
		return nil, fmt.Errorf("missing holes")
	}
	holes, err := decodeFillMap(v.Holes)
	if err != nil {
		return nil, fmt.Errorf("holes: %w", err)
	}
	return Choose{Option: v.Option, Holes: holes}, nil
}

// decodeFillMap decodes a map of enveloped fills, naming the key of the one that fails. Keys are sorted
// so the same input always names the same first error.
func decodeFillMap[K ~string](raws map[K]json.RawMessage) (map[K]Fill, error) {
	keys := make([]K, 0, len(raws))
	for k := range raws {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make(map[K]Fill, len(raws))
	for _, k := range keys {
		f, err := UnmarshalFill(raws[k])
		if err != nil {
			return nil, fmt.Errorf("%q: %w", string(k), err)
		}
		out[k] = f
	}
	return out, nil
}

func decodeSetupCall(raw []byte) (SetupCall, error) {
	var v struct {
		Op     OptionID                   `json:"op"`
		As     string                     `json:"as"`
		Inputs map[HoleID]json.RawMessage `json:"inputs"`
		Expect json.RawMessage            `json:"expect"`
	}
	if err := sumwire.StrictDecode(raw, &v); err != nil {
		return SetupCall{}, fmt.Errorf("setup call: %w", err)
	}
	if v.Op == "" {
		return SetupCall{}, fmt.Errorf("setup call: missing op")
	}
	if v.Inputs == nil {
		return SetupCall{}, fmt.Errorf("setup call %s: missing inputs", v.Op)
	}
	if !present(v.Expect) {
		return SetupCall{}, fmt.Errorf("setup call %s: missing expect", v.Op)
	}
	inputs, err := decodeFillMap(v.Inputs)
	if err != nil {
		return SetupCall{}, fmt.Errorf("setup call %s: inputs: %w", v.Op, err)
	}
	expect, err := UnmarshalFill(v.Expect)
	if err != nil {
		return SetupCall{}, fmt.Errorf("setup call %s: expect: %w", v.Op, err)
	}
	return SetupCall{Op: v.Op, As: v.As, Inputs: inputs, Expect: expect}, nil
}

// UnmarshalEnvStep decodes the {"kind","model"} envelope of one EnvStep; an unknown kind is refused.
func UnmarshalEnvStep(raw []byte) (EnvStep, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, fmt.Errorf("testplan: env step: %w", err)
	}
	var step EnvStep
	switch kind {
	case "advanceClock":
		step, err = decodeAdvanceClock(model)
	case "failNext":
		step, err = decodeFailNext(model)
	default:
		return nil, fmt.Errorf("testplan: env step: unknown kind %q (want advanceClock|failNext)", kind)
	}
	if err != nil {
		return nil, fmt.Errorf("testplan: env step %s: %w", kind, err)
	}
	return step, nil
}

func decodeAdvanceClock(model json.RawMessage) (EnvStep, error) {
	var v struct {
		Duration string `json:"duration"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	step := AdvanceClock{Duration: v.Duration}
	if err := checkAdvanceClock(step); err != nil {
		return nil, err
	}
	return step, nil
}

func decodeFailNext(model json.RawMessage) (EnvStep, error) {
	var v struct {
		Component string  `json:"component"`
		Op        string  `json:"op"`
		Code      *string `json:"code"`
		Every     bool    `json:"every"`
	}
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return nil, err
	}
	if v.Code == nil {
		return nil, fmt.Errorf("component, op and code are required")
	}
	step := FailNext{Component: v.Component, Op: v.Op, Code: *v.Code, Every: v.Every}
	if err := checkFailNext(step); err != nil {
		return nil, err
	}
	return step, nil
}

// ---- the stored record ----

// DecodePlan decodes .phaseArtifacts.testPlan[<contractKey>] strictly: an unknown field at any level, an
// unknown fill kind, or a missing required field is refused.
func DecodePlan(raw json.RawMessage) (TestPlanRecord, error) {
	r, err := decodeRecord(raw)
	if err != nil {
		return TestPlanRecord{}, fmt.Errorf("testplan: test plan: %w", err)
	}
	return r, nil
}

// RecordedFills is every contract plan of the project.json document projectJSON
// (.phaseArtifacts.testPlan) that decodes as a fill (DecodePlan), by contract key: what the acceptance
// plan's PlanLiterals resolve against (CheckOptions.Plans). A plan that does not decode is left out: it is
// Check's to refuse at its own record. A document that does not decode has none.
func RecordedFills(projectJSON []byte) map[string]TestPlanRecord {
	var doc struct {
		PhaseArtifacts *struct {
			TestPlan map[string]json.RawMessage `json:"testPlan"`
		} `json:"phaseArtifacts"`
	}
	out := map[string]TestPlanRecord{}
	if json.Unmarshal(projectJSON, &doc) != nil || doc.PhaseArtifacts == nil {
		return out
	}
	for key, raw := range doc.PhaseArtifacts.TestPlan {
		if rec, err := DecodePlan(raw); err == nil {
			out[key] = rec
		}
	}
	return out
}

// DecodeAcceptancePlan decodes .phaseArtifacts.acceptancePlan, which has the record's shape.
func DecodeAcceptancePlan(raw json.RawMessage) (TestPlanRecord, error) {
	r, err := decodeRecord(raw)
	if err != nil {
		return TestPlanRecord{}, fmt.Errorf("testplan: acceptance plan: %w", err)
	}
	return r, nil
}

// UnmarshalJSON decodes the record strictly, as DecodePlan does.
func (r *TestPlanRecord) UnmarshalJSON(raw []byte) error {
	rec, err := decodeRecord(raw)
	if err != nil {
		return fmt.Errorf("testplan: record: %w", err)
	}
	*r = rec
	return nil
}

func decodeRecord(raw json.RawMessage) (TestPlanRecord, error) {
	var v struct {
		Contract   string                     `json:"contract"`
		FormDigest string                     `json:"formDigest"`
		Principals map[string]json.RawMessage `json:"principals"`
		Subjects   map[string]json.RawMessage `json:"subjects"`
		Holes      map[HoleID]json.RawMessage `json:"holes"`
		AuthoredAt string                     `json:"authoredAt"`
	}
	if err := sumwire.StrictDecode(raw, &v); err != nil {
		return TestPlanRecord{}, err
	}
	if v.Contract == "" {
		return TestPlanRecord{}, fmt.Errorf("missing contract")
	}
	if v.FormDigest == "" {
		return TestPlanRecord{}, fmt.Errorf("missing formDigest")
	}
	if v.Principals == nil || v.Subjects == nil || v.Holes == nil {
		return TestPlanRecord{}, fmt.Errorf("principals, subjects and holes are required (an empty object when there are none)")
	}
	principals, err := decodeMapOf(v.Principals, decodePrincipalValue)
	if err != nil {
		return TestPlanRecord{}, fmt.Errorf("principals: %w", err)
	}
	subjects, err := decodeMapOf(v.Subjects, decodeExtraSubject)
	if err != nil {
		return TestPlanRecord{}, fmt.Errorf("subjects: %w", err)
	}
	holes, err := decodeFillMap(v.Holes)
	if err != nil {
		return TestPlanRecord{}, fmt.Errorf("holes: %w", err)
	}
	return TestPlanRecord{Contract: v.Contract, FormDigest: v.FormDigest, Principals: principals, Subjects: subjects, Holes: holes, AuthoredAt: v.AuthoredAt}, nil
}

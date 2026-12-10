package testplan

import (
	"encoding/json"
	"fmt"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/sumwire"
)

// The decoding half of the scenario's wire form (form_reftargets.go): ScenarioForm.UnmarshalJSON is the
// inverse of its MarshalJSON, so a form a consumer reads back is the form in memory, every hole's whole
// ref-target catalog and every sum restored (TestScenarioForm_RoundTrips). Each sum decodes strictly from
// its {"kind","model"} envelope; an unknown kind is refused (GC-2).

// UnmarshalJSON decodes the scenario from its wire form, expanding each hole's ref targets back to its
// whole catalog: the first refTargetCount ids of refTargetLists[the hole's schema], then its own.
func (sf *ScenarioForm) UnmarshalJSON(raw []byte) error {
	var w struct {
		scenarioFormWire
		Skip json.RawMessage `json:"skip,omitempty"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	out := ScenarioForm(w.scenarioFormWire)
	skip, err := optionalSkip(w.Skip)
	if err != nil {
		return err
	}
	out.Skip = skip
	lists := out.RefTargetLists
	out.RefTargetLists = nil
	var bad error
	out = mapScenarioHoles(out, func(h Hole) Hole {
		if h.RefTargetCount == 0 {
			return h
		}
		list := lists[h.Schema]
		if h.RefTargetCount > len(list) {
			bad = fmt.Errorf("testplan: scenario %s hole %s takes %d ref targets of schema %s, which lists %d", out.ID, h.ID, h.RefTargetCount, h.Schema, len(list))
			return h
		}
		h.RefTargets = append(append([]RefTargetID{}, list[:h.RefTargetCount]...), h.RefTargets...)
		h.RefTargetCount = 0
		return h
	})
	if bad != nil {
		return bad
	}
	*sf = out
	return nil
}

// optionalSkip decodes a scenario's skip: none when absent or null.
func optionalSkip(raw json.RawMessage) (DerivedSkip, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	return UnmarshalDerivedSkip(raw)
}

// UnmarshalJSON decodes a step, its Access from its envelope.
func (st *StepForm) UnmarshalJSON(raw []byte) error {
	type plain StepForm
	var w struct {
		plain
		Access json.RawMessage `json:"access"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	out := StepForm(w.plain)
	a, err := UnmarshalAccess(w.Access)
	if err != nil {
		return err
	}
	out.Access = a
	*st = out
	return nil
}

// UnmarshalJSON decodes an option, its Discharge from its envelope (null for a catalog entry, which
// discharges nothing).
func (o *Option) UnmarshalJSON(raw []byte) error {
	type plain Option
	var w struct {
		plain
		Discharge json.RawMessage `json:"discharge"`
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		return err
	}
	out := Option(w.plain)
	out.Discharge = nil
	if len(w.Discharge) > 0 && string(w.Discharge) != "null" {
		d, err := UnmarshalDischarge(w.Discharge)
		if err != nil {
			return err
		}
		out.Discharge = d
	}
	*o = out
	return nil
}

// UnmarshalAccess decodes an Access from its {"kind","model"} envelope strictly.
func UnmarshalAccess(raw []byte) (Access, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, fmt.Errorf("testplan: access: %w", err)
	}
	switch kind {
	case "reads":
		v, err := decodeVariant[Reads](kind, model)
		return v, err
	case "writes":
		v, err := decodeVariant[Writes](kind, model)
		return v, err
	}
	return nil, fmt.Errorf("testplan: access: unknown kind %q (want reads | writes)", kind)
}

// UnmarshalDischarge decodes a Discharge from its {"kind","model"} envelope strictly.
func UnmarshalDischarge(raw []byte) (Discharge, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, fmt.Errorf("testplan: discharge: %w", err)
	}
	switch kind {
	case "probeVia":
		v, err := decodeVariant[ProbeVia](kind, model)
		return v, err
	case "uiObserve":
		v, err := decodeVariant[UIObserve](kind, model)
		return v, err
	case "responseIsReply":
		v, err := decodeVariant[ResponseIsReply](kind, model)
		return v, err
	case "principalFor":
		v, err := decodeVariant[PrincipalFor](kind, model)
		return v, err
	case "mintBySetup":
		return unmarshalMint(model)
	}
	return nil, fmt.Errorf("testplan: discharge: unknown kind %q (want probeVia | uiObserve | responseIsReply | mintBySetup | principalFor)", kind)
}

// unmarshalMint decodes a MintBySetup, its path one PathSeg envelope per segment.
func unmarshalMint(model json.RawMessage) (Discharge, error) {
	var w struct {
		Component string            `json:"component"`
		Op        string            `json:"op"`
		Path      []json.RawMessage `json:"path"`
	}
	if err := json.Unmarshal(model, &w); err != nil {
		return nil, fmt.Errorf("testplan: discharge mintBySetup: %w", err)
	}
	m := MintBySetup{Component: w.Component, Op: w.Op, Path: make([]PathSeg, 0, len(w.Path))}
	for _, seg := range w.Path {
		s, err := UnmarshalPathSeg(seg)
		if err != nil {
			return nil, err
		}
		m.Path = append(m.Path, s)
	}
	return m, nil
}

// UnmarshalPathSeg decodes a PathSeg from its {"kind","model"} envelope strictly.
func UnmarshalPathSeg(raw []byte) (PathSeg, error) {
	kind, model, err := sumwire.OpenEnvelope(raw)
	if err != nil {
		return nil, fmt.Errorf("testplan: path segment: %w", err)
	}
	switch kind {
	case "member":
		v, err := decodeVariant[Member](kind, model)
		return v, err
	case "index":
		v, err := decodeVariant[Index](kind, model)
		return v, err
	}
	return nil, fmt.Errorf("testplan: path segment: unknown kind %q (want member | index)", kind)
}

// decodeVariant decodes one variant of a sum strictly from its model.
func decodeVariant[V any](kind string, model json.RawMessage) (V, error) {
	var v V
	if err := sumwire.StrictDecode(model, &v); err != nil {
		return v, fmt.Errorf("testplan: %s: %w", kind, err)
	}
	return v, nil
}

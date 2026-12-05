package methodcheck

import (
	"encoding/json"
	"fmt"
)

// ExpectKind discriminates Expect variants.
type ExpectKind string

// The Expect variants.
const (
	ExpectReturns  ExpectKind = "returns"
	ExpectFails    ExpectKind = "fails"
	ExpectSucceeds ExpectKind = "succeeds"
)

const expectKindsWant = "returns|fails|succeeds"

// Expect is the outcome a step, probe or arrange call asserts: a result value, an error, or a bare
// success. A nil Expect is an absent assertion (TP-EXPECT-REQUIRED refuses it). The wire form is the
// house envelope {"kind": "<variant>", "model": {...}}; an unknown kind is refused at decode.
//
//sumtype:decl
type Expect interface {
	Kind() ExpectKind
	isExpect()
}

// Returns asserts the operation's result contains Value (a subset match, see the generated
// comparator). Value is a JSON value; an empty, null or {} Value asserts nothing (TP-EXPECT-REQUIRED).
type Returns struct {
	Value json.RawMessage `json:"value"`
}

// Fails asserts the operation fails with the error Code; "" is allowed only when the contract
// declares no error model.
type Fails struct {
	Code string `json:"code"`
}

// Succeeds asserts the operation returns without error and without a result (a void operation).
type Succeeds struct{}

// Kind implements Expect.
func (Returns) Kind() ExpectKind { return ExpectReturns }

// Kind implements Expect.
func (Fails) Kind() ExpectKind { return ExpectFails }

// Kind implements Expect.
func (Succeeds) Kind() ExpectKind { return ExpectSucceeds }

func (Returns) isExpect()  {}
func (Fails) isExpect()    {}
func (Succeeds) isExpect() {}

type (
	returnsWire  Returns
	failsWire    Fails
	succeedsWire Succeeds
)

// MarshalJSON writes the envelope.
func (v Returns) MarshalJSON() ([]byte, error) { return marshalEnvelope(v.Kind(), returnsWire(v)) }

// MarshalJSON writes the envelope.
func (v Fails) MarshalJSON() ([]byte, error) { return marshalEnvelope(v.Kind(), failsWire(v)) }

// MarshalJSON writes the envelope.
func (v Succeeds) MarshalJSON() ([]byte, error) { return marshalEnvelope(v.Kind(), succeedsWire(v)) }

// UnmarshalExpect decodes the {"kind","model"} envelope; an unknown kind is an error.
func UnmarshalExpect(raw []byte) (Expect, error) {
	kind, model, err := openEnvelope(raw)
	if err != nil {
		return nil, fmt.Errorf("methodcheck: expect: want a {\"kind\": %s, \"model\": {...}} envelope: %w", expectKindsWant, err)
	}
	switch ExpectKind(kind) {
	case ExpectReturns:
		var v returnsWire
		if err := strictUnmarshal(model, &v); err != nil {
			return nil, fmt.Errorf("methodcheck: expect returns: %w", err)
		}
		return Returns(v), nil
	case ExpectFails:
		var v failsWire
		if err := strictUnmarshal(model, &v); err != nil {
			return nil, fmt.Errorf("methodcheck: expect fails: %w", err)
		}
		return Fails(v), nil
	case ExpectSucceeds:
		var v succeedsWire
		if err := strictUnmarshal(model, &v); err != nil {
			return nil, fmt.Errorf("methodcheck: expect succeeds: %w", err)
		}
		return Succeeds(v), nil
	}
	return nil, fmt.Errorf("methodcheck: expect: unknown kind %q (want %s)", kind, expectKindsWant)
}

// decodeExpect decodes one optional expect field: an absent field is a nil Expect.
func decodeExpect(raw json.RawMessage) (Expect, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	return UnmarshalExpect(raw)
}

// UnmarshalJSON decodes a StepBinding, routing expect and before through the envelope decoder.
func (s *StepBinding) UnmarshalJSON(raw []byte) error {
	var aux struct {
		Seq       int             `json:"seq"`
		Operation string          `json:"operation"`
		Inputs    []TestArg       `json:"inputs"`
		Expect    json.RawMessage `json:"expect"`
		Probes    []Probe         `json:"probes"`
		Before    json.RawMessage `json:"before"`
	}
	if err := strictUnmarshal(raw, &aux); err != nil {
		return err
	}
	expect, err := decodeExpect(aux.Expect)
	if err != nil {
		return fmt.Errorf("step %d expect: %w", aux.Seq, err)
	}
	before, err := decodeExpect(aux.Before)
	if err != nil {
		return fmt.Errorf("step %d before: %w", aux.Seq, err)
	}
	*s = StepBinding{Seq: aux.Seq, Operation: aux.Operation, Inputs: aux.Inputs, Expect: expect, Probes: aux.Probes, Before: before}
	return nil
}

// UnmarshalJSON decodes a Probe, routing expect through the envelope decoder.
func (p *Probe) UnmarshalJSON(raw []byte) error {
	var aux struct {
		For       string          `json:"for"`
		Component string          `json:"component"`
		Operation string          `json:"operation"`
		Inputs    []TestArg       `json:"inputs"`
		Expect    json.RawMessage `json:"expect"`
		As        string          `json:"as"`
	}
	if err := strictUnmarshal(raw, &aux); err != nil {
		return err
	}
	expect, err := decodeExpect(aux.Expect)
	if err != nil {
		return fmt.Errorf("probe %s.%s expect: %w", aux.Component, aux.Operation, err)
	}
	*p = Probe{For: aux.For, Component: aux.Component, Operation: aux.Operation, Inputs: aux.Inputs, Expect: expect, As: aux.As}
	return nil
}

// UnmarshalJSON decodes a ContractCall, routing expect through the envelope decoder.
func (c *ContractCall) UnmarshalJSON(raw []byte) error {
	var aux struct {
		Component string          `json:"component"`
		Operation string          `json:"operation"`
		As        string          `json:"as"`
		Inputs    []TestArg       `json:"inputs"`
		Expect    json.RawMessage `json:"expect"`
	}
	if err := strictUnmarshal(raw, &aux); err != nil {
		return err
	}
	expect, err := decodeExpect(aux.Expect)
	if err != nil {
		return fmt.Errorf("contractCall %s.%s expect: %w", aux.Component, aux.Operation, err)
	}
	*c = ContractCall{Component: aux.Component, Operation: aux.Operation, As: aux.As, Inputs: aux.Inputs, Expect: expect}
	return nil
}

package testplan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// mustWire is the fill's envelope; the witness tests use it to compare fills on the wire.
func mustWire(f Fill) []byte {
	raw, err := MarshalFill(f)
	if err != nil {
		panic(err)
	}
	return raw
}

// fillKindOf is the kind a fill writes.
func fillKindOf(f Fill) FillKind {
	var e struct {
		Kind FillKind `json:"kind"`
	}
	if err := json.Unmarshal(mustWire(f), &e); err != nil {
		panic(err)
	}
	return e.Kind
}

const goodRecordHead = `{"contract":"c","formDigest":"d","principals":{"m":{"subject":"u","roles":["r"]}},"subjects":{"o":{"actor":"a","subject":"s","roles":["r"]}},"holes":{}`

// Every required field of every shape is refused when absent: one case per field.
func TestFillWire_EachRequiredFieldRefused(t *testing.T) {
	fills := map[string]string{
		"choose option":          `{"kind":"choose","model":{"holes":{}}}`,
		"choose holes":           `{"kind":"choose","model":{"option":"o"}}`,
		"setup inputs":           `{"kind":"setup","model":{"calls":[{"op":"setup:a.B","expect":{"kind":"succeeds","model":{}}}]}}`,
		"setup op":               `{"kind":"setup","model":{"calls":[{"inputs":{},"expect":{"kind":"succeeds","model":{}}}]}}`,
		"setup expect":           `{"kind":"setup","model":{"calls":[{"op":"setup:a.B","inputs":{}}]}}`,
		"subjects extra":         `{"kind":"subjects","model":{}}`,
		"extra actor":            `{"kind":"subjects","model":{"extra":{"k":{"subject":"s","roles":[]}}}}`,
		"extra subject":          `{"kind":"subjects","model":{"extra":{"k":{"actor":"a","roles":[]}}}}`,
		"extra roles":            `{"kind":"subjects","model":{"extra":{"k":{"actor":"a","subject":"s"}}}}`,
		"principal subject":      `{"kind":"principal","model":{"roles":[]}}`,
		"principal roles":        `{"kind":"principal","model":{"subject":"s"}}`,
		"principal empty":        `{"kind":"principal","model":{}}`,
		"advanceClock duration":  `{"kind":"env","model":{"steps":[{"kind":"advanceClock","model":{}}]}}`,
		"failNext code":          `{"kind":"env","model":{"steps":[{"kind":"failNext","model":{"component":"c","op":"o"}}]}}`,
		"failNext component":     `{"kind":"env","model":{"steps":[{"kind":"failNext","model":{"op":"o","code":"X"}}]}}`,
		"failNext op":            `{"kind":"env","model":{"steps":[{"kind":"failNext","model":{"component":"c","code":"X"}}]}}`,
		"env steps":              `{"kind":"env","model":{}}`,
		"uiActions items":        `{"kind":"uiActions","model":{}}`,
		"uiObservations items":   `{"kind":"uiObservations","model":{}}`,
		"envelope kind":          `{"model":{}}`,
		"envelope model":         `{"kind":"omit"}`,
		"envelope null model":    `{"kind":"omit","model":null}`,
		"envelope empty kind":    `{"kind":"","model":{}}`,
		"ref target empty":       `{"kind":"ref","model":{"target":""}}`,
		"choose option empty":    `{"kind":"choose","model":{"option":"","holes":{}}}`,
		"literal json":           `{"kind":"literal","model":{}}`,
		"returns value":          `{"kind":"returns","model":{}}`,
		"fails code":             `{"kind":"fails","model":{}}`,
		"stray field in omit":    `{"kind":"omit","model":{"hook":1}}`,
		"stray field in succeed": `{"kind":"succeeds","model":{"hook":1}}`,
	}
	for name, raw := range fills {
		if _, err := UnmarshalFill([]byte(raw)); err == nil {
			t.Errorf("%s: accepted: %s", name, raw)
		}
	}
}

func TestDecodePlan_EachRequiredFieldRefused(t *testing.T) {
	tail := `}`
	cases := map[string]string{
		"contract":          `{"formDigest":"d","principals":{},"subjects":{},"holes":{}}`,
		"formDigest":        `{"contract":"c","principals":{},"subjects":{},"holes":{}}`,
		"principals":        `{"contract":"c","formDigest":"d","subjects":{},"holes":{}}`,
		"subjects":          `{"contract":"c","formDigest":"d","principals":{},"holes":{}}`,
		"holes":             `{"contract":"c","formDigest":"d","principals":{},"subjects":{}}`,
		"principal subject": `{"contract":"c","formDigest":"d","principals":{"m":{"roles":[]}},"subjects":{},"holes":{}}`,
		"principal roles":   `{"contract":"c","formDigest":"d","principals":{"m":{"subject":"u"}},"subjects":{},"holes":{}}`,
		"principal empty":   `{"contract":"c","formDigest":"d","principals":{"m":{}},"subjects":{},"holes":{}}`,
		"subject actor":     `{"contract":"c","formDigest":"d","principals":{},"subjects":{"o":{"subject":"s","roles":[]}},"holes":{}}`,
		"subject subject":   `{"contract":"c","formDigest":"d","principals":{},"subjects":{"o":{"actor":"a","roles":[]}},"holes":{}}`,
		"subject roles":     `{"contract":"c","formDigest":"d","principals":{},"subjects":{"o":{"actor":"a","subject":"s"}},"holes":{}}`,
	}
	for name, raw := range cases {
		if _, err := DecodePlan(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := DecodePlan(json.RawMessage(goodRecordHead + tail)); err != nil {
		t.Fatalf("control record refused: %v", err)
	}
}

func TestFillWire_TrailingDataRefused(t *testing.T) {
	for _, raw := range []string{
		fillFixtures[FillOmit] + `}`,
		fillFixtures[FillOmit] + `]`,
		fillFixtures[FillOmit] + ` {}`,
		`{"kind":"omit","model":{}}{"kind":"omit","model":{}}`,
		`{"kind":"omit","model":{}}x`,
	} {
		if _, err := UnmarshalFill([]byte(raw)); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if _, err := DecodePlan(json.RawMessage(goodRecordHead + `}}`)); err == nil {
		t.Error("record with a trailing } accepted")
	}
}

func TestFillWire_DuplicateKeysRefused(t *testing.T) {
	fills := map[string]string{
		"envelope kind":  `{"kind":"omit","kind":"succeeds","model":{}}`,
		"envelope model": `{"kind":"omit","model":{},"model":{}}`,
		"model field":    `{"kind":"fails","model":{"code":"A","code":"B"}}`,
		"choose holes":   `{"kind":"choose","model":{"option":"o","holes":{"h":{"kind":"omit","model":{}},"h":{"kind":"succeeds","model":{}}}}}`,
		"setup inputs":   `{"kind":"setup","model":{"calls":[{"op":"o","inputs":{"p":{"kind":"omit","model":{}},"p":{"kind":"omit","model":{}}},"expect":{"kind":"succeeds","model":{}}}]}}`,
		"literal":        `{"kind":"literal","model":{"json":{"a":1,"a":2}}}`,
	}
	for name, raw := range fills {
		_, err := UnmarshalFill([]byte(raw))
		if err == nil || !strings.Contains(err.Error(), "duplicate key") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	records := map[string]string{
		"holes":      `{"contract":"c","formDigest":"d","principals":{},"subjects":{},"holes":{"h":{"kind":"omit","model":{}},"h":{"kind":"omit","model":{}}}}`,
		"principals": `{"contract":"c","formDigest":"d","principals":{"m":{"subject":"u","roles":[]},"m":{"subject":"v","roles":[]}},"subjects":{},"holes":{}}`,
		"subjects":   `{"contract":"c","formDigest":"d","principals":{},"subjects":{"o":{"actor":"a","subject":"s","roles":[]},"o":{"actor":"a","subject":"t","roles":[]}},"holes":{}}`,
		"top level":  `{"contract":"c","contract":"x","formDigest":"d","principals":{},"subjects":{},"holes":{}}`,
	}
	for name, raw := range records {
		_, err := DecodePlan(json.RawMessage(raw))
		if err == nil || !strings.Contains(err.Error(), "duplicate key") {
			t.Errorf("record %s: err = %v", name, err)
		}
	}
}

// A plain json.Marshal of a container (or of a record) keeps the envelopes.
func TestFillWire_PlainMarshalKeepsEnvelopes(t *testing.T) {
	setup := Setup{Calls: []SetupCall{{Op: "setup:a.B", As: "m", Inputs: map[HoleID]Fill{"setup/in/p": Literal{JSON: json.RawMessage(`1`)}}, Expect: Succeeds{}}}}
	choose := Choose{Option: "o", Holes: map[HoleID]Fill{"h": Ref{Target: "s1.result"}}}
	for name, v := range map[string]any{"choose": choose, "setup": setup, "setup call": setup.Calls[0], "choose in map": map[string]Fill{"k": choose}} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(string(raw), `"kind"`) || !strings.Contains(string(raw), `"model"`) {
			t.Errorf("%s: envelopes dropped: %s", name, raw)
		}
	}
	if raw, _ := json.Marshal(setup); !strings.HasPrefix(string(raw), `{"kind":"setup","model":{"calls":[`) {
		t.Errorf("setup = %s", raw)
	}
	if _, err := UnmarshalFill([]byte(`{"kind":"setup","model":{"calls":[{"op":"o","inputs":{}}]}}`)); err == nil || !strings.Contains(err.Error(), "missing expect") {
		t.Errorf("setup call without expect: %v", err)
	}
	if _, err := UnmarshalFill([]byte(`{"kind":"","model":{}}`)); err == nil || !strings.Contains(err.Error(), "no kind") {
		t.Errorf("empty kind: %v", err)
	}
	raw, _ := json.Marshal(setup.Calls[0])
	if string(raw) != `{"op":"setup:a.B","as":"m","inputs":{"setup/in/p":{"kind":"literal","model":{"json":1}}},"expect":{"kind":"succeeds","model":{}}}` {
		t.Errorf("setup call = %s", raw)
	}
	back, err := UnmarshalFill(mustWire(setup))
	if err != nil || !reflect.DeepEqual(back, Fill(setup)) {
		t.Errorf("setup round trip: %v", err)
	}
}

func TestPlanRecord_UnmarshalJSONIsStrict(t *testing.T) {
	var r TestPlanRecord
	if err := json.Unmarshal([]byte(goodRecordHead+`}`), &r); err != nil || r.Contract != "c" || r.Principals["m"].Subject != "u" {
		t.Fatalf("r=%#v err=%v", r, err)
	}
	if err := json.Unmarshal([]byte(goodRecordHead+`,"hook":1}`), &r); err == nil {
		t.Error("unknown field accepted")
	}
	if err := json.Unmarshal([]byte(`{"contract":"c","formDigest":"d","principals":{"m":{}},"subjects":{},"holes":{}}`), &r); err == nil {
		t.Error("empty principal accepted")
	}
}

// Marshal refuses what decode refuses, and writes nil roles as [].
func TestFillWire_MarshalAgreesWithDecode(t *testing.T) {
	for name, f := range map[string]Fill{
		"empty ref":          Ref{},
		"empty choose":       Choose{Holes: map[HoleID]Fill{}},
		"empty literal":      Literal{},
		"empty returns":      Returns{},
		"empty principal":    Principal{},
		"setup without op":   Setup{Calls: []SetupCall{{Expect: Succeeds{}}}},
		"setup no expect":    Setup{Calls: []SetupCall{{Op: "o"}}},
		"blank extra":        Subjects{Extra: map[string]ExtraSubject{"k": {}}},
		"empty advanceClock": Env{Steps: []EnvStep{AdvanceClock{}}},
		"empty failNext":     Env{Steps: []EnvStep{FailNext{}}},
		"nil fill in choose": Choose{Option: "o", Holes: map[HoleID]Fill{"h": nil}},
	} {
		if raw, err := MarshalFill(f); err == nil {
			t.Errorf("%s: marshalled %s", name, raw)
		}
	}
	if _, err := json.Marshal(TestPlanRecord{Contract: "c", FormDigest: "d", Principals: map[string]Principal{"m": {}}}); err == nil {
		t.Error("record with an empty principal marshalled")
	}
	raw := string(mustWire(Principal{Subject: "s"}))
	if raw != `{"kind":"principal","model":{"subject":"s","roles":[]}}` {
		t.Errorf("nil roles = %s", raw)
	}
	rec, err := json.Marshal(TestPlanRecord{Contract: "c", FormDigest: "d", Principals: map[string]Principal{"m": {Subject: "s"}},
		Subjects: map[string]ExtraSubject{"o": {Actor: "a", Subject: "s"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePlan(rec); err != nil {
		t.Errorf("a record with nil roles does not decode back: %v\n%s", err, rec)
	}
}

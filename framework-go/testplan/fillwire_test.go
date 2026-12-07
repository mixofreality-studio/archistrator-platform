package testplan

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// fillFixtures is one wire fixture per FillKind, each with every field the variant carries.
var fillFixtures = map[FillKind]string{
	FillLiteral:  `{"kind":"literal","model":{"json":{"title":"milk","n":[1,2]}}}`,
	FillRef:      `{"kind":"ref","model":{"target":"s2.result.todos[0].id"}}`,
	FillOmit:     `{"kind":"omit","model":{}}`,
	FillReturns:  `{"kind":"returns","model":{"value":{"done":true}}}`,
	FillFails:    `{"kind":"fails","model":{"code":"NOT_FOUND"}}`,
	FillSucceeds: `{"kind":"succeeds","model":{}}`,
	FillChoose: `{"kind":"choose","model":{"option":"mint:listManager.CreateList#/listId","holes":{` +
		`"a/pre/s1/title":{"kind":"literal","model":{"json":"x"}},` +
		`"a/pre/s1/as":{"kind":"choose","model":{"option":"principal:member","holes":{}}}}}}`,
	FillPrincipal: `{"kind":"principal","model":{"subject":"agent-1","roles":["member"],"onBehalfOf":"user-1","intents":["read"]}}`,
	FillUIActions: `{"kind":"uiActions","model":{"items":[` +
		`{"kind":"click","model":{"target":{"element":"add","nth":1}}},` +
		`{"kind":"fill","model":{"target":{"element":"title"},"value":"milk"}}]}}`,
	FillUIObservations: `{"kind":"uiObservations","model":{"items":[` +
		`{"kind":"visible","model":{"target":{"element":"list"}}},` +
		`{"kind":"text","model":{"target":{"element":"count"},"text":"1"}}]}}`,
	FillSetup: `{"kind":"setup","model":{"calls":[` +
		`{"op":"setup:listManager.CreateList","as":"member","inputs":{"title":{"kind":"literal","model":{"json":"a"}},"parent":{"kind":"omit","model":{}}},"expect":{"kind":"returns","model":{"value":{"id":"1"}}}},` +
		`{"op":"setup:listManager.Touch","inputs":{"id":{"kind":"ref","model":{"target":"setup1.result.id"}}},"expect":{"kind":"succeeds","model":{}}}]}}`,
	FillEnv: `{"kind":"env","model":{"steps":[` +
		`{"kind":"advanceClock","model":{"duration":"24h"}},` +
		`{"kind":"failNext","model":{"component":"store","op":"Save","code":"BUSY"}},` +
		`{"kind":"failNext","model":{"component":"store","op":"Save","code":"Refused","every":true}}]}}`,
	FillSubjects: `{"kind":"subjects","model":{"extra":{"other":{"actor":"member","subject":"u2","roles":["member"]}}}}`,
}

func canonical(t *testing.T, raw []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("not json: %v\n%s", err, raw)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestFillWire_RoundTripEveryVariant(t *testing.T) {
	if len(fillFixtures) != len(fillKinds) {
		t.Fatalf("%d fixtures for %d fill kinds", len(fillFixtures), len(fillKinds))
	}
	for _, k := range fillKinds {
		fx, ok := fillFixtures[k]
		if !ok {
			t.Fatalf("no fixture for %s", k)
		}
		f, err := UnmarshalFill([]byte(fx))
		if err != nil {
			t.Fatalf("%s: decode: %v", k, err)
		}
		out, err := MarshalFill(f)
		if err != nil {
			t.Fatalf("%s: marshal: %v", k, err)
		}
		if got, want := canonical(t, out), canonical(t, []byte(fx)); got != want {
			t.Errorf("%s: round trip\n got %s\nwant %s", k, got, want)
		}
	}
}

func TestFillWire_DecodesToTheVariant(t *testing.T) {
	f, err := UnmarshalFill([]byte(fillFixtures[FillChoose]))
	if err != nil {
		t.Fatal(err)
	}
	c, ok := f.(Choose)
	if !ok || c.Option != "mint:listManager.CreateList#/listId" || len(c.Holes) != 2 {
		t.Fatalf("choose = %#v", f)
	}
	if _, ok := c.Holes["a/pre/s1/title"].(Literal); !ok {
		t.Errorf("nested hole = %T", c.Holes["a/pre/s1/title"])
	}
	f, err = UnmarshalFill([]byte(fillFixtures[FillSetup]))
	if err != nil {
		t.Fatal(err)
	}
	s := f.(Setup)
	if _, ok := s.Calls[0].Expect.(Returns); !ok {
		t.Errorf("setup expect = %T", s.Calls[0].Expect)
	}
	if _, ok := s.Calls[0].Inputs["parent"].(Omit); !ok {
		t.Errorf("setup input = %T", s.Calls[0].Inputs["parent"])
	}
	f, err = UnmarshalFill([]byte(fillFixtures[FillEnv]))
	if err != nil {
		t.Fatal(err)
	}
	if e := f.(Env); !reflect.DeepEqual(e.Steps, []EnvStep{AdvanceClock{Duration: "24h"}, FailNext{Component: "store", Op: "Save", Code: "BUSY"}, FailNext{Component: "store", Op: "Save", Code: "Refused", Every: true}}) {
		t.Errorf("env steps = %#v", e.Steps)
	}
}

func TestFillWire_UnknownKindRefused(t *testing.T) {
	_, err := UnmarshalFill([]byte(`{"kind":"guess","model":{}}`))
	if err == nil {
		t.Fatal("unknown kind accepted")
	}
	for _, k := range fillKinds {
		if !strings.Contains(err.Error(), string(k)) {
			t.Errorf("error does not list %s: %v", k, err)
		}
	}
	if _, err := UnmarshalFill([]byte(`{"kind":"setup","model":{"calls":[{"op":"setup:a.B","inputs":{},"expect":{"kind":"guess","model":{}}}]}}`)); err == nil {
		t.Error("unknown nested kind accepted")
	}
	if _, err := UnmarshalEnvStep([]byte(`{"kind":"sleep","model":{}}`)); err == nil {
		t.Error("unknown env step kind accepted")
	}
}

func TestFillWire_UnknownFieldRefused(t *testing.T) {
	cases := map[string]string{
		"model":     `{"kind":"literal","model":{"json":1,"hook":true}}`,
		"envelope":  `{"kind":"omit","model":{},"hook":true}`,
		"nested":    `{"kind":"choose","model":{"option":"o","holes":{"h":{"kind":"fails","model":{"code":"X","hook":1}}}}}`,
		"setupCall": `{"kind":"setup","model":{"calls":[{"op":"setup:a.B","inputs":{},"expect":{"kind":"succeeds","model":{}},"hook":1}]}}`,
		"listModel": `{"kind":"env","model":{"steps":[],"hook":1}}`,
		"uiItem":    `{"kind":"uiActions","model":{"items":[{"kind":"click","model":{"target":{"element":"a"},"hook":1}}]}}`,
		"principal": `{"kind":"principal","model":{"subject":"s","roles":[],"hook":1}}`,
		"extra":     `{"kind":"subjects","model":{"extra":{"k":{"actor":"a","subject":"s","roles":[],"hook":1}}}}`,
	}
	for name, raw := range cases {
		_, err := UnmarshalFill([]byte(raw))
		if err == nil {
			t.Errorf("%s: unknown field accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), `"hook"`) {
			t.Errorf("%s: error does not name the field: %v", name, err)
		}
	}
}

func TestFillWire_RequiredFieldsRefused(t *testing.T) {
	for name, raw := range map[string]string{
		"literal json":    `{"kind":"literal","model":{}}`,
		"ref target":      `{"kind":"ref","model":{}}`,
		"returns value":   `{"kind":"returns","model":{}}`,
		"fails code":      `{"kind":"fails","model":{}}`,
		"choose holes":    `{"kind":"choose","model":{"option":"o"}}`,
		"principal roles": `{"kind":"principal","model":{"subject":"s"}}`,
		"setup calls":     `{"kind":"setup","model":{}}`,
		"setup expect":    `{"kind":"setup","model":{"calls":[{"op":"setup:a.B","inputs":{}}]}}`,
		"no model":        `{"kind":"omit"}`,
	} {
		if _, err := UnmarshalFill([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A fails code of "" is a code the contract may not declare (Check's), so the codec accepts it, as the
// S1 expect envelope did.
func TestFillWire_FailsEmptyCodeDecodes(t *testing.T) {
	f, err := UnmarshalFill([]byte(`{"kind":"fails","model":{"code":""}}`))
	if err != nil || f != (Fails{}) {
		t.Fatalf("f=%#v err=%v", f, err)
	}
}

// The S1 expect envelope (methodcheck's Returns, Fails and Succeeds, deleted in S6) wrote exactly these
// bytes: a recorded expect decodes unchanged as a fill and re-marshals to them.
func TestFillWire_ExpectKindsUnchanged(t *testing.T) {
	cases := []struct {
		s1   string
		want Fill
	}{
		{`{"kind":"returns","model":{"value":{"done":true}}}`, Returns{Value: json.RawMessage(`{"done":true}`)}},
		{`{"kind":"fails","model":{"code":"NOT_FOUND"}}`, Fails{Code: "NOT_FOUND"}},
		{`{"kind":"succeeds","model":{}}`, Succeeds{}},
	}
	for _, c := range cases {
		raw := []byte(c.s1)
		got, err := UnmarshalFill(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s decodes to %#v, want %#v", raw, got, c.want)
		}
		back, err := MarshalFill(got)
		if err != nil {
			t.Fatal(err)
		}
		if canonical(t, back) != canonical(t, raw) {
			t.Errorf("re-marshal %s != %s", back, raw)
		}
	}
}

func TestDecodePlan_Strict(t *testing.T) {
	good := `{"contract":"listManager","formDigest":"abc","principals":{"member":{"subject":"u1","roles":["member"]}},` +
		`"subjects":{},"holes":{"a/s1/expect":` + fillFixtures[FillSucceeds] + `,"a/setup":` + fillFixtures[FillSetup] + `},"authoredAt":"2026-12-05"}`
	rec, err := DecodePlan(json.RawMessage(good))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rec.Holes["a/s1/expect"].(Succeeds); !ok || rec.Principals["member"].Subject != "u1" {
		t.Fatalf("record = %#v", rec)
	}
	out, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if canonical(t, out) != canonical(t, []byte(good)) {
		t.Errorf("record round trip\n got %s\nwant %s", out, good)
	}
	acc, err := DecodeAcceptancePlan(json.RawMessage(good))
	if err != nil || !reflect.DeepEqual(acc, rec) {
		t.Errorf("acceptance plan: %v", err)
	}
	for name, raw := range map[string]string{
		"top-level field": strings.Replace(good, `"subjects":{}`, `"subjects":{},"hook":true`, 1),
		"principal field": strings.Replace(good, `"roles":["member"]}}`, `"roles":["member"],"hook":1}}`, 1),
		"bad fill kind":   strings.Replace(good, `"kind":"succeeds"`, `"kind":"guess"`, 1),
		"no holes":        `{"contract":"c","formDigest":"d","principals":{},"subjects":{}}`,
		"no contract":     strings.Replace(good, `"contract":"listManager",`, ``, 1),
	} {
		if _, err := DecodePlan(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := DecodeAcceptancePlan(json.RawMessage(raw)); err == nil {
			t.Errorf("%s: accepted as acceptance plan", name)
		}
	}
}

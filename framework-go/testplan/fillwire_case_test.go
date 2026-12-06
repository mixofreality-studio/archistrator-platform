package testplan

import (
	"encoding/json"
	"strings"
	"testing"
)

// A key matches a field by exact case: Go's decoder alone would take "Kind" for "kind".
func TestFillWire_CaseVariantKeysRefused(t *testing.T) {
	fills := map[string]string{
		"duplicate by case":  `{"kind":"fails","Kind":"succeeds","model":{"code":"X"}}`,
		"upper envelope":     `{"KIND":"omit","MODEL":{}}`,
		"upper model":        `{"kind":"omit","Model":{}}`,
		"upper model field":  `{"kind":"fails","model":{"Code":"X"}}`,
		"nested fill":        `{"kind":"choose","model":{"option":"o","holes":{"h":{"kind":"fails","model":{"CODE":"X"}}}}}`,
		"setup call field":   `{"kind":"setup","model":{"calls":[{"Op":"o","inputs":{},"expect":{"kind":"succeeds","model":{}}}]}}`,
		"extra subject":      `{"kind":"subjects","model":{"extra":{"k":{"Actor":"a","subject":"s","roles":[]}}}}`,
		"principal field":    `{"kind":"principal","model":{"Subject":"s","roles":[]}}`,
		"list field":         `{"kind":"env","model":{"Steps":[]}}`,
		"env step field":     `{"kind":"env","model":{"steps":[{"kind":"advanceClock","model":{"Duration":"1h"}}]}}`,
		"returns model name": `{"kind":"returns","model":{"Value":1}}`,
	}
	for name, raw := range fills {
		if _, err := UnmarshalFill([]byte(raw)); err == nil {
			t.Errorf("%s: accepted: %s", name, raw)
		}
	}
	records := map[string]string{
		"contract twice by case": `{"contract":"c","Contract":"x","formDigest":"d","principals":{},"subjects":{},"holes":{}}`,
		"upper field":            `{"contract":"c","FormDigest":"d","principals":{},"subjects":{},"holes":{}}`,
		"principal field":        `{"contract":"c","formDigest":"d","principals":{"m":{"subject":"u","Roles":[]}},"subjects":{},"holes":{}}`,
		"subject field":          `{"contract":"c","formDigest":"d","principals":{},"subjects":{"o":{"actor":"a","Subject":"s","roles":[]}},"holes":{}}`,
	}
	for name, raw := range records {
		if _, err := DecodePlan(json.RawMessage(raw)); err == nil {
			t.Errorf("record %s: accepted", name)
		}
	}
}

// Keys the codec does not own stay open and case-sensitive: a literal's and a returns' values, a map's
// own keys (hole ids, input names, extra-subject keys).
func TestFillWire_OpenValuesKeepTheirCase(t *testing.T) {
	for _, raw := range []string{
		`{"kind":"literal","model":{"json":{"Title":"x","title":"y"}}}`,
		`{"kind":"returns","model":{"value":{"ID":1,"Id":2}}}`,
		`{"kind":"choose","model":{"option":"o","holes":{"A/s1":{"kind":"omit","model":{}},"a/s1":{"kind":"omit","model":{}}}}}`,
		`{"kind":"subjects","model":{"extra":{"Other":{"actor":"a","subject":"s","roles":[]},"other":{"actor":"a","subject":"s","roles":[]}}}}`,
	} {
		if _, err := UnmarshalFill([]byte(raw)); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// Every variant but Principal writes its own envelope under a plain json.Marshal, alone and in a map.
func TestFillWire_PlainMarshalOfEveryVariant(t *testing.T) {
	for _, k := range fillKinds {
		if k == FillPrincipal {
			continue
		}
		fx := fillFixtures[k]
		f, err := UnmarshalFill([]byte(fx))
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		alone, err := json.Marshal(f)
		if err != nil || canonical(t, alone) != canonical(t, []byte(fx)) {
			t.Errorf("%s alone: %s (%v)", k, alone, err)
		}
		inMap, err := json.Marshal(map[string]Fill{"a": f})
		want := `{"a":` + fx + `}`
		if err != nil || canonical(t, inMap) != canonical(t, []byte(want)) {
			t.Errorf("%s in a map: %s (%v)", k, inMap, err)
		}
	}
	// Principal stays the plain record shape.
	raw, err := json.Marshal(Principal{Subject: "s", Roles: []string{"r"}})
	if err != nil || strings.Contains(string(raw), "kind") {
		t.Errorf("principal = %s (%v)", raw, err)
	}
}

// exactKeys walks nested structs, maps and slices (the codec's own structs keep their sub-objects raw,
// so only a direct test reaches those branches).
func TestExactKeys_WalksNestedTypes(t *testing.T) {
	type leaf struct {
		Name string `json:"name"`
	}
	type root struct {
		Leaf  leaf            `json:"leaf"`
		List  []leaf          `json:"list"`
		ByKey map[string]leaf `json:"byKey"`
		Open  json.RawMessage `json:"open"`
		Skip  string          `json:"-"`
	}
	ok := `{"leaf":{"name":"a"},"list":[{"name":"b"}],"byKey":{"K":{"name":"c"}},"open":{"ANY":1}}`
	bad := map[string]string{
		"struct key":       `{"Leaf":{}}`,
		"nested struct":    `{"leaf":{"Name":"a"}}`,
		"slice element":    `{"list":[{"name":"b"},{"NAME":"b"}]}`,
		"map value":        `{"byKey":{"K":{"Name":"c"}}}`,
		"ignored tag name": `{"Skip":"x"}`,
	}
	var r root
	if err := strictDecode([]byte(ok), &r); err != nil {
		t.Fatalf("control: %v", err)
	}
	for name, raw := range bad {
		if err := strictDecode([]byte(raw), &r); err == nil {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
}

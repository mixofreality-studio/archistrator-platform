package sumwire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// exactKeys walks nested structs, maps and slices (the codecs' own structs keep their sub-objects raw, so
// only a direct test reaches those branches).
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
	if err := StrictDecode([]byte(ok), &r); err != nil {
		t.Fatalf("control: %v", err)
	}
	for name, raw := range bad {
		if err := StrictDecode([]byte(raw), &r); err == nil {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
}

type Base struct {
	ID   string `json:"id"`
	Note string `json:"note"`
}

type Inner struct {
	Deep string `json:"deep"`
}

// exactKeys names fields as encoding/json does: an untagged embedded struct's fields are the outer
// object's own (flattened; an outer field shadows a promoted one), a pointer embed included; an
// unexported field has no key. Each key the decoder accepts in that exact case is accepted, and every case
// variant of it is refused.
func TestExactKeys_NamesFieldsAsEncodingJSON(t *testing.T) {
	type withEmbeds struct {
		Base
		*Inner
		Note   string `json:"note"` // shadows Base.Note
		hidden string
		Tagged Base `json:"tagged"` // a tagged embed-shaped field stays one object
	}
	ok := `{"id":"a","deep":"d","note":"n","tagged":{"id":"b","note":"m"}}`
	var v withEmbeds
	if err := StrictDecode([]byte(ok), &v); err != nil {
		t.Fatalf("control: %v", err)
	}
	if v.ID != "a" || v.Inner == nil || v.Deep != "d" || v.Note != "n" || v.Tagged.ID != "b" {
		t.Fatalf("decoded %+v", v)
	}
	_ = v.hidden
	for name, raw := range map[string]string{
		"promoted key by case":     `{"ID":"a"}`,
		"pointer-promoted by case": `{"Deep":"d"}`,
		"unexported field":         `{"hidden":"h"}`,
		"tagged embed's field":     `{"tagged":{"ID":"b"}}`,
		"embed as an object":       `{"Base":{"id":"a"}}`,
	} {
		if err := StrictDecode([]byte(raw), &v); err == nil {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
}

// A field tagged "-," is the key "-" (a field tagged exactly "-" has none). The type is built by
// reflection: a literal "-," tag is what vet's linters flag as a likely mistake.
func TestExactKeys_DashCommaIsTheKeyDash(t *testing.T) {
	typ := reflect.StructOf([]reflect.StructField{
		{Name: "Dash", Type: reflect.TypeFor[string](), Tag: `json:"-,"`},
		{Name: "Skip", Type: reflect.TypeFor[string](), Tag: `json:"-"`},
	})
	v := reflect.New(typ)
	if err := StrictDecode([]byte(`{"-":"x"}`), v.Interface()); err != nil {
		t.Fatalf("the key \"-\": %v", err)
	}
	if got := v.Elem().Field(0).String(); got != "x" {
		t.Fatalf("Dash = %q, want x", got)
	}
	for _, raw := range []string{`{"Dash":"x"}`, `{"Skip":"y"}`} {
		if err := StrictDecode([]byte(raw), v.Interface()); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

type twinA struct {
	Same string
}

type twinB struct {
	Same string
}

// Two embedded structs that promote one json name at one depth are a type encoding/json silently drops the
// name of: exactKeys panics on it rather than guess.
func TestExactKeys_PanicsOnAmbiguousPromotion(t *testing.T) {
	type ambiguous struct {
		twinA
		twinB
	}
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(r.(string), `"Same"`) {
			t.Fatalf("recover() = %v, want a panic naming the promoted key", r)
		}
	}()
	var v ambiguous
	_ = StrictDecode([]byte(`{}`), &v)
}

// The envelope is strict: no other key, no key in another case, a kind and a model.
func TestOpenEnvelope_Strict(t *testing.T) {
	kind, model, err := OpenEnvelope([]byte(`{"kind":"k","model":{"a":1}}`))
	if err != nil || kind != "k" || string(model) != `{"a":1}` {
		t.Fatalf("control: %q %s %v", kind, model, err)
	}
	for _, raw := range []string{
		`{"KIND":"k","model":{}}`,
		`{"kind":"k","Model":{}}`,
		`{"kind":"k","model":{},"extra":1}`,
		`{"kind":"k","kind":"j","model":{}}`,
		`{"kind":"","model":{}}`,
		`{"kind":"k"}`,
		`{"kind":"k","model":null}`,
		`{"kind":"k","model":{}} {}`,
	} {
		if _, _, err := OpenEnvelope([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

// MarshalEnvelope writes what OpenEnvelope opens, for a kind of any string type.
func TestMarshalEnvelope_RoundTrips(t *testing.T) {
	type kindName string
	raw, err := MarshalEnvelope(kindName("k"), map[string]int{"a": 1})
	if err != nil || string(raw) != `{"kind":"k","model":{"a":1}}` {
		t.Fatalf("%s %v", raw, err)
	}
	if kind, model, err := OpenEnvelope(raw); err != nil || kind != "k" || string(model) != `{"a":1}` {
		t.Fatalf("%q %s %v", kind, model, err)
	}
}

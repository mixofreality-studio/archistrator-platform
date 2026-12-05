package methodcheck

import (
	"encoding/json"
	"strings"
	"testing"
)

// returns is the test shorthand for a Returns: s is a JSON value, or bare text (quoted into a
// JSON string); "" is the empty Returns.
func returns(s string) Expect {
	if s == "" {
		return Returns{}
	}
	if json.Valid([]byte(s)) {
		return Returns{Value: json.RawMessage(s)}
	}
	q, _ := json.Marshal(s)
	return Returns{Value: q}
}

func TestExpect_DecodeVariants(t *testing.T) {
	cases := []struct {
		raw  string
		want Expect
	}{
		{`{"kind":"returns","model":{"value":{"a":1}}}`, Returns{Value: json.RawMessage(`{"a":1}`)}},
		{`{"kind":"fails","model":{"code":"notFound"}}`, Fails{Code: "notFound"}},
		{`{"kind":"succeeds","model":{}}`, Succeeds{}},
	}
	for _, c := range cases {
		got, err := UnmarshalExpect([]byte(c.raw))
		if err != nil {
			t.Fatalf("%s: %v", c.raw, err)
		}
		if gk, ok := got.(Returns); ok {
			if string(gk.Value) != string(c.want.(Returns).Value) {
				t.Errorf("%s: got %s", c.raw, gk.Value)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %#v want %#v", c.raw, got, c.want)
		}
		back, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		again, err := UnmarshalExpect(back)
		if err != nil || again != got {
			t.Errorf("round trip of %s: %v %#v", back, err, again)
		}
	}
}

func TestExpect_StringResultRefused(t *testing.T) {
	raw := `{"id":"p","version":1,"slots":{},"phaseArtifacts":{"testPlan":{"c":{"component":"c","principals":{},"bindings":[{"scenario":"s","arrange":[],"steps":[{"seq":1,"operation":"Do","inputs":[],"expect":{"result":"{\"a\":1}","errorExpected":false},"probes":[]}],"skip":null}]}}}}`
	_, _, err := DecodeProject([]byte(raw))
	if err == nil {
		t.Fatal("the JSON-in-a-string result decoded")
	}
	for _, want := range []string{"expect", "returns|fails|succeeds"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

func TestExpect_UnknownKindRefused(t *testing.T) {
	_, err := UnmarshalExpect([]byte(`{"kind":"maybe","model":{}}`))
	if err == nil || !strings.Contains(err.Error(), `unknown kind "maybe" (want returns|fails|succeeds)`) {
		t.Fatalf("err = %v", err)
	}
}

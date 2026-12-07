package projectmodel

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// A contract's errorKinds (its error codes onto the platform's kinds) and errorModel (the pointer at
// its error $def) are fields of the contract schema: ParseContract reads them and ValidateContract
// admits them.
func TestContract_ErrorKinds(t *testing.T) {
	raw := json.RawMessage(`{"component":"listManager","layer":"Manager","goPackage":"internal/manager/list",
		"errorKinds":{"Refused":"Unauthorized"},
		"errorModel":{"def":"ListError","discriminator":"kind"},
		"$defs":{"ListError":{"type":"object","properties":{"kind":{"type":"string","enum":["Refused","NotFound"]}}}},
		"interface":{"name":"ListManager","operations":[{"name":"Open","params":[],"error":true}]}}`)
	c, err := ParseContract("listManager", raw)
	if err != nil {
		t.Fatal(err)
	}
	if c.ErrorKinds["Refused"] != "Unauthorized" || len(c.ErrorKinds) != 1 {
		t.Fatalf("ErrorKinds = %v", c.ErrorKinds)
	}
	if c.ErrorModel == nil || *c.ErrorModel != (ErrorModel{Def: "ListError", Discriminator: "kind"}) {
		t.Fatalf("ErrorModel = %v", c.ErrorModel)
	}
	codes, err := c.ErrorCodes()
	if err != nil || !slices.Equal(codes, []string{"NotFound", "Refused"}) {
		t.Fatalf("ErrorCodes = %v, %v", codes, err)
	}
	if probs := ValidateContract("listManager", raw); len(probs) != 0 {
		t.Fatalf("ValidateContract refuses errorKinds/errorModel: %v", probs)
	}
}

// ErrorModel.Codes resolves the discriminator's enum through $ref, both of the def and of the
// property, and says which link fails.
func TestErrorModel_Codes(t *testing.T) {
	defs := map[string]json.RawMessage{
		"AccessError":  json.RawMessage(`{"$ref":"#/$defs/AccessFault"}`),
		"AccessFault":  json.RawMessage(`{"type":"object","properties":{"kind":{"$ref":"#/$defs/FaultKind"},"n":{"type":"integer"}}}`),
		"FaultKind":    json.RawMessage(`{"type":"string","enum":["Gone","Busy","Gone"]}`),
		"Loop":         json.RawMessage(`{"$ref":"#/$defs/Loop"}`),
		"NotAnEnum":    json.RawMessage(`{"type":"object","properties":{"kind":{"type":"string"}}}`),
		"Dangling":     json.RawMessage(`{"type":"object","properties":{"kind":{"$ref":"#/$defs/Nowhere"}}}`),
		"IntegerCodes": json.RawMessage(`{"type":"object","properties":{"kind":{"enum":[1,2]}}}`),
	}
	codes, err := ErrorModel{Def: "AccessError", Discriminator: "kind"}.Codes(defs)
	if err != nil || !slices.Equal(codes, []string{"Busy", "Gone"}) {
		t.Fatalf("Codes through $ref = %v, %v", codes, err)
	}
	for _, tc := range []struct {
		em   ErrorModel
		want string
	}{
		{ErrorModel{Def: "Missing", Discriminator: "kind"}, "names no $def"},
		{ErrorModel{Def: "AccessFault", Discriminator: "code"}, `no property "code"`},
		{ErrorModel{Def: "AccessFault", Discriminator: "n"}, "is no enum"},
		{ErrorModel{Def: "NotAnEnum", Discriminator: "kind"}, "is no enum"},
		{ErrorModel{Def: "Dangling", Discriminator: "kind"}, "Nowhere"},
		{ErrorModel{Def: "Loop", Discriminator: "kind"}, "$ref chain"},
		{ErrorModel{Def: "IntegerCodes", Discriminator: "kind"}, "no non-empty string"},
		{ErrorModel{Def: "AccessError"}, "needs both"},
	} {
		if _, err := tc.em.Codes(defs); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want one containing %q", tc.em, err, tc.want)
		}
	}
}

// An errorModel carrying a field the pointer does not define is a misspelling ValidateContract names.
func TestValidateContract_ErrorModelFields(t *testing.T) {
	raw := json.RawMessage(`{"component":"x","layer":"Manager","goPackage":"internal/manager/x",
		"errorModel":{"def":"XError","discrimnator":"kind"},
		"interface":{"name":"X","operations":[{"name":"Open","params":[],"error":true}]}}`)
	probs := ValidateContract("x", raw)
	if len(probs) != 1 || !strings.Contains(probs[0].Path, "discrimnator") {
		t.Fatalf("ValidateContract = %v, want the unknown field discrimnator", probs)
	}
}

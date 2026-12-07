package projectmodel

import (
	"encoding/json"
	"testing"
)

// A contract's errorKinds (its error codes onto the platform's kinds) is a field of the contract
// schema: ParseContract reads it and ValidateContract admits it.
func TestContract_ErrorKinds(t *testing.T) {
	raw := json.RawMessage(`{"component":"listManager","layer":"Manager","goPackage":"internal/manager/list",
		"errorKinds":{"Refused":"Unauthorized"},
		"interface":{"name":"ListManager","operations":[{"name":"Open","params":[],"error":true}]}}`)
	c, err := ParseContract("listManager", raw)
	if err != nil {
		t.Fatal(err)
	}
	if c.ErrorKinds["Refused"] != "Unauthorized" || len(c.ErrorKinds) != 1 {
		t.Fatalf("ErrorKinds = %v", c.ErrorKinds)
	}
	if probs := ValidateContract("listManager", raw); len(probs) != 0 {
		t.Fatalf("ValidateContract refuses errorKinds: %v", probs)
	}
}

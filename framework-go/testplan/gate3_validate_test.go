package testplan_test

import (
	"encoding/json"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/validate"
)

// Gate 3 judges a remedied design under the whole-document gate itself (validate.Run), which an internal
// test of testplan cannot import (validate imports testplan): this external test file hands it over.
func init() {
	testplan.WholeDocumentGate = func(p methodcheck.Project) ([]methodcheck.Finding, []testplan.Finding, error) {
		raw, err := json.Marshal(p)
		if err != nil {
			return nil, nil, err
		}
		r, err := validate.Run(raw, validate.Options{Method: methodcheck.ValidateOptions{SupportedSurfaces: methodcheck.Surfaces()}})
		return r.Method, r.Plan, err
	}
}

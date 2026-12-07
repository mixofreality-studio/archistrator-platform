package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ValueFault is the VALUE phase's own judgment of a value answering a hole of the form whose schema is key:
// a Literal (returns false), or a Returns (returns true), which must also assert something. It is nil
// exactly when Check's VALUE phase admits the value there. It needs only the form, so the old-plan
// converter (migrate.ConvertPlan) can put a value only where it is legal.
func (f PlanForm) ValueFault(key SchemaKey, value json.RawMessage, returns bool) error {
	if returns && emptyValue(value) {
		return fmt.Errorf("returns %s asserts nothing", value)
	}
	if vs, bad := validateValue(f.Schemas[key], value, returns); bad {
		return errors.New(vs.text())
	}
	return nil
}

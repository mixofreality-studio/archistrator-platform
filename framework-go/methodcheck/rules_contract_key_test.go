package methodcheck

import (
	"strings"
	"testing"
)

// The acceptance plan answers to the key "acceptance" wherever a plan is named by key (its form, its check,
// its write gate), so a contract filed under that key would make two plans one: CONTRACT-KEY-RESERVED
// refuses it, an Error located on the contract. Any other key, a different spelling included, is free.
func TestContractKey_AcceptanceReserved(t *testing.T) {
	contract := `{"component":"x","layer":"utility","interface":{"name":"X","layer":"utility","operations":[{"name":"Do","params":[],"error":false}]}}`
	reserved := func(t *testing.T, key string) []Finding {
		t.Helper()
		fs, err := ValidateProjectJSON([]byte(`{"serviceContracts":{"`+key+`":`+contract+`}}`), ValidateOptions{SupportedSurfaces: Surfaces()})
		if err != nil {
			t.Fatal(err)
		}
		var out []Finding
		for _, f := range fs {
			if f.RuleID == ruleContractKeyReserved {
				out = append(out, f)
			}
		}
		return out
	}

	fs := reserved(t, AcceptancePlanKey)
	if len(fs) != 1 {
		t.Fatalf("a contract keyed %q: want one CONTRACT-KEY-RESERVED finding, got %d: %+v", AcceptancePlanKey, len(fs), fs)
	}
	f := fs[0]
	if f.RuleID != "CONTRACT-KEY-RESERVED" {
		t.Fatalf("rule id = %q, want CONTRACT-KEY-RESERVED", f.RuleID)
	}
	if f.Severity != SeverityError {
		t.Errorf("CONTRACT-KEY-RESERVED is an Error, got %v", f.Severity)
	}
	if f.Location == nil || f.Location.Section != "serviceContracts."+AcceptancePlanKey {
		t.Errorf("the finding is located on the contract (serviceContracts.%s), got %+v", AcceptancePlanKey, f.Location)
	}
	if !strings.Contains(f.Message, "acceptance plan") {
		t.Errorf("the message names what holds the key: %q", f.Message)
	}

	for _, key := range []string{"acceptanceManager", "Acceptance", "x"} {
		if fs := reserved(t, key); len(fs) > 0 {
			t.Errorf("key %q is free, got %+v", key, fs)
		}
	}
}

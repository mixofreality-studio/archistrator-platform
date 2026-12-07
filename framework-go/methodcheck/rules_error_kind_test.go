package methodcheck

import (
	"encoding/json"
	"strings"
	"testing"
)

// CONTRACT-ERROR-KIND: every code of a contract's error $def that is not a platform kind maps to one in
// errorKinds; a mapping onto no platform kind, or of a code no error $def declares, is refused too.
func TestContractErrorKind(t *testing.T) {
	listError := json.RawMessage(`{"type":"object","properties":{"kind":{"type":"string","enum":["Refused","NotFound","Unavailable"]},"message":{"type":"string"}}}`)
	for _, c := range []struct {
		name  string
		kinds map[string]string
		want  []string // substrings, one per finding
	}{
		{"unmapped", nil, []string{"code Refused is no platform error kind", "code Unavailable is no platform error kind"}},
		{"mapped", map[string]string{"Refused": "Unauthorized", "Unavailable": "Infrastructure"}, nil},
		{"onto no kind", map[string]string{"Refused": "Denied", "Unavailable": "Infrastructure"}, []string{`maps Refused to "Denied"`}},
		{"undeclared code", map[string]string{"Refused": "Unauthorized", "Unavailable": "Infrastructure", "Gone": "NotFound"}, []string{"maps Gone, which no error $def"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := Project{ServiceContracts: map[string]ServiceContract{"listManager": {
				Layer: "Manager", Defs: map[string]json.RawMessage{"ListError": listError, "View": json.RawMessage(`{"type":"string","enum":["all"]}`)},
				ErrorKinds: c.kinds,
			}}}
			got := errorKindFindings(p)
			if len(got) != len(c.want) {
				t.Fatalf("findings %v, want %d", got, len(c.want))
			}
			for i, f := range got {
				if f.RuleID != ruleContractErrorKind || f.Severity != SeverityError || !strings.Contains(f.Message, c.want[i]) {
					t.Errorf("finding %d = %s %v %q, want an Error with %q", i, f.RuleID, f.Severity, f.Message, c.want[i])
				}
			}
		})
	}
	if got := ErrorCodes(ServiceContract{Defs: map[string]json.RawMessage{"View": json.RawMessage(`{"enum":["a"]}`)}}); len(got) != 0 {
		t.Errorf("a $def not named <X>Error is no error model: %v", got)
	}
}

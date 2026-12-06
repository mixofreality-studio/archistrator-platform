package methodcheck

import (
	"slices"
	"strings"
	"testing"
)

// contractErrorFindings is the CONTRACT-OP-ERROR findings ValidateProjectJSON raises over a project
// holding only the contracts given, by message.
func contractErrorFindings(t *testing.T, contracts string) []string {
	t.Helper()
	fs, err := ValidateProjectJSON([]byte(`{"serviceContracts":`+contracts+`}`), ValidateOptions{SupportedSurfaces: Surfaces()})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range fs {
		if f.RuleID != ruleContractOpError {
			continue
		}
		if f.Severity != SeverityError {
			t.Errorf("CONTRACT-OP-ERROR is an Error, got %v: %s", f.Severity, f.Message)
		}
		if f.Location == nil || !strings.HasPrefix(f.Location.Section, "serviceContracts.") {
			t.Errorf("CONTRACT-OP-ERROR must be located on its contract (serviceContracts.<key>), got %+v", f.Location)
		}
		out = append(out, f.Message)
	}
	return out
}

// Every operation of a Manager, Engine or ResourceAccess returns an error as its last result: the generated
// port does, and the construction gate refuses one that does not (the app generator's contract validation
// refuses such a contract at record). The rule makes the whole-document gate hold the same convention, so a
// design change judged by that gate alone (a remedy, gate 3) cannot leave a contract the record refuses.
func TestContractOpError_LayersWhoseOpsReturnAnError(t *testing.T) {
	op := func(name string, errs bool) string {
		e := "false"
		if errs {
			e = "true"
		}
		return `{"name":"` + name + `","params":[],"error":` + e + `}`
	}
	contract := func(layer string, ops ...string) string {
		return `{"component":"x","layer":"` + layer + `","interface":{"name":"X","layer":"` + layer + `","operations":[` + strings.Join(ops, ",") + `]}}`
	}
	for _, tc := range []struct {
		layer string
		fires bool
	}{
		{"resourceaccess", true}, {"ResourceAccess", true}, {"resourceAccess", true},
		{"engine", true}, {"manager", true}, {"Manager", true},
		{"client", false}, {"utility", false},
	} {
		t.Run(tc.layer, func(t *testing.T) {
			got := contractErrorFindings(t, `{"x":`+contract(tc.layer, op("ReadThing", false), op("WriteThing", true))+`}`)
			if !tc.fires {
				if len(got) > 0 {
					t.Fatalf("a %s's operations are free to return no error, got %q", tc.layer, got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], "x.ReadThing") || !strings.Contains(got[0], "error:true") {
				t.Fatalf("want one finding naming x.ReadThing and error:true, got %q", got)
			}
		})
	}
}

// The layer is the interface's, else the contract's own: a contract that states only one is still judged.
func TestContractOpError_LayerFromEitherField(t *testing.T) {
	got := contractErrorFindings(t, `{"a":{"component":"a","layer":"ResourceAccess","interface":{"name":"AAccess","operations":[{"name":"Read","params":[],"error":false}]}}}`)
	if !slices.ContainsFunc(got, func(m string) bool { return strings.Contains(m, "a.Read") }) {
		t.Fatalf("a contract whose layer only its own field states is still a ResourceAccess, got %q", got)
	}
}

func TestOpsReturnError(t *testing.T) {
	for layer, want := range map[string]bool{"ResourceAccess": true, "resourceaccess": true, "Engine": true, "Manager": true, "Client": false, "Utility": false, "": false} {
		if got := OpsReturnError(layer); got != want {
			t.Errorf("OpsReturnError(%q) = %v, want %v", layer, got, want)
		}
	}
}

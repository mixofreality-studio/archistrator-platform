package validate_test

import (
	"bufio"
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/validate"
)

// kitDefectsPath is the kit defect table, next to the kits: every equivalence fixture by name, with the
// Error rule ids it exists to demonstrate (its named defect).
var kitDefectsPath = filepath.Join(kitDir, "defects.txt")

// kitDefects reads the kit defect table: "<fixture> <RULE-ID>[,<RULE-ID>…]" or "<fixture> -" (no named
// defect), "#" comments and blank lines skipped. A fixture listed twice is a table fault.
func kitDefects(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(kitDefectsPath)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			t.Fatalf("%s: %q is not \"<fixture> <RULE-ID>[,…]|-\"", kitDefectsPath, line)
		}
		if _, dup := out[f[0]]; dup {
			t.Fatalf("%s: %s listed twice", kitDefectsPath, f[0])
		}
		out[f[0]] = []string{}
		if f[1] != "-" {
			out[f[0]] = strings.Split(f[1], ",")
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// kitErrors is the Error findings of the whole-document gate over raw on a platform that generates every
// surface (a kit is judged as a design, not as an environment: an unsupported surface is no kit's
// defect), by rule id.
func kitErrors(t *testing.T, raw []byte) map[string][]string {
	t.Helper()
	fs, err := validate.ProjectJSON(raw, validate.Options{Method: methodcheck.ValidateOptions{SupportedSurfaces: methodcheck.Surfaces()}})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, f := range fs {
		if f.Severity == methodcheck.SeverityError {
			out[string(f.RuleID)] = append(out[string(f.RuleID)], f.Message)
		}
	}
	return out
}

// TestKits_ErrorsAreTheirNamedDefects: every kit (every equivalence fixture: the testplan kits, the halted
// runs, todomvc and greenfield) raises no Error but the named defect the table declares for it, and raises
// every one it declares (a declared defect that no longer fires is a stale row). A kit that carries an
// unnamed Error is a design the design gates refuse, so the tests that witness or replay it would judge a
// design no project could hold.
func TestKits_ErrorsAreTheirNamedDefects(t *testing.T) {
	fx := equivalenceFixtures(t)
	table := kitDefects(t)
	if got, want := slices.Sorted(maps.Keys(table)), slices.Sorted(maps.Keys(fx)); !slices.Equal(got, want) {
		t.Fatalf("%s lists %v; want exactly the equivalence fixtures %v", kitDefectsPath, got, want)
	}
	for _, name := range slices.Sorted(maps.Keys(fx)) {
		t.Run(name, func(t *testing.T) {
			got, declared := kitErrors(t, fx[name]), table[name]
			for _, id := range slices.Sorted(maps.Keys(got)) {
				if !slices.Contains(declared, id) {
					t.Errorf("%s is not %s's named defect %v:\n  %s", id, name, declared, strings.Join(got[id], "\n  "))
				}
			}
			for _, id := range declared {
				if _, ok := got[id]; !ok {
					t.Errorf("declared defect %s no longer fires on %s (Errors %v)", id, name, slices.Sorted(maps.Keys(got)))
				}
			}
		})
	}
}

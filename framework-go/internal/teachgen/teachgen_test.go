package teachgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pkgWith is a directory holding one Go file of package testplan with src, the minimum the generator
// reads: a Fill variant per its kind() and an envelope-marshalled variant of each other sum.
func pkgWith(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

const sumsSrc = `package testplan

type FillKind string

const FillLit FillKind = "lit"

// Lit is a literal.
type Lit struct{}

func (Lit) fill()          {}
func (Lit) kind() FillKind { return FillLit }

// Probe is a probe.
type Probe struct{}

func (Probe) discharge() {}
func (v Probe) MarshalJSON() ([]byte, error) { return sumwire.MarshalEnvelope("probe", v) }

// Clock is a clock.
type Clock struct{}

func (Clock) envStep() {}
func (v Clock) MarshalJSON() ([]byte, error) { return sumwire.MarshalEnvelope("clock", v) }

// Wait is a wait.
type Wait struct{}

func (Wait) derivedSkip() {}
func (v Wait) MarshalJSON() ([]byte, error) { return sumwire.MarshalEnvelope("wait", v) }
`

func TestGenerate_TeachesEveryVariant(t *testing.T) {
	gen, err := Generate(pkgWith(t, sumsSrc))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`FillLit: "Lit is a literal."`, `"probe": "Probe is a probe."`, `"clock": "Clock is a clock."`, `"wait": "Wait is a wait."`} {
		if !strings.Contains(string(gen.Go), want) {
			t.Errorf("the generated Go lacks %s:\n%s", want, gen.Go)
		}
	}
}

// A marker on a pointer receiver makes only the pointer a variant; the generator refuses it rather
// than teach a type whose value is no variant.
func TestGenerate_RefusesAPointerMarker(t *testing.T) {
	src := sumsSrc + `
// Ptr is a pointer variant.
type Ptr struct{}

func (*Ptr) envStep() {}
`
	if _, err := Generate(pkgWith(t, src)); err == nil || !strings.Contains(err.Error(), "(*Ptr).envStep") {
		t.Fatalf("a pointer-receiver marker was not refused: %v", err)
	}
}

// The first sentence is cut at the first ". ", so one ending in an abbreviation is refused, never
// taught cut short.
func TestGenerate_RefusesAnAbbreviationAtTheCut(t *testing.T) {
	for _, abbr := range []string{"e.g.", "i.e."} {
		src := strings.Replace(sumsSrc, "// Clock is a clock.", "// Clock moves time, "+abbr+" a day ahead.", 1)
		if _, err := Generate(pkgWith(t, src)); err == nil || !strings.Contains(err.Error(), abbr) {
			t.Errorf("%s: a first sentence cut at the abbreviation was not refused: %v", abbr, err)
		}
	}
}

func TestSplice_ReplacesBetweenTheMarkers(t *testing.T) {
	got, err := Splice([]byte("a\n"+Begin+"old"+End+"\nb"), "new")
	if err != nil || string(got) != "a\n"+Begin+"new"+End+"\nb" {
		t.Fatalf("Splice = %q, %v", got, err)
	}
	if _, err := Splice([]byte("no markers"), "x"); err == nil {
		t.Error("a document with no markers was spliced")
	}
}

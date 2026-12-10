package conformance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every Go module of the platform is a release a tag cuts, so the release gate fires on every module's
// tag prefix: a module whose tags the gate does not name is released ungated (final-review F8, and its
// residual: the infrastructure modules otel and postgres that the train tags).
func TestReleaseGate_NamesEveryModuleTag(t *testing.T) {
	root := filepath.Join("..")
	gate, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release-gate.yml"))
	if os.IsNotExist(err) {
		t.Skip("the platform checkout's .github is not here")
	}
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, e.Name(), "go.mod")); err != nil {
			continue
		}
		checked++
		if want := "- '" + e.Name() + "/v*'"; !strings.Contains(string(gate), want) {
			t.Errorf("release-gate.yml does not gate the tags of module %s (want %s)", e.Name(), want)
		}
	}
	if checked == 0 {
		t.Fatal("no module found beside framework-go-conformance")
	}
}

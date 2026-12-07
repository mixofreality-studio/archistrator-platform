package composegen_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/composegen"
)

// TestScenarioCompose_FaultSeams: a scenario's failNext reaches the generated subject. Every built
// Manager, ResourceAccess and Utility gets a fault wrapper that New<Iface> returns; no Engine does;
// a Manager is built over its ResourceAccess dependencies wrapped and its Engine dependencies bare;
// Workflows() registers Managers over bare collaborators.
func TestScenarioCompose_FaultSeams(t *testing.T) {
	m, _ := loadConformance(t, "todomvc")
	out, _, err := composegen.EmitScenarioCompose(m, scenarioCfg)
	if err != nil {
		t.Fatalf("EmitScenarioCompose: %v", err)
	}
	src := string(out)

	ras, mgrs, engines := 0, 0, 0
	for key, c := range m.Contracts {
		if !isBuiltNonClient(c) {
			continue
		}
		iface := c.Doc.Interface.Name
		wrapper := regexp.MustCompile(`(?m)^type fault` + iface + ` struct \{$`)
		wrapped := regexp.MustCompile(`(?m)^\treturn fault` + iface + `\{inner: build\w+\(s\), take: s\.h\.TakeFault\}$`)
		switch strings.ToLower(c.Layer) {
		case "engine":
			engines++
			if wrapper.MatchString(src) || strings.Contains(src, "fault"+iface+"{") {
				t.Errorf("%s: an Engine must get no fault wrapper", key)
			}
		case "manager":
			mgrs++
			if !wrapper.MatchString(src) || !wrapped.MatchString(src) {
				t.Errorf("%s: want a fault wrapper that New%s returns", key, iface)
			}
		case "resourceaccess", "utility":
			ras++
			if !wrapper.MatchString(src) || !wrapped.MatchString(src) {
				t.Errorf("%s: want a fault wrapper that New%s returns", key, iface)
			}
		}
	}
	if ras == 0 || mgrs == 0 || engines == 0 {
		t.Fatalf("the fixture must hold a Manager, a ResourceAccess and an Engine: got %d, %d, %d", mgrs, ras, engines)
	}

	// The memoized instance stays bare, and take asks the host about the contract key.
	if regexp.MustCompile(`(?m)^func build\w+\(s \*subject\) \w+\.\w+ \{\n\treturn memoize\(s, "\w+", func\(\) \w+\.\w+ \{\n\t\treturn fault`).MatchString(src) {
		t.Error("a build function must memoize the bare instance")
	}

	// Manager constructor arguments: RA dependencies wrapped, Engine dependencies bare.
	for _, c := range m.Contracts {
		if !strings.EqualFold(c.Layer, "manager") {
			continue
		}
		for _, d := range c.Deps {
			dc := m.Contracts[d.Component]
			if d.Component == "" || dc == nil || dc.Doc == nil {
				continue
			}
			wrappedDep := "fault" + dc.Doc.Interface.Name + "{inner: build"
			bareDep := regexp.MustCompile(`New` + c.Doc.Interface.Name + `\([^\n]*\bbuild` + upperFirstForTest(d.Component) + `\(s\)`)
			switch strings.ToLower(dc.Layer) {
			case "resourceaccess", "utility":
				if !regexp.MustCompile(`New` + c.Doc.Interface.Name + `\([^\n]*` + regexp.QuoteMeta(wrappedDep)).MatchString(src) {
					t.Errorf("%s: dependency %s must be handed over wrapped", c.Doc.Interface.Name, d.Component)
				}
			case "engine":
				if !bareDep.MatchString(src) {
					t.Errorf("%s: Engine dependency %s must be bare", c.Doc.Interface.Name, d.Component)
				}
			}
		}
	}

	// Workflows() registers over bare collaborators.
	i := strings.Index(src, "func Workflows()")
	if i < 0 {
		t.Fatal("no Workflows()")
	}
	if strings.Contains(src[i:], "fault") {
		t.Errorf("Workflows() must register over unwrapped collaborators:\n%s", src[i:])
	}

	// Error mapping: a Manager's through the kind table, a ResourceAccess's non-retryable.
	for _, want := range []string{
		"func faultError(component, code string) error {",
		"return fwm.New(kind, \"scenario fault: \"+code)",
		"func raFaultError(component, code string) error {",
		"for _, k := range fwra.Kinds() {",
		"k.String() == name",
		"mapped, ok := contractErrorKinds[component][code]",
		"var contractErrorKinds = map[string]map[string]string{",
		"kind := fwra.Infrastructure",
		"e.Retryable = false",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func upperFirstForTest(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

package main

import (
	"os"
	"reflect"
	"testing"
)

const p = platformPrefix

func TestStalePins(t *testing.T) {
	tests := []struct {
		name string
		pins map[string]string
		tags []string
		want []StalePin
	}{
		{"stale direct pin",
			map[string]string{p + "a": "v0.2.0"},
			[]string{"a/v0.1.0", "a/v0.2.0", "a/v0.3.0"},
			[]StalePin{{Module: p + "a", Pinned: "v0.2.0", Newest: "v0.3.0"}}},
		{"stale indirect pin parsed from go.mod",
			PlatformPins("module x\n\nrequire (\n\t" + p + "b v0.1.6 // indirect\n)\n"),
			[]string{"b/v0.1.6", "b/v0.3.0"},
			[]StalePin{{Module: p + "b", Pinned: "v0.1.6", Newest: "v0.3.0"}}},
		{"current pins admitted",
			map[string]string{p + "a": "v0.3.0", p + "b": "v1.0.0"},
			[]string{"a/v0.2.0", "a/v0.3.0", "b/v1.0.0"},
			nil},
		{"prerelease and older tags never newer",
			map[string]string{p + "a": "v0.3.0"},
			[]string{"a/v0.3.0", "a/v0.4.0-rc.1", "a/v0.2.9", "a/v0.3.1+meta", "a/latest"},
			nil},
		{"semver compares numerically",
			map[string]string{p + "a": "v0.9.0"},
			[]string{"a/v0.9.0", "a/v0.10.0"},
			[]StalePin{{Module: p + "a", Pinned: "v0.9.0", Newest: "v0.10.0"}}},
		{"non-platform modules ignored",
			map[string]string{"github.com/other/mod": "v0.1.0"},
			[]string{"mod/v0.9.0"},
			nil},
		{"unknown module reported",
			map[string]string{p + "zzz": "v0.1.0"},
			[]string{"a/v0.1.0"},
			[]StalePin{{Module: p + "zzz", Pinned: "v0.1.0", Unverified: true}}},
		{"pinned tag absent reported",
			map[string]string{p + "a": "v0.2.0"},
			[]string{"a/v0.1.0"},
			[]StalePin{{Module: p + "a", Pinned: "v0.2.0", Newest: "v0.1.0", Unverified: true}}},
		{"deterministic module order",
			map[string]string{p + "b": "v0.1.0", p + "a": "v0.1.0"},
			[]string{"a/v0.1.0", "a/v0.2.0", "b/v0.1.0", "b/v0.2.0"},
			[]StalePin{
				{Module: p + "a", Pinned: "v0.1.0", Newest: "v0.2.0"},
				{Module: p + "b", Pinned: "v0.1.0", Newest: "v0.2.0"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := StalePins(tc.pins, tc.tags); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestPlatformPinsReadsSeatedGoModTmpl(t *testing.T) {
	b, err := os.ReadFile("../../assets/scaffold/go.mod.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	pins := PlatformPins(string(b))
	for _, m := range []string{"framework-go-infrastructure-temporal", "framework-go-infrastructure-github"} {
		if got := pins[p+m]; got != "v0.3.0" {
			t.Errorf("%s pinned at %q, want v0.3.0", m, got)
		}
	}
	for m, v := range pins {
		if len(m) <= len(p) {
			t.Errorf("bad pin %s %s", m, v)
		}
	}
}

// TestPinsCurrent pins the -check gate's verdicts (ISS-040): a committed scaffold pinning
// app-generator v0.34.0 is refused once v0.37.0 is tagged, a pin whose own tag is absent is
// refused, an empty tag list is refused, and a current scaffold is admitted.
func TestPinsCurrent(t *testing.T) {
	mod := func(v string) string {
		return "module x\n\nrequire (\n\t" + p + "framework-go-app-generator " + v + "\n)\n"
	}
	tags := []string{"framework-go-app-generator/v0.34.0", "framework-go-app-generator/v0.35.0", "framework-go-app-generator/v0.37.0"}
	if err := pinsCurrent(mod("v0.34.0"), tags); err == nil {
		t.Error("v0.34.0 admitted although v0.37.0 is tagged")
	}
	if err := pinsCurrent(mod("v0.36.0"), tags); err == nil {
		t.Error("v0.36.0 admitted although its tag is absent")
	}
	if err := pinsCurrent(mod("v0.37.0"), nil); err == nil {
		t.Error("admitted with no tags to check against")
	}
	if err := pinsCurrent(mod("v0.37.0"), tags); err != nil {
		t.Errorf("current pin refused: %v", err)
	}
}

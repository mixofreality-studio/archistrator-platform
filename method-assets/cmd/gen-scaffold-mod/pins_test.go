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

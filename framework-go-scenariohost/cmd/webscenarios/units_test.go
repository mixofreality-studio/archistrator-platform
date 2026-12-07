package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Each generated spec runs against an app launched for it alone (SPEC §5.7: the environment is reset
// between scenarios): one launch and one stop per spec, the spec named to Playwright, each run under
// an output directory of its own, and the runs' verdict indexes merged into the config's results.json
// beside the verdicts an earlier invocation recorded. A grep launches only the specs declaring a test
// it matches; the surface project runs the surface check alone.
func TestWebscenarios_EachSpecOnItsOwnLaunch(t *testing.T) {
	root := t.TempDir()
	gen := filepath.Join(root, "generated", "todoWebApp")
	if err := os.MkdirAll(gen, 0o750); err != nil {
		t.Fatal(err)
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(gen, "playwright.config.gen.ts"), "export default defineConfig({\n  outputDir: '../../test-results/todoWebApp',\n});\n")
	write(filepath.Join(gen, "a-P1.spec.gen.ts"), "test('a-P1 — A', async () => {});\n")
	write(filepath.Join(gen, "b-P1.spec.gen.ts"), "test.skip('b-P1 — B', { annotation: {} }, async () => {});\n")
	write(filepath.Join(gen, "surface.spec.gen.ts"), "test('surface', async () => {});\n")
	results := filepath.Join(root, "test-results", "todoWebApp", "results.json")
	write(results, `[{"scenario":"older-P1","status":"pass","durationMs":1}]`)

	runs := func(args ...string) (starts int, specs []string, code int) {
		st := &fakeStack{base: "http://127.0.0.1:1"}
		d := deps{
			start: func(context.Context, options) (stack, error) { starts++; return st, nil },
			exec: func(_ context.Context, c command, _, _ io.Writer) (int, error) {
				spec, out := c.argv[len(c.argv)-1], ""
				for i, a := range c.argv {
					if a == "--output" {
						out = c.argv[i+1]
					}
				}
				specs = append(specs, spec)
				id := filepath.Base(spec)[:len(filepath.Base(spec))-len(".spec.gen.ts")]
				write(filepath.Join(out, "results.json"), `[{"scenario":"`+id+`","status":"pass","durationMs":2,"videoRef":"v.webm"}]`)
				return 0, nil
			},
			inventory: func(context.Context) ([]string, error) { return nil, nil },
		}
		var out, errOut bytes.Buffer
		code = run(t.Context(), append([]string{"-C", root, "-config", "generated/todoWebApp/playwright.config.gen.ts"}, args...), nil, d, &out, &errOut)
		if st.stopped != starts {
			t.Errorf("%d launches, %d stops", starts, st.stopped)
		}
		return starts, specs, code
	}

	starts, specs, code := runs("-project", "scenarios")
	want := []string{filepath.Join("generated", "todoWebApp", "a-P1.spec.gen.ts"), filepath.Join("generated", "todoWebApp", "b-P1.spec.gen.ts")}
	if code != 0 || starts != 2 || !slices.Equal(specs, want) {
		t.Fatalf("scenarios: exit %d, %d launches, specs %v; want 0, 2, %v", code, starts, specs, want)
	}
	raw, err := os.ReadFile(results)
	if err != nil {
		t.Fatal(err)
	}
	var merged []map[string]any
	if err := json.Unmarshal(raw, &merged); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range merged {
		ids = append(ids, r["scenario"].(string))
	}
	if !slices.Equal(ids, []string{"a-P1", "b-P1", "older-P1"}) {
		t.Errorf("merged index %v, want a-P1, b-P1 and the earlier older-P1", ids)
	}
	if merged[0]["videoRef"] != "runs/0/v.webm" {
		t.Errorf("a run's artifact ref %v, want it relative to the config's output (runs/0/v.webm)", merged[0]["videoRef"])
	}

	if starts, specs, _ = runs("-grep", `(?:^|\s)b-P1 — `); starts != 1 || len(specs) != 1 || filepath.Base(specs[0]) != "b-P1.spec.gen.ts" {
		t.Errorf("grep b-P1: %d launches of %v, want b-P1's alone", starts, specs)
	}
	if starts, specs, _ = runs("-project", "surface"); starts != 1 || filepath.Base(specs[0]) != surfaceSpec {
		t.Errorf("project surface: %d launches of %v, want the surface check alone", starts, specs)
	}
}

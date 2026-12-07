package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The per-spec runs: each generated spec under the config's directory runs against an app launched for
// it alone (run), and the verdict indexes of the runs are merged into the config's own.

// surfaceSpec is the generated surface check's file: the Playwright project "surface" runs it alone, and
// "scenarios" runs every other spec (the generated config's projects).
const surfaceSpec = "surface.spec.gen.ts"

// specTitle is a test declaration's title in a generated spec: test('<title>', …) or test.skip(…).
var specTitle = regexp.MustCompile(`(?m)^test(?:\.skip)?\('((?:[^'\\]|\\.)*)'`)

// specUnits is the generated specs of o's config directory a run takes, one launch each, relative to the
// directory Playwright runs in and in name order: those of o's project (surface: the surface check;
// scenarios: every other spec), and, with a grep, only those declaring a test whose title it matches.
// None (the directory holds no generated spec, or cannot be read) runs everything in one launch.
func specUnits(o options) []string {
	dir := filepath.Dir(o.config)
	specs, err := filepath.Glob(filepath.Join(o.dir, dir, "*.spec.gen.ts"))
	if err != nil {
		return nil
	}
	slices.Sort(specs)
	grep, err := regexp.Compile(o.grep)
	if err != nil {
		grep = nil // a pattern Go cannot read is Playwright's to apply
	}
	var out []string
	for _, path := range specs {
		if inProject(o.project, filepath.Base(path)) && (o.grep == "" || grep == nil || declaresMatch(path, grep)) {
			out = append(out, filepath.Join(dir, filepath.Base(path)))
		}
	}
	return out
}

// inProject: spec file base belongs to the generated config's Playwright project ("" is every project).
func inProject(project, base string) bool {
	switch project {
	case "surface":
		return base == surfaceSpec
	case "scenarios":
		return base != surfaceSpec
	}
	return true
}

// declaresMatch: the spec declares a test whose title grep matches.
func declaresMatch(path string, grep *regexp.Regexp) bool {
	src, err := os.ReadFile(path) // #nosec G304 -- a generated spec of the app under test
	if err != nil {
		return true // unreadable: Playwright decides
	}
	for _, m := range specTitle.FindAllStringSubmatch(string(src), -1) {
		if grep.MatchString(strings.ReplaceAll(m[1], `\'`, `'`)) {
			return true
		}
	}
	return false
}

// configOutputDir is the generated config's outputDir (outputDir: '<path>', relative to the config), where
// its reporter keeps results.json; the config's directory's test-results when it names none.
var configOutputDir = regexp.MustCompile(`outputDir:\s*'([^']+)'`)

// resultsIndex merges the runs' verdict indexes (the generated reporter's results.json) into the
// config's: a scenario's latest verdict wins, every other recorded verdict stays.
type resultsIndex struct {
	dir     string // the config's output directory
	entries map[string]map[string]any
}

func newResultsIndex(o options) *resultsIndex {
	config := filepath.Join(o.dir, o.config)
	out := filepath.Join(filepath.Dir(config), "test-results")
	if src, err := os.ReadFile(config); err == nil { // #nosec G304 -- the app's generated config
		if m := configOutputDir.FindSubmatch(src); m != nil {
			out = filepath.Join(filepath.Dir(config), string(m[1]))
		}
	}
	if abs, err := filepath.Abs(out); err == nil {
		out = abs
	}
	idx := &resultsIndex{dir: out, entries: map[string]map[string]any{}}
	_ = idx.load(filepath.Join(out, "results.json"), "")
	return idx
}

// runDir is run i's own output directory, under the config's.
func (x *resultsIndex) runDir(i int) string {
	return filepath.Join(x.dir, "runs", strconv.Itoa(i))
}

// merge reads run directory out's index, its artifact references made relative to the config's.
func (x *resultsIndex) merge(out string) error {
	rel, err := filepath.Rel(x.dir, out)
	if err != nil {
		return err
	}
	err = x.load(filepath.Join(out, "results.json"), rel)
	if errors.Is(err, os.ErrNotExist) {
		return nil // a run with no scenario of its own (a skipped spec's surface, no test matched)
	}
	return err
}

func (x *resultsIndex) load(path, prefix string) error {
	raw, err := os.ReadFile(path) // #nosec G304 G703 -- the reporter's own index under the config's output directory
	if err != nil {
		return err
	}
	var rs []map[string]any
	if err := json.Unmarshal(raw, &rs); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, r := range rs {
		id, _ := r["scenario"].(string)
		for _, ref := range []string{"videoRef", "traceRef"} {
			if s, ok := r[ref].(string); ok && prefix != "" {
				r[ref] = filepath.ToSlash(filepath.Join(prefix, s))
			}
		}
		x.entries[id] = r
	}
	return nil
}

// write is the merged index, in scenario order, at the config's results.json.
func (x *resultsIndex) write() error {
	ids := make([]string, 0, len(x.entries))
	for id := range x.entries {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, x.entries[id])
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(x.dir, 0o750); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(x.dir, "results.json"), append(b, '\n'), 0o600)
}

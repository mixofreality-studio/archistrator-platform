// Command testplan-baseline runs the test-plan obligation engine over archived bench runs and prints a
// markdown table: per run and contract, the obligations by family, the existential findings by family
// (Unsatisfiable at ContractScope), and
// whether a witness plan exists. It is a measurement; nothing here tunes the engine.
//
// Usage:
//
//	testplan-baseline -archives <dir> -list <archives.txt> [-trim <outdir>]
//
// The list holds one run per line: "<ledger id> <runId> [halt]" ('#' starts a comment). Each archive's
// project.json (harvest/project.json, else state-repo/.aiarch/state/project.json) is read and never
// rewritten. In memory, at the JSON level and before decoding, the command:
//
//   - trims the document to the design slots the engine reads: slots mission (0), glossary (1),
//     coreUseCases (4) and systemDesign (5), serviceContracts, and phaseArtifacts.{srs,uiDesign}; plan
//     bindings of any older shape (testPlan, acceptancePlan, ...) are dropped, as is all run state;
//   - deletes the stale node field linkedCompId everywhere, which the strict codec now refuses;
//   - passes the result through migrate.StripObservations (objectNode, inState, anchor).
//
// A run that still does not decode is reported as one row, "decode error: <reason>". With -trim, the
// trimmed, stripped document of each run marked "halt" is written to <outdir>/runNNN.json: the committed
// halt fixtures CI loads, since the archives are not readable there.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan/migrate"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func say(w io.Writer, format string, a ...any) {
	_, _ = fmt.Fprintf(w, format+"\n", a...)
}

// designSlotKinds are the slot kind ordinals kept: mission, glossary, coreUseCases, systemDesign.
var designSlotKinds = []int{0, 1, 4, 5}

type entry struct {
	id, runID string
	halt      bool
}

func readList(path string) ([]entry, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is the operator's own command-line argument
	if err != nil {
		return nil, err
	}
	var out []entry
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || len(f) > 3 || (len(f) == 3 && f[2] != "halt") {
			return nil, fmt.Errorf("list line %q: want \"<id> <runId> [halt]\"", line)
		}
		out = append(out, entry{id: f[0], runID: f[1], halt: len(f) == 3})
	}
	return out, nil
}

func readProject(dir string) ([]byte, error) {
	for _, rel := range []string{"harvest/project.json", "state-repo/.aiarch/state/project.json"} {
		raw, err := os.ReadFile(filepath.Join(dir, rel)) //nolint:gosec // dir is the operator's own command-line argument
		if err == nil {
			return raw, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("no project.json under %s", dir)
}

// trim reduces a raw project document to the design slots and deletes linkedCompId, at the JSON level.
func trim(raw []byte) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	out := map[string]any{}
	for _, k := range []string{"id", "serviceContracts"} {
		if v, ok := doc[k]; ok {
			out[k] = v
		}
	}
	if err := keep(out, doc, "slots", designSlots); err != nil {
		return nil, err
	}
	if err := keep(out, doc, "phaseArtifacts", designArtifacts); err != nil {
		return nil, err
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	dropKey(tree, "linkedCompId")
	return json.Marshal(tree)
}

// keep copies doc[key], reduced by f, into out when the document has it.
func keep(out map[string]any, doc map[string]json.RawMessage, key string, f func(json.RawMessage) (any, error)) error {
	v, ok := doc[key]
	if !ok {
		return nil
	}
	kept, err := f(v)
	if err != nil {
		return err
	}
	out[key] = kept
	return nil
}

func designSlots(raw json.RawMessage) (any, error) {
	var slots map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &slots); err != nil {
		return nil, fmt.Errorf("slots: %w", err)
	}
	kept := map[string]map[string]json.RawMessage{}
	for k, s := range slots {
		var kind int
		if err := json.Unmarshal(s["kind"], &kind); err != nil {
			return nil, fmt.Errorf("slot %s kind: %w", k, err)
		}
		if slices.Contains(designSlotKinds, kind) {
			kept[k] = map[string]json.RawMessage{"status": s["status"], "kind": s["kind"], "model": s["model"]}
		}
	}
	return kept, nil
}

func designArtifacts(raw json.RawMessage) (any, error) {
	var pa map[string]json.RawMessage
	if err := json.Unmarshal(raw, &pa); err != nil {
		return nil, fmt.Errorf("phaseArtifacts: %w", err)
	}
	kept := map[string]json.RawMessage{}
	for _, k := range []string{"srs", "uiDesign"} {
		if x, ok := pa[k]; ok {
			kept[k] = x
		}
	}
	return kept, nil
}

func dropKey(v any, key string) {
	switch t := v.(type) {
	case map[string]any:
		delete(t, key)
		for _, c := range t {
			dropKey(c, key)
		}
	case []any:
		for _, c := range t {
			dropKey(c, key)
		}
	}
}

// load is the whole in-memory pipeline: trim, then strip observations.
func load(dir string) ([]byte, error) {
	raw, err := readProject(dir)
	if err != nil {
		return nil, err
	}
	t, err := trim(raw)
	if err != nil {
		return nil, err
	}
	s, _, err := migrate.StripObservations(t)
	if err != nil {
		return nil, err
	}
	return s, nil
}

func famCounts(m map[testplan.Family]int) string {
	if len(m) == 0 {
		return "-"
	}
	fams := make([]string, 0, len(m))
	for f := range m {
		fams = append(fams, string(f))
	}
	slices.Sort(fams)
	parts := make([]string, 0, len(fams))
	for _, f := range fams {
		parts = append(parts, fmt.Sprintf("%s %d", f, m[testplan.Family(f)]))
	}
	return strings.Join(parts, ", ")
}

func short(err error) string {
	s := strings.ReplaceAll(err.Error(), "\n", " ")
	s = strings.ReplaceAll(s, "|", "/")
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("testplan-baseline", flag.ContinueOnError)
	fs.SetOutput(stderr)
	archives := fs.String("archives", "", "directory holding the run-* archives")
	list := fs.String("list", "", "archives.txt")
	trimDir := fs.String("trim", "", "write the halt-marked runs' trimmed, stripped documents here as runNNN.json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *archives == "" || *list == "" {
		say(stderr, "usage: testplan-baseline -archives <dir> -list <archives.txt> [-trim <outdir>]")
		return 2
	}
	entries, err := readList(*list)
	if err == nil {
		err = ensureDir(*trimDir)
	}
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	say(stdout, "| run | contract | obligations by family | gaps by family | witness |")
	say(stdout, "|---|---|---|---|---|")
	for _, e := range entries {
		stripped, err := load(filepath.Join(*archives, e.runID))
		if err != nil {
			say(stdout, "| %s | - | decode error: %s | - | - |", e.id, short(err))
			continue
		}
		if err := writeHalt(*trimDir, e, stripped); err != nil {
			say(stderr, "%v", err)
			return 1
		}
		report(stdout, e.id, stripped)
	}
	return 0
}

// ensureDir creates the -trim directory before any row prints, so a missing one cannot cut the table short.
func ensureDir(dir string) error {
	if dir == "" {
		return nil
	}
	return os.MkdirAll(dir, 0o750)
}

// writeHalt writes a halt-marked run's document to dir/runNNN.json; it does nothing without -trim.
func writeHalt(dir string, e entry, stripped []byte) error {
	if dir == "" || !e.halt {
		return nil
	}
	name := "run" + strings.TrimPrefix(e.id, "RUN-") + ".json"
	return os.WriteFile(filepath.Join(dir, name), append(stripped, '\n'), 0o600)
}

// report prints the table rows of one run's stripped document.
func report(w io.Writer, id string, stripped []byte) {
	p, ok, err := methodcheck.DecodeProject(stripped)
	if err != nil || !ok {
		if err == nil {
			err = errors.New("empty document")
		}
		say(w, "| %s | - | decode error: %s | - | - |", id, short(err))
		return
	}
	keys := make([]string, 0, len(p.ServiceContracts))
	for k := range p.ServiceContracts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if len(keys) == 0 {
		say(w, "| %s | - | no service contracts committed | - | - |", id)
	}
	for _, key := range keys {
		reportContract(w, id, p, key)
	}
}

func reportContract(w io.Writer, id string, p methodcheck.Project, key string) {
	obs, err := testplan.Obligations(p, key)
	if err != nil {
		say(w, "| %s | %s | decode error: Obligations: %s | - | no |", id, key, short(err))
		return
	}
	oc := map[testplan.Family]int{}
	for _, o := range obs {
		oc[o.Family()]++
	}
	gc := map[testplan.Family]int{}
	for _, g := range testplan.Unsatisfiable(p, testplan.ContractScope{Contract: key}) {
		gc[g.Family]++
	}
	wit := "yes"
	if _, err := testplan.Witness(p, key); err != nil {
		wit = "no"
	}
	say(w, "| %s | %s | %s | %s | %s |", id, key, famCounts(oc), famCounts(gc), wit)
}

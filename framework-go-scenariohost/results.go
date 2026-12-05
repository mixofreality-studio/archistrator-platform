package scenariohost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// resultsFile is the index every scenario run leaves behind, one per component
// under ResultsDir(component). Its shape is the scenario-results contract: the
// reader behind the CheckRun record reads nothing else.
const resultsFile = "results.json"

// replayTimeout bounds one flush's replay pass (listing, fetching and
// replaying every new history).
const replayTimeout = 2 * time.Minute

// Status values a ScenarioResult may carry.
const (
	StatusPass = "pass"
	StatusFail = "fail"
	StatusSkip = "skip"
	// StatusTimeout marks a scenario that outlived ScenarioTimeout.
	StatusTimeout = "timeout"
)

// ScenarioResult is one scenario's verdict as written to results.json. The
// JSON field names are the wire contract shared with the methodcheck mirror
// type of the same name and with Playwright's reporter, which writes the same
// shape (with VideoRef / TraceRef) for UI clients.
type ScenarioResult struct {
	Scenario   string `json:"scenario"`
	Status     string `json:"status"` // pass|fail|skip|timeout
	DurationMs int    `json:"durationMs"`
	Stdout     string `json:"stdout,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	VideoRef   string `json:"videoRef,omitempty"`
	TraceRef   string `json:"traceRef,omitempty"`
}

// resultKey is what a verdict is stored under. Several components (facets)
// can share one Go package — one test process — and bind the SAME scenario id,
// so the scenario id alone would let one facet's verdict overwrite another's.
type resultKey struct{ component, scenario string }

// Results collects per-(component, scenario) verdicts and writes one
// results.json per component on flush. It is embedded in Host so a Host
// records and flushes directly; a zero value is ready to use.
type Results struct {
	mu       sync.Mutex
	entries  map[resultKey]ScenarioResult
	declared map[string]bool // the package's components (Main); a verdict for another fails the flush
	windows  map[resultKey]window
	// replayFailed holds the replay gate's failures per scenario (replay.go):
	// they override the recorded verdict at every flush, so a re-run that
	// passes cannot wash a non-deterministic history out.
	replayFailed map[resultKey][]string
}

// Record stores r under (component, r.Scenario), replacing an earlier verdict
// for the same pair (a re-run supersedes, it does not duplicate).
func (h *Host) Record(component string, r ScenarioResult) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries == nil {
		h.entries = map[resultKey]ScenarioResult{}
	}
	h.entries[resultKey{component, r.Scenario}] = r
}

// ran records the wall-clock window (component, scenario) last ran in; the
// replay gate attributes a workflow execution to the scenario whose window
// holds its start.
func (h *Host) ran(component, scenario string, w window) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.windows == nil {
		h.windows = map[resultKey]window{}
	}
	h.windows[resultKey{component, scenario}] = w
}

// scenarioAt is the scenario whose run window holds t.
func (h *Host) scenarioAt(t time.Time) (resultKey, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, w := range h.windows {
		if !t.Before(w.start) && !t.After(w.end) {
			return k, true
		}
	}
	return resultKey{}, false
}

// failReplay marks (component, scenario) failed by the replay gate with msg.
func (h *Host) failReplay(k resultKey, msg string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.replayFailed == nil {
		h.replayFailed = map[resultKey][]string{}
	}
	h.replayFailed[k] = append(h.replayFailed[k], msg)
}

// declare names the components whose generated scenarios live in the package
// (Main's arguments). Once any is declared, a verdict recorded under a component
// the package did not declare fails the flush, as a verdict with no component
// does: it belongs to no index this package writes.
func (h *Host) declare(components ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.declared == nil {
		h.declared = map[string]bool{}
	}
	for _, c := range components {
		h.declared[c] = true
	}
}

// ResultsDir is component's results directory, ResultsRoot/<component>/: the
// one tree its results.json (and, for a UI client, its videos and traces)
// lands in.
func (h *Host) ResultsDir(component string) string {
	return filepath.Join(h.ResultsRoot, component)
}

// Flush first runs the replay gate (replay.go) when the host has one, then
// writes ResultsDir(c)/results.json for every component c that recorded a
// verdict in this process: that component's verdicts, sorted by scenario id,
// as an indented JSON array, merged by scenario id into any index already there
// (a subset run keeps the other scenarios' verdicts; delete the directory for a
// fresh index). A component none of whose scenarios ran — a
// `go test -run` that selects no TestScenario_ (make method-check), or a
// component that projects no scenario at all — gets NO index: its last
// recorded index stays as it was, and a component with no index at all is
// what record-check-run refuses (a component that projects zero scenarios is
// a model defect CONTRACT-OP-REACHED reports, never "nothing to test"). A scenario
// the replay gate failed is written as a fail whose Stderr names each history
// that did not replay. A verdict recorded without a component, or under a
// component the package did not declare, fails the flush before anything is
// written: it belongs to no index. The error joins the replay failures this
// flush found (each is reported by one flush only) with any write failure.
func (h *Host) Flush() error {
	ctx, cancel := context.WithTimeout(context.Background(), replayTimeout)
	defer cancel()
	replayErr := h.replayHistories(ctx)
	return errors.Join(replayErr, h.writeIndexes())
}

// writeIndexes writes every component's results.json (Flush).
func (h *Host) writeIndexes() error {
	byComponent, orphan, undeclared := h.verdictsByComponent()
	if len(orphan) > 0 {
		sort.Strings(orphan)
		return fmt.Errorf("scenariohost: verdicts recorded with no component: %s", strings.Join(orphan, ", "))
	}
	if len(undeclared) > 0 {
		sort.Strings(undeclared)
		return fmt.Errorf("scenariohost: verdicts recorded under a component the package does not test: %s", strings.Join(undeclared, ", "))
	}

	components := make([]string, 0, len(byComponent))
	for c := range byComponent {
		components = append(components, c)
	}
	sort.Strings(components)
	for _, c := range components {
		if err := h.writeIndex(c, byComponent[c]); err != nil {
			return err
		}
	}
	return nil
}

// verdictsByComponent groups the verdicts by component — a replay-failed
// scenario turned into a fail carrying the replay findings — and names the
// scenarios recorded with no component and those recorded under a component
// the package did not declare (component/scenario).
func (h *Host) verdictsByComponent() (byComponent map[string][]ScenarioResult, orphan, undeclared []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	byComponent = map[string][]ScenarioResult{}
	for k, r := range h.entries {
		if k.component == "" {
			orphan = append(orphan, k.scenario)
			continue
		}
		if len(h.declared) > 0 && !h.declared[k.component] {
			undeclared = append(undeclared, k.component+"/"+k.scenario)
			continue
		}
		if msgs := h.replayFailed[k]; len(msgs) > 0 {
			r.Status = StatusFail
			r.Stderr = strings.Join(append(nonEmpty(r.Stderr), msgs...), "\n")
		}
		byComponent[k.component] = append(byComponent[k.component], r)
	}
	return byComponent, orphan, undeclared
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// writeIndex merges one component's verdicts into its results.json by
// scenario id — this process's verdicts replace the prior index's entry for the
// same scenario, every other prior entry survives — and writes the result
// sorted by scenario id. A subset run therefore never wipes the verdicts of the
// scenarios it did not run; a caller that wants a fresh index deletes
// test-results/<component>/ first.
func (h *Host) writeIndex(component string, verdicts []ScenarioResult) error {
	dir := h.ResultsDir(component)
	path := filepath.Join(dir, resultsFile)
	merged := map[string]ScenarioResult{}
	// #nosec G304 -- path is the host's own ResultsRoot/<component>/results.json: a fixed file name under the results directory this process writes.
	prior, err := os.ReadFile(path)
	switch {
	case err == nil:
		var old []ScenarioResult
		if err := json.Unmarshal(prior, &old); err != nil {
			return fmt.Errorf("scenariohost: read prior %s: %w", path, err)
		}
		for _, r := range old {
			merged[r.Scenario] = r
		}
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("scenariohost: read prior %s: %w", path, err)
	}
	for _, r := range verdicts {
		merged[r.Scenario] = r
	}
	out := make([]ScenarioResult, 0, len(merged))
	for _, r := range merged {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Scenario < out[j].Scenario })
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("scenariohost: encode %s results: %w", component, err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("scenariohost: mkdir %s: %w", dir, err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("scenariohost: write %s: %w", path, err)
	}
	return nil
}

// ScenarioTimeout is the per-scenario cap (env AIARCH_SCENARIO_TIMEOUT, a Go
// duration; default 15m). A scenario that outlives it is recorded as timeout and
// the process exits, so one hung scenario can never hang a job.
func ScenarioTimeout() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("AIARCH_SCENARIO_TIMEOUT")); err == nil && d > 0 {
		return d
	}
	return 15 * time.Minute
}

// RunScenario runs fn as the sub-test named id and records its verdict under
// (component, id) — component is the contract the scenario was projected for,
// one of the package's facets when several share it (a verdict with no
// component fails the next Flush):
// pass, fail or skip (a skip after a failure stays a fail, as in `go test`),
// plus the wall-clock duration. A panic inside fn is recorded as a fail and
// re-raised so the testing package reports it as usual. The run's window is
// kept too: the replay gate attributes every workflow execution started in it
// to this scenario.
//
// The sub-test's own log (t.Log, the failure message) is NOT captured here:
// the testing package offers no in-process hook on a test's log stream, so
// Stdout / Stderr stay empty (but for the replay gate's findings) and the
// venue's raw `go test -json` stream, which is uploaded next to results.json,
// carries that text.
//
// Every git repository the host keeps is reset to its seed (main at the initial
// commit, no other branch) before fn runs, so what one scenario arranged or wrote
// is never the next scenario's starting state.
//
// Every scenario also runs on a Postgres database of its own (PostgresDatabase),
// empty when fn starts and dropped when the scenario ends; PostgresDSN names it
// meanwhile, so components composed and resources written inside fn use it. Under
// -short there is no Postgres: PostgresDSN is unchanged and no scenario is
// skipped for it.
//
// A scenario still running after ScenarioTimeout() is recorded as timeout, the
// verdicts of this process are flushed (the replay gate is skipped), and the
// process exits with code 1: a hung scenario cannot be interrupted in-process.
func (h *Host) RunScenario(t *testing.T, component, id string, fn func(t *testing.T)) {
	t.Helper()
	t.Run(id, func(t *testing.T) {
		if err := h.resetGitRepos(); err != nil {
			t.Fatalf("scenariohost: %v", err)
		}
		if h.PostgresURL != "" {
			h.followLaunch(t, h.postgresDatabase(t))
		}
		start := time.Now()
		limit := ScenarioTimeout()
		timer := time.AfterFunc(limit, func() {
			h.Record(component, ScenarioResult{Scenario: id, Status: StatusTimeout,
				DurationMs: int(time.Since(start) / time.Millisecond),
				Stderr:     fmt.Sprintf("scenario exceeded %s", limit)})
			_ = h.writeIndexes()
			fmt.Fprintf(os.Stderr, "scenariohost: %s/%s timed out\n", component, id)
			os.Exit(1)
		})
		defer func() {
			panicked := recover()
			h.finishScenario(t, component, id, start, timer, panicked)
		}()
		fn(t)
	})
}

// finishScenario records the verdict of one scenario once it has returned (or
// panicked), then re-raises a panic so the testing package reports it as usual.
func (h *Host) finishScenario(t *testing.T, component, id string, start time.Time, timer *time.Timer, panicked any) {
	if !timer.Stop() {
		// The watchdog already fired: it records the timeout and exits the
		// process, so this scenario must not record a verdict of its own.
		select {}
	}
	r := ScenarioResult{Scenario: id, DurationMs: int(time.Since(start) / time.Millisecond)}
	// The host is shared per process: a scope this scenario leaked would suppress every
	// later scenario's faults, so it is reported here and reset.
	if n := h.resetNonStimulus(); n != 0 {
		t.Errorf("scenariohost: %s/%s left %d non-stimulus scope(s) open (BeginNonStimulus without its end)", component, id, n)
	}
	// Nothing the scenario started outlives it (temporal.go); ending it
	// before the verdict lets a failure to end it fail the scenario.
	if err := h.endScenarioWorkflows(start); err != nil {
		t.Error(err)
	}
	switch {
	case panicked != nil, t.Failed():
		r.Status = StatusFail
	case t.Skipped():
		r.Status = StatusSkip
	default:
		r.Status = StatusPass
	}
	h.Record(component, r)
	h.ran(component, id, window{start: start, end: time.Now()})
	if panicked != nil {
		panic(panicked)
	}
}

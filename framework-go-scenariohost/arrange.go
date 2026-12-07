package scenariohost

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The arrange primitives (first-pass-correctness design W2, ruling 10): the
// two typed setup actions a declarative test binding may use besides a
// contract call - move the clock, make the next call of an operation fail.
// State is never loaded into a resource directly: setup reaches it only through
// real contract calls. An agent never writes this code; a generated test calls
// these with the values of a schema-complete ArrangeCall record.

// arrangeState is the mutable part of the host the primitives share: the test
// clock's offset and the registered one-shot faults.
type arrangeState struct {
	mu          sync.Mutex
	clockOffset time.Duration
	faults      []fault
	nextFaultID int
	// nonStimulus counts the open non-stimulus scopes (BeginNonStimulus); a fault is
	// taken only while it is 0.
	nonStimulus atomic.Int64
}

// fault is one registered one-shot failure, owned by the test that registered it.
type fault struct {
	id                       int
	component, op, errorCode string
}

// Clock is the time source generated components read in a scenario: real time
// plus whatever the scenario advanced it by (AdvanceClock). It satisfies
// framework-go/utilities/security.Clock and any other Now() time source.
type Clock interface{ Now() time.Time }

// Now is the host clock's reading: real time shifted by every AdvanceClock the
// running scenario made.
func (h *Host) Now() time.Time {
	h.arrange.mu.Lock()
	defer h.arrange.mu.Unlock()
	return time.Now().Add(h.arrange.clockOffset)
}

// Clock is the host clock as a time source a generated component takes.
func (h *Host) Clock() Clock { return h }

// AdvanceClock moves the host clock forward by d for the rest of t. The shift
// is undone when t ends, so the next scenario of the process starts at real
// time. A negative d fails t: a scenario moves time forward, never back.
//
// Only the host clock moves. The Temporal dev server the host boots runs in
// real time (the Go SDK's dev-server wrapper has no time-skipping mode), so a
// workflow timer is not fired by this call; what a scenario can age is whatever
// reads Host.Now - the RA contexts the generated constructors build.
func (h *Host) AdvanceClock(t *testing.T, d time.Duration) {
	t.Helper()
	undo, err := h.advanceClock(d)
	if err != nil {
		t.Fatalf("scenariohost: AdvanceClock: %v", err)
	}
	t.Cleanup(undo)
}

// advanceClock is AdvanceClock without a testing.T (the arrange server's core): it moves the host
// clock forward by d and returns what undoes the shift. A negative d is refused.
func (h *Host) advanceClock(d time.Duration) (undo func(), err error) {
	if d < 0 {
		return nil, fmt.Errorf("negative duration %v", d)
	}
	h.arrange.mu.Lock()
	h.arrange.clockOffset += d
	h.arrange.mu.Unlock()
	return func() {
		h.arrange.mu.Lock()
		h.arrange.clockOffset -= d
		h.arrange.mu.Unlock()
	}, nil
}

// FailNext registers a one-shot fault: the next call of component's op fails
// with errorCode. Faults on one (component, op) fire in registration order, one
// per call.
//
// A fault is honoured only where a seam asks TakeFault: the fault wrappers of
// the generated scenariocompose package (every Manager built by New<Iface>, and
// every ResourceAccess and Utility built by New<Iface> or handed to a Manager's
// activity worker), and, over HTTP, the web Managers of faults.gen.go. An Engine
// has no seam (a failNext on it is no legal Env step: PRE), and neither does Workflows().
//
// A failNext is consumed only by the stimulus: setup calls and probes run in the
// non-stimulus scope (BeginNonStimulus), where TakeFault leaves it pending. A fault
// nothing took by the time t ends FAILS t, naming the component, the
// operation and the error code: either the harness has no seam there or the
// path the scenario drove never reached it. It is still dropped, so it cannot
// leak into the next scenario.
func (h *Host) FailNext(t *testing.T, component, op, errorCode string) {
	t.Helper()
	undo, err := h.failNext(component, op, errorCode)
	if err != nil {
		t.Fatalf("scenariohost: FailNext: %v", err)
	}
	t.Cleanup(func() {
		if undo() {
			t.Errorf("scenariohost: failNext %s.%s (%s) was arranged but no call took it: the harness has no fault seam there, the path never reached it, or a setup/probe scope was open and suppressed the take", component, op, errorCode)
		}
	})
}

// failNext is FailNext without a testing.T (the arrange server's core): it registers the fault and
// returns what drops it. The returned func reports whether the fault was still pending, that is,
// whether no call took it.
func (h *Host) failNext(component, op, errorCode string) (drop func() (pending bool), err error) {
	if component == "" || op == "" || errorCode == "" {
		return nil, fmt.Errorf("needs a component, an operation and an error code (got %q, %q, %q)", component, op, errorCode)
	}
	h.arrange.mu.Lock()
	h.arrange.nextFaultID++
	id := h.arrange.nextFaultID
	h.arrange.faults = append(h.arrange.faults, fault{id: id, component: component, op: op, errorCode: errorCode})
	h.arrange.mu.Unlock()
	return func() bool {
		h.arrange.mu.Lock()
		defer h.arrange.mu.Unlock()
		n := len(h.arrange.faults)
		h.arrange.faults = slices.DeleteFunc(h.arrange.faults, func(f fault) bool { return f.id == id })
		return len(h.arrange.faults) < n
	}, nil
}

// TakeFault consumes the oldest fault registered for (component, op) and
// returns its error code; ok is false when none is pending. It is the half of
// FailNext a fault seam calls before each operation: scenariocompose's Manager,
// ResourceAccess and Utility wrappers, and over HTTP the faults.gen.go of the web
// Managers (GET /faults/take). An Engine has no seam. A fault no seam takes
// fails the test that arranged it.
//
// A failNext is consumed only by the stimulus. While a non-stimulus scope is open
// (BeginNonStimulus: every generated setup contractCall and every probe closure
// opens one) TakeFault returns ("", false) and leaves the fault pending.
//
// Async caveat, both directions: async work a setup call started that runs after its
// scope closed still sees faults; and a probe or setup scope that is open while the
// stimulus's own async work asks TakeFault suppresses that take.
//
// Known exception: browser MCP-tool and page-navigation probes are not scoped, so
// they can consume a fault on the exact top-level operation they read.
func (h *Host) TakeFault(component, op string) (errorCode string, ok bool) {
	if h.arrange.nonStimulus.Load() > 0 {
		return "", false
	}
	h.arrange.mu.Lock()
	defer h.arrange.mu.Unlock()
	i := slices.IndexFunc(h.arrange.faults, func(f fault) bool { return f.component == component && f.op == op })
	if i < 0 {
		return "", false
	}
	errorCode = h.arrange.faults[i].errorCode
	h.arrange.faults = slices.Delete(h.arrange.faults, i, i+1)
	return errorCode, true
}

// BeginNonStimulus opens a non-stimulus scope and returns the func that closes it.
// While any scope is open TakeFault consumes nothing, so a setup call or a probe can
// never swallow the fault armed for the stimulus. Scopes nest (an atomic counter, safe
// for concurrent use); end is idempotent, so calling it twice closes the scope once.
// A scenario that leaves a scope open is reported against itself and the counter is
// reset when it finishes (finishScenario), because the host is shared by every
// scenario of the process.
func (h *Host) BeginNonStimulus() (end func()) {
	h.arrange.nonStimulus.Add(1)
	var once sync.Once
	return func() { once.Do(func() { h.arrange.nonStimulus.Add(-1) }) }
}

// resetNonStimulus zeroes the scope counter, returning how many scopes were still open.
func (h *Host) resetNonStimulus() int64 { return h.arrange.nonStimulus.Swap(0) }

package scenariohost

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The clock is the host's, not the process's: a scenario that advances it
// moves every generated RA context that reads Host.Now, and the advance is
// undone when the scenario ends so the next scenario starts at real time.
func TestAdvanceClock_ShiftsRAClock(t *testing.T) {
	h := &Host{}
	const d = 36 * time.Hour

	t.Run("scenario", func(t *testing.T) {
		before := time.Now()
		h.AdvanceClock(t, d)
		got := h.Clock().Now()
		if shift := got.Sub(before); shift < d || shift > d+time.Minute {
			t.Fatalf("clock shifted by %v, want about %v", shift, d)
		}
		h.AdvanceClock(t, time.Hour)
		if shift := h.Now().Sub(before); shift < d+time.Hour {
			t.Fatalf("a second advance must accumulate, shifted by %v", shift)
		}
	})

	if shift := time.Until(h.Now()); shift > time.Minute || shift < -time.Minute {
		t.Errorf("the advance outlived its scenario: clock is %v from real time", shift)
	}
}

func TestAdvanceClock_RefusesNegative(t *testing.T) {
	if os.Getenv("AIARCH_SUBPROCESS") == "advance-negative" {
		(&Host{}).AdvanceClock(t, -time.Second)
		return
	}
	out := runSubprocess(t, "TestAdvanceClock_RefusesNegative", "advance-negative")
	if !strings.Contains(out, "negative") {
		t.Errorf("a negative advance must fail the test naming it, got:\n%s", out)
	}
}

func TestFailNext_OneShot(t *testing.T) {
	h := &Host{}

	t.Run("scenario", func(t *testing.T) {
		h.FailNext(t, "todoManager", "AddTodo", "unavailable")
		if code, ok := h.TakeFault("todoManager", "AddTodo"); !ok || code != "unavailable" {
			t.Fatalf("first call: TakeFault = %q, %v; want unavailable, true", code, ok)
		}
		if code, ok := h.TakeFault("todoManager", "AddTodo"); ok {
			t.Fatalf("a fault is one-shot, but the second call also got %q", code)
		}
	})

	t.Run("only the named operation", func(t *testing.T) {
		h.FailNext(t, "todoManager", "AddTodo", "unavailable")
		if _, ok := h.TakeFault("todoManager", "ListTodos"); ok {
			t.Error("a fault registered for AddTodo fired on ListTodos")
		}
		if _, ok := h.TakeFault("otherManager", "AddTodo"); ok {
			t.Error("a fault registered for todoManager fired on otherManager")
		}
		// Take it, so the scenario ends with nothing unconsumed.
		if _, ok := h.TakeFault("todoManager", "AddTodo"); !ok {
			t.Error("the fault registered for AddTodo was not there to take")
		}
	})

	t.Run("queued faults fire in order", func(t *testing.T) {
		h.FailNext(t, "c", "o", "first")
		h.FailNext(t, "c", "o", "second")
		for _, want := range []string{"first", "second"} {
			if code, ok := h.TakeFault("c", "o"); !ok || code != want {
				t.Fatalf("TakeFault = %q, %v; want %q", code, ok, want)
			}
		}
	})

	// An unconsumed fault must not leak into the next scenario.
	if code, ok := h.TakeFault("todoManager", "AddTodo"); ok {
		t.Errorf("an unconsumed fault outlived its scenario: %q", code)
	}
}

func TestFailNext_RefusesIncomplete(t *testing.T) {
	if os.Getenv("AIARCH_SUBPROCESS") == "failnext-empty" {
		(&Host{}).FailNext(t, "c", "", "boom")
		return
	}
	out := runSubprocess(t, "TestFailNext_RefusesIncomplete", "failnext-empty")
	if !strings.Contains(out, "FailNext") {
		t.Errorf("an empty operation must fail the test, got:\n%s", out)
	}
}

// A fault nothing took fails the test, naming the component, the operation and that no call took it:
// the arranged failure was never reached, which is not component behaviour.
func TestFailNext_UnconsumedFailsTheTest(t *testing.T) {
	if os.Getenv("AIARCH_SUBPROCESS") == "failnext-unconsumed" {
		(&Host{}).FailNext(t, "todoListAccess", "AppendTodo", "Infrastructure")
		return
	}
	out := runSubprocess(t, "TestFailNext_UnconsumedFailsTheTest", "failnext-unconsumed")
	for _, want := range []string{"todoListAccess.AppendTodo", "Infrastructure", "no call took it"} {
		if !strings.Contains(out, want) {
			t.Errorf("an unconsumed failNext must fail the test naming %q, got:\n%s", want, out)
		}
	}
}

// A fault a call took is consumed: the test passes and nothing is left pending.
func TestFailNext_ConsumedPasses(t *testing.T) {
	h := &Host{}
	t.Run("scenario", func(t *testing.T) {
		h.FailNext(t, "todoListAccess", "AppendTodo", "Infrastructure")
		if code, ok := h.TakeFault("todoListAccess", "AppendTodo"); !ok || code != "Infrastructure" {
			t.Fatalf("TakeFault = %q, %v; want Infrastructure, true", code, ok)
		}
	})
	// t.Run reports a failed subtest to its parent, so reaching here with t unfailed is the proof.
	if t.Failed() {
		t.Fatal("a consumed failNext failed the test")
	}
}

// A sticky fault (FailEvery) answers every call of its op, not just the next, and is dropped when its
// test ends; a one-shot of the same op armed after it never fires, since faults fire in order.
func TestFailEvery_Sticky(t *testing.T) {
	h := &Host{}
	t.Run("scenario", func(t *testing.T) {
		h.FailEvery(t, "listManager", "RewordTodo", "Refused")
		for i := range 3 {
			if code, ok := h.TakeFault("listManager", "RewordTodo"); !ok || code != "Refused" {
				t.Fatalf("call %d: TakeFault = %q, %v; want Refused, true", i+1, code, ok)
			}
		}
		if _, ok := h.TakeFault("listManager", "AddTodo"); ok {
			t.Error("a sticky fault on RewordTodo failed AddTodo")
		}
	})
	if t.Failed() {
		t.Fatal("a taken FailEvery failed the test")
	}
	if code, ok := h.TakeFault("listManager", "RewordTodo"); ok {
		t.Errorf("a sticky fault outlived its test: %q", code)
	}
}

// A sticky fault no call took fails its test as a one-shot does.
func TestFailEvery_UntakenFailsTheTest(t *testing.T) {
	if os.Getenv("AIARCH_SUBPROCESS") == "failevery-untaken" {
		(&Host{}).FailEvery(t, "listManager", "RewordTodo", "Refused")
		return
	}
	out := runSubprocess(t, "TestFailEvery_UntakenFailsTheTest", "failevery-untaken")
	for _, want := range []string{"failNext every listManager.RewordTodo", "Refused", "no call took it"} {
		if !strings.Contains(out, want) {
			t.Errorf("an untaken FailEvery must fail the test naming %q, got:\n%s", want, out)
		}
	}
}

// In a null-subject run (AIARCH_NULL_OPS set) an untaken fault fails nothing, one-shot or sticky: the
// nulled call cut the path that would take it, and the real run is what proves it aimed. It is still
// dropped at the end of its test.
func TestFailNext_UntakenInANullRunFailsNothing(t *testing.T) {
	t.Setenv(NullOpsEnv, "ListManager.OpenList")
	h := &Host{}
	t.Run("scenario", func(t *testing.T) {
		h.FailNext(t, "todoListAccess", "AppendTodo", "Infrastructure")
		h.FailEvery(t, "listManager", "OpenList", "Refused")
	})
	if t.Failed() {
		t.Fatal("an untaken fault failed a null-subject run")
	}
	if _, ok := h.TakeFault("listManager", "OpenList"); ok {
		t.Error("the untaken fault outlived its test")
	}
}

// runSubprocess re-runs one test of this binary with AIARCH_SUBPROCESS=mode, to
// observe a t.Fatalf that would otherwise fail the observing test.
func runSubprocess(t *testing.T, test, mode string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+test+"$", "-test.v", "-test.short")
	cmd.Env = append(os.Environ(), "AIARCH_SUBPROCESS="+mode)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("subprocess %s passed, want a failure:\n%s", mode, out)
	}
	return string(out)
}

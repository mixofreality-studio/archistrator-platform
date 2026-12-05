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

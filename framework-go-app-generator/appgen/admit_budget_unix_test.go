//go:build unix

package appgen

import (
	"os"
	"slices"
	"syscall"
	"testing"
	"time"
)

// admissionActivityTimeout is the start-to-close timeout of the local activity in which archistrator's
// delivery Manager runs AdmitTier1 (its tier1AdmissionTimeout, internal/manager/delivery: 2 minutes,
// three attempts). The pass never runs inside a workflow task: it is CPU work over every generator, so
// the Manager hands it to a local activity, and that timeout is the deadline a pass must meet.
const admissionActivityTimeout = 2 * time.Minute

// admissionBudget is the CPU time one pass may cost: a quarter of the activity's timeout. A worker is
// shared (other activities, other workflows, the garbage collector) and CI-class cores are slower than
// a developer's, so a pass that costs the whole timeout on an idle machine would time out on a loaded
// one; four times the measured cost is the headroom kept.
const admissionBudget = admissionActivityTimeout / 4

// processCPU is the CPU time (user + system, every thread: the garbage collector's included) the
// process has used.
func processCPU(t *testing.T) time.Duration {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatal(err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// The server rail runs AdmitTier1 as a local activity under admissionActivityTimeout. The test pins
// what one pass of EVERY artifact kind costs against admissionBudget, on the todomvc fixture (the
// largest conformance project) and on archistrator's own project as it is today
// (archistrator.own.project.json under its own appgen.json, the config it is built with).
//
// It measures CPU time, not wall time. The check is pure CPU work, so on an idle worker the two
// agree, but `go test ./...` runs the module's packages in parallel and a wall clock then measures
// the neighbours. todomvc takes the median of three runs per kind (it is cheap); the own project one
// run per kind (a pass costs seconds of CPU, and CPU time hardly varies between runs).
func TestAdmitTier1_UnderActivityBudget(t *testing.T) {
	own, err := os.ReadFile("../testdata/archistrator.own.project.json")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../testdata/archistrator.own.appgen.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   Input
		runs int
	}{
		{"todomvc", fixtureInput(t, "todomvc", "server", false), 3},
		{"archistrator", Input{Project: own, ModulePath: "github.com/mixofreality-studio/archistrator/server", ModuleDir: "server", Config: cfg}, 1},
	}
	for _, c := range cases {
		for _, k := range ArtifactKinds() {
			t.Run(c.name+"/"+string(k), func(t *testing.T) {
				var runs []time.Duration
				for range c.runs {
					before := processCPU(t)
					AdmitTier1(c.in, k)
					runs = append(runs, processCPU(t)-before)
				}
				slices.Sort(runs)
				median := runs[len(runs)/2]
				t.Logf("CPU time: %v", runs)
				if median > admissionBudget {
					t.Fatalf("%v of CPU time is over the %v budget (a quarter of the %v admission activity timeout; runs %v)", median, admissionBudget, admissionActivityTimeout, runs)
				}
			})
		}
	}
}

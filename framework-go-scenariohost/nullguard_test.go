package scenariohost

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A generated scenario package's TestMain (Main, MainWithWorkflows) refuses to run when AIARCH_NULL_OPS
// is set in its environment: a null-subject run only ever sets it per subtest, inside testgen
// -discriminate's batch (TestDiscriminate), whose process carries it empty. A stray export would null
// every scenario's subject and, through NullRun, silence the untaken-fault checks, so a real run would
// pass proving nothing. The batch's own process environment (the variable set empty) still runs.
func TestMain_RefusesAStrayNullOpsExport(t *testing.T) {
	run := func(env string) (string, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^$") // #nosec G204 -- this test binary
		cmd.Env = append(os.Environ(), env)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run(NullOpsEnv + "=ListManager.OpenList")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("with %s exported the package ran (want exit 2), got %v:\n%s", NullOpsEnv, err, out)
	}
	for _, want := range []string{NullOpsEnv + "=ListManager.OpenList", "testgen -discriminate", "unset it"} {
		if !strings.Contains(out, want) {
			t.Errorf("the refusal does not say %q:\n%s", want, out)
		}
	}
	if out, err := run(NullOpsEnv + "="); err != nil {
		t.Errorf("with %s set empty (the batch's process) the package was refused: %v\n%s", NullOpsEnv, err, out)
	}
}

package testgen

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/internal/modsandbox"
)

// The harness compiles (and runs) generated test files in a throwaway module: the real framework-go,
// a stub scenario host (the real one boots Temporal and Postgres; a generated file's assertions do not need
// them) and whatever component stubs the test writes. It runs offline against the module cache.

// stubScenariohost is the part of the scenario host a generated file touches, minus the substrates. Its
// method set mirrors scenariohost's (host.go, callcontext.go, arrange.go); TestGo_TypeChecksAgainstTheRealHost
// holds the two together.
const stubScenariohost = `package scenariohost

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	fwe"github.com/mixofreality-studio/archistrator-platform/framework-go/engine"
	fwm "github.com/mixofreality-studio/archistrator-platform/framework-go/manager"
	fwra "github.com/mixofreality-studio/archistrator-platform/framework-go/resourceaccess"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/utilities/security"
)

type Host struct {
	faults      map[string]string
	nonStimulus atomic.Int32
}

// Last is the host the most recent Start returned, so a test can look at its scope counter afterwards.
var Last *Host

// NonStimulusDepth is the number of open non-stimulus scopes (a stub-only accessor for the leak test).
func (h *Host) NonStimulusDepth() int { return int(h.nonStimulus.Load()) }
type Principal struct {
	Subject    string
	Roles      []string
	OnBehalfOf string
}
type Worker interface{}
type Workflows struct{ Register func(Worker) }

func Start(t *testing.T) *Host                                              { Last = &Host{}; return Last }
func Main(m *testing.M, components ...string)                               { os.Exit(m.Run()) }
func MainWithWorkflows(m *testing.M, wf Workflows, components ...string)    { os.Exit(m.Run()) }
// RunScenario recovers a panic the way the real host does, failing the scenario with it.
func (h *Host) RunScenario(t *testing.T, component, id string, fn func(t *testing.T)) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("scenario %s panicked: %v", id, r)
		}
	}()
	fn(t)
}
func (h *Host) Context(t *testing.T) context.Context                        { return t.Context() }
func (h *Host) PrincipalContext(t *testing.T, p Principal) context.Context {
	return security.WithPrincipal(t.Context(), security.Principal{Kind: security.PrincipalUser, Subject: p.Subject, Roles: p.Roles})
}
func (h *Host) ResourceAccessContextAs(t *testing.T, p Principal, key string) fwra.Context {
	return fwra.Context{Context: h.PrincipalContext(t, p), IdempotencyKey: fwra.IdempotencyKey(key)}
}
func (h *Host) EngineContextAs(t *testing.T, p Principal) fwe.Context {
	return fwe.Context{Context: h.PrincipalContext(t, p)}
}
func (h *Host) ManagerContextAs(t *testing.T, p Principal) fwm.Context {
	return fwm.Context{Context: h.PrincipalContext(t, p)}
}
func (h *Host) ResourceAccessContext(t *testing.T, key string) fwra.Context {
	return fwra.Context{Context: t.Context(), IdempotencyKey: fwra.IdempotencyKey(key)}
}
func (h *Host) EngineContext(t *testing.T) fwe.Context   { return fwe.Context{Context: t.Context()} }
func (h *Host) ManagerContext(t *testing.T) fwm.Context  { return fwm.Context{Context: t.Context()} }
// ProbeCalls mirrors scenariohost.ProbeCalls; the stub's probe deadline is 200ms (STUB_PROBE_DEADLINE
// overrides it), so a test of a hung read does not wait ten seconds.
type ProbeCalls struct{ ctx context.Context }

func (h *Host) ProbeContext(t *testing.T) ProbeCalls {
	d := 200 * time.Millisecond
	if v, err := time.ParseDuration(os.Getenv("STUB_PROBE_DEADLINE")); err == nil {
		d = v
	}
	ctx, cancel := context.WithTimeout(t.Context(), d)
	t.Cleanup(cancel)
	return ProbeCalls{ctx}
}
func (p ProbeCalls) Context(t *testing.T) context.Context { return p.ctx }
func (p ProbeCalls) PrincipalContext(t *testing.T, pr Principal) context.Context {
	return security.WithPrincipal(p.ctx, security.Principal{Kind: security.PrincipalUser, Subject: pr.Subject, Roles: pr.Roles})
}
func (p ProbeCalls) ResourceAccessContext(t *testing.T, key string) fwra.Context {
	return fwra.Context{Context: p.ctx, IdempotencyKey: fwra.IdempotencyKey(key)}
}
func (p ProbeCalls) ResourceAccessContextAs(t *testing.T, pr Principal, key string) fwra.Context {
	return fwra.Context{Context: p.PrincipalContext(t, pr), IdempotencyKey: fwra.IdempotencyKey(key)}
}
func (p ProbeCalls) EngineContext(t *testing.T) fwe.Context { return fwe.Context{Context: p.ctx} }
func (p ProbeCalls) EngineContextAs(t *testing.T, pr Principal) fwe.Context {
	return fwe.Context{Context: p.PrincipalContext(t, pr)}
}
func (p ProbeCalls) ManagerContext(t *testing.T) fwm.Context { return fwm.Context{Context: p.ctx} }
func (p ProbeCalls) ManagerContextAs(t *testing.T, pr Principal) fwm.Context {
	return fwm.Context{Context: p.PrincipalContext(t, pr)}
}
func (h *Host) AdvanceClock(t *testing.T, d time.Duration) {}
func (h *Host) FailNext(t *testing.T, component, op, errorCode string) {
	if h.faults == nil {
		h.faults = map[string]string{}
	}
	h.faults[component+"."+op] = errorCode
}

// BeginNonStimulus opens a non-stimulus scope and returns the function that closes it. Scopes nest.
// The generated tests open one around every setup (arrange) contract call and every probe, and close
// it with a defer so a panic or t.Fatal cannot leak it (the host is one per package process). The stub
// counts them like the real host must: atomically (workers call TakeFault from their own goroutines),
// and end is idempotent.
func (h *Host) BeginNonStimulus() (end func()) {
	h.nonStimulus.Add(1)
	var once sync.Once
	return func() { once.Do(func() { h.nonStimulus.Add(-1) }) }
}

// TakeFault mirrors the real host's: a registered fault is consumed by the first call that asks,
// except while a non-stimulus scope is open, when it answers ("", false) and leaves the fault pending.
//
// A failNext is consumed only by the stimulus, at any depth. The scope is host-wide and covers the
// synchronous span of a setup call or probe only, so it fails in both directions: async work a setup
// call started that runs after the scope closes still sees the fault, and a probe or setup scope open
// while the stimulus's own async work asks TakeFault suppresses that fault. Setup must leave nothing
// running, and a probe must not overlap the stimulus's async work. Exception: a probe that is not a
// route call (an MCP tool call, a page navigation) runs outside the scope's bypass and can consume a
// fault on the exact top-level operation it reads.
func (h *Host) TakeFault(component, op string) (string, bool) {
	if h.nonStimulus.Load() > 0 {
		return "", false
	}
	code, ok := h.faults[component+"."+op]
	delete(h.faults, component+"."+op)
	return code, ok
}
`

// moduleOpts shapes the throwaway module.
type moduleOpts struct {
	mcp      bool // add the MCP SDK
	realHost bool // build against the real scenario host (type-checking only: running it boots Temporal)
}

// writeModule lays out a module example.com/app/server holding the given files (module-relative paths) beside
// the stub scenario host, and returns its root.
func writeModule(t *testing.T, files map[string]string, opts moduleOpts) string {
	t.Helper()
	root := t.TempDir()
	platform, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	const base = modsandbox.PlatformBase
	all := map[string]string{}
	extra := map[string]string{}
	if opts.mcp {
		extra["github.com/modelcontextprotocol/go-sdk"] = "v1.6.1"
	}
	var gomod string
	var sums []byte
	if opts.realHost {
		gomod, sums, err = modsandbox.RealHost(platform, "example.com/app/server", extra)
	} else {
		all["stub/scenariohost/go.mod"] = "module " + base + "framework-go-scenariohost\n\ngo 1.25\n\nrequire " + base + "framework-go v0.0.0\n"
		all["stub/scenariohost/scenariohost.go"] = stubScenariohost
		gomod, sums, err = modsandbox.Render(platform, "example.com/app/server", map[string]string{
			base + "framework-go":              filepath.Join(platform, "framework-go"),
			base + "framework-go-scenariohost": "./stub/scenariohost",
		}, []string{"framework-go-app-generator", "framework-go-mcp-generator"}, extra)
	}
	if err != nil {
		t.Fatal(err)
	}
	all["go.mod"] = gomod
	all["go.sum"] = string(sums)
	maps.Copy(all, files)
	for p, body := range all {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// goIn runs the go tool in root, offline, and returns its combined output.
func goIn(root string, env []string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(modsandbox.Env(), env...)
	raw, err := cmd.CombinedOutput()
	return string(raw), err
}

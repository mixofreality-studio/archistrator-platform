// Command webscenarios runs an app's generated Playwright scenarios under the scenario host (Plan 3
// Task 3.5, design decision D6). It boots the host's substrates (the Temporal dev server, Postgres,
// the git and GitHub doubles), launches the composed app into them through its generated run
// contract, serves the arrange endpoint a browser scenario's advanceClock and failNext
// reach (the app forwards /__scenariohost to it), and runs `npx playwright test` against the launched
// app. Each generated spec of the config's directory runs against an app launched for it alone (the
// environment is reset between scenarios, as each Go scenario runs on a database of its own), under an
// output directory of its own, and the runs' verdicts are merged into the config's results.json; a grep
// or a project launches only the specs it selects. Playwright's own webServer would kill the app with SIGKILL and leak its Postgres container;
// here the app and the host are stopped by their owner, and the run fails (exit 3) naming any
// container or volume it leaves behind.
//
//	go tool webscenarios -C uitests -config generated/<contract>/playwright.config.gen.ts \
//	    [-grep <regexp>] [-project surface] [-module <dir>] [-- extra playwright args]
//
// Flags:
//
//	-C        the directory playwright runs in, where its config and node_modules live (default .)
//	-config   the Playwright config to run, relative to -C (required)
//	-grep     only the tests whose title matches
//	-project  only the Playwright project of that name (for example surface)
//	-module   the app's Go module root, holding .aiarch/state/project.json and appgen.json
//	          (default: the module of the working directory)
//
// The environment is passed to Playwright unchanged (AIARCH_NULL_OPS of a discrimination run,
// AIARCH_SCENARIO_TIMEOUT_MS, ...), plus PLAYWRIGHT_TEST_BASE_URL (the launched app) and, when the
// plan declares principals, AIARCH_DEV_PRINCIPAL: the browser's subject, which is the app's process
// principal (every plan principal is allowlisted beside it). For a surface's test plan that is the
// first in name order; for an acceptance run (-config generated/acceptance/...) it is the principal the
// acceptance plan's fill chooses at its principal/browser hole, and a web spec without one is an error
// naming that hole (planPrincipals).
//
// A plan whose Client is an mcpApp (the System's surface of the config's directory name) runs in the
// harness MCP host: webscenarios serves it in front of the launched app (scenariohost.ServeMCPAppHost)
// and PLAYWRIGHT_TEST_BASE_URL is the host's origin, which forwards the app's own routes; a web or
// machine plan runs against the app directly.
//
// The exit status is Playwright's. A bad invocation is 2, a launch or teardown failure is 1, and a
// leftover container or volume is 3.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/mixofreality-studio/archistrator-platform/framework-go-app-generator/devstack"
	scenariohost "github.com/mixofreality-studio/archistrator-platform/framework-go-scenariohost"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
	"github.com/mixofreality-studio/archistrator-platform/framework-go/testplan"
)

// Exit statuses besides Playwright's own.
const (
	exitFailure  = 1
	exitUsage    = 2
	exitLeftover = 3
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code := run(ctx, os.Args[1:], os.Environ(), realDeps(), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// options is one invocation.
type options struct {
	dir, config, grep, project, module string
	extra                              []string
}

// parseArgs reads the flags; what follows "--" goes to Playwright unchanged.
func parseArgs(args []string, errOut io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("webscenarios", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.StringVar(&o.dir, "C", ".", "the directory playwright runs in")
	fs.StringVar(&o.config, "config", "", "the Playwright config to run, relative to -C")
	fs.StringVar(&o.grep, "grep", "", "only the tests whose title matches")
	fs.StringVar(&o.project, "project", "", "only the Playwright project of that name")
	fs.StringVar(&o.module, "module", "", "the app's Go module root")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.config == "" {
		return o, errors.New("webscenarios: -config is required")
	}
	o.extra = fs.Args()
	return o, nil
}

// stack is a launched app a run drives.
type stack interface {
	// BaseURL is the launched app's origin.
	BaseURL() string
	// Principal is the subject the app runs as ("" when the surface's plan declares none).
	Principal() string
	// Stop ends the app, the arrange server and the host, returning what it could not give back.
	Stop() error
}

// command is the Playwright invocation.
type command struct {
	dir  string
	argv []string
	env  []string
}

// deps is what a run touches outside itself.
type deps struct {
	// start boots the host and launches the app into it.
	start func(ctx context.Context, o options) (stack, error)
	// exec runs a command, returning its exit status.
	exec func(ctx context.Context, c command, stdout, stderr io.Writer) (int, error)
	// inventory lists the docker containers and volumes that exist now.
	inventory func(ctx context.Context) ([]string, error)
}

func realDeps() deps {
	return deps{start: startReal, exec: execReal, inventory: devstack.DockerInventory}
}

// serveHostFunc serves the harness MCP host for an mcpApp surface of the launched app.
type serveHostFunc func(ctx context.Context, app *scenariohost.App, surface string) (*scenariohost.AppHost, error)

// playwrightCommand is the invocation of o against the launched app st, under environ.
func playwrightCommand(o options, st stack, environ []string) command {
	argv := []string{"npx", "playwright", "test", "--config", o.config}
	if o.grep != "" {
		argv = append(argv, "--grep", o.grep)
	}
	if o.project != "" {
		argv = append(argv, "--project", o.project)
	}
	argv = append(argv, o.extra...)
	env := append([]string(nil), environ...)
	env = append(env, "PLAYWRIGHT_TEST_BASE_URL="+st.BaseURL())
	if p := st.Principal(); p != "" {
		env = append(env, "AIARCH_DEV_PRINCIPAL="+p)
	}
	return command{dir: o.dir, argv: argv, env: env}
}

// report writes one line to w; a diagnostic that cannot be written has nowhere else to go.
func report(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format+"\n", args...)
}

// run is one invocation; it returns the exit status.
func run(ctx context.Context, args, environ []string, d deps, stdout, stderr io.Writer) int {
	o, err := parseArgs(args, stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			report(stderr, "%v", err)
		}
		return exitUsage
	}
	// Teardown and the leftover check outlive a cancelled run: an interrupted run must still give
	// its containers back.
	cleanup := context.WithoutCancel(ctx)
	before, err := d.inventory(cleanup)
	if err != nil {
		report(stderr, "webscenarios: docker inventory: %v", err)
		return exitFailure
	}
	units := specUnits(o)
	if len(units) == 0 {
		return leftoverStatus(cleanup, d, before, launchAndRun(ctx, d, o, environ, nil, stdout, stderr), stderr)
	}
	return leftoverStatus(cleanup, d, before, runEach(ctx, d, o, environ, units, stdout, stderr), stderr)
}

// runEach runs each spec against an app launched for it alone, as each Go scenario runs on a database of
// its own (SPEC §5.7: the environment is reset between scenarios): what one scenario wrote is never the
// next one's starting state. Each run writes under its own output directory, so Playwright's clearing of
// it never takes another run's verdicts, and the runs' indexes are merged into the config's. The status
// is the first failing run's.
func runEach(ctx context.Context, d deps, o options, environ, units []string, stdout, stderr io.Writer) int {
	idx := newResultsIndex(o)
	code := 0
	fail := func(c int) {
		if code == 0 {
			code = c
		}
	}
	for i, spec := range units {
		out := idx.runDir(i)
		fail(launchAndRun(ctx, d, o, environ, []string{"--pass-with-no-tests", "--output", out, spec}, stdout, stderr))
		if err := idx.merge(out); err != nil {
			report(stderr, "webscenarios: results of %s: %v", spec, err)
			fail(exitFailure)
		}
	}
	if err := idx.write(); err != nil {
		report(stderr, "webscenarios: results: %v", err)
		fail(exitFailure)
	}
	return code
}

// launchAndRun launches the app, runs Playwright with extra arguments appended, and stops the app: the
// run's exit status.
func launchAndRun(ctx context.Context, d deps, o options, environ, extra []string, stdout, stderr io.Writer) int {
	st, err := d.start(ctx, o)
	if err != nil {
		report(stderr, "webscenarios: launch: %v", err)
		return exitFailure
	}
	c := playwrightCommand(o, st, environ)
	c.argv = append(c.argv, extra...)
	code := playwright(ctx, d, c, stdout, stderr)
	if err := st.Stop(); err != nil {
		report(stderr, "webscenarios: stop: %v", err)
		if code == 0 {
			code = exitFailure
		}
	}
	return code
}

// playwright runs c and returns its exit status; a run that could not start is a failure.
func playwright(ctx context.Context, d deps, c command, stdout, stderr io.Writer) int {
	code, err := d.exec(ctx, c, stdout, stderr)
	if err != nil {
		report(stderr, "webscenarios: playwright: %v", err)
		return exitFailure
	}
	return code
}

// leftoverStatus is the run's exit status once its app is stopped: code, unless the run left a
// container or volume behind (exit 3, naming it), or the docker inventory could not be taken.
func leftoverStatus(ctx context.Context, d deps, before []string, code int, stderr io.Writer) int {
	after, err := d.inventory(ctx)
	if err != nil {
		report(stderr, "webscenarios: docker inventory: %v", err)
		return exitFailure
	}
	if left := devstack.DockerLeftovers(ctx, before, after); len(left) > 0 {
		report(stderr, "webscenarios: the run left behind: %v", left)
		return exitLeftover
	}
	return code
}

// execReal runs c with its output on the given writers; a command that ran and failed is its exit
// status, one that could not run is an error.
func execReal(ctx context.Context, c command, stdout, stderr io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, c.argv[0], c.argv[1:]...) // #nosec G204 -- npx playwright with arguments from the flags
	cmd.Dir = c.dir
	cmd.Env = c.env
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	}
	return 0, err
}

// launched is the real stack: the booted host and the app launched into it.
type launched struct {
	host      *scenariohost.Host
	web       *scenariohost.WebApp
	principal string
}

func (l *launched) BaseURL() string        { return l.web.App.BaseURL }
func (l *launched) Principal() string      { return l.principal }
func (l *launched) App() *scenariohost.App { return l.web.App }

func (l *launched) Stop() error {
	err := l.web.Stop()
	l.host.Close()
	return err
}

// launchFunc boots the host and launches the app at module as principals, the first being the process
// principal; browser is the subject the browser runs as (the first principal's).
type launchFunc func(ctx context.Context, module string, principals []scenariohost.Principal, browser string) (stack, error)

// startReal boots the host and launches the app of the module o names, as the principals of the plan
// o's config belongs to (planPrincipals).
func startReal(ctx context.Context, o options) (stack, error) {
	return startWith(ctx, o, launchReal, scenariohost.ServeMCPAppHost)
}

// appStack is a launched stack that exposes its app, which a harness host fronts.
type appStack interface {
	stack
	App() *scenariohost.App
}

// hostedStack is a launched app fronted by the harness MCP host of its mcpApp surface: the run's
// browser opens the host, which opens the app in a frame and reaches the app's routes through itself.
type hostedStack struct {
	stack
	host *scenariohost.AppHost
}

func (h *hostedStack) BaseURL() string { return h.host.URL }

// Stop closes the host, then stops the app (the host fronts it).
func (h *hostedStack) Stop() error { return errors.Join(h.host.Close(), h.stack.Stop()) }

// mcpAppSurface is the surface id of the MCP App the plan of config belongs to, when the
// module's System says it is one (a facet resolves to its component).
func mcpAppSurface(module, config string) (string, bool, error) {
	raw, err := os.ReadFile(filepath.Join(module, ".aiarch", "state", "project.json")) // #nosec G304 -- the app under test
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	p, ok, err := methodcheck.DecodeProject(raw)
	if err != nil {
		return "", false, fmt.Errorf("project.json: %w", err)
	}
	if !ok {
		return "", false, nil
	}
	id, s, ok := p.ClientSurface(filepath.Base(filepath.Dir(config)))
	return id, ok && s == methodcheck.SurfaceMCPApp, nil
}

// startWith resolves the module and the plan's principals and hands them to launch; for the plan of
// an mcpApp surface it then serves the harness host in front of the launched app.
func startWith(ctx context.Context, o options, launch launchFunc, serve serveHostFunc) (stack, error) {
	module := o.module
	if module == "" {
		var err error
		if module, err = moduleRoot(); err != nil {
			return nil, err
		}
	}
	// The config is relative to the directory playwright runs in.
	config := o.config
	if !filepath.IsAbs(config) {
		config = filepath.Join(o.dir, config)
	}
	principals, browser, err := planPrincipals(module, config)
	if err != nil {
		return nil, err
	}
	surface, isApp, err := mcpAppSurface(module, config)
	if err != nil {
		return nil, err
	}
	st, err := launch(ctx, module, principals, browser)
	if err != nil || !isApp {
		return st, err
	}
	fronted, ok := st.(appStack)
	if !ok {
		return nil, errors.Join(fmt.Errorf("webscenarios: the launched stack exposes no app for the MCP App host of %s", surface), st.Stop())
	}
	host, err := serve(ctx, fronted.App(), surface)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("webscenarios: mcp app host for %s: %w", surface, err), st.Stop())
	}
	return &hostedStack{stack: st, host: host}, nil
}

// launchReal is the production launch: the host's substrates, then the app into them.
func launchReal(ctx context.Context, module string, principals []scenariohost.Principal, browser string) (stack, error) {
	h, err := scenariohost.Boot(ctx)
	if err != nil {
		return nil, err
	}
	web, err := h.LaunchWeb(ctx, module, principals...)
	if err != nil {
		h.Close()
		return nil, err
	}
	return &launched{host: h, web: web, principal: browser}, nil
}

// moduleRoot is the nearest directory at or above the working directory holding a go.mod.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", fmt.Errorf("no go.mod at or above %s: pass -module", dir)
		}
		d = parent
	}
}

// acceptanceSurface is the directory name generated/<name>/ an acceptance run's config lives in.
const acceptanceSurface = "acceptance"

// planPrincipal is one named actor of a plan as project.json carries it.
type planPrincipal struct {
	Subject    string   `json:"subject"`
	Roles      []string `json:"roles"`
	OnBehalfOf string   `json:"onBehalfOf"`
	Intents    []string `json:"intents"`
}

// planPrincipals is the principals a Playwright config's run launches the app as, and the subject
// the browser runs as (<module>/.aiarch/state/project.json). The surface is the config's directory
// name (generated/<surface>/playwright.config.gen.ts).
//
// An acceptance config (generated/acceptance/) takes the acceptance plan's principals and extra subjects
// (phaseArtifacts.acceptancePlan, decoded by testplan.DecodeAcceptancePlan) with the browser's principal
// first: the one every variant's browser hole (testplan.BrowserHole) chooses. The app's process principal
// is the SPA's own identity, because its fetches carry no header, so the principal the browser plays must
// be the first, and one launch serves one: variants choosing different browser principals are an error
// naming them. An acceptance plan with web specs under the config's directory and no browser choice is an
// error naming the hole, and so is a choice of a principal the plan does not declare.
//
// Any other config takes the surface's test plan's principals (phaseArtifacts.testPlan.<surface>),
// in name order, the browser being the first. A model or a plan with none yields none: the app then
// runs as its default principal.
func planPrincipals(module, config string) (principals []scenariohost.Principal, browser string, err error) {
	raw, err := os.ReadFile(filepath.Join(module, ".aiarch", "state", "project.json")) // #nosec G304 -- the app under test
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	var doc struct {
		PhaseArtifacts struct {
			TestPlan map[string]struct {
				Principals map[string]planPrincipal `json:"principals"`
			} `json:"testPlan"`
			AcceptancePlan json.RawMessage `json:"acceptancePlan"`
		} `json:"phaseArtifacts"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, "", fmt.Errorf("project.json: %w", err)
	}
	dir := filepath.Dir(config)
	surface := filepath.Base(dir)
	if surface != acceptanceSurface {
		principals, browser := principalsInOrder(doc.PhaseArtifacts.TestPlan[surface].Principals, "")
		return principals, browser, nil
	}
	return acceptancePrincipals(doc.PhaseArtifacts.AcceptancePlan, webSpecs(dir))
}

// acceptancePrincipals is planPrincipals for an acceptance run over a plan (absent: the model has none)
// whose generated specs include a browser spec when web is set.
func acceptancePrincipals(raw json.RawMessage, web bool) ([]scenariohost.Principal, string, error) {
	rec, err := decodeAcceptance(raw)
	if err != nil {
		return nil, "", err
	}
	first, err := browserPrincipal(rec)
	if err != nil {
		return nil, "", err
	}
	if first == "" && web {
		return nil, "", errors.New("webscenarios: the acceptance specs run in a browser but the acceptance plan answers no variant's " + string(testplan.BrowserHole("<variant>")) + ": one principal owns the browser")
	}
	all := map[string]planPrincipal{}
	for k, p := range rec.Principals {
		all[k] = planPrincipal{Subject: p.Subject, Roles: p.Roles, OnBehalfOf: p.OnBehalfOf, Intents: p.Intents}
	}
	for k, es := range rec.Subjects {
		all[k] = planPrincipal{Subject: es.Subject, Roles: es.Roles}
	}
	if _, ok := all[first]; first != "" && !ok {
		return nil, "", fmt.Errorf("webscenarios: the acceptance plan's browser runs as %q, which is none of its principals", first)
	}
	principals, browser := principalsInOrder(all, first)
	return principals, browser, nil
}

// decodeAcceptance is the recorded acceptance plan (testplan.DecodeAcceptancePlan); an empty one when none
// is recorded.
func decodeAcceptance(raw json.RawMessage) (testplan.TestPlanRecord, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return testplan.TestPlanRecord{}, nil
	}
	rec, err := testplan.DecodeAcceptancePlan(raw)
	if err != nil {
		return rec, fmt.Errorf("webscenarios: %w", err)
	}
	return rec, nil
}

// chosenKey is the principal key a browser hole's choice names ("principal:<key>" or "subject:<key>").
func chosenKey(f testplan.Fill) (string, bool) {
	ch, ok := f.(testplan.Choose)
	if !ok {
		return "", false
	}
	for _, prefix := range []string{"principal:", "subject:"} {
		if k, cut := strings.CutPrefix(string(ch.Option), prefix); cut && k != "" {
			return k, true
		}
	}
	return "", false
}

// browserPrincipal is the principal key every variant's browser hole chooses ("principal:<key>" or
// "subject:<key>"), "" when none is answered. Variants choosing different principals are an error: one
// launch serves one browser identity.
func browserPrincipal(rec testplan.TestPlanRecord) (string, error) {
	byKey := map[string][]string{}
	for id, f := range rec.Holes {
		scn, ok := testplan.BrowserHoleScenario(id)
		if !ok {
			continue
		}
		key, named := chosenKey(f)
		if !named {
			return "", fmt.Errorf("webscenarios: the acceptance plan's %s names no principal", id)
		}
		byKey[key] = append(byKey[key], scn)
	}
	keys := slices.Sorted(maps.Keys(byKey))
	switch len(keys) {
	case 0:
		return "", nil
	case 1:
		return keys[0], nil
	}
	var parts []string
	for _, k := range keys {
		slices.Sort(byKey[k])
		parts = append(parts, k+" ("+strings.Join(byKey[k], ", ")+")")
	}
	return "", fmt.Errorf("webscenarios: the acceptance variants run their browsers as %s, but one launch serves one browser identity", strings.Join(parts, " and "))
}

// principalsInOrder is the principals in name order with the one named first (when set) moved to the
// front, and the first one's subject.
func principalsInOrder(byName map[string]planPrincipal, first string) ([]scenariohost.Principal, string) {
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	if i := slices.Index(names, first); first != "" && i >= 0 {
		names = slices.Insert(slices.Delete(names, i, i+1), 0, first)
	}
	out := make([]scenariohost.Principal, 0, len(names))
	for _, name := range names {
		p := byName[name]
		out = append(out, scenariohost.Principal{Subject: p.Subject, Roles: p.Roles, OnBehalfOf: p.OnBehalfOf, Intents: p.Intents})
	}
	if len(out) == 0 {
		return nil, ""
	}
	return out, out[0].Subject
}

// webSpecs reports whether dir holds a generated Playwright spec.
func webSpecs(dir string) bool {
	specs, err := filepath.Glob(filepath.Join(dir, "*.spec.gen.ts"))
	return err == nil && len(specs) > 0
}

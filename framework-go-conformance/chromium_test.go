//go:build conformance

package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The browser runtime's final-page check and its settle wait, in real Chromium, on both browser surfaces
// of the todomvc fixture (Task 6.10, binding; the emitter's contract since the test-plan redesign's
// Task 6.4): a browser step asserts what its replies show, waits until the page's API calls have settled
// (settled, which never waits on an event stream), then asserts the final page again at rest (atRest).
//
//	(a) the generated scenarios run in real Chromium: a web scenario through the web surface, and an MCP
//	    App scenario inside the harness MCP host;
//	(b) a page that leaves the state its step asserted (it shows Synced, makes one more call, then shows
//	    Reverted) fails the final-page check, with each surface's own runtime, while a page that stays
//	    passes it;
//	(c) an MCP App step settles well within the scenario timeout: the host page's MCP client holds a
//	    standing GET /mcp event stream, which settled ignores (it would never settle otherwise).

// browserPassing is a scenario both surfaces run against the harvested SPA and pass (webPasses).
const browserPassing = "come-back-to-an-intact-list-P1"

// sseProbe is the stream probe's scenario id: a spec the test adds to the MCP App's generated specs.
const sseProbe = "sse-probe"

// sseProbeSpec opens the MCP App in the harness host, as its scenarios do, and waits on settled: it
// counts the GETs accepting text/event-stream the page has open (begun, not finished) when settled
// returns, and requires at least one, so the settle is shown to return with the stream still open.
const sseProbeSpec = `import { test, expect } from '@playwright/test';
import type { Request } from '@playwright/test';
import { installLatency, openApp, settled } from './runtime.gen';

test('sse-probe — settled returns with an event stream open', async ({ page }, testInfo) => {
  testInfo.annotations.push({ type: 'scenario', description: 'sse-probe' });
  const streams = new Set<Request>();
  page.on('request', (r) => {
    if (r.method() === 'GET' && (r.headers()['accept'] ?? '').includes('text/event-stream')) streams.add(r);
  });
  page.on('requestfinished', (r) => streams.delete(r));
  page.on('requestfailed', (r) => streams.delete(r));
  await installLatency(page, 0);
  await openApp(page, '#/');
  await expect.poll(() => streams.size, { timeout: 30_000, message: 'the host opens an event stream' }).toBeGreaterThan(0);
  await settled(page);
  expect(streams.size, 'an event stream is still open when settled returns').toBeGreaterThan(0);
});
`

// leavePage is the synthetic page: it shows Synced at once, then calls /api/ping (answered after a
// short delay) and, when the answer lands, shows what the page's mode says: Reverted for "leave", Synced
// again for "stay".
const leavePage = `<!doctype html>
<html><body>
<p data-testid="status">Synced</p>
<script>
  const mode = new URLSearchParams(location.search).get('mode');
  fetch('/api/ping').then((r) => r.text()).then(() => {
    document.querySelector('[data-testid=status]').textContent = mode === 'leave' ? 'Reverted' : 'Synced';
  });
</script>
</body></html>`

// leaveServer serves the synthetic page and its API.
func leaveServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/page", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(leavePage))
	})
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte("pong"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// leaveSpec is one Playwright spec over the synthetic page, with a surface's generated runtime: the
// step the emitter writes for a browser step whose reply shows Synced (the reply's observation, the
// settle wait, the final page at rest), in real Chromium.
func leaveSpec(surface string) string {
	return fmt.Sprintf(`import { test, expect } from '@playwright/test';
import { atRest, installLatency, settled } from '../generated/%[1]s/runtime.gen';

for (const mode of ['stay', 'leave']) {
  test(%[2]q + ' ' + mode, async ({ page, browserName }) => {
    expect(browserName).toBe('chromium');
    expect(page.context().browser()?.browserType().name()).toBe('chromium');
    await installLatency(page, 0);
    await page.goto(process.env.LEAVE_URL + '/page?mode=' + mode);
    const status = page.getByTestId('status');
    // what the step's reply shows
    await expect(status).toHaveText('Synced');
    // the final page: the step's calls completed, it ends on what its last replies show
    await settled(page);
    await expect(status).toHaveText('Synced', atRest);
  });
}
`, surface, surface)
}

// leaveConfig runs the leave specs alone, in Chromium, reporting as JSON.
const leaveConfig = `import { defineConfig } from '@playwright/test';
export default defineConfig({
  testDir: '.',
  workers: 1,
  timeout: 60000,
  use: { browserName: 'chromium' },
  reporter: [['json', { outputFile: 'leave-results.json' }], ['list']],
});
`

// playwrightVerdicts reads a Playwright JSON report: test title -> status of its last result.
func playwrightVerdicts(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path) // #nosec G304 -- the report this test's run wrote
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Suites []suite `json:"suites"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := map[string]string{}
	var walk func([]suite)
	walk = func(ss []suite) {
		for _, s := range ss {
			for _, spec := range s.Specs {
				for _, test := range spec.Tests {
					if n := len(test.Results); n > 0 {
						out[spec.Title] = test.Results[n-1].Status
					}
				}
			}
			walk(s.Suites)
		}
	}
	walk(report.Suites)
	return out
}

type suite struct {
	Specs []struct {
		Title string `json:"title"`
		Tests []struct {
			Results []struct {
				Status string `json:"status"`
			} `json:"results"`
		} `json:"tests"`
	} `json:"specs"`
	Suites []suite `json:"suites"`
}

// surfaceVerdict runs one generated scenario of surface through the scenario host and returns its
// recorded verdict and how long the run took.
func surfaceVerdict(t *testing.T, ctx context.Context, dir, surface, id string) (string, time.Duration, string) {
	t.Helper()
	start := time.Now()
	out, _ := run(t, ctx, dir, "go", "tool", "webscenarios", "-C", "uitests",
		"-config", "generated/"+surface+"/playwright.config.gen.ts", "-grep", `(?:^|\s)`+id+` — `, "--", "--no-deps")
	took := time.Since(start)
	raw, err := os.ReadFile(filepath.Join(dir, "uitests", "test-results", surface, "results.json")) // #nosec G304 -- the scenario host's own index
	if err != nil {
		t.Fatalf("no verdict recorded for %s %s: %v\n%s", surface, id, err, tail(out))
	}
	var verdicts []struct{ Scenario, Status string }
	if err := json.Unmarshal(raw, &verdicts); err != nil {
		t.Fatal(err)
	}
	for _, v := range verdicts {
		if v.Scenario == id {
			return v.Status, took, out
		}
	}
	t.Fatalf("%s %s recorded no verdict:\n%s", surface, id, tail(out))
	return "", took, out
}

func TestChromium_FinalPageAndMcpAppSettle(t *testing.T) {
	raw, err := Fixture("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	impl, err := FixtureImpl("todomvc")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
	defer cancel()
	if _, err := RunChainOn(ctx, "todomvc", raw, dir, WithImpl(impl)); err != nil {
		t.Fatalf("RunChain (harvested bodies and SPA): %v", err)
	}
	seatUITests(t, ctx, dir)

	// (a) and (c): one generated scenario per surface, in real Chromium against the harvested SPA. The
	// MCP App scenario's steps each wait on settled inside the host, whose MCP client keeps GET /mcp open.
	const timeout = 90 * time.Second
	t.Setenv("AIARCH_SCENARIO_TIMEOUT_MS", fmt.Sprint(timeout.Milliseconds()))
	for _, surface := range []string{webSurface, mcpAppSurfaceKey} {
		t.Run(surface+": a scenario runs in Chromium", func(t *testing.T) {
			spec, err := os.ReadFile(filepath.Join(dir, "uitests", "generated", surface, browserPassing+".spec.gen.ts")) // #nosec G304 -- the tree this test built
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(spec), "await settled(page);") || !strings.Contains(string(spec), ", atRest);") {
				t.Fatalf("the generated %s spec waits on no settle, or asserts no final page at rest:\n%s", surface, spec)
			}
			status, took, out := surfaceVerdict(t, ctx, dir, surface, browserPassing)
			if status != "pass" {
				t.Fatalf("%s %s: verdict %q, want pass:\n%s", surface, browserPassing, status, tail(out))
			}
			if took >= timeout {
				t.Errorf("%s %s took %s, at or past the scenario timeout %s: a step did not settle", surface, browserPassing, took, timeout)
			}
			t.Logf("%s %s passed in %s (timeout %s)", surface, browserPassing, took.Round(time.Second), timeout)
		})
	}

	// (c), the stream: inside the real harness host, the page holds a GET accepting text/event-stream (the
	// MCP client's standing GET /mcp) open, and settled still returns. The probe is a spec of the MCP App's
	// own, run with its generated runtime under the scenario host like any of its scenarios.
	t.Run(mcpAppSurfaceKey+": settled returns with an event stream open", func(t *testing.T) {
		probe := filepath.Join(dir, "uitests", "generated", mcpAppSurfaceKey, sseProbe+".spec.gen.ts")
		if err := os.WriteFile(probe, []byte(sseProbeSpec), 0o600); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Remove(probe) }()
		status, took, out := surfaceVerdict(t, ctx, dir, mcpAppSurfaceKey, sseProbe)
		if status != "pass" {
			t.Fatalf("the stream probe: verdict %q, want pass:\n%s", status, tail(out))
		}
		t.Logf("settled returned with an event stream open (probe took %s)", took.Round(time.Second))
	})

	// (b): the final-page check, with each surface's own generated runtime, over the synthetic page.
	srv := leaveServer(t)
	leave := filepath.Join(dir, "uitests", "leave")
	if err := os.MkdirAll(leave, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, surface := range []string{webSurface, mcpAppSurfaceKey} {
		if err := os.WriteFile(filepath.Join(leave, surface+".spec.ts"), []byte(leaveSpec(surface)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(leave, "playwright.config.ts"), []byte(leaveConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEAVE_URL", srv.URL)
	out, err := run(t, ctx, filepath.Join(dir, "uitests"), "npx", "playwright", "test", "-c", "leave/playwright.config.ts")
	if err == nil {
		t.Fatalf("every leave spec passed: a page that left its asserted state passed the final-page check\n%s", tail(out))
	}
	got := playwrightVerdicts(t, filepath.Join(leave, "leave-results.json"))
	for _, surface := range []string{webSurface, mcpAppSurfaceKey} {
		if v := got[surface+" stay"]; v != "passed" {
			t.Errorf("%s: the page that stays Synced: %q, want passed\n%s", surface, v, tail(out))
		}
		if v := got[surface+" leave"]; v != "failed" {
			t.Errorf("%s: the page that leaves for Reverted: %q, want failed at the final page\n%s", surface, v, tail(out))
		}
	}
	if !strings.Contains(out, "Reverted") {
		t.Errorf("the leave failure does not show the page it ended on (Reverted):\n%s", tail(out))
	}
}

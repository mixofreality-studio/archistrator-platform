// The runtime every generated Playwright spec of a surface runs on. testgen copies this file,
// byte for byte, to <uitests>/generated/<surface>/runtime.gen.ts; nothing in it is specific to
// one surface, and an agent never edits it (a spec is declarative: it names an element of the
// UI design, an action, an observable, and the platform acts).
//
// Five things live here:
//   - installLatency: every same-origin API request of the page is held for a while, so a state
//     that only appears after the server answers is visibly slower than one the page shows at once;
//     it also tracks those requests in flight, which settled reads;
//   - settled: waits until the page's API calls have completed (none in flight for a quiet window),
//     before a step's final page is asserted under atRest's short timeout. An event stream (the MCP
//     client's standing GET /mcp) is no call and is not waited for (isEventStream). Its limits: a page
//     that polls faster than the quiet window, or holds a long-lived fetch that is not an event
//     stream, never settles, and the step fails on the wait;
//   - immediate: the timeout of an assertion about what the user sees the instant an action lands
//     (Layer A). It is short on purpose: a checkbox that flips only after the server answers
//     fails it under the injected latency;
//   - arrange / probe: a scenario's typed setup and its probes, executed over REST against the
//     running server, as the process principal (X-Dev-Principal when AIARCH_DEV_PRINCIPAL is set) or,
//     for a call that names an actor (`as`), as that actor's subject: the launch honours the header
//     only for a subject its allowlist holds. mcpCall is the same for a tool of the /mcp endpoint,
//     with one session per (app, actor); contractCall is a step of an acceptance spec that is not a
//     browser action, made the same way;
//     A setup contract call is made on the server's real component through /__scenariohost/contractCall,
//     which sits outside the null-operation middleware, so a null-subject run never nulls setup. The
//     two setup actions only the scenario host can perform (advanceClock, failNext) are POSTed to the
//     server's /__scenariohost/<kind> endpoint, which the local profile forwards to the host serving
//     the run (go tool webscenarios);
//   - assertNever: the exhaustiveness check of every switch over a sum type.
import { expect } from '@playwright/test';
import type { FrameLocator, Page, Request, TestInfo } from '@playwright/test';

/** The iframe the harness MCP host (scenariohost's mcpapphost) renders an MCP App in. */
export const APP_FRAME = 'iframe#mcp-app';

/** The MCP App's own frame inside the host's page: what an MCP App spec locates its elements in. */
export function appFrame(page: Page): FrameLocator {
  return page.frameLocator(APP_FRAME);
}

/**
 * Opens an MCP App's screen the way a host does: the harness host page loads the app's resource into
 * its frame with route as the app's location, and the app has mounted once its root is there. An MCP
 * App has no address bar, so this stands where a web spec's page.goto would. The host reaches the
 * app's resource through several calls to the server (initialize, the tool list, the tool, the
 * resource read), and installLatency holds each of them, so the wait is far longer than an
 * assertion's default.
 */
export async function openApp(page: Page, route: string): Promise<void> {
  await page.goto('/?route=' + encodeURIComponent(route));
  await expect(appFrame(page).locator('#root')).toBeAttached({ timeout: 60_000 });
}

/** The timeout of an assertion about what the user sees the instant an action lands. */
export const immediate = { timeout: Number(process.env.AIARCH_UI_IMMEDIATE_MS ?? 250) };

/**
 * The timeout of an assertion about a step's final page, made once its calls have completed (settled):
 * the page is at rest, so what it shows holds already or never will.
 */
export const atRest = { timeout: Number(process.env.AIARCH_UI_AT_REST_MS ?? 250) };

/** The compile-time proof that a switch over a sum type handled every variant. */
export function assertNever(x: never): never {
  throw new Error('unreachable variant: ' + JSON.stringify(x));
}

/** A page's same-origin API calls installLatency tracks: those in flight, and when the set last changed. */
type Calls = { inFlight: Set<Request>; changed: number };

const pageCalls = new WeakMap<Page, Calls>();

/**
 * Whether a request is a long-lived event stream (server-sent events) rather than a call: a GET that
 * accepts only text/event-stream (the MCP client's standing GET /mcp), or a GET answered with one
 * (contentType, once the response is in). It never finishes, so settled does not wait for it. A POST
 * answered as an event stream (an MCP tool call under the streamable HTTP transport, which accepts JSON
 * too) ends with its answer: it is a call, and stays tracked.
 */
export function isEventStream(method: string, accept: string | undefined, contentType?: string): boolean {
  if (method.toUpperCase() !== 'GET') {
    return false;
  }
  const types = (v: string | undefined): string[] =>
    (v ?? '').split(',').map((t) => (t.split(';')[0] ?? '').trim().toLowerCase()).filter((t) => t !== '');
  const accepted = types(accept);
  return (accepted.length > 0 && accepted.every((t) => t === 'text/event-stream')) || types(contentType)[0] === 'text/event-stream';
}

/**
 * Holds every same-origin fetch/XHR request of the page for ms milliseconds before it reaches the
 * server, and tracks it in flight until it finishes or fails (settled reads that). An event stream
 * (isEventStream) is neither held nor tracked: one that announces itself by its Accept header is let
 * through untracked, one known only by its response's content type is dropped from the calls when the
 * response arrives. Install it before the first navigation. Documents, scripts and other origins are not
 * delayed: the page loads normally and only its API answers late.
 */
export async function installLatency(page: Page, ms: number): Promise<void> {
  const calls: Calls = { inFlight: new Set(), changed: Date.now() };
  pageCalls.set(page, calls);
  const done = (request: Request): void => {
    if (calls.inFlight.delete(request)) {
      calls.changed = Date.now();
    }
  };
  page.on('requestfinished', done);
  page.on('requestfailed', done);
  page.on('response', (response) => {
    const request = response.request();
    if (isEventStream(request.method(), request.headers()['accept'], response.headers()['content-type'])) {
      done(request);
    }
  });
  await page.route('**/*', (route) => {
    const request = route.request();
    const type = request.resourceType();
    const sameOrigin = new URL(request.url()).origin === new URL(page.url()).origin;
    const proceed = (): void => {
      route.continue().catch(() => undefined); // the page may be gone by then
    };
    if ((type !== 'fetch' && type !== 'xhr') || !sameOrigin || isEventStream(request.method(), request.headers()['accept'])) {
      proceed();
      return;
    }
    calls.inFlight.add(request);
    calls.changed = Date.now();
    if (ms <= 0) {
      proceed();
      return;
    }
    setTimeout(proceed, ms);
  });
}

/**
 * Waits until the page's API calls have completed: none of those installLatency tracks is in flight, and
 * none has begun or ended for a quiet window (AIARCH_UI_SETTLE_MS, 500 by default), so a reply that leads
 * the page to call again is waited out too. A step's final page is asserted after it: what holds then is
 * the page the step ends on, not one it passed through. An event stream is not waited for
 * (isEventStream). A page that polls faster than the quiet window, or holds a long-lived fetch that is
 * not an event stream, never settles: the wait times out and the step fails.
 */
export async function settled(page: Page): Promise<void> {
  const calls = pageCalls.get(page);
  if (calls === undefined) {
    throw new Error('settled: installLatency tracks the page\'s calls; install it before the first navigation');
  }
  const quiet = Number(process.env.AIARCH_UI_SETTLE_MS ?? 500);
  await expect
    .poll(() => calls.inFlight.size === 0 && Date.now() - calls.changed >= quiet, { timeout: 60_000, intervals: [50] })
    .toBe(true);
}

/**
 * What a call is expected to answer: the methodcheck Expect sum. returns: a result holding value (an
 * object or array as a subset, anything else equal); fails: an error, carrying code when one is named;
 * succeeds: no error, the result ignored.
 */
export type Expectation =
  | { readonly kind: 'returns'; readonly value: unknown }
  | { readonly kind: 'fails'; readonly code?: string }
  | { readonly kind: 'succeeds' };

/** One operation of a generated Manager route, with its arguments and expectation. */
export type ContractCall = {
  readonly verb: string;
  readonly path: string;
  readonly args: Readonly<Record<string, unknown>>;
  readonly expect: Expectation;
  /** The subject sent as X-Dev-Principal (absent: the launch's process principal). */
  readonly as?: string;
  /**
   * 'result': the call reaches an MCP client's tool by the Manager route it fronts, and the tool answers
   * the route's result under "result", the shape the expectation is written in: the answer is put in
   * that shape before it is matched or kept.
   */
  readonly wrap?: 'result';
};

/** One tool of the app's /mcp endpoint, with its arguments and expectation. */
export type ToolCall = {
  readonly tool: string;
  readonly args: Readonly<Record<string, unknown>>;
  readonly expect: Expectation;
  /** The subject sent as X-Dev-Principal (absent: the launch's process principal). */
  readonly as?: string;
};

/** The typed setup of a scenario: exactly the three things the scenario host can arrange. */
export type ArrangeCall =
  | ({ readonly kind: 'contractCall' } & ContractCall)
  | { readonly kind: 'advanceClock'; readonly duration: string }
  | {
      readonly kind: 'failNext';
      readonly component: string;
      readonly operation: string;
      readonly errorCode: string;
      /** Sticky: every call of the operation fails for the rest of the scenario, not just the next. */
      readonly every?: boolean;
    };

/**
 * Runs one arrange step; the switch is exhaustive over ArrangeCall. A setup contract call whose result a
 * later call's argument reads (keep) answers with it (resultAt reads it); otherwise, and for a host step,
 * it answers nothing.
 */
export async function arrange(testInfo: TestInfo, call: ArrangeCall, keep = false): Promise<unknown> {
  switch (call.kind) {
    case 'contractCall':
      return callContract(testInfo, call, 'arrange', arrangeContractPath, keep);
    case 'advanceClock':
    case 'failNext':
      await callHost(testInfo, call);
      return undefined;
    default:
      return assertNever(call);
  }
}

/**
 * The value at path in an earlier call's result (from): each step a member name or an array index. A
 * path that leads nowhere fails the scenario, naming what was read: a call never runs with an argument
 * its plan did not mean.
 */
export function resultAt(from: unknown, path: readonly (string | number)[], what: string): unknown {
  let at: unknown = from;
  for (const seg of path) {
    let next: unknown;
    if (typeof seg === 'number') {
      next = Array.isArray(at) ? at[seg] : undefined;
    } else if (at !== null && typeof at === 'object' && !Array.isArray(at)) {
      next = (at as Record<string, unknown>)[seg];
    }
    if (next === undefined) {
      throw new Error(what + ': the result has no ' + JSON.stringify(path) + ': ' + JSON.stringify(from));
    }
    at = next;
  }
  return at;
}

/** The path the local-profile server forwards to the scenario host's arrange endpoint. */
const hostPath = '/__scenariohost/';

/**
 * The prefix under which the local-profile server serves its generated routes over the real
 * components, outside the null-operation middleware: a setup contract call goes to
 * <prefix><route path>, never to the route itself, which a null-subject run may have nulled.
 */
const arrangeContractPath = hostPath + 'contractCall';

/**
 * Performs one of the setup actions only the scenario host can: POST /__scenariohost/<kind> with the
 * call's fields (the kind is the path). The host answers 200 once it has arranged the world, 400 for
 * a call it cannot read and 500 carrying the text of an arrange that failed; a server that serves no
 * endpoint answers 405, which fails the scenario rather than running it against a world it did not
 * arrange.
 */
async function callHost(testInfo: TestInfo, call: Exclude<ArrangeCall, { kind: 'contractCall' }>): Promise<void> {
  const { kind, ...body } = call;
  const res = await fetch(new URL(hostPath + kind, baseURL(testInfo)).toString(), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  const text = await res.text();
  expect(res.status, 'arrange ' + kind + ' failed: ' + res.status + ' ' + text).toBeLessThan(400);
}

/**
 * The untaken-fault check of a spec that armed a fault, the browser's counterpart of the t.Cleanup a Go
 * scenario's failNext registers: POST /__scenariohost/settleFaults drops every fault the run arranged and
 * answers the ones no call took, and any such fails the spec, naming it. A fault no call took was aimed
 * at a call the path never made (or at a component with no fault seam), so the spec did not test what
 * its plan says it does.
 */
export async function settleFaults(testInfo: TestInfo): Promise<void> {
  const res = await fetch(new URL(hostPath + 'settleFaults', baseURL(testInfo)).toString(), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: '{}',
  });
  const text = await res.text();
  expect(res.status, 'settleFaults failed: ' + res.status + ' ' + text).toBe(200);
  const { untaken } = JSON.parse(text) as { untaken: readonly string[] };
  expect(untaken, 'a fault the scenario arranged was never taken').toEqual([]);
}

/**
 * Runs one probe: a read-only operation observed after the step. It reads the real component through
 * the arrange route (outside the fault seam and the null-operation middleware), so a probe consumes no
 * failNext and a null-subject run cannot null what it reads.
 */
export async function probe(testInfo: TestInfo, call: ContractCall): Promise<void> {
  await callContract(testInfo, call, 'probe', arrangeContractPath);
}

/**
 * Runs one acceptance step that is not a browser action: an operation of a generated route called
 * as the actor it names (as), expecting what the step's expectation says.
 */
export async function contractCall(testInfo: TestInfo, call: ContractCall): Promise<void> {
  await callContract(testInfo, call, 'step');
}

function baseURL(testInfo: TestInfo): string {
  const base = testInfo.project.use.baseURL ?? process.env.PLAYWRIGHT_TEST_BASE_URL;
  if (!base) {
    throw new Error('no base URL: set PLAYWRIGHT_TEST_BASE_URL to the running server');
  }
  return base;
}

/**
 * The request headers of a call: the principal the call is made as (as, else the process
 * principal of the run, AIARCH_DEV_PRINCIPAL). The launch honours the header only for a subject its
 * allowlist holds, so a call as an actor the plan did not declare is refused with 401.
 */
function headers(as?: string): Record<string, string> {
  const principal = as ?? process.env.AIARCH_DEV_PRINCIPAL;
  return principal ? { 'X-Dev-Principal': principal } : {};
}

/** The text of a query/path value: scalars as written, anything else as JSON. */
function wireText(value: unknown): string {
  return typeof value === 'object' && value !== null ? JSON.stringify(value) : String(value);
}

/**
 * Spells the arguments onto the route as the generated handler reads them: a {param} of the path
 * takes its value from the arguments, and the rest is the query of a GET or the JSON body of
 * anything else.
 */
function requestFor(base: string, call: ContractCall, prefix: string): { url: string; init: RequestInit } {
  const fields: Record<string, unknown> = { ...call.args };
  let path = call.path;
  for (const name of Object.keys(fields)) {
    const hole = '{' + name + '}';
    if (path.includes(hole)) {
      path = path.split(hole).join(encodeURIComponent(wireText(fields[name])));
      delete fields[name];
    }
  }
  const url = new URL(prefix + path, base);
  if (call.verb === 'GET') {
    for (const [name, value] of Object.entries(fields)) {
      url.searchParams.set(name, wireText(value));
    }
    return { url: url.toString(), init: { method: call.verb, headers: headers(call.as) } };
  }
  return {
    url: url.toString(),
    init: { method: call.verb, headers: { 'Content-Type': 'application/json', ...headers(call.as) }, body: JSON.stringify(fields) },
  };
}

/** The code a generated handler answers each Manager error kind with. */
const wireCodes: Readonly<Record<string, string>> = {
  ContractMisuse: 'contract_misuse',
  NotFound: 'not_found',
  Unauthorized: 'forbidden',
  FailedPrecondition: 'failed_precondition',
  Infrastructure: 'infrastructure',
};

async function callContract(testInfo: TestInfo, call: ContractCall, label: string, prefix = '', keep = false): Promise<unknown> {
  const { url, init } = requestFor(baseURL(testInfo), call, prefix);
  const res = await fetch(url, init);
  const text = await res.text();
  const where = label + ' ' + call.verb + ' ' + call.path;
  const want = call.expect;
  switch (want.kind) {
    case 'fails': {
      expect(res.status, where + ' must be refused: ' + text).toBeGreaterThanOrEqual(400);
      const code = want.code;
      if (code) {
        const wire = wireCodes[code];
        expect(text.includes(code) || (wire !== undefined && text.includes(wire)), where + ' must answer ' + code + ': ' + text).toBe(true);
      }
      return undefined;
    }
    case 'succeeds':
      expect(res.status, where + ' failed: ' + text).toBeLessThan(400);
      return keep && text !== '' ? shaped(call, JSON.parse(text)) : undefined;
    case 'returns': {
      expect(res.status, where + ' failed: ' + text).toBeLessThan(400);
      const actual: unknown = shaped(call, text === '' ? null : JSON.parse(text));
      matchResult(where, actual, want.value);
      return keep ? actual : undefined;
    }
    default:
      return assertNever(want);
  }
}

/** The answer in the shape the call's expectation is written in (ContractCall.wrap). */
function shaped(call: ContractCall, answer: unknown): unknown {
  return call.wrap === 'result' ? { result: answer } : answer;
}

/** Asserts the answer holds what the expectation names: an object or array as a subset, anything else equal. */
function matchResult(where: string, actual: unknown, want: unknown): void {
  if (typeof want === 'object' && want !== null) {
    expect(actual, where).toMatchObject(want as Record<string, unknown> | unknown[]);
  } else {
    expect(actual, where).toEqual(want);
  }
}

/** The MCP protocol revision the runtime speaks (the one devstack.Smoke makes its handshake with). */
const mcpProtocol = '2025-06-18';

type McpReply = { result?: Record<string, unknown>; error?: { message: string } };

/** The open /mcp sessions of this run, one per (app, actor): a session belongs to the principal that opened it. */
const mcpSessions = new Map<string, Promise<string>>();

/**
 * One JSON-RPC message posted to /mcp: the reply of a call (undefined for a notification) and the
 * session the server assigned.
 */
async function mcpPost(
  url: string,
  as: string | undefined,
  session: string | undefined,
  message: Record<string, unknown>,
): Promise<{ reply: McpReply | undefined; session: string | undefined }> {
  const res = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
      ...(session ? { 'Mcp-Session-Id': session, 'MCP-Protocol-Version': mcpProtocol } : {}),
      ...headers(as),
    },
    body: JSON.stringify(message),
  });
  const text = await res.text();
  if (!res.ok) {
    throw new Error('mcp ' + String(message.method) + ' as ' + (as ?? 'the process principal') + ': ' + res.status + ' ' + text);
  }
  const sid = res.headers.get('Mcp-Session-Id') ?? session;
  if (!('id' in message)) {
    return { reply: undefined, session: sid };
  }
  // The reply is a JSON body, or the first data event of an event stream.
  const data = (res.headers.get('Content-Type') ?? '').startsWith('text/event-stream')
    ? (text.split('\n').find((line) => line.startsWith('data:')) ?? 'data:').slice('data:'.length).trim()
    : text;
  return { reply: JSON.parse(data) as McpReply, session: sid };
}

/** Opens a session as the actor: initialize, then the initialized notification (the handshake devstack.Smoke makes). */
async function mcpOpen(url: string, as: string | undefined): Promise<string> {
  const init = await mcpPost(url, as, undefined, {
    jsonrpc: '2.0',
    id: 1,
    method: 'initialize',
    params: { protocolVersion: mcpProtocol, capabilities: {}, clientInfo: { name: 'acceptance', version: '0' } },
  });
  if (init.reply?.error || !init.session) {
    throw new Error('mcp initialize as ' + (as ?? 'the process principal') + ': ' + (init.reply?.error?.message ?? 'no session id'));
  }
  await mcpPost(url, as, init.session, { jsonrpc: '2.0', method: 'notifications/initialized' });
  return init.session;
}

/**
 * Calls one tool of the app's /mcp endpoint as the actor (as, else the process principal) and
 * returns its structured content, or its text when it has none. A session is opened once per
 * (app, actor) and kept. An error answer is the call's failure unless the expectation says an error
 * is expected, in which case it must carry the expected code; a result expectation is matched as a
 * contract call's is.
 */
export async function mcpCall(testInfo: TestInfo, call: ToolCall): Promise<unknown> {
  const url = new URL('/mcp', baseURL(testInfo)).toString();
  const key = url + '\u0000' + (call.as ?? '');
  let opened = mcpSessions.get(key);
  if (!opened) {
    opened = mcpOpen(url, call.as);
    mcpSessions.set(key, opened);
    opened.catch(() => mcpSessions.delete(key)); // a failed open is not kept
  }
  const session = await opened;
  const { reply } = await mcpPost(url, call.as, session, {
    jsonrpc: '2.0',
    id: 2,
    method: 'tools/call',
    params: { name: call.tool, arguments: call.args },
  });
  const where = 'tools/call ' + call.tool;
  const result = reply?.result as
    | { isError?: boolean; structuredContent?: unknown; content?: { type: string; text?: string }[] }
    | undefined;
  const text = (result?.content ?? []).map((c) => c.text ?? '').join('\n');
  const failed = reply?.error !== undefined || result?.isError === true;
  const failure = reply?.error?.message ?? text;
  const want = call.expect;
  if (want.kind === 'fails') {
    expect(failed, where + ' must be refused: ' + text).toBe(true);
    const code = want.code;
    if (code) {
      const wire = wireCodes[code];
      expect(failure.includes(code) || (wire !== undefined && failure.includes(wire)), where + ' must answer ' + code + ': ' + failure).toBe(true);
    }
    return undefined;
  }
  expect(failed, where + ' failed: ' + failure).toBe(false);
  const actual: unknown = result?.structuredContent ?? text;
  switch (want.kind) {
    case 'returns':
      matchResult(where, actual, want.value);
      break;
    case 'succeeds':
      break;
    default:
      return assertNever(want);
  }
  return actual;
}

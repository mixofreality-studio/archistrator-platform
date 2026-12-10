# todomvc conformance fixture

Provenance: the `project.json` harvested from paid bench run RUN-021
(`run-20261105T141816Z-04ce59ca`, 2026-11-05), produced by archistrator at
commit `b31bc72f` (server v0.8.139 / webapp v0.6.122). Component and contract
ids (`todo-web-app`, `list-manager`, ...) are the harvest's as-is.

Edits applied to the harvest by Plan 1 (the complete list of that step):

- `id` set to `todomvc-conformance`.
- Removed top-level `activityExecution`, `testingState` and `research`.
- `phaseArtifacts` reduced to `testPlan` and `uiDesign` (dropped `srs`,
  `integrationNote`, `uxRequirements`).
- `slots`, `serviceContracts` and `reviewPolicy` kept verbatim. The harvest has
  no top-level `moduleDir` key, so none is carried.

Fixtures live under `framework-go-conformance/testdata/` (not a `testdata/conformance/`
elsewhere) because `go:embed` cannot reference parent directories. The app-generator unit
tests read them by relative path (internal/testfixtures).

## Rebinding to binding model v2 (FPC plan 2, Task 2.13)

The harvest was admissible only under the pre-v2 rules. Plan 2's rules (UC-*,
CC-DECIDED-BY-ACTOR-STEP, SCN-*, TP-* v2, UID-*) refuse it with ~330 Error
findings. This is the one real app rebound by hand; `TestConformance_RUN021Proof`
holds the result to zero Error findings, with no waiver. Every judgement made:

### Use cases (slot 4) and dynamic views (slot 5)

- UC-START-NOT-ACTION: in all 12 use cases the labelled `start` in an actor's lane
  became an unlabelled start followed by the actor's act as its own `action` node
  `n1a` (lane and `linkedActorId` = the actor). The actor-to-Client calls of the
  system's first step moved onto a step of `n1a`; the Client-to-Manager calls stay.
- UC-PATH-OUTCOME / UC-OUTCOME-AT-ASKING-SURFACE: every path
  now ends in one `sendSignal` per originating actor (`out-<actor>`, in the actor's lane).
  Each guarded branch has its own, drawn before the merge (the design as authored; no rule
  now requires distinct replies per branch, test-plan redesign S3): the permitted, accepted or primary branch keeps
  `out-<actor>`, the other takes a suffixed id (`-refused` in work-the-list, resume-the-list
  and drive-the-list-from-agent-tooling; `-unchanged` in add-a-todo; `-active` in
  toggle-all-todos; `-removed` in reword-a-todo). Where two actors originate (work-the-list,
  resume-the-list) each branch has two, in sequence. The probes of the bound plans
  (`testPlan`, `acceptancePlan`) name the signal their scenario's path carries.
- reword-a-todo (the RUN-021 Escape path): `n1a` is the member double-clicking the title
  (a call into `todo-web-app`); `n2` (decided by the member) has a step in which the
  member calls `todo-web-app` (CC-DECIDED-BY-ACTOR-STEP); `n3` is a `sendSignal` to the
  member saying the title is unchanged; the retitle path ends in `out-team-member` and the
  blank-reword path in `out-team-member-removed`, each before the `n8` merge. `n4` keeps its web and MCP actor calls, so the commit is a third web
  stimulus (dblclick, fill, press Enter).

### Contracts

- `readOnly: true` on the operations a probe reads: `TodoListAccess.RecallList`,
  `MessageBus.Subscribe`, `ListManager.OpenList` (a browser can probe only through a
  Manager route) and every operation of the two pure Engines.
- `blocking: true` on `MessageBus.Subscribe` (final-review F6, CONTRACT-BLOCKING-DECLARED): it is
  a long poll (it blocks until the next Publish), so no plan is offered it as a probe;
  `GetSequence` is the bus's non-blocking read. The messageBus plan is re-stamped on its form.

### Test plans

- Setup calls key their inputs by the catalog option's input hole ids (`setup/in/<param>`, RUN-047 F4).
  The listManager, todoApi and todoMcpServer plans, and the acceptance plan, are re-stamped on their
  forms after RUN-047 F5 (a ref target is offered only to a parameter of its own $def); no answer
  changed. `TestTodomvc_EveryPlanIsFresh` holds every plan, the acceptance plan included, to its
  current form and to no plan-owned Check Error.
- `principals`: `team-member` runs as subject `alice` (role `member`), `team-agent` as
  `agent-1` (role `agent`, `onBehalfOf` `alice`: the retired principal-delegation rule, Task 2.13c), on
  every plan whose Client an actor calls.
- Browser steps are `{kind, model}` UIAction envelopes over design element ids; the
  observations are UIObservable envelopes. `MarkTodo` is a `check` (it was a `click`),
  so the generated spec asserts `toBeChecked(immediate)` under injected latency.
- The web plan's reword scenarios are P1 (abandon: dblclick, Escape) and P2/P3 (commit:
  dblclick, fill, press Enter). The harvest bound P2/P3 to one `fill` that never
  committed anything.
- Arrange: the harvest relied on hook-seeded state. Go plans now build it with
  `todoListAccess.RecordTodo`/`SetCompletion` contract calls; browser plans, which can call
  only Manager routes, build it with `ListManager.AddTodo` and `ToggleAll`.
- Probes for what an actor is shown: each new `sendSignal` is an expected output of the last
  stimulus open (the retired state rule) and of the actor's stimulus (the retired actor-observed rule), so the plan that
  owns that stimulus carries a probe `for` the signal node. They are copies of the
  binding's own state read (`RecallList`, `Subscribe`, `OpenList`). A pure Engine has nothing
  to read but its own operation, so it probes itself, with `before` equal to the expectation
  (the vacuity check needs a declared first state).

### Lanes (UC-LANE-RESOLVES, RUN-024 escape)

- UC-LANE-RESOLVES (an Error at architecture) holds every lane (`roleName`) to naming a
  declared actor of its use case or a System component. The harvest drew the Manager's
  steps in a lane called `List Keeping` (the volatility the Manager encapsulates, not a
  component) and two propagation steps in `Other Surfaces`. Data fix only: `List Keeping`
  is now `List Manager` (the `ListManager` component, 56 nodes) and `Other Surfaces` is
  now `Message Bus` (the `MessageBus` component, the two nodes whose steps call it). No
  node, edge, step or contract changed; the actors were already linked
  (UC-ACTOR-DOOR passes unchanged).

### Not changed / known limits

- The dialect has no type-and-submit: add-a-todo and the work-the-list steps keep a bare
  `fill` and the post-commit observables the harvest recorded. The first run of the
  generated Playwright on a built app decides whether that needs a `press Enter` step.
- The harvest's work-the-list web steps continue from one another's state without arrange.
- Elements that exist only when the list is non-empty or on a notice are marked `repeats`:
  it is the design's only way to say "not on an empty page" for the surface check.
- The `#/active` and `#/completed` screens carry no elements of their own (ids are unique
  in a design and every element lives on `#/`); they exist so `url` observations resolve.
- The uiDesign `content` (narrative nothing reads) is unchanged. Its principle P3, no optimistic
  mutation, now contradicts Layer A, which asserts a checkbox shows its new state at once; the
  contradiction is the harvest's `server-confirmed state` question from spec section 8, not
  settled here.
- testgen warns that reword-a-todo-P1's `n3` output is Immediate and no observable is joined
  to it; the join is not implemented.

## Rebinding for the strong proof (FPC plan 2, Task 2.13c)

Run over the harvested bodies, the 2.13 bindings failed for reasons the null build hid. Every
change, by cause:

- Engines carry `expect` only. A pure Engine's step probed its own operation with its own inputs
  (the retired probe-self rule), so those probes are gone; a step on a read-only operation that asserts a result
  discharges the outputs it reaches (the retired state rule), and its falsifiability is the null run's.
- The store is shared by every scenario of a package. `todoListAccess` scenarios assumed seeded
  state that no longer exists (no hooks): each builds it with `RecordTodo`/`SetCompletion`
  arranges (an operation that is the scenario's own stimulus cannot be arranged, the retired hook rule, so
  `add-a-todo-P1` starts from an empty list) and the `RecallList` read steps no longer probe
  themselves. The three chains (`drive-the-list-from-agent-tooling-P1`, `work-the-list-P1/P2`)
  remove the todo that exists (`true`), then complete the removed one (refused, `NotFound`); the
  last step's probe names the owner by the step's own result, since the list is empty before and
  after it. The cause of the "arrange does not take effect" failures in the `listManager` plan was
  not owner mismatch but shared state: `RecordTodo` is `ON CONFLICT DO NOTHING`, so a todo id (and
  list) left by an earlier scenario won. Every `listManager` binding now opens by emptying
  `alice` and `bob` (`SetAllCompletion(true)` then `PurgeCompleted`).
- A `listManager` stimulus is called by a Client, not an actor. The plan's principals are keyed by
  the originating actor (the stimulus's `input.actor` / `input.viaActors`), as every plan's are:
  `team-member` and `team-agent`, never the calling component. A key naming a Client
  (`todo-web-app`) is refused (the retired principal-resolves rule), and an actor with no principal runs
  anonymously, which the access engine refuses as `incompleteQuestion`. The harvested
  ListManager reads its agent's delegation from `Claims["delegations"]` (grantor and intents).
  The scenario host (FPC plan 3, Task 3.0) now writes the claim in exactly that shape: a
  principal with `onBehalfOf` carries one grant `{grantor, intents}` built from `onBehalfOf` and
  the new `TestPrincipal.intents`, and `onBehalfOf` without intents has no reach (a grant with no
  intents permits nothing). The `team-agent` principal of the machine clients (`todoApi`,
  `todoMcpServer`) declares `onBehalfOf` `alice` and the seven `Intent` values its scenarios use
  (`read`, `add`, `reword`, `discard`, `mark`, `toggleAll`, `clearCompleted`). The Manager
  scenarios an agent originates run as that delegated agent too.
- `messageBus`: the `Subscribe` probes stay (the contract has no non-blocking read) and are
  bounded; their pre-state read times out and counts as not held. `resume-the-list-P3` (a
  `Subscribe` step) arranges one `Publish` first so it returns, and drops the probes that repeated
  its own call.
- `listManager` `add-a-todo-P2` (a refused add changes nothing) declares the list as its `before`
  state in place of the vacuity check.
- Contract and body adaptation (the one change to a harvested body): the harvest answered a
  refused title (`accepted:false,title:""`) and an all-completed toggle (`markCompleted:false`)
  with the zero value, which a null subject also returns, so no binding could tell the ruling from
  its absence. `ListRulingEngine`'s `TitleRuling` gains `reason` (`blank` when refused) and
  `ToggleTarget` gains `basis` (`someActive` / `allCompleted`); the engine reports them and the
  bindings assert them. The final tally of `work-the-list-P1` is bound over a list with one
  active todo (count 1), not zero.

## Harvested implementation bodies (`impl/`, FPC plan 2, Task 2.13b)

`impl/` holds the RUN-021 harvest's hand-written component bodies, the non-generated,
non-test `.go` files of `harvest/app/server/internal/**` and `cmd/server/hooks.go`
(list-manager, list-ruling and access-granting engines, todo-list-access, message-bus).
`conformance.WithImpl(FixtureImpl("todomvc"))` overlays them on the scaffold after the
generators have run and before the first build: each directory the overlay writes a Go file
into loses its generated `null.gen.go`, and `hooks.go` replaces nullgen's. The subtest
`TestConformance_RUN021Proof/discriminate_impl` then runs `testgen -discriminate` over the
real bodies and requires zero `TP-BROKEN` and zero survivors.

The `testdata` path keeps these files out of the platform module's build and lint.

Adaptations to the harvest (the complete list):

- The module path in every import is `example.com/conformance/todomvc` (the scaffold's), not
  the harvest's `github.com/local/todomvc-run-20261105T141816Z-04ce59ca`.
- `cmd/server/hooks.go` gains `MCPMount` (and the `mcp` import): the generated composition
  root now asks the app for it, and the harvest predates the seam. It returns the
  authenticated handler unchanged.
- Plan 3 Task 3.4: `cmd/server/hooks.go` loses `PolicyDecisionPoint`, `listVerbs` and
  `listPolicy`. The composition root's authorization policy is generated from the model
  (`policy.gen.go`: an authenticated principal may take exactly the verbs the generated transports
  send, on its own `listCatalog` scope); whose list an operation touches stays the ListManager's
  decision through AccessGrantingEngine.
- Task 2.13c: `engine/listruling/listrulingengine.go` reports the new `TitleRuling.reason` and
  `ToggleTarget.basis` (see "Rebinding for the strong proof"); the matching fields are added to the
  fixture's `listRulingEngine` contract.
- Nothing else is changed; no interface of a component moved between binding model v1 and v2.

## Review follow-ups (Task 2.13c, round 1)

- `TitleRuling.reason` (`"" | "blank"`) and `ToggleTarget.basis` (`someActive | allCompleted`) are
  declared as `enum` in `serviceContracts.listRulingEngine.$defs`, like `View` and `Intent`.
- Owed to the app (Task 2.11's follow-up; this task does not edit the app): the `$defs` mirror of
  `TestPrincipal.onBehalfOf`, an `enum` (`agent`) for `methodcheck.Actor.kind`, the two agent
  principals in archistrator's own `project.json`, and the prompt updates for the retired expect-zero rule,
  the retired principal-delegation rule, the retired probe-self rule and the relaxed, now retired, state rule.
- Needs a lead ruling: the retired state rule is relaxed for any read-only operation whose step asserts a result
  or error (Managers and ResourceAccess reads as well as Engines), while decision 2 scoped the
  probe-less proof to pure Engines. Narrowing it to Engine-layer contracts plus ResourceAccess reads
  is the alternative. The `ListRulingEngine` body and contract change (`reason`, `basis`) widens the
  plan's "fix the binding or the harness, never the body"; the retired expect-zero rule is the justification.
- `TestGo_TypeChecksAgainstTheRealHost` (framework-go-app-generator/testgen) fails for a cause that
  is not the module cache: the realHost module replaces only `../framework-go-scenariohost`, whose
  HEAD consumes `projectmodel.Substrate`, `SubstrateTemporal` and `InfraEnvName`, which the released
  framework-go-projectmodel v0.4.0 lacks. It passes only after projectmodel is released and pinned
  (the Step-3 release), or once `moduleOpts{realHost: true}` also replaces framework-go-projectmodel
  with the local tree.

## Machine clients rebound for the wire (FPC plan 3, Task 3.6)

`todoApi` (REST, 8 scenarios) and `todoMcpServer` (MCP, 20) were authored for an in-process subject and
never ran before Plan 3 drove them against the launched app. They are rebound so that every scenario
passes over the wire against the harvested bodies (`TestConformance_ClientsOverWire`):

- Each binding takes the `arrange` of the same-id `listManager` binding (the alice and bob lists the
  scenario starts from), so the list a step reads or changes exists before the first step.
- Each step takes the `listManager` step's inputs, its error expectation, and its result (the MCP
  client's wrapped as `{"result": ...}`, the REST client's plain).
- Each probe reads the stepped owner's list (`todoListAccess.RecallList`) and expects the list the
  steps up to it leave: add, reword (a blank wording removes the todo), discard, mark, toggle-all and
  clear-completed change it; a refused step and a read (`OpenList`) leave it as arranged. A read-only
  step, which would otherwise prove nothing about the world, carries `before`: the state the probe
  holds first.
- No second agent principal was needed: the "outside delegation" scenarios act on bob's list as the
  agent delegated by alice, and the Manager refuses them (the `team-agent` principal carries the
  seven intents of its own delegation, written by the scenario host as `Claims["delegations"]`).

`TestConformance_Discriminate_Web` runs the browser half of `-discriminate` through the scenario host.
The fixture's SPA is the generated scaffold (the harvest's hand-written bodies are the server's), so the
browser scenarios that assert what the user sees are `TP-BROKEN` against it and are never nulled.
(Superseded by "Acceptance plan and the harvested SPA" below: the harvest's SPA is seated.)

## Acceptance plan and the harvested SPA (FPC plan 4, Task 4.5)

### The acceptance plan

`.phaseArtifacts.acceptancePlan` binds the residual use-case paths (`scenario.AcceptanceResidual`): the
variants no single client's plan covers. Over this fixture that is 14 variants, not the two use cases the
design sketch named: every variant of `work-the-list` and `resume-the-list` (two actors originate them, so
the outcome one actor sees on a client the other did not call through belongs to no client plan), and
`reword-a-todo-P2/P3@todoMcpServer` (a path through two clients, the surface and the MCP server).

- Principals: `team-member` is `alice`, `team-agent` is `agent-1` (`onBehalfOf` `alice`, the seven
  intents). `browserActor` is `team-member`: the launch runs as `alice`, and the agent's requests name
  themselves with the per-request `X-Dev-Principal` the launch allowlists.
- The 10 variants that run: the six `@todoApi` variants (the agent writes over REST; each step is followed
  by a fresh page load as the member, which shows the write, and a read as the agent), the two
  `resume-the-list-P2/P3@todoWebApp` variants (the member opens the list in the browser; an MCP read as
  the agent shows the same list) and `reword-a-todo-P2/P3@todoMcpServer` (the member starts a reword in
  the browser, the commit is an MCP call, and the browser, which leaves edit mode, shows it).
- The 4 variants the plan skips, each with `until: 2026-12-31` (the programme's waiver horizon, as the
  the retired acceptance bound rule waiver; no activity unblocks them, since a skip that waited on the SPA's activity would become
  an Error the day that activity integrates, the retired skip rule, though the path is no more drivable; the date is
  bounded so the skip expires into the retired skip rule rather than hiding for good) and a reason the generated Go file reports as the verdict `skip`:
  `work-the-list-P1/P2@todoWebApp` (the dialect has no type-and-submit, and a reword is three browser acts
  where the path has one stimulus: the browser cannot drive these paths in the steps the use case has;
  earmark E25, the dialect's missing type-and-submit act and multi-act steps) and
  `work-the-list-P3@todoWebApp`, `resume-the-list-P1@todoWebApp` (the SPA opens the requester's own list,
  so a member's browser is never refused another member's: the refused path has no browser driver;
  earmark E26, the SPA's owner-less open-list).
- Arrange goes through the Manager's routes (a browser spec can reach nothing else): the list is emptied
  (`ToggleAll`, `ClearCompleted`, twice: the second pair empties a list that was all completed), then built
  with `AddTodo`. The launch is shared by every spec of the plan, so each spec starts by emptying `alice`'s
  list. A todo's id is derived from owner and request id (`sha256(owner NUL requestId)[:16]` in hex), so a
  step names the todo it acts on by that id.
- `todoApi.ListOpenList`, `todoMcpServer.ListOpenList` and `todoWebApp.OpenList` are marked `readOnly`:
  an acceptance probe reads through a client and only a read-only operation may be a probe.
- Slots 9 and 10 carry `N-ATP` and `M-ACCEPT`, and `MEND` depends on `M-ACCEPT`, as the app's derivation
  now emits them.

### The harvested SPA

`impl/webApp/src/todo-web-app/**` is the RUN-021 harvest's hand-written SPA (`harvest/app/webApp/src/
todo-web-app/`), overlaid after `webgen generate` and before `npm install`. The scaffold's `api/` and
`contracts/` are what its imports name, so no import was adapted. The complete list of edits, all to make
it satisfy the fixture's UI design (the harvest located elements by `data-testid`, which the role-and-name
dialect does not use):

- `NewTodoInput`: `aria-label` is the design's `What needs to be done?` (was `New todo`).
- `StatusStrip`: `aria-label="Notice"`. `list-refused`: `role="status"`, `aria-label="List refused"`.
- `Footer`: the count is `role="status"`, `aria-label="Items left"`.
- `App`: the list is named for its view, none on `#/`, `Active todos`, `Completed todos`.
- `TodoItem`: the `li` is `Todo`, the checkbox `Completed`, the edit input `Edit todo`, the delete button
  `Delete`; the title is a heading (`h2`, `Todo title`) rather than a button, with the double-click handler
  and a tab stop on it, which `jsx-a11y` refuses for a heading, so the file disables those two rules.

The browser scenarios of the fixture's own web plan were all `TP-BROKEN` against the scaffold SPA. Against
this one 4 of the 19 pass (`come-back-to-an-intact-list-P1`, `resume-the-list-P2`, `resume-the-list-P3`,
`see-how-many-todos-are-left-P1`) and are null-discriminated with no survivor; 15 are `TP-BROKEN`
(`webPasses`, `TestConformance_Discriminate_Web`). The 15 start from a page nothing opened, or assert what
the plan's single act per step cannot do (add a todo, reword in place), or a refusal the SPA never shows.

### The proof

`TestConformance_Acceptance` builds the fixture with the harvested bodies and SPA, launches it with every
principal of the plan allowlisted and requires a verdict for every residual variant: `pass` for the 10 that
run, `skip` for the 4 the plan skips. `TestConformance_Acceptance_RedRoutesToTheClient` builds the same
fixture with `TodoItem.tsx` changed in memory so a completed todo is never rendered checked, and requires
the verdict of `work-the-list-P1@todoApi` to be `fail`. `TestDevPrincipals_PerRequestHeaderOnlyWhenAllowlisted`
holds the header to the launch's allowlist.

### Findings of the first run (fixed in app-generator testgen)

- A hash-only navigation to the route the page is already on is a same-document no-op, so every browser
  probe after the first showed the page the agent's earlier steps had left. A probe's navigation now leaves
  the page first (`about:blank`).
- A variant whose first browser act is not a navigation (a double-click) ran against a blank page. It now
  opens the surface's entry screen first.
- `testgen -discriminate` waits the Playwright test timeout (300s) for every browser scenario that cannot
  pass. `TestConformance_Discriminate_Web` and `TestConformance_ClientsOverWire` set it to 90s
  (`AIARCH_SCENARIO_TIMEOUT_MS`): with the SPA seated they exceeded the 115 minute budget.

## Delivery surfaces and the MCP App (FPC plan 5, Task 5.5)

The brief (`archistrator-bench/benchmarks/todomvc/research/00-founder-brief.txt:27-30`) names four delivery
channels. The fixture now lists them as the mission's `deliverySurfaces`, each with the brief's own words
as its `source` (slot 0; the seven objectives are numbered 1..7, the harvest left every `number` 0, so an
entry can name its objective):

| kind | audience | source | objective |
|---|---|---|---|
| `rest` | machine | "reachable both as an ordinary web API" | 6 |
| `mcpTools` | machine | "as an MCP surface, so our other agent tooling can drive it too" | 6 |
| `web` | human | "a real frontend on top (an ordinary web app" | 7 |
| `mcpApp` | human | "an MCP Apps surface so it can be embedded the same way our other MCP-hosted UIs are" | 7 |

The harvested System had no MCP Apps Client (the brief asked for one and RUN-021 built an MCP tool server
instead, which `SYS-SURFACE-REQUIRED` now refuses). The fixture gains `todo-mcp-app` (`surface: mcpApp`,
contract key `todoMcpApp`) beside `todo-web-app`:

- Slot 5: the component, the relationship `todo-mcp-app -> list-manager`, and in every view where
  `team-member` enters through `todo-web-app` inside an alt group, the same alt call into `todo-mcp-app` and
  its call into `list-manager`. `SYS-SURFACE-ENTRY` (core use cases only: `work-the-list`,
  `resume-the-list`) holds with no waiver, so none is recorded. `reword-a-todo` (not core) gets no
  `todo-mcp-app` calls: its web calls carry no alt, so a second un-alted client would add a stimulus to
  every `reword` variant (the retired step rule), and the double-click and fill that make a commit meaningful are the
  browser editor's.
- `serviceContracts.todoMcpApp`: `todoWebApp`'s contract under the new component and interface name.
- `phaseArtifacts.uiDesign["todo-mcp-app"]`: `todo-web-app`'s design with `surface: "todo-mcp-app"`;
  `phaseArtifacts.testPlan.todoMcpApp`: `todoWebApp`'s principals and bindings, less the three `reword`
  bindings (the MCP App has no stimulus on those paths: the retired bound rule) and less every `url` observable (four
  bindings: an MCP App has no address bar, and testgen refuses the observable). The remaining `visible`
  and `text` observables still assert what the user sees.
- `phaseArtifacts.acceptancePlan`: the six residual variants `resume-the-list-P{1,2,3}@todoMcpApp` and
  `work-the-list-P{1,2,3}@todoMcpApp`, each a copy of its `@todoWebApp` binding, skipped until 2026-12-31
  (earmark E28: the acceptance emitter drives the SPA page, not the harness host).
- Slots 9 and 10: `U-SPA-todo-mcp-app` (`surface: mcpApp`), its dependencies the web app's, and
  `M-ACCEPT` depends on it. The items `C-todo-api` and `C-todo-mcp-server` carry `surface` (`rest`,
  `mcpTools`) where they carried `machineClient: true`.
- `impl/webApp/src/todo-mcp-app/routes/App.tsx` re-exports the harvested SPA's `App`; `main.tsx` is the
  generated host-bridge seat.

`TestConformance_McpAppSurface` (tag `conformance`, CI job `conformance-mcpapp`, required by the release
gate) is the bench's `frontend-mcpapps-surface` probe over the built fixture (initialize, a tool whose
`_meta.ui.resourceUri` names `ui://todomvc/todo-mcp-app/shell.html` and no tool the Client does not
reach, `resources/list`, `resources/read` with the MCP Apps mime type and one self-contained document),
then the MCP App's 16 scenarios, one scenario-host launch each, in the harness MCP host (`go tool
webscenarios` serves the host for an mcpApp plan). The MCP App reuses the harvested SPA, so the web
surface's `webPasses` pins apply to it unchanged: the same 4 pass
(`come-back-to-an-intact-list-P1`, `resume-the-list-P2`, `resume-the-list-P3`,
`see-how-many-todos-are-left-P1`) and the other 12 are not.

The first real run in the host found one fault in the generated runtime: `openApp` waited the default 5
seconds for the app's root, but the host reaches the resource through four calls to the server and the
injected latency holds each of them 1.5 seconds. The wait is now 60 seconds.

### Proof accounting of the MCP App (Plan 5 CI fix)

The two discriminate proofs count the MCP App's 16 scenarios as browser scenarios beside the web app's 19 (35 in all): `-discriminate` runs a `uitests/generated/<surface>` spec through the scenario host (the harness MCP host for an mcpApp), never as a Go test, and names it under the surface's contract key. `nullBuildBroken` and `implScenarios` stay 106 (Go scenarios only); `browserSurfaces` names the two browser surfaces and `webPasses` pins apply to each.

## The performer rule (ISS-044-1)

Scenario derivation now attaches a node's outputs, states and hints to the latest stimulus whose callee is, or
reaches, the component that performs the node, not to the last stimulus opened. In this fixture what an actor is
shown moved off the trailing `publish(ListChanged)`, the entry step's `Subscribe` and the engine calls onto the
`ListManager` operation, and a few action outputs moved from `Publish` onto the `TodoListAccess` call. Only
`.phaseArtifacts.testPlan` bindings changed:

- `listManager`: the step's existing `RecallList` probe is copied for each `sendSignal` its stimulus now
  carries (`out-<actor>`, with its suffix): the step that adds, clears, discards, marks, rewords or toggles in
  `add-a-todo-P1/P2`, `clear-completed-todos-P1`, `discard-a-todo-P1`, `mark-a-todo-completed-or-active-P1`,
  `reword-a-todo-P2/P3` and `toggle-all-todos-P1/P2`, and step 6 of `drive-the-list-from-agent-tooling-P1/P2`
  and `work-the-list-P1/P2/P3`.
- `messageBus`: a `Publish` stimulus no longer carries any output. Its `Subscribe` probe still observes the
  publish (without it the void operation is the retired null-satisfied rule), so each step keeps exactly one, `for` the node
  whose call opens the stimulus; the identical copies `for` the `out-<actor>` signals are removed
  (`add-a-todo-P1`, `clear-completed-todos-P1`, `discard-a-todo-P1`, `drive-the-list-from-agent-tooling-P1`,
  `mark-a-todo-completed-or-active-P1`, `reword-a-todo-P2/P3`, `toggle-all-todos-P1/P2`, and
  `work-the-list-P2`, whose two copies become one `for` `n7`).

## A long poll is no observer (ISS-044-2)

The plan rule against a long-poll probe (now OBS) is an Error, and the design gate `OBS-E` does not count a long poll as
a reader. The design rules it replaced did not fire on this fixture: since the performer rule its `publish` calls owe no effect.
that rule did, on the ten `messageBus` bindings that probed `Publish` with `Subscribe`. The design now has
the non-blocking read the rules ask for:

- Contract: `MessageBus.GetSequence(owner) → integer`, `readOnly`, the owner's change counter now (0 before the
  first publish). `impl/.../messagebusutility.go` implements it.
- Dynamic view `resume-the-list`: `todo-web-app` calls `getSequence(owner) → sequence` on the bus beside its
  `subscribe`.
- `messageBus` test plan: the ten `Subscribe` probes are `GetSequence` probes expecting `1`, and
  `resume-the-list-P3` gains step 2 for the projected `GetSequence` stimulus.

This supersedes the `Subscribe` probes described above.

## The plans are fills (test-plan redesign, Task 6.10)

The 9 contract plans and the acceptance plan are fills of their plan forms (`testplan.Form`,
`testplan.AcceptanceForm`). `migrate.ConvertPlan` converted each binding-model plan; the holes it left
were completed by hand from the contracts, the use cases and the UI designs, never from `impl/`.
`TestTodomvcFill_CheckClean` holds every plan to `testplan.Check` with Tier 1 injected and no finding
(the acceptance plan keeps the platform's OBS/no-host Warning for its MCP App variants), and
`TestTodomvcFill_NoLowerLayerSetup` holds every setup call to the plan's own Surface. The binding-model
plans are kept, for the conversion's own test, in
`framework-go/testplan/migrate/testdata/todomvc-binding-plans.json`.

- **Setup goes through the plan's own layer** (SPEC §5.3). The Manager and Client plans' arranges into
  `todoListAccess` are rebuilt on the plan's surface: `RecordTodo` becomes the surface's `AddTodo` (the
  Manager's own op; `todoApi`/`todoMcpServer` `ListAddTodo`; the browser plans through the REST
  sibling `todo-api`), `SetCompletion` becomes `MarkTodo`, and the clean-up pairs
  (`SetAllCompletion` + `PurgeCompleted` on both lists) are dropped: each scenario runs on an
  environment of its own (SPEC §5.7), and `OpenList` reports a list nobody added to as empty.
- **Minted ids are references.** The todo ids the old plans wrote (`t1`…, and the ids the old
  acceptance plan copied from a run) are ids the Manager mints. Every `todoId` input that named one is
  a `Ref` to the setup call that added the todo, and a `Returns` no longer names the id.
- **Another member.** The refused paths act on bob's list: `bob` is an extra subject of the member role
  (`subjects`), which sets bob's list up and reads it. `todoApi`'s only actor is the agent, so bob is
  no identity of its form; its refused scenarios set up no list of bob's (ListError: Refused is decided
  before any read).
- **Effects through the surface.** `listManager`'s effect probes read `ListManager.OpenList` (the all
  view) as the list's owner, in place of `todoListAccess.RecallList`.
- **Effects per path.** A write owes an effect only on a path that writes: the refused paths
  (`work-the-list-P3`, `drive-the-list-from-agent-tooling-P2`, and the acceptance variants of
  `work-the-list-P3`) owe none, since the one call label naming every write op is one segment whose
  access decision refuses. Their refusal is proven by the reply alone.
- **The browser variants of the acceptance plan run.** The engineer no longer skips (E25/E26 are gone):
  a gesture is several actions (fill, Enter), and the two refused browser variants
  (`resume-the-list-P1@todoWebApp`, `work-the-list-P3@todoWebApp`) reach the Manager's refusal through
  the environment (`failNext` with `Refused`, which `errorKinds` makes the wire's Unauthorized): the
  SPA opens the requester's own list, which the Manager never refuses. A refusal is a decision-type
  code, which the Manager would answer every call the same way, so each is armed sticky (`failNext`
  with `every: true`): the refused reword, committed on Enter and again on blur (its field kept open:
  S-CHANGE-REFUSED), meets the refusal both times from one arming. A probe never takes one: an MCP
  tool's probe (`resume-the-list-P1`'s `ListOpenList`) requests the Manager route the tool fronts,
  under the arrange prefix. Each spec that arms a fault ends
  with the untaken-fault check (`settleFaults`), so a fault aimed at a call the page never makes fails
  it. Each browser spec runs on an app launched for it alone (`webscenarios`), so no variant clears
  what another left.
- **DISC/separate.** Pairs of scenarios a decision separates assert something their sibling's final
  page contradicts: the browser plans observe the hidden row, refusal notice or status strip the UI
  design names. A component that cannot affect the decision (`accessGrantingEngine`, `messageBus` on
  ListManager's title and toggle decisions) owes no Separate, so its fills follow the use-case path.
- **Error kinds.** `listManager` and `todoListAccess` point at their error model with `errorModel`
  (`{"def": "ListError" / "AccessError", "discriminator": "kind"}`) and map its codes onto their
  layer's kinds in `errorKinds` (CONTRACT-ERROR-KIND; a Manager's are errorcode's, a ResourceAccess's
  resourceaccess's): Refused → Unauthorized, TodoNotFound → NotFound, InvalidRequest →
  ContractMisuse, Unavailable / StoreUnavailable → Infrastructure. A failNext named by such a code
  reaches a client as the component's own refusal would (the harvest's `facadeErr` maps the same).
- **Activities integrated.** `activityExecution` records every component's building activity as
  complete (the harvest is that build): a plan's setup or probe through another component waits on
  nothing (`testplan.DerivedSkip`).

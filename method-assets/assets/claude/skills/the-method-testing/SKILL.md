---
name: the-method-testing
description: Reference for Juval Löwy's testing & quality doctrine in The Method (Righting Software ch. 2/9/11/12/13/14, App A). The authoritative source for the testing strategy — test types, when tests are written, the three quality roles, and where testing sits in the activity graph. Use when another skill or activity needs the by-the-book testing classification. No BDD/Gherkin.
model: inherit
skills: the-method
---

# The Method — Testing & Quality Doctrine

The authoritative statement of how Löwy treats testing and quality assurance.
Other skills ([[the-method-activity-list]], [[the-method-review-routing]],
[[the-method-handoff]]) cite this rather than re-deriving it.

Canonical sources (Löwy, *Righting Software*): ch02
(unit vs regression), ch09 (roles, cost, daily build), ch11 (test activities in
the network), ch12 (quality multiplication), ch13 (TradeMe staffing), ch14
(the hand-off, smoke tests, QA), App A (per-service test plan).

## 1. Test types (and Löwy's stance)

- **Unit testing** — *necessary but "borderline useless" on its own* (ch02):
  defects live in the *interactions between units*, not the units. Never treat
  passing unit tests as system verification ("the streetlight effect").
- **Regression testing — the load-bearing verification** (ch02). *"The only
  way to verify change is full regression testing of the system, its
  subsystems, its components and interactions, and finally its units."*
  Volatility-based decomposition exists partly to make end-to-end +
  per-subsystem + per-component regression feasible.
- **Integration testing** — folded into regression, per use case.
- **System testing** — on this platform, not an activity: the union of passing
  per-component scenario runs (§ Deterministic component scenarios) is the
  proof that the system works.
- **Smoke tests** — daily clean build + power-up to "exercise the plumbing."
- **Black-box testing against the test plan** (per service, App A) — here the
  plan is the component's filled plan form.

> **No BDD/Gherkin.** Löwy never mentions it. In aiarch we removed the BDD
> layer entirely. The load-bearing tests are **black-box integration tests**
> generated from each component's filled plan form (see §7): **Go** scenario
> tests booting the real downstream stack through `scenariohost` (Temporal dev
> server, Postgres testcontainer, the in-process `FakeGitHub` + `LocalGitRepo`
> for GitHub, …); **Playwright** flows for
> any SPA/UI surface (browser-driven, hence inherently out-of-process even
> though TS). Every Client has a contract with ops, derived rather than authored, and its ops say how it is
> driven: a **web** client has one op per user action, each taking the
> param `action`, a typed UI action `{kind, model}` (a step's act hole holds one or more, in order, as one gesture) whose target is an element id
> of the surface's typed UI design, found by the role and accessible name that
> design gives it, never by test id (Playwright); an
> **MCP** client has one op per generated MCP tool (op = the tool's Go method
> name, tool = its lower-camel form, params = the tool's input properties), and
> its Go scenario test calls those tools on an in-process MCP server, served by
> the generated tools handlers that the generated `scenariocompose` package wires
> to real managers. A **REST**
> machine client has one op per generated route, spelled the same way
> (ManagerBase + op), and its Go scenario test requests that route on an
> in-process server of the generated handlers, composed the same way. Each surface
> is tested on its own, through that client: the same Manager method over HTTP
> and over MCP are separate tests of separate clients, and a machine client's
> contract is derived from the Manager, never authored. Hand-written
> and white-box tests in component packages are
> removed before merge and the `scenario-tests-only` gate rejects them (§7 R1).

## 2. When tests are written — test-PLAN-first, NOT TDD

Löwy is *test-plan-first*, not test-first. There is no red-green-refactor.

Per-service life cycle (App A, Figure A-1): `Requirements → Detailed Design`,
then two parallel branches — `Construction → Integration` and `Test Plan` —
that join at the integration phase's `testing` gate.

- The test-engineer fills the plan form of the component's **derived scenarios** — Löwy's
  *"list of all the ways the developer will later demonstrate the service does
  not work,"* here fixed by the use cases rather than invented. The test plan
  follows the design review (the form needs the frozen contract) and runs in
  parallel with construction: construction does not wait for it.
- Construction builds the component only — no tests.
- The integration task generates the black-box scenario tests from the
  reviewed plan, each building its subject from the generated `scenariocompose`
  package (the integration agent wires and writes no test code
  `[ARCH-TEST-COMPOSE]`), runs them against the integrated component on the real downstream stack and records the run;
  the `testing` task — the join — reviews that run. Regression is the union of
  every component's run.

The discipline: **plan the tests beside the code, then integrate and run the
plan's tests against the integrated component.**

## 3. The three quality roles (do NOT collapse them)

Löwy (ch09) prescribes three *distinct* roles. QA ≠ testing.

| Role | What | Owns | Agent |
|---|---|---|---|
| **Test engineer** | A full engineer who writes code to *break* the system. Not a tester. *"Every software project should have a test engineer."* | Each component's plan, the fill of its generated form, on its test-plan task (early, high-float); a perf rig only when a justified additive calls for one | `test-engineer` |
| **QA engineer** | A *single senior* expert on the *process*: "what will it take to assure quality?" *Not* test execution. *"A sign of organizational maturity."* | Quality gates, process audit, defect taxonomy — a phase-spanning **role**, booked as indirect cost, not an activity | `qa-engineer` |

Löwy's third role, the **software tester** who *runs* system testing and
regression and files defects (ch09), has no agent here: the activity's own
integration task generates the scenario tests, runs them and records the run, so nobody is dispatched just to run tests. In Löwy's projects the
Regression Test Harness is developer-owned and the System Test Harness
test-engineer-owned (ch13); on this platform **the platform generates the
scenario tests from the fill**, so neither harness is an activity.

## 4. Where testing sits in the activity graph

State is git-as-DB: these testing outputs are typed records in
`.aiarch/state/project.json`, NOT `designs/*.md` files. The per-component test
plan the test-engineer fills is `.phaseArtifacts.testPlan[<contractKey>]`
(the `.serviceContracts` key, the only key a plan is filed under); the
job's check runs land in `.testingState.checkRuns[]`, recorded only by the workflow (never by an
agent); the perf rig, quality gates and
defects stay under `.testingState`. Per-activity status lives in
`.activityConstruction`.

Testing contributes **no activity of its own** to the network. Table 11-1's #4
(Test Plan) and #21 (System Testing) are carried by every coding activity's own
lifecycle (App A): the `test_plan` phase fills the component's plan form after
the design review, in parallel with construction, and the `testing` review task
inside the `integration` phase joins the two branches: it gates on the
CheckRun the integration job recorded for those scenarios at the current revision. The network's sink is the project-end milestone, with every
terminal activity feeding it directly.

| Lifecycle task | Position | Owner | project.json target |
|---|---|---|---|
| `stp` — fill the component's plan form | after `designReview`, parallel to `construction` | test-engineer | `.phaseArtifacts.testPlan[<contractKey>]` |
| `integration` — the job generates the tests from the plan; the agent wires and writes no test code; the job runs the checks and records the run | after `codeReview` | the workflow records the CheckRun (never the agent) | `.testingState.checkRuns[]` |
| `testing` — review the run at the current revision | gate of the `integration` phase; joins `integration` and `stpReview` | reviewers read the run | — |

**When integration finds the plan wrong.** A plan cannot run against an implementation before integration, so a wrong answer can only be found there. Integration never edits the fill: it alleges, naming the hole ids whose answer is wrong and citing the clause each answer contradicts (`reportPlanDefect`). The red run still stands. If the allegation is admissible the platform opens a system-authored send-back round on `stpReview`: the test-engineer re-derives the named holes blind to the implementation and may let an answer stand; the review rules on fault; the tests regenerate and every scenario re-runs. It is rework inside the activity, not a scope change, and it is bounded at two round trips per activity, after which the activity escalates and the record names the dispute.

**Not activities:**
- **Scenario tests** (Table 11-1 #5's harness) — generated by the platform from
  the fill (`testgen`).
- **Daily build + smoke** — build automation is platform infrastructure (CI
  runs `GOWORK=off go build/test` from the module root).
- **QA process + gates** — the `qa-engineer` is a phase-spanning role, booked
  as indirect cost; its outputs still land in `.testingState.qualityGates` /
  `.testingState.qualityAuditReport`.
- **Performance testing** — not in Table 11-1's noncoding list; a project that
  genuinely needs it adds it as a justified additive activity
  (`.testingState.perfHarness`).

The Test Plan is an **early high-float enabler** — deferring it
"consumes 77% of [its] float… very risky" (ch11). The testing gate on each
activity's integration phase is where that value (~15% of project value, ch07)
is realized, and it largely resists compression.

### Deterministic component scenarios

Every test an archistrator-built app runs is **derived deterministically from
the use-case activity diagrams committed in `project.json`**, per Kim, Kang,
Baik and Ko's I/O-explicit activity-diagram technique (*Test Cases Generation
from UML Activity Diagrams*, SNPD 2007): each node is classified as input,
output, action or decision; every elementary path is enumerated, each loop
unrolled once, one stimulus per path (the single-stimulus principle). A
component's plan is every scenario in which some stimulus is an input to it.
The scenarios are derived on read and never stored. From them and the contracts
the platform generates each contract's **plan form** (`getTestPlanForm`): one
hole per value or choice the plan needs. The test engineer's **fill** of that
form is the only thing committed (`.phaseArtifacts.testPlan[<contractKey>]`),
and `testgen` generates all of the black-box integration test code from it:
each scenario's subject, principals, setup, environment and expectations. The
plan is a typed record: there are no hooks and no escape hatches, and nobody
writes test code `[ARCH-TEST-COMPOSE]`. The full design is
`docs/superpowers/specs/2026-12-04-test-plan-redesign.md` (archistrator repo);
the mechanical rules are `framework-go/scenario` (derivation), the plan check
`framework-go/testplan` (`checkTestPlan`, whose findings name a family: VALUE,
STALE, OBS, PRE, RUNAS or DISC), the null-subject run (`TP-DISCRIMINATE`) and
the `scenario-tests-only` and `ARCH-TEST-COMPOSE` arch gates (no other test may
exist in component code, and no test is composed by hand).

### Writing a test plan

The test-plan step of a service, frontend or acceptance activity runs this
procedure, once per contract (a component publishing several contract facets
has one plan per facet). The tools are MCP tools; there is no shell, and none is
needed: the fill is a JSON file you write at `.aiarch/fill/<planKey>.json` in the
activity worktree (`<planKey>` is the contract key, or `acceptance`; the file is
untracked). Write it once, then change it with Edit, and pass its path as
`fillPath` to `checkTestPlan` and `recordPhaseArtifact`; never resend the fill
inline.

1. **Get the form.** Call `getTestPlanForm` with the contract key (`acceptance`
   for the acceptance plan). A large form arrives as a saved file path instead
   of inline text: Read it in pages with offset/limit until you have all of it.
   The form is pretty-printed: a string too long for one Read line is folded into
   `{"foldedText":[…parts…]}`, and its value is the parts concatenated. A fill never
   copies the form's prose.
   It lays out every scenario with its title, guards,
   path and steps, and every hole with the fill kinds it accepts, its schema,
   its options and the earlier results it may reference; the table below says
   what each kind is. The form fixes the scenarios and the steps: you never add,
   drop or reorder one, and you copy its `digest` into the fill's `formDigest`
   `[VALUE, STALE]`.
2. **Build the branch's world.** Read each scenario's title, guards and path to
   learn which branch it takes, and decide the state that makes the component
   take it. Build that state with the scenario's `setup` (real contract calls
   from the form's catalog, each input keyed by the catalog option's own input
   hole id, `setup/in/<param>`) and `env` (`failNext`, `advanceClock`) only. There
   is no storage to reach. Setup runs on the real components, never takes a
   fault, and runs before the environment; a `setup<i>.result…` ref names only
   an earlier setup call, and a `probe<k>.<n>` ref only a probe step k's effect
   chose `[VALUE]`. A refusal the component decides (a decision code) is armed
   with `"every": true`, so a retry meets the same answer; a transient kind such
   as Infrastructure is the one-shot. The code must be one of the callee's error
   model, or, for a callee with no `errorModel`, one of its layer's error kinds
   `[VALUE]`.
3. **Fill every hole.** Each answer is an envelope of a kind the hole accepts,
   and every hole is answered, the options' own holes of each `choose` too:

   ```json
   {"contract": "<contract key>", "formDigest": "<the form's digest>",
    "principals": {"<actor>": {"subject": "u1", "roles": ["member"]}},
    "subjects": {},
    "holes": {
      "<scenario>/s1/in/title": {"kind":"literal","model":{"json":"Buy milk"}},
      "<scenario>/s1/expect":   {"kind":"returns","model":{"value":{"title":"Buy milk"}}},
      "<scenario>/s2/expect":   {"kind":"fails","model":{"code":"NotFound"}},
      "<scenario>/s3/expect":   {"kind":"succeeds","model":{}}}}
   ```

   A `fails` names one of its expect hole's `codes` (the codes the callee
   declares) or a kind of the callee's layer `[VALUE]`.

   A browser step has an `act` hole (`uiActions`) and reply holes
   (`uiObservations`), and every item of either is itself an envelope:

   ```json
   "<scenario>/s1/act": {"kind":"uiActions","model":{"items":[
       {"kind":"fill","model":{"target":{"element":"new-todo"},"value":"Buy milk"}},
       {"kind":"press","model":{"target":{"element":"new-todo"},"key":"Enter"}}]}},
   "<scenario>/s1/reply/<node>": {"kind":"uiObservations","model":{"items":[
       {"kind":"text","model":{"target":{"element":"todo-label","nth":0},"text":"Buy milk"}}]}}
   ```

   Targets are design element ids: `{"element": "<id>"}`, with a zero-based
   `"nth"` for an instance of a repeating element, never the DOM `[VALUE]`.
   Actions: `navigate` (`route`); `click`, `dblclick`, `hover`, `check`,
   `uncheck` (`target`); `fill` (`target`, `value`); `press` (`target`, `key`);
   `select` (`target`, `option`). Observables: `visible`, `hidden`, `absent`,
   `checked`, `unchecked`, `enabled`, `disabled`, `focused` (`target`); `text`
   (`target`, `text`); `value` (`target`, `value`); `count` (`target`, `n`);
   `url` (`route`). The step's whole gesture is one step, in order (adding a todo
   is `fill` then `press` Enter), and the generated test opens the entry screen
   before the first step.
4. **Take values from the design, never from code.** Values come from the
   contract's schemas and descriptions, the component's SRS, the glossary and
   the use case, all in the form's `context`. A value an earlier call mints is a
   `ref`, never a literal `[VALUE]`: an input hole whose `minted` is `value`
   takes a `ref` only (to reach a not-found refusal, a step expected to `fails`
   states an id no step minted, such as `"absent-1"`), and a probe parameter the
   step's own Precondition mints
   has no hole (the option's `fixed`: the probe reads that id). A known limit:
   an id a Precondition fixes on a scenario's first stimulus has no input hole
   either, so "the first step on an unknown id is refused" cannot be planned
   there; it is not a hole you missed. An expect hole's
   `minted` names the minted ids of the call's result (`result`, `result.id`,
   `result.todos[0].id`): a `returns` never states one. An object states the
   members you name; an array matches element by element, its length exact, so
   each element leaves the id out. A call that mints its whole result (its hole
   offers `succeeds`, not `returns`) is expected as `succeeds`, and a later step
   refs the id `[VALUE]`.
5. **Make every assertion count.** Each operation the plan calls must fail its
   test when it does nothing: some step asserts a `fails` where that step can
   fail, a `returns` that a do-nothing answer would not satisfy, or chooses an
   effect probe. A declared error alone is no failure: a step can fail only on
   the refusing side of a decision drawn on its path, given an id no step minted
   (the not-found refusal above), or under a `failNext` the env offers on a call
   it makes. Never assert a `fails` on a path that succeeds `[DISC]`. A probe
   whose inputs read the step's own result (the id the step mints) has no
   before-state to compare: it kills only when its `returns` states the literal
   the step wrote at the member that holds it, one the option's `echoes` names
   for that step parameter (the wording at `result.todos[0].wording`), never the
   id, and not a value the setup or an earlier step also wrote `[DISC]`. A
   browser step states no outcome (its expect hole accepts nothing); what holds
   it is a reply observed past the gesture (not the element the gesture touched,
   not the URL a navigate went to) or its effect probe `[DISC]`. An effect probe
   is owed per path, only where the path writes, and a probe after a step
   expected to fail is no differential `[OBS]`. Two scenarios a decision splits
   must assert in conflict at or after the deciding step: two `returns` that
   disagree at a shared path (a superset is no conflict), a success against a
   `fails`, two `fails` codes of the hole's `codes` neither of which contains
   the other, or conflicting expectations of the same chosen probe. A browser
   pair is judged on its final page only, which the generated test re-asserts
   once the page settles `[DISC]`.
6. **Check, then record.** Call `checkTestPlan` with `partial: true` and
   `fillPath` (the fill file's path) after each scenario you fill: Edit the
   file, then check it again by its path. Then call it without `partial`
   until it reports nothing. Then call `recordPhaseArtifact` once, mapKey = the
   contract key (the acceptance plan: `acceptance`) and `fillPath`, in place of
   an inline `{"testPlan": <fill>}` (acceptance: `{"acceptancePlan": <fill>}`)
   payload. The record runs the same gate, and no waiver covers a plan write: an
   unanswered hole always refuses. Then `publishDraft`.
7. **When the design blocks the plan.** The plan's gate judges only the plan's
   own findings. Once none of the check's findings is the plan's own,
   `checkTestPlan` adds a section "Blocked by findings this plan does not own",
   listing each finding of a contract, a dynamic view, a use case or the
   platform that blocks this plan, with its owner and its reference
   `<code>@<locus>`; the section changes no verdict. A finding listed in the
   blocked section is never this plan's own, even when the verdict lists it too
   (the acceptance verdict carries the document's design findings). When the
   section is non-empty:
   - a service or frontend plan calls `reportPlanBlocker` with `fillPath` (the same `.aiarch/fill/<planKey>.json`, never the fill inline), those
     references exactly as printed, and a rationale naming the hole ids they
     block, then `publishDraft` and stops;
   - the acceptance plan has no `reportPlanBlocker`: its design findings are
     raised while the use cases and the architecture are drawn, before this step
     runs, so if it is blocked anyway, finish the task with a summary naming each
     listed finding for the operator to route.

   **When no honest fill meets a finding of your own.** Fill honestly first. If
   `checkTestPlan` still reports a `DISC/separate` or `DISC/kill` that you
   believe no honest fill can meet `[DISC]`, a service or frontend plan calls
   `reportPlanBlocker` with `fillPath`, that finding's reference and a
   rationale. The reference is the code, `@`, then the printed location: the
   check line `[DISC] (hole add-a-todo-P2/s1/expect) DISC/separate: ...` is
   claimed as `DISC/separate@hole add-a-todo-P2/s1/expect`. Claim each such
   finding the plan cannot meet. The platform judges the claim with its own
   witness of the contract:
   - it refuses with a counter-example (the witness's fills of the scenarios
     involved): adopt them if they are honest for their paths, and check again.
     If one contradicts its path's labels or the contract, call
     `reportPlanBlocker` again with the same reference and a `dispute` (at most
     4 KB) citing that label or contract text. A dispute is taken only after a
     counter-example;
   - it refuses naming design findings of the contract (e.g.
     `DISC-E/separate@contract listRulingEngine op JudgeTitle`): call
     `reportPlanBlocker` again naming the claim and every one of those
     references together. The claim and the findings then go to the findings'
     owners (the design is re-opened), `publishDraft` and stop;
   - it admits the claim, or takes the dispute: the activity stops as a
     platform defect for triage, never as a pass. `publishDraft` and stop.

   Never contort a fill to pass or to dodge a finding: asserting a refusal on a
   path that permits is a wrong plan, not a cure.

<!-- teach:begin -->
<!-- Generated by framework-go/cmd/gen-teach from the testplan variants' Go doc comments; do not edit by hand. -->

**Fills.** The `kind` of every answer you write (`{"kind": …, "model": …}`); a hole lists the kinds it accepts.

| `kind` | What it is |
|---|---|
| `literal` | Literal is a value written out, {"json": the value}, valid against the hole's schema (full JSON Schema) and taken from the contract, the SRS, the glossary or the use case, never from an implementation, and never a minted id (an input whose hole's minted is value takes a ref), except to reach a not-found refusal: a step expected to fail states an id no step minted, such as "absent-1". |
| `ref` | Ref is an earlier result, {"target": a target id}: one of the hole's targets, the first refTargetCount ids of its scenario's refTargetLists under the hole's schema then its own refTargets (a probeK.N target only when step K's effect chose option N), or setupI.result… naming the I-th call of the scenario's own setup list, an earlier one whose result fits; a value an earlier call mints is a ref, never a literal. |
| `omit` | Omit, {}, leaves out an optional (pointer) parameter. |
| `returns` | Returns asserts the call answers with a result containing {"value": the expected JSON}: a non-empty subset of the result, valid against its schema, written as raw JSON and never as JSON in a string, and never stating a minted id (the hole's minted): an object states the members it names, and an array matches element by element, its length exact, so each element leaves the minted id out. |
| `fails` | Fails asserts the call fails with an error carrying {"code": the code}: one of the hole's codes (the callee's declared error codes) or a kind of its layer, for that refusal; accepted only on an operation that declares an error, and asserted only where the step can fail: on the refusing side of a decision on its path, given an id no step minted, or under a failNext the env offers, never on a path that succeeds. |
| `succeeds` | Succeeds, {}, asserts the call returns without error: on an operation with no result (never as a machine client's reply, which is its response), on one that mints its whole result (its hole's minted names result: an id no design knows before the call, so a later call refs it and its effect probe proves the write), or on a setup call. |
| `choose` | Choose picks one option, {"option": an option id, "holes": {hole id: fill, …}}, of the hole's options or of the form's catalog the hole names, and fills every one of that option's own holes. |
| `principal` | Principal is the identity an actor's calls run as, {"subject", "roles", "onBehalfOf", "intents"}, written in the plan's principals under the actor: onBehalfOf, the delegating human's subject, is required for an agent actor and refused for any other, and intents are allowed only with it. |
| `uiActions` | UIActions are a browser step's gesture, {"items": [action, …]}: at least one UI action, performed in order, each itself an envelope {"kind": …, "model": …} (a click is {"kind":"click","model":{"target":{"element":"add"}}}) on a UI-design element (or a route) of the step's screen. |
| `uiObservations` | UIObservations are what the user is shown, {"items": [observable, …]}: at least one UI observable, each itself an envelope {"kind": …, "model": …} (a text is {"kind":"text","model":{"target":{"element":"count"},"text":"1 item left"}}) on a UI-design element (or a route) of the asking screen. |
| `setup` | Setup is the scenario's free setup list, {"calls": [{"op", "as", "inputs", "expect"}, …]}: real contract calls from the setup catalog, made in order before the precondition mints, the environment and the first step, each with its inputs keyed by the catalog option's input hole ids (setup/in/<param>) and expecting returns or succeeds, never fails. |
| `env` | Env is the scenario's environment list, {"steps": [env step, …]}: failNext steps (with "every": true for a code the component decides, once for a transient kind) and advanceClock steps from the env catalog, taken after every setup call and before the first step, which change the test's environment and never its stored state. |
| `subjects` | Subjects are other identities of an actor role the plan uses (another member, say), written in the plan's subjects as {key: {"actor", "subject", "roles"}}, and a call may run as one by its key. |

**Options.** What an option of a choice hole is (its `discharge`); you choose one with `choose`.

| `kind` | What it is |
|---|---|
| `probeVia` | ProbeVia is an effect probe, offered only on a step whose path writes: a non-blocking read of the surface the generated test calls after the step with the inputs you fill, whose answer you state, and which it also reads before the step, failing the step as vacuous when the answer already held then (no such differential after a step expected to fail, or for a probe reading the step's own result: one keyed by the id the step mints kills only when its answer states a value the step wrote, one of its literal inputs). |
| `uiObserve` | UIObserve is a browser reply: what the user is shown, as UI observations over UI-design elements of the asking screen, in the step's reply hole (it discharges an ObserveReply on a Browser surface). |
| `responseIsReply` | ResponseIsReply is a machine client's reply: the response is what the actor sees, so the step's expect is returns or fails, never succeeds unless the call mints its whole response, and there is no extra hole (it discharges an ObserveReply on a Machine surface). |
| `mintBySetup` | MintBySetup is a precondition's mint: a writing operation of the surface, called before the first step, whose result carries the id at its path, which the step's parameter then takes instead of a value you write (it discharges a Precondition). |
| `principalFor` | PrincipalFor is a run-as: the principal record an originating actor's calls run as (it discharges a RunAs). |

**Environment steps.** The steps of an `env` answer, each `{"kind": …, "model": …}`.

| `kind` | What it is |
|---|---|
| `advanceClock` | AdvanceClock moves the harness clock forward by {"duration": a positive Go duration}, after the setup has run, and is offered only when the harness controls the clock the subject runs on (never on a browser surface, a machine client or the acceptance plan, which drive the launched app). |
| `failNext` | FailNext, {"component", "op", "code", "every"}, makes a call the subject makes (drawn) into a component with a fault seam, on an op that can fail, fail with a code of the callee's error model: with "every": true for a code the component decides (a refusal), which every call of the op then meets for the rest of the scenario, and without it, once, for a transient kind such as Infrastructure. |

**Platform skips.** A scenario's `skip` on the form or in the generated test; the platform derives it and you never write one.

| `kind` | What it is |
|---|---|
| `waitsOn` | WaitsOn: a scenario whose fill calls (in setup, a probe or an acceptance step) a component whose building activity has not integrated is skipped until that activity integrates, and its assertions still count toward the plan. |
| `noHost` | NoHost: an acceptance variant the harness cannot host (an MCP App with no acceptance host) is skipped, and the form lays out no hole for it. |
| `incomplete` | Incomplete: a scenario a committed fill leaves holes of unanswered is skipped, never run, and kills nothing; a plan you record cannot be incomplete, because the record refuses every unanswered hole. |

<!-- teach:end -->

## 5. Layers and testing (structural, not type-per-layer)

Löwy does **not** map a test *type* to each layer. The mapping is structural:
- Each **service** (any layer) gets its filled plan form + generated
  integration tests, run on its own testing task.
- The **system** gets no test activity of its own; the union of passing
  component runs is the proof, and the scenario tests are platform-generated.
- Features — and thus end-to-end testability — emerge only once the
  **Managers** integrate the lower layers (ch07), so the platform skips a
  scenario that calls a component whose activity has not integrated yet, until
  it has (a derived skip; the engineer never writes one).
- aiarch specifics (governed by §7): invariants that *look* per-layer —
  **Engine** determinism, **ResourceAccess** idempotency (same-content →
  same-SHA) — are **promoted to an observable at the Client surface and asserted
  black-box**, never via a white-box test reaching into the package. Manager
  Temporal workflows, Client↔Manager wiring, and the SPA are all exercised
  through the **generated scenario tests against the real downstream stack**;
  the whole system through the union of those runs. Only a genuinely
  un-surfaceable invariant keeps one contract-level check, and it never gates
  alone.

## 6. Cost & economics

- Testing ≈ **15%** of project value (ch07), realized on each activity's
  testing gate. Within a service: Test Plan 10% + Integration 15% (App A).
- **Quality multiplies** (ch12): system quality = *product* of component
  qualities (10 components at 90% → 35% system quality). You cannot skimp.
- *"Quality is not free, but it does tend to pay for itself"* (ch14); quality →
  productivity → shorter schedule (ch09).
- The test plan and testing phases of each activity = **direct cost**. The QA
  engineer, like every phase-spanning role, = **indirect cost**; ongoing
  regression + daily build/smoke run on platform-generated tests and build
  automation, also **indirect cost**.

## 7. Test-authoring constitution (binding for archistrator-built systems)

Löwy's three roles are *distinct humans he trusts as professionals*. In aiarch
the "developer" and the "test engineer" are **AI agents**, and a single agent
writing both a component and its own test is a **cheating surface Löwy never
faced**: the test can be shaped to the implementation's shortcuts, or assert on
internals instead of contract behaviour. This constitution makes the role
separation and the black-box surface **structurally binding, not cultural**. It
applies to archistrator itself and to **every system archistrator builds**.

- **R1 — Every test is black-box against a published contract.** The only
  tests permitted in archistrator-built component code (managers, engines,
  resource access, clients, the UI app) are the generated scenario tests and
  the generated null-subject file; any white-box or hand-written test is removed by the
  integration task before merge, and the `scenario-tests-only` gate enforces it.
  White-box, in-package, internals-reaching tests are an anti-pattern *in
  Löwy's own terms* (App A's per-service testing is "black-box against the test
  plan"), not a tier we keep.
- **R2 — The load-bearing tier is the only routine tier.** The generated
  scenario tests drive each component's **contract** against the real
  downstream stack, organized **by core use case** (every scenario id is a path
  through one). Unit tests are "borderline useless" (ch02) → write none. A
  sub-surface invariant (Engine determinism, ResourceAccess idempotency) is
  verified by **promoting it to an observable** a probe can read and asserting
  it black-box — the promotion doubles as real observability. Only a genuinely
  un-surfaceable invariant gets one contract-level check, and **it never gates
  alone**.
- **R3 — The test host is a separate module and the tests are integration
  tests.** For Go systems the real downstream stack is booted by
  `framework-go-scenariohost` (Temporal dev server, Postgres testcontainer,
  the in-process `FakeGitHub` + `LocalGitRepo` for GitHub, …), a module outside
  the server package tree; the generated
  tests live beside the component as an external test package and talk to it
  only through its contract. UI surfaces are driven by Playwright against the
  integrated system. Placement is CI-asserted (R6).
- **R4 — Multi-surface systems get a cross-surface equivalence test.** When two
  Client surfaces expose the same operations over different transports (e.g. an
  HTTP API and an MCP server mirroring it method-for-method), a
  **transport-agnostic step layer** drives each core use case through *both* and
  asserts identical committed state. This is what keeps "mirrors method-for-
  method" honest as both surfaces evolve. Tests of a machine client over the wire,
  through the real policy, arrive in a later platform release; until then a
  machine client's scenarios run in-process through its generated handlers.
- **R5 — Author separation is binding.** The tests have no human (or agent)
  author: they are **generated** from the component's plan, the fill of its form
  (`.phaseArtifacts.testPlan[<contractKey>]`) by the platform's `testgen`. The
  scenarios themselves are not authored either — they derive from the committed
  use cases. What *is* authored is the **fill** — concrete values, expected
  results and probes — written by `test-engineer` on the component's test-plan
  task, and that authoring is **blind to the implementation**: it sees only the
  use cases + the component's contract, never the component source. The
  construction agent writes no tests; the integration agent wires the component
  and writes no test code (it writes none at all, `[ARCH-TEST-COMPOSE]`), and the
  job runs the tests and records the run. **This separation IS the anti-cheat guarantee** —
  one agent must never author both a component and the plan that judges it;
  black-box surface alone is not enough without it.
- **R6 — Enforcement is mechanical.** The arch checker / CI asserts: (a) the
  `scenario-tests-only` rule — a component package holds no `_test.go` other
  than the generated scenario tests and the generated null-subject file, both
  external-package, and no hooks file (`ARCH-TEST-COMPOSE`: the subject of every
  generated test comes from the generated `scenariocompose` package);
  (b) `make gen-tests-check` — the generated tests match the committed fills;
  and `make test-discriminate` (`TP-DISCRIMINATE`) — every stimulus operation is
  killed by some scenario that stimulates it: with the operation doing nothing,
  that scenario fails. The unit is the operation. One no scenario kills is a
  survivor,
  `TP-DISCRIMINATE <component> <op>: no scenario kills it (stimulated by …)`,
  so a plan that would pass without the behavior it claims to test is an error,
  not a pass; one whose every scenario fails against its real subject
  (`TP-BROKEN <component> <scenario>`) is
  `TP-DISCRIMINATE <component> <op>: unjudged — …`; a killed one is
  `TP-KILLED <component> <op>: killed by …`, evidence and not a finding;
  (c) `…/internal/…` is never imported cross-tree (compiler-true, asserted for
  clarity). **Architecture-fitness tests (the layering arch checker) are not
  "tests" in this constitution's sense and stay** — they verify structure, not
  behaviour, and cannot be gamed by importing internals (that is the thing they
  forbid). The platform's own modules keep their tests; only archistrator-built
  component code is subject to this constitution.

## Anti-patterns

- **Unit tests as system verification** — they verify units, not interactions.
- **TDD / test-first ceremony** — Löwy is test-*plan*-first, not test-first.
- **BDD/Gherkin** — not in The Method; removed from aiarch.
- **Collapsing the three roles** — test-engineer ≠ tester ≠ QA.
- **Planning a test-harness, daily-build/smoke, or QA activity** — the
  harness and build automation are platform-generated; QA is a role, not an
  activity. Performance testing enters only as a justified additive.
- **Deferring the test plan** — it is an early high-float enabler.
- **Ignoring a red daily build + smoke** — a constant, defect-free codebase
  "accelerates the schedule like nothing else."
- **White-box / in-package internals-reaching tests** (§7 R1) — not Löwy (App A
  is black-box-against-the-test-plan), and the primary agent cheating surface.
- **One agent authoring a component *and* the plan that judges it**
  (§7 R5) — the plan's author must be blind to the implementation; the tests
  themselves have no author at all, since they are generated from the fill.
- **Inventing scenarios** — the set is derived from the use cases; a missing
  case is a missing use-case path, fixed in system design, not in the plan.
- **A hand-written `_test.go` beside the generated ones** (§7 R1) — the
  `scenario-tests-only` gate rejects it before merge.

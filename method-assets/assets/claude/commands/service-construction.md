# /service-construction

> The Construction step of a service activity: implement the component exactly to its frozen contract, verify, and add your commits to the activity PR.

**Arguments** — `$ARGUMENTS` is `<component_id> <activity_id>`. Parse once; do not swap. Commits land on the existing activity branch `activity/<activity_id>` and its single PR.

**Agent + skills.** Work to the standard of the **`junior-developer`** agent (`.claude/agents/junior-developer.md`). Follow **[[the-method-layers]]** (layer + call-direction rules) and **[[the-method-project-state]]** for reading the contract from state.

**Goal / intention.** Per Löwy's senior hand-off (ch. 14): once a senior developer has designed and the architect has reviewed a component's contract, a junior developer builds that one component against it — nothing more. Junior developers are not the unskilled; they are "not yet capable of doing detailed design correctly," so their job is construction, done well, one service at a time. Per ch. 14 §4: developers should never code more than one service at a time, and will spend considerable time testing and integrating that service. Any design refinement, however trivial, goes back to the senior developer who designed the contract — a junior never widens a contract silently. Once construction is finished, the junior proceeds to code review with that same senior developer, not a peer. "Done" means the frozen contract is satisfied and the component's own fast checks (format, build, vet) pass — Löwy's tracking is binary phase exit, not "almost done."

**Checks.** Call `run_checks()` until it reports every check passing, and finish with one full `run_checks()` call. Do not run the checks yourself.

## Steps

> **Operator notes first.** First call `getOperatorNotes`; if it returns notes, act on them before anything else. They are the operator's steer for this attempt (a send-back, retry or re-queue note) and outrank the defaults below.

> **A design gap is a failure, not a state.** If the committed design leaves something unimplementable, such as a relationship no dynamic view calls, say so and stop with your work unpublished rather than recording "Pending architect amendment" or anything like it: nothing ever reads such a note, and the activity would finish with the gap in it.

> **State changes go through the `aiarch-state` MCP tools, not hand-edits.** Where a step below says to record a service contract, phase artifact, or testing artifact and "commit onto branch", do it with the matching tool — `recordServiceContract` / `recordPhaseArtifact` / `recordTestingState` — and finish with `publishDraft`. Do **not** hand-edit `.aiarch/state/project.json` or run `git` for state; only source/doc **files** (code, docs) are git-committed by you. See [[the-method-project-state]].

1. **Read the contract** from `.aiarch/state/project.json` → `.serviceContracts["<contractKey>"]` — the component's `contractKey`, not its kebab id; read it per [[the-method-project-state]]. It carries `Layer`, `Ops`, `Inbound`/`Outbound`, `DataContracts`, `ErrorModel`, `Idempotency`. Implement exactly it. If it has a gap, do NOT widen it (see `junior-developer`).
2. **Implement** in the package the contract names — the `goPackage` in `.serviceContracts["<contractKey>"]` (its `Layer` fixes the layer). Stay inside the component. Do NOT edit `*/generated/`. Commit onto `activity/<activity_id>`.
   - **The job already generated the contract.** `<goPackage>/contract.gen.go` and `fake/fake.gen.go` exist before you start; never edit them and never write your own generator. Commit them with your code.
   - **The file layout is fixed for every app**: one hand-written file named `<package leaf><stereotype>.go` (`internal/resourceaccess/todolist/todolistaccess.go`, `internal/manager/list/listmanager.go`, `internal/engine/pricing/pricingengine.go`). The arch check rejects any other file.
   - **Nothing hand-written is exported.** The generated constructor is the only way in: `contract.gen.go` declares `New<Infra><Iface>` (ResourceAccess) or `New<Iface>` (Manager, Engine, Utility) and delegates to an UNEXPORTED builder you write in the file above: `new<Infra><Iface>` / `new<Iface>` with the same parameters, returning the interface. The concrete type stays unexported.
   - **A Manager supplies its workflows.** Its builder returns a type with a method `WorkerManifest() genWorkerManifest`, listing its workflows, its activity options and its activity dependencies. `worker.gen.go` is generated at integration and reads this method; the generated `RegisterManagerWorker` panics at boot without it.
   - **Dependencies: the job owns the module graph.** To use a package, add the import and call `run_checks()`: it tidies the module first. Then commit `go.mod` and `go.sum` with your code. Never run `go get` or `go mod tidy` yourself; the sandbox has no module proxy, so they fail. Imports are limited to the framework's menu (the platform modules, your own module, and the sanctioned drivers: `pgx`, `go-git`, `go.temporal.io`, `github.com/google/uuid`, the MCP SDK); the arch check rejects anything else, so do not work around it.
3. **Verify YOUR code.** Call `run_checks()`.
4. **No tests here.** Construction builds the component only. Do NOT generate, and do NOT write or edit any `_test.go`: construction starts after the test-plan review and does not read the plan; and the integration task generates the black-box scenario tests from the reviewed plan, whose subjects come from the generated `scenariocompose` package, and runs them against the integrated component. The arch gate rejects any other test in a component package `[ARCH-TEST-COMPOSE]`.
5. **Stop.** Do not mark phase status (the Manager owns it) and do not merge. Leave the PR for the gate.

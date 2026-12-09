# /acceptance-test-plan <activityId>

> The Acceptance Test Plan step (N-ATP): fill the acceptance plan form, the use-case paths no single client plan covers, so the M-ACCEPT milestone can run them against the composed app and a failure routes to a named activity.

**Arguments** — `$ARGUMENTS` is `<activity_id>` (one token). Work lands on the shared activity branch `activity/<activity_id>` and its single PR — you are contributing commits to a PR that already exists. Do NOT open a second PR.

**Agent + skills.** Work to the standard of the **`test-engineer`** agent (`.claude/agents/test-engineer.md`). Follow **[[the-method-testing]]** (§ Writing a test plan) and **[[the-method-project-state]]** for the shape of `.aiarch/state/project.json`: read it only through the `aiarch-state` MCP read tools (`getTestPlanForm`, `getCommittedSlot`, `projectStateReadProject`); this step has no shell, so no jq. Write it only through `recordPhaseArtifact`.

**Goal / intention.** Each client's own test plan proves that client against its own contract. Some use-case paths no single client projection can cover: the path an agent walks through the REST API and a member sees in the browser, the path an event enters before any client, the reply that comes back to an actor who did not make the call. Those paths are the *residual*, and the platform computes it from the committed use cases and lays it out as the acceptance plan form; you never choose it (`listAcceptanceScenarios` says why each variant is residual). Each variant, `<scenario>@<client>`, is the use-case path as one actor walks it through that client, so a path that leaves one client mid-way has steps on two contracts. Your job is the fill. "Done" means every hole of the acceptance form is filled and `checkTestPlan` reports nothing `[VALUE]`. This step writes no test code, adds or drops no variant, and never reads the source: you see the contracts and the use cases.

**Checks.** Call `run_checks()` until it reports every check passing, and finish with one full `run_checks()` call. Do not run the checks yourself.

## Steps

> **Operator notes first.** First call `getOperatorNotes`; if it returns notes, act on them before anything else. They are the operator's steer for this attempt (a send-back, retry or re-queue note) and outrank the defaults below.

1. Run the procedure of [[the-method-testing]] (§ Writing a test plan) once, for the contract key `acceptance`: `getTestPlanForm` with `acceptance` (a large form arrives as a saved file path, so Read it in pages with offset/limit), fill it in the file `.aiarch/fill/acceptance.json`, `checkTestPlan` with its `fillPath` until it reports nothing, then `recordPhaseArtifact` once with mapKey `acceptance` and the same `fillPath`. There is one acceptance plan per project. A step input a client plan already answers is a ref to that plan's literal, `plan:<component>:<hole>.result`, not a restated value. A variant with browser steps also answers its browser hole: the principal whose browser every web step of it runs in, since one launch serves one browser identity `[RUNAS]`. This step holds no `reportPlanBlocker`: when the check's own findings are clean but it lists findings this plan does not own, do not contort the fill; finish the task with a summary naming each listed finding for the operator to route (the procedure's last step).
2. `publishDraft`.
3. **Stop.** Do not mark phase status (the Manager owns that) and do not merge. Leave the PR open for the gate.

# /frontend-test-plan <componentId> <activityId>

> The Flows step of a frontend activity: fill this UI surface's generated plan form, in parallel with construction, so the integration task can generate the black-box flow tests from the fill and run them against the integrated surface.

**Arguments** — `$ARGUMENTS` is `<component_id> <activity_id>`. Parse once; do not swap them. Work lands on the shared activity branch `activity/<activity_id>` and its single, existing PR. Do NOT open a second PR.

**Agent + skills.** Work to the standard of the **`test-engineer`** agent (`.claude/agents/test-engineer.md`). Follow **[[the-method-testing]]** (§ Writing a test plan) and **[[the-method-project-state]]** for the shape of `.aiarch/state/project.json`: read it only through the `aiarch-state` MCP read tools (`getTestPlanForm`, `getCommittedSlot`, `projectStateReadProject`); this step has no shell, so no jq. Write it only through `recordPhaseArtifact`.

**Goal / intention.** Per ch. 9, a test engineer is "not a tester, but a full-fledged software engineer" whose code exists to break the system; per ch. 11 a Client's test plan is scheduled early. On this platform the scenarios are derived from the committed use-case activity diagrams, and the platform lays them out as the surface's plan form: for a browser surface, per step the user's gesture on the approved design's screens and what the user is shown after it. Your job is the fill. "Done" means every hole of the form is filled and `checkTestPlan` reports nothing `[VALUE]`. This step writes no test code, adds or drops no scenario, does not judge the design concept's aesthetics, and never reads the surface's source: you see the approved design (`.phaseArtifacts.uiDesign[<component_id>]`), the contract and the use cases.

**Checks.** Call `run_checks()` until it reports every check passing, and finish with one full `run_checks()` call. Do not run the checks yourself.

**Sent back from integration.** If your operator notes report plan defects, integration has alleged that named holes of the fill are answered wrongly. The note is a claim to check, not evidence. Re-derive only the named holes from the design, the contract and the use case, and change an answer only where the claim holds; an answer that follows from them stays as it is, because integration must then fix the surface. Do not copy a value from the implementation or from an observed result into an answer. To let the answers stand, still re-record the fill unchanged with `recordPhaseArtifact`, then `publishDraft`: the job fails a run that does not advance the branch, and an unchanged plan publishes a re-affirm commit.

## Steps

> **Operator notes first.** First call `getOperatorNotes`; if it returns notes, act on them before anything else. They are the operator's steer for this attempt (a send-back, retry or re-queue note) and outrank the defaults below.

1. Run the procedure of [[the-method-testing]] (§ Writing a test plan) for each contract of the surface (its own and each facet's): `getTestPlanForm` with the contract key (a large form arrives as a saved file path: Read it in pages with offset/limit), fill `.aiarch/fill/<contract key>.json`, `checkTestPlan` with its `fillPath` until it reports nothing, then `recordPhaseArtifact` once with mapKey = the contract key and that `fillPath`. Say what the user does, not how the control is built: the platform checks that the design's role takes the action and that the built surface has every element the design names. When the check lists findings this plan does not own and its own findings are clean, the procedure's last step (`reportPlanBlocker` with `fillPath` and the references it prints) replaces the record; so may an own `[DISC]` finding no honest fill meets.
2. `publishDraft`.
3. **Stop.** Do not mark phase status (the Manager owns it) or merge; leave the PR open.

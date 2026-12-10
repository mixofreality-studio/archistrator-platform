# /service-test-plan <componentId> <activityId>

> The Test Plan step of a service activity: fill this component's generated plan form, in parallel with construction, so the integration task can generate the black-box tests from the fill and run them against the integrated component.

**Arguments** — `$ARGUMENTS` is `<component_id> <activity_id>` (two space-separated tokens). Parse once; do not swap them. Work lands on the shared activity branch `activity/<activity_id>` and its single PR — you are contributing commits to a PR that already exists. Do NOT open a second PR.

**Agent + skills.** Work to the standard of the **`test-engineer`** agent (`.claude/agents/test-engineer.md`). Follow **[[the-method-testing]]** (§ Writing a test plan) and **[[the-method-project-state]]** for the shape of `.aiarch/state/project.json`: read it only through the `aiarch-state` MCP read tools (`getTestPlanForm`, `getCommittedSlot`, `projectStateReadProject`); this step has no shell, so no jq. Write it only through `recordPhaseArtifact`.

**Goal / intention.** Per ch. 9, a test engineer is "not a tester, but a full-fledged software engineer" whose code exists to break the system; per App A the Service Test Plan is its own branch of the activity, written beside construction and joined with it at testing. On this platform the scenarios are derived from the committed use-case activity diagrams, and the platform lays them out as the contract's plan form: one hole per value or choice. Your job is the fill. "Done" means every hole of the form is filled and `checkTestPlan` reports nothing `[VALUE]`. This step writes no test code, adds or drops no scenario, and never reads the component source: you see the contract, the SRS, the glossary and the use cases.

**Checks.** Call `run_checks()` until it reports every check passing, and finish with one full `run_checks()` call. Do not run the checks yourself.

**Sent back from integration.** If your operator notes report plan defects, integration has alleged that named holes of the fill are answered wrongly. The note is a claim to check, not evidence. Re-derive only the named holes from the contract and the use case, and change an answer only where the claim holds; an answer that follows from the contract and use case stays as it is, because integration must then fix the component. Do not copy a value from the implementation or from an observed result into an answer. To let the answers stand, still re-record the fill unchanged with `recordPhaseArtifact`, then `publishDraft`: the job fails a run that does not advance the branch, and an unchanged plan publishes a re-affirm commit.

## Steps

> **Operator notes first.** First call `getOperatorNotes`; if it returns notes, act on them before anything else. They are the operator's steer for this attempt (a send-back, retry or re-queue note) and outrank the defaults below.

1. Run the procedure of [[the-method-testing]] (§ Writing a test plan) for each contract of the component: `getTestPlanForm` with the contract key (the `.serviceContracts` key, e.g. `billingEngine` for `billing-engine`; a large form arrives as a saved file path, so Read it in pages with offset/limit), fill it in the file `.aiarch/fill/<contract key>.json`, `checkTestPlan` with its `fillPath` until it reports nothing, then `recordPhaseArtifact` once with mapKey = the contract key and the same `fillPath`. A component publishing several contract facets has one plan per facet, each under its facet's key. When the check lists findings this plan does not own and its own findings are clean, the procedure's last step (`reportPlanBlocker` with `fillPath` and the references it prints) replaces the record; so may an own `[DISC]` finding no honest fill meets.
2. `publishDraft`.
3. **Stop.** Do not mark phase status (the Manager owns it) or merge; leave the PR open.

# archistrator.own.* fixtures

- `archistrator.own.project.json` is a snapshot of archistrator's `.aiarch/state/project.json`.
- `archistrator.own.appgen.json` is a snapshot of archistrator's `server/appgen.json`.

Both were taken at archistrator commit `41c9949d` (2026-12-09, test-plan redesign Task 6.15).

One edit since: the final-review fix wave (F5) stopped offering advanceClock on machine-client and
browser forms, which moves those forms' digests, so the eight web and MCP client plans' `formDigest`
were re-stamped on their new forms (no answer changed). archistrator re-stamps its own the same way.

A second edit since: RUN-047's fix (a step on an op that mints its whole result is expected as
succeeds, and no expectation states a minted part) moves the forms of eight contracts (agenticJobAccess,
billingManager, deliveryManager, mcpClient, mcpClientBilling, mcpClientOperations, operationsManager,
sourceControlAccess), so their plans' `formDigest` were re-stamped (no hole id moved). sourceControlAccess
stated 22 minted values: its steps on ops that mint their whole result (a bare string ref Def) now expect
succeeds, and its other expectations leave out the minted member (`Repo`). archistrator converts its own
plans the same way.

A third: a setup call's inputs are keyed by the catalog option's input hole ids (`setup/in/<param>`, the
spelling the form shows), so the 16 bare-parameter keys of the plans' setup calls were re-keyed (no value
changed). archistrator re-keys its own the same way.

A fourth: a form's schema table keeps a $def apart from an inline schema of equal body, and a ref target
is offered only to a parameter of its own $def (RUN-047 F5), which moves the forms of sixteen contracts;
their plans' `formDigest` were re-stamped (no hole id moved, no answer changed).

A fifth (RUN-047 review): a minted id is never a literal, at an input either (its hole takes a ref), a
probe parameter the step's Precondition mints is fixed to it, and a number id also offers succeeds. That
moves the forms of twelve contracts; their plans' `formDigest` were re-stamped (no answer changed). Check
over the snapshot now also reports 38 VALUE/minted at sourceControlAccess's literal repo refs (inputs
that a minted RepoRef or BranchRef should ref): archistrator's own re-authoring task converts them to refs.

They are archistrator's own project *as it is today*, as opposed to `archistrator.project.json`. That
older file is a November snapshot, and it stays the realistic generator fixture that modelgen,
transportgen and composegen test against.

These tests read the `.own` snapshots:

- `appgen/TestAdmitTier1_OwnProjectHasOnlyItsKnownProblems`. It pins the known own-design problem set,
  `ownOpLessSteps`.
- `appgen/TestAdmitTier1_UnderActivityBudget`.

## Refresh

1. Copy both files from the archistrator checkout:
   ```
   cp <archistrator>/.aiarch/state/project.json archistrator.own.project.json
   cp <archistrator>/server/appgen.json archistrator.own.appgen.json
   ```
2. Update the commit above.
3. Run `go test ./appgen -run 'TestAdmitTier1_OwnProject|TestAdmitTier1_UnderActivityBudget'`.
4. If archistrator's own-design re-authoring task has removed the prose-label op "" steps, empty
   `ownOpLessSteps`. The test then asserts no Local problem at all.

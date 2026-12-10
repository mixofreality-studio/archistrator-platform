---
name: the-method-service-contract
description: Design the service contract for one component before construction starts. 3–5 ops per contract, max 12, reject ≥20. Walks Appendix B contract design rules and Appendix C §6 standard check. Invoke per component during detailed-design activities in Phase 3.
---

# Service Contract

The service contract is the public face of a component — the set of operations its clients call. The decomposition (Phase 1) gave you the components; this skill turns each component into a contract that sits in the area of minimum cost. Get this wrong and the system's per-service and integration costs are non-linearly worse, regardless of how clean the architecture looked.

Invoke this skill once per component during Phase 3's detailed-design activities. Each invocation produces one contract file. Together with `[[the-method-handoff]]`, this skill defines who-designs-what and to-what-standard during construction.

Per `[[the-method-doctrine]]` Directive 4 (*features as integration, not implementation*): operations on the contract are integration points where features compose — they are not implementations of features. A contract operation named after a feature is a Directive 4 violation.

## Canonical source

**Primary:** Löwy, Appendix B "Service Contract Design".

Sections walked:
- §1 "Is This a Good Design?" and §2 "Modularity and Cost" — the area-of-minimum-cost framing
- §3 "Services and Contracts" — contracts as facets; cohesive, logically consistent, independent
- §4 "Factoring Contracts" — factor down, sideways, or up
- §5 "Contract Design Metrics" — size, properties, contracts-per-service
- §6 "The Contract Design Challenge" — why this is hard and who should do it

**Standard reference:** App C §6 "Service Contract Design Guidelines" — six items, walked as a checklist at the end of every contract design.

Cross-references:
- `[[the-method-layers]]` — contracts must respect call-direction rules (Managers may queue to Managers; Engines/RA may not receive queued calls; only Managers and Clients publish or subscribe to events). The contract is the public surface those rules constrain. Includes the "Temporal mapping" table — which applies to the **Manager layer only**; Engines/ResourceAccess/Resources import no Temporal.
- `[[the-method-handoff]]` — who designs and reviews each contract.
- **Temporal vocabulary (Manager layer only).** The canonical naming and grammar for Workflow / Activity / Signal / Query / Update / Timer / Schedule / ChildWorkflow / ContinueAsNew. These names belong to the **Manager layer**, which owns Temporal; every Manager contract MUST classify each public op as one of these primitives. Engine/ResourceAccess/Resource/Utility contracts carry no Temporal classification.

## Input

State is git-as-DB: all of this lives in `.aiarch/state/project.json` (a typed JSON aggregate), NOT in `designs/<product>/*.md` files. Markdown/DSL is a render-on-read of the typed state, never the source of truth.

- The component from the committed **architecture** artifact in `project.json` (its name, layer tag, description, and the relationships into and out of it).
- The component's relevant **operational concepts** from the committed operational-concepts artifact (sync/queued map entries, pub/sub events, layered interaction notes).
- The **hand-off model** from the committed handoff artifact — who designs and who reviews.

## Output

The contract is a **typed entry in `.aiarch/state/project.json` under `.serviceContracts["<contractKey>"]`** — the component's `contractKey` (camelCase, server-derived from its kebab id: `billing-engine` → `billingEngine`; read it from the component's `contractKey` on the committed System, `.slots["5"].model.components[]`) — git is the database. It is NOT a `designs/.../contracts/<ComponentName>.md` file; any markdown (including the Step 8 template) is a render-on-read of that JSON.

The JSON shape mirrors the Go `ServiceContract` type (`internal/resourceaccess/projectstate/servicecontract.go`): `Component`, `Layer`, `Stereotype`, `Volatility`, `Status` (`IN-DESIGN` | `FROZEN`), `Inbound` / `Outbound` parties, `Ops` (operation signatures + their I/O structs), `DataContracts`, `ErrorModel`, `Idempotency`, `Revisions`.

The `.serviceContracts` map accumulates the per-component contract corpus that drives Phase 3 construction. A construction agent reads its component's entry directly from `.serviceContracts["<contractKey>"]` in project state. Repeat the skill for each component.

## Procedure

### Step 1 — Enumerate operations the component must expose

From the architecture and operational concepts:

- For each dynamic view that touches the component, list the operations a caller invokes on it.
- For each event the component publishes or subscribes to (Managers and Clients only — per `[[the-method-layers]]`), list it as a pub/sub interaction, not a contract operation.
- For each cross-Manager queued call into this component, list the queued operation.

Do not invent operations to anticipate features. Each operation must trace to a current operational-concepts entry. New operations to support new use cases are added later, when those use cases are designed; the contract evolves with the system.

**Every API has a use case.** Every operation you add must be called by a use case's dynamic view; add the call (or a use case) or don't add the op. methodcheck `CONTRACT-OP-REACHED` is an Error: it fails the repo's method check and the `recordServiceContract` write that leaves an op uncalled.

**A write needs a read; an id needs a mint; a decision needs a difference.** The three design-time existential gates hold at contract granularity too `[OBS-E, PRE-E, DISC-E]`.
- **Observe.** Any op of any contracted component that is not read-only (`readOnly: true`), which a projected scenario expects outputs or states from, needs a reader of what it changes `[OBS-E]`. The reader must be read-only and NON-BLOCKING: a result-returning write such as a receipt does not count. It is a read-only op of the same contract or of a same-layer peer contract that shares its state (for a ResourceAccess, another ResourceAccess over the same Resource); a reader in another layer does not count, and a dynamic view calls it `[OBS-E]`. An op that waits for something to happen (a long poll: `Subscribe`, `Await`, `Wait*`) declares `blocking: true`, and a long poll (`Subscribe`, `Await`, `Wait*`) does not count as a reader, because a probe may not call it `[OBS]`; every other read declares `blocking: false`; a read-only op named for a long poll that declares neither is refused `[CONTRACT-BLOCKING-DECLARED]`. A bus needs a non-blocking read of what was delivered that a dynamic view calls. If no use case calls such a read, the architecture is wrong: raise it rather than invent an unreached op `[OBS-E]`.
- **A Manager op's readOnly flag is derived.** It is what the op's drawn call chain does: an op whose chain writes is a write, whatever the contract says. Authoring `readOnly: true` on such an op is refused (`ManagerReadOnlyConflict`, naming the use case, scenario and node where the chain writes). To keep the flag, draw the op's chain as a read-only path; otherwise drop the flag.
- **Create.** An id a scenario must create first is a named scalar `$defs` entry (for example `TodoId` or `ListId`: a string or integer definition with no enum), never an inline `string` param; the obligation engine raises a precondition, set up through the component's own create op, only for a named id definition `[PRE-E]`. Give the component an op that mints each such id.
- **Differ.** A read-only decision whose answer alone decides a scenario's branch answers every branch non-zero (an outcome enum, for example decision: permitted|refused, not a bare boolean) or refuses via a contract error code; a zero answer is indistinguishable from a null subject `[DISC-E]`.
- **Findings arrive typed.** A design finding owned by detailed design reaches you as an AmendContract remedy over this contract, one of: AddReadOp (add a non-blocking read over the state), MarkNonBlocking (the existing read is not a long poll), AddMintOp (add an op that creates the id definition), AddWriterOp (add an op that writes the state), MarkReadOnly (the op is a read declared as a write), WidenResult (the answer must be able to differ between branches), WidenParam (a parameter's schema admits no value); AddEntryRoute (a browser surface's screen needs an entry route) is the frontend detailed design's, not yours. Apply it as a contract change and call the op from a dynamic view, or raise it when only the architecture can change the view `[OBS-E, CONTRACT-OP-REACHED]`.
- **Every Manager, Engine and ResourceAccess op declares `error: true`**, even a total one `[CONTRACT-OP-ERROR]`.
- **Name the refusals: `errorModel` and `errorKinds`.** Declare the contract's error codes as `errorModel` (`{"def": "<the error $def>", "discriminator": "kind"}`, whose string enum is the codes) and map, in `errorKinds`, every code that is not itself a kind of the contract's layer to one: a Manager's (or a Client's) to the errorcode kinds (ContractMisuse, NotFound, Unauthorized, FailedPrecondition, Infrastructure), a ResourceAccess's or a Utility's to the resourceaccess kinds (Transient, RateLimited, Infrastructure, Auth, NotFound, Conflict, QuotaExhausted, ContentPolicy, ContractMisuse), an Engine's to the engine kinds (ContractMisuse, InvalidInput, InternalInvariant) `[CONTRACT-ERROR-KIND]`. The wire carries only the layer's kinds, so an unmapped code reaches a caller as an infrastructure failure, and a test plan can arm a fault only with a code the model declares (or, with no model, a kind of the layer).

### Step 2 — Group operations into contract(s)

Per App B §3.2: a contract is a *facet* of the service. A service may support one or two contracts (App B §5.4 / App C §6.4). Most services have one.

Group operations so that the operations within a single contract are:

- **Logically consistent.** All operations belong to the same facet. `ReadCode()` and `OpenPort()` are not the same facet (App B §4.2 "Factoring Sideways").
- **Cohesive.** The contract describes the interaction completely — no missing operation that callers will need (App B §3.3).
- **Independent.** The contract does not depend on another contract to make sense (App B §3.3).

If a candidate operation does not fit any of the existing groups, split it into a separate contract. App B §4 names the three factoring moves:

| Move | When | How |
|---|---|---|
| Factor down | An operation makes sense only for some implementations (e.g., `AdjustBeam` only for optical scanners) | Move it to a derived contract; let the base contract serve the broader population |
| Factor sideways | Operations are unrelated facets (e.g., reading vs port management) | Split into two independent contracts, both supported by the same service |
| Factor up | The same operation appears in unrelated contracts and belongs equally to both (e.g., `Abort`, `RunDiagnostics`) | Pull it into a common base contract |

### Step 3 — Apply the size metrics (App B §5.2 / App C §6.2)

| Operation count | Verdict | Action |
|---|---|---|
| 1 | Suspect | Investigate — too coarse, too few parameters? Factor up into a wider contract, or fold into the next subsystem. App B §5.2: *"a contract with just one operation is a red flag."* |
| 2 | Suspect for the same reason | Same investigation |
| **3–5** | **Target range** | Proceed |
| 6–9 | Drifting away from minimum cost | Look for collapsible operations |
| 10–12 | Borderline poor | Look hard for factoring opportunities; document why if you keep it |
| ≥ 13 | Poor design | Must factor. Do not waive. |
| ≥ 20 | **Reject** | App B §5.2 / App C §6.2.d: *"You must immediately reject contracts with 20 operations or more."* No justification can save this. Return to Step 2. |

The size metric is an evaluation tool, not a validation tool (App B §5.5). Passing the size metric does not prove the contract is good — but failing it proves the contract is bad.

### Step 4 — Apply the property-and-shape rules

- **No property-like operations** (App B §5.3 / App C §6.3). `GetX` / `SetX` pairs leak state shape to clients. Replace with behavioural operations: `DoSomething`, not `GetSomethingAndDecideWhatToDo`.
- **No CRUD shape.** A contract whose operations are `Create / Read / Update / Delete` is a data contract pretending to be a service contract. If the component is genuinely a CRUD store, it is a ResourceAccess and its contract should still expose business-meaningful operations, not raw CRUD.
- **Contracts per service: 1 or 2** (App B §5.4 / App C §6.4). Three or more independent contracts on one service usually signals the service is too big — split the service, or merge two of the contracts into the next-best facet.

### Step 5 — Verify layer interaction rules against the contract

Cross-reference `[[the-method-layers]]`:

| The contract's component is | Then operations must... |
|---|---|
| Manager | Be invokable by Clients and by other Managers (queued). May call Engines / ResourceAccess. May publish / subscribe to events. |
| Engine | Be invokable by Managers (and ResourceAccess in rare cases). No queued operations on this contract. No events published. |
| ResourceAccess | Be invokable by Managers and Engines. No queued operations. No events published. |
| Resource | Domain-specific contract. No queued operations. No events published. |
| Utility | Invokable by anyone. |
| Client | Every Client has a contract, and nobody authors it. A browser surface's is derived from its dynamic-view labels when its UI design is recorded. A machine client's is derived from the operations of the Manager behind it when that Manager's contract is recorded: one per route or tool its views reach. Its scenarios then run through that client against the real components below it. `recordServiceContract` refuses layer `client`. |

**Names are Go.** `interface.name` and each operation name are exported Go identifiers, one spelling, recorded capitalised: the plan compares operation names exactly, and a dynamic view's label still resolves because labels match ignoring case. Each param name is a Go identifier that is no keyword and no name the generated code uses (`rc` among them). `recordServiceContract` refuses anything else and lists them.

If the contract violates a layer rule (e.g., an Engine contract that publishes events), the violation is **in the decomposition**, not in the contract. Return to `[[the-method-architecture]]` and fix it there.

### Step 5b — Classify Manager operations by Temporal primitive

**Every Manager is Temporal-hosted.** Durable execution is mandatory for every Manager (`[[platform-runtime-doctrine]]`), and generation always emits the Manager's Temporal layer: its worker, its Activities and their workflow-side invokers. There is no plain synchronous Manager, so do not design one, and do not write a contract note that calls the Manager synchronous, in-process or Temporal-free.

**Temporal is a Manager-layer concern only.** The Manager layer owns workflow/sequencing and is the *only* layer that imports or references Temporal. Engine, ResourceAccess, Resource, and Utility code MUST NOT import Temporal or carry any Temporal classification on their contracts. When a Manager workflow needs to make a call that does I/O (a ResourceAccess op), the Manager wraps that call in a Temporal **Activity it defines and registers itself** — the Activity body delegates to the plain ResourceAccess method. Pure, deterministic Engine ops are called directly from workflow code (no Activity wrapper, because replay re-derives the same result).

So the "op kind" classification below applies to **Manager contracts only**:

| Component layer | Temporal classification | Notes |
|---|---|---|
| Manager | `Workflow` (entry method invoked via `StartWorkflow`) · `Signal` (handler invoked via `SignalWorkflow`) · `Query` (handler invoked via `QueryWorkflow`, read-only) · `Update` (handler invoked via `UpdateWorkflow`, validated write with response) · `Schedule` (a recurring workflow registered at startup; not invoked directly by callers) | A single Manager service-contract typically lists multiple `Workflow` ops (one per use-case method) and the `Signal` / `Query` / `Update` ops the inflight workflows accept. **In addition**, the Manager contract documents the **Activities it registers** — one per ResourceAccess call the workflow makes — each with its `RetryPolicy` name (e.g., `default`, `aggressive`, `externalGateway`) and explicit timeouts (`StartToClose`, optional `ScheduleToClose`, `HeartbeatTimeout` for long-running). These Activities are the Manager's implementation surface, not public ops callers invoke. |
| Engine | **None.** A plain, deterministic, no-I/O function. Imports no Temporal. The contract MUST declare the determinism guarantees (no `time.Now()`, no RNG, no global mutable state, no I/O) so the calling Manager can safely invoke it directly from workflow code. Naming: imperative or noun-phrase, NOT past tense. |
| ResourceAccess | **None.** A plain method that performs I/O. Imports no Temporal. The contract declares **idempotency** and **error-retryability** (which error classes are transient vs terminal — a property of the operation, not of Temporal), plus a non-normative **orchestration guidance** note (recommended timeout, which errors are terminal). The Manager that calls this op wraps it in a Temporal Activity and chooses the actual `RetryPolicy`/timeouts at that call site. |
| Resource | **None** — storage/external systems, not Temporal participants. | |
| Utility | **None** — synchronous in-process. | |

A Manager contract lacking the Temporal classification (on its public ops *and* its registered Activities) is **incomplete**, not a "minor omission" — the classification drives downstream construction (Worker registration, signal/query handler wiring, RetryPolicy selection). Conversely, **any Temporal classification appearing on an Engine, ResourceAccess, Resource, or Utility contract is a layer violation** — those layers do not know Temporal exists.

### Step 5c — Walk the `[[the-method-layers]]` Temporal mapping (Manager contracts only)

If this contract is a **Manager**, walk the mapping in `[[the-method-layers]]` "Temporal mapping" for every public op and every Activity the Manager registers. If a public op falls outside that table (e.g., a Manager op invoked via direct method call rather than `StartWorkflow`), revise the op's classification. Every Manager is Temporal-hosted (Step 5b), so hosting is not a choice to revise.

Do not allow a public op on a Manager contract that bypasses Temporal.

If this contract is an **Engine, ResourceAccess, Resource, or Utility**, skip this step entirely — these layers do not participate in Temporal and their contracts carry no Temporal classification (per Step 5b).

### Step 6 — Verify reuse-readiness

App B §3.3 / §4: good contracts are reusable in principle even when no one else plans to reuse them today. The reusability lens catches:

- Operations specific to the current implementation (e.g., `ScanBarcode128` vs `ReadCode`) — too narrow.
- Operations describing a workflow (`StartOrderThenReserveStockThenChargeCard`) — UI flow leaking into the contract.
- Operations that would change if the underlying technology swapped — encapsulation broke.

Ask: *"If a second team built a different service implementing the same business facet, would they implement this contract unchanged?"* If yes, the contract is reusable. If no, revise.

### Step 7 — Walk the App C §6 standard check

Six items. Each marked PASS / WAIVED (with justification) / FAIL (return to Step 2).

| # | Guideline | How to verify against this contract | Status |
|---|---|---|---|
| 1 | Design reusable service contracts | The reuse test from Step 6 passes — the contract describes a business facet, not an implementation | |
| 2a | Avoid contracts with a single operation | Operation count ≥ 2; if exactly 2, both have been justified | |
| 2b | Strive for 3–5 operations | Operation count is in [3, 5] (preferred) or [3, 9] (acceptable with justification) | |
| 2c | Avoid contracts with more than 12 operations | Operation count ≤ 12 | |
| 2d | Reject contracts with 20+ operations | Operation count < 20 — non-waivable | |
| 3 | Avoid property-like operations | No `GetX` / `SetX` pairs; no operations whose name reveals state shape | |
| 4 | Limit contracts per service to 1 or 2 | This service supports ≤ 2 contracts total (counting this one) | |
| 5 | Avoid junior hand-offs | Per the committed handoff artifact, this contract is being designed by the architect or a senior developer — not a junior | |
| 6 | Only architect or competent senior developers design contracts | Designer named in the committed handoff artifact's contract assignment table | |

Items 2d, 5, and 6 are non-waivable. The others may be waived with a written justification.

### Step 8 — Record the contract in `project.json .serviceContracts["<contractKey>"]`

The canonical form is the typed JSON entry (shape in **Output** above). The markdown below is the equivalent **human rendering** — use it to review the contract, but the source of truth is the JSON in `.aiarch/state/project.json`, not a `designs/*.md` file:

```markdown
# Service Contract — <ComponentName>

Component: <ComponentName>
Layer: <Manager | Engine | ResourceAccess | Resource | Utility>
Designer: <name from the committed handoff artifact>
Reviewer: <architect>
Date: <YYYY-MM-DD>

## Facets (contracts)

This service supports N contract(s):
1. `I<Name>` — <one-sentence facet description>
2. (optional second contract — non-business cross-cutting facet only, e.g., diagnostics)

## Contract 1 — `I<Name>`

### Description
What facet of the service this contract represents. Written in business language, not implementation language.

### Operations

**Manager contract** — include the "Temporal kind" column:

| Operation | Temporal kind | Inputs | Output | Behaviour |
|---|---|---|---|---|
| `op1(a, b)` | Workflow / Signal / Query / Update / Schedule | `a: TypeA, b: TypeB` | `ResultC` | Behaviour described as a contract: pre-condition, post-condition, side-effects, sync/queued. For Workflows: name the workflow id derivation. For Signals/Queries/Updates: name the WorkflowType this op handles. |
| `op2(x)` | ... | `x: TypeX` | `void` | ... |

**Engine / ResourceAccess / Resource / Utility contract** — omit the "Temporal kind" column entirely (these layers import no Temporal — see Step 5b):

| Operation | Inputs | Output | Behaviour |
|---|---|---|---|
| `op1(a, b)` | `a: TypeA, b: TypeB` | `ResultC` | Pre-condition, post-condition, side-effects. For ResourceAccess: declare idempotency + error-retryability (transient vs terminal) + advisory orchestration guidance (recommended timeout). For Engines: declare determinism guarantees. |
| `op2(x)` | `x: TypeX` | `void` | ... |

**Layer rules the record verb enforces.** An Engine's interface name ends in `Engine`, a ResourceAccess's in `Access`. Every Engine, ResourceAccess and Manager operation declares `error: true`, even a total one, whose implementation simply returns nil: never reason "total, so no error". The arch gate refuses anything else at construction, when the contract is frozen, so `recordServiceContract` refuses it at record time. A Utility or Client operation may declare `error: false`.

### Layer interaction notes
- Callers: <list of Manager / Client names from the committed architecture artifact>
- Sync or queued: <per the committed operational-concepts artifact sync/queued map>
- Events published: <none for Engine / RA / Resource; events listed for Manager and Client>
- Events subscribed: <same constraint>

**Manager contracts only** — add these Temporal-infrastructure notes:
- Task queue: <e.g., `system-design`, `construction` — one queue per Manager>
- Workflow id derivation: <how the workflow id is computed from inputs, e.g., `{projectId}:{artifactKind}`>
- Activities registered: <one per ResourceAccess call this Manager's workflows make — each wrapping a plain RA method, with its RetryPolicy name and timeouts. The RA component imports no Temporal; the Activity wrapper lives here, in the Manager.>
- RetryPolicy library reference: <link to the committed operational-concepts artifact "Activity RetryPolicies" section>

## Factoring decisions

- <Why these operations belong together as one facet>
- <Any factor-down, factor-sideways, or factor-up decisions taken; cite App B examples>
- <Any operation that was tempting to add and was rejected, with reason>

## Reuse review

How a different team implementing the same business facet would implement this contract unchanged. If they would have to change it, identify which operation leaks the current implementation and revise.

## App C §6 standard check

| # | Guideline | Status | Justification (if waived) |
|---|---|---|---|
| 1 | Reusable | PASS | |
| 2a | ≥ 2 operations | PASS | |
| 2b | 3–5 operations | PASS (4 ops) | |
| 2c | ≤ 12 operations | PASS | |
| 2d | < 20 operations | PASS | |
| 3 | No property-like ops | PASS | |
| 4 | ≤ 2 contracts per service | PASS | |
| 5 | Not a junior hand-off | PASS (designer: senior-dev-1) | |
| 6 | Architect or senior designer | PASS (designer: senior-dev-1, reviewer: architect) | |

## Open questions for review

- <Anything the architect should resolve before sign-off>
```

## Exit criteria (for router)

- A `.serviceContracts["<contractKey>"]` entry exists in `.aiarch/state/project.json` (shape per **Output**)
- Operations are listed with inputs, outputs, and behaviour
- Operation count is in [3, 12] (or in [2, 12] with a written justification for the low count); count is **never** ≥ 20
- No property-like operations
- Number of contracts on the service is 1 or 2
- Layer interaction rules respected (verified against `[[the-method-layers]]`)
- Designer and reviewer named per the committed handoff artifact
- All nine App C §6 items are PASS or WAIVED with justification — items 2d, 5, and 6 are PASS only (non-waivable)
- Architect has reviewed (review chain from the committed handoff artifact)

Repeat per component until every Manager, Engine, ResourceAccess, and Resource has a contract file. Then construction may begin on a per-component basis.

## When to revisit a contract

- A new use case the contract was not designed for needs to invoke the component — review whether the use case is an integration of existing operations (preferred) or whether a new operation is required (re-run this skill, append a revision)
- A `[[the-method-scope-change]]` event modifies the component's responsibility — re-run this skill for that component
- A code review during construction reveals the contract leaks implementation — re-run from Step 6

## Anti-patterns to reject

- **Fat managers (≥ 20 operations)** — App B §5.2 / App C §6.2.d: non-waivable. Return to Step 2 and factor.
- **Property-style operations** (`GetX` / `SetX`) — these are CRUD, not service operations. App B §5.3.
- **Contracts that mirror UI flows** — UI volatility leaks into the contract. The contract is the integration point; the UI sequences calls to it, not the other way round.
- **CRUD-shaped contracts on Managers** — Managers orchestrate behaviour, not data. CRUD on a Manager means the Manager is misclassified as a data store.
- **One-operation contracts** — App B §5.2 red flag. Investigate before accepting.
- **Three or more contracts on one service** — App C §6.4 violated. Split the service or merge facets.
- **Designing contracts to pass the metrics** — App B §5.5 explicitly warns against this. Design for cohesion and reuse; if the contract is good, the metrics follow.
- **Junior hand-off without architect review of every contract** — App C §6.5 / §6.6 violated. Non-waivable.
- **Skipping the App C §6 check** — the check is what makes contract review reproducible across the team.

package methodcheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// project.go holds the LIGHTWEIGHT STRUCTURAL mirror of the committed
// `.aiarch/state/project.json` document. It decodes the SAME on-disk shape the
// aiarch projectstate codec writes (captured verbatim from EncodeProjectJSON), but
// carries ONLY the fields the ported rules + the alignment check read. Enums are
// decoded from their canonical camelCase wire NAMES (the shape the SPA + the git
// store persist). framework-go imports nothing from aiarch — these are independent
// structs that happen to mirror the same JSON contract.

// ---- enum string constants (mirror projectstate/enumjson.go wire names) ----

// Component kinds (the `kind` field of a System component).
const (
	kindClient         = "client"
	kindManager        = "manager"
	kindEngine         = "engine"
	kindResourceAccess = "resourceAccess"
	kindResource       = "resource"
	kindUtility        = "utility"
)

// Layer wire names (the `layer` field of a System component).
const (
	layerClient         = "client"
	layerManager        = "manager"
	layerEngine         = "engine"
	layerResourceAccess = "resourceAccess"
	layerResource       = "resource"
	layerUtility        = "utility"
)

// CallMode wire names.
const (
	modeSync        = "sync"
	modeQueued      = "queued"
	modeEventPubSub = "eventPubSub"
)

// Component build-status wire names (the optional `buildStatus` field). Absent (the
// empty string) means BUILT — a component expected to carry code.
const (
	buildStatusPlanned  = "planned"  // designed but not yet constructed; no code expected yet
	buildStatusExternal = "external" // framework-provided (Utility only); no app code of its own
)

// EdgeKind wire names.
const (
	edgeControlFlow = "controlFlow"
	edgeGuardedFlow = "guardedFlow"
)

// ActivityNodeKind wire names (only the ones the activity-diagram rules —
// including the path walker in activitypaths.go — read).
const (
	nodeStart    = "start"
	nodeAction   = "action"
	nodeDecision = "decision"
	nodeMerge    = "merge"
	nodeFork     = "fork"
	nodeJoin     = "join"
	nodeEnd      = "end"
	nodeSwitch   = "switch"
)

// UseCase trigger wire names (the `trigger` field of a use case). They are the CC-*
// family's alignment key against the activity diagram's entry nodes: a timer-triggered
// use case must enter on a timeEvent, a busMessage one on an acceptEvent, and a
// clientAction one on neither (see ccTriggerEvent in rules_callchain.go).
const (
	triggerClientAction = "clientAction"
	triggerTimer        = "timer"
	triggerBusMessage   = "busMessage"
)

// UML event node kinds (standard UML alternative diagram entries alongside a plain
// `start` node): a timeEvent fires on a schedule/timer, an acceptEvent fires on an
// external signal. Both are legal ENTRY points for an activity diagram — a diagram
// whose only ingress is one of these nodes is well-formed even though the node
// itself carries no incoming edge (it is not an orphan; nothing "leads into" a
// trigger). See ucActivityDiagram (rules.go) / ucActPresent (rules_statevalidation.go).
const (
	kindTimeEvent   = "timeEvent"
	kindAcceptEvent = "acceptEvent"
)

// Further node kinds beyond the control-flow set above: a sendSignal is a REPLY to the
// linked actor (no payload), a note a human comment, and a swimLane the structural
// carrier of a node's RoleName/LinkedActorID. Activity diagrams carry sequencing only
// (test-plan redesign §4): there is no objectNode, inState or anchor. methodcheck only
// mirrors the kinds; scenario_adapter.go hands the wire kinds through verbatim.
const (
	kindSendSignal = "sendSignal"
	kindNote       = "note"
	kindSwimLane   = "swimLane"
)

// activityNodeKinds is the closed enum of node kinds an activity diagram may carry.
// A kind outside it (objectNode among them) is refused at decode.
var activityNodeKinds = map[string]bool{
	nodeStart: true, nodeAction: true, nodeDecision: true, nodeMerge: true, nodeFork: true,
	nodeJoin: true, nodeEnd: true, nodeSwitch: true, kindSwimLane: true, kindNote: true,
	"loop": true, "goto": true, "interruptEdge": true,
	kindTimeEvent: true, kindAcceptEvent: true, kindSendSignal: true,
}

// Classification wire names.
const classCore = "core"

// CheckStatus wire names.
const (
	checkPass   = "pass"
	checkWaived = "waived"
	checkFail   = "fail"
)

// Axis wire names.
const (
	axisSameCustomerOverTime  = "sameCustomerOverTime"
	axisAllCustomersAtOneTime = "allCustomersAtOneTime"
)

// DeliveryStyle wire names.
const (
	styleCloud = "cloud"
	styleLocal = "local"
	styleBoth  = "both"
)

// DeploymentProfile wire names.
const (
	profileCloud = "cloud"
	profileLocal = "local"
	profileTest  = "test"
)

// ContainerSurface wire names — how a container is CONSUMED. The three
// human-facing surfaces (spa/mobile/cli) plus agentHarness are the "frontend"
// set DEP-FRONTEND-PRESENT requires; `service` is the default and is the
// back-end case, so every pre-existing document (which carries no surface at
// all) parses as a service and is unaffected.
const (
	surfaceSPA          = "spa"
	surfaceMobile       = "mobile"
	surfaceAgentHarness = "agentHarness"
	surfaceCLI          = "cli"
	surfaceService      = "service"
)

// ElementRole wire names — what an infrastructure node or external software
// system DOES. Typed so the deployment rules can find the edge gateway and the
// identity provider structurally, rather than by string-matching "Envoy" or
// "Keycloak" against a name the drafting agent chose freely. `other` is the
// default, so pre-existing documents parse unchanged.
const (
	roleGateway          = "gateway"
	roleIdentityProvider = "identityProvider"
	roleAgentHarness     = "agentHarness"
	roleOther            = "other"
)

// ReviewCommitted is the slot status ordinal that marks an architect-approved slot
// (projectstate.ReviewCommitted == iota: None=0, AwaitingReview=1, Committed=2).
// The committed JSON encodes status as the integer ordinal.
const reviewCommitted = 2

// ---- typed models (mirror the per-slot `model` JSON) ----

// MissionStatement mirrors the Mission slot model.
type MissionStatement struct {
	Vision     string      `json:"vision"`
	Objectives []Objective `json:"objectives"`
	Mission    string      `json:"mission"`
	// DeliverySurfaces are the channels the brief commits the system to (FPC W6).
	DeliverySurfaces []DeliverySurface `json:"deliverySurfaces"`
}

// Objective is one numbered business objective.
type Objective struct {
	Number    int    `json:"number"`
	Statement string `json:"statement"`
}

// Glossary mirrors the Glossary slot model.
type Glossary struct {
	Items []GlossaryItem `json:"items"`
}

// GlossaryItem is one glossary entry.
type GlossaryItem struct {
	Term       string `json:"term"`
	Definition string `json:"definition"`
	Category   string `json:"category"`
}

// ScrubbedRequirements mirrors the ScrubbedRequirements slot model.
type ScrubbedRequirements struct {
	Items []Requirement `json:"items"`
}

// Requirement is one scrubbed requirement.
type Requirement struct {
	ID        string `json:"id"`
	Statement string `json:"statement"`
}

// Volatilities mirrors the Volatilities slot model.
type Volatilities struct {
	Items []Volatility `json:"items"`
}

// Volatility is one identified volatility.
type Volatility struct {
	Name      string `json:"name"`
	Rationale string `json:"rationale"`
	Axis      string `json:"axis"`
}

// CoreUseCases mirrors the CoreUseCases slot model.
type CoreUseCases struct {
	Decisions []UseCaseDecision `json:"decisions"`
}

// UseCaseDecision pairs a use case with its inclusion rationale.
type UseCaseDecision struct {
	UseCase         UseCase `json:"useCase"`
	RejectionReason string  `json:"rejectionReason"`
}

// UseCase mirrors a use-case model.
type UseCase struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Actors         []Actor          `json:"actors"`
	Trigger        string           `json:"trigger"`
	Classification string           `json:"classification"`
	VariationOf    *string          `json:"variationOf"`
	Activity       *ActivityDiagram `json:"activity"`
}

// Actor is a use-case participant role.
type Actor struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	// Kind classifies the actor ("agent" for an automated actor that acts on someone's behalf, "system" for an external system that is a lane only);
	// empty is a human. TP-PRINCIPAL-DELEGATION reads it, and the actor's role when it is empty.
	Kind string `json:"kind,omitempty"`
}

// ActivityDiagram mirrors a use-case activity diagram.
type ActivityDiagram struct {
	Nodes []ActivityNode `json:"nodes"`
	Edges []ActivityEdge `json:"edges"`
}

// ActivityNode is a node in an activity diagram.
type ActivityNode struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`

	// RoleName + LinkedActorID are populated for a NodeSwimLane node: the lane's role
	// name and an optional link to a use-case Actor. LinkedActorID mirrors the app
	// side's nullable *string as a plain string ("" when absent) — methodcheck's
	// structural mirrors decode nullable wire fields into their zero value rather than
	// carrying a pointer (see BuildStatus/ContractKey elsewhere in this file).
	RoleName      string `json:"roleName"`
	LinkedActorID string `json:"linkedActorId"`

	// DecidedBy names WHO resolves this node's branch (rollout rulings 2026-07-31).
	// It is legal ONLY on a decision/switch kind, and it resolves exactly like a call
	// endpoint: against the System's components UNION the owning use case's actors.
	// Empty means absent (the shape every pre-rulings committed node has) — same
	// zero-value mirroring as LinkedActorID above. CC-DECIDED-BY (rules_callchain.go)
	// checks both halves; nothing here enforces them.
	DecidedBy string `json:"decidedBy"`
}

// UnmarshalJSON decodes a node strictly: an unknown field (inState, anchor, ...) or a
// kind outside the closed enum (objectNode) is refused. There is no tolerant decode.
func (n *ActivityNode) UnmarshalJSON(raw []byte) error {
	type plain ActivityNode
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var v plain
	if err := dec.Decode(&v); err != nil {
		return err
	}
	if !activityNodeKinds[v.Kind] {
		return fmt.Errorf("unknown node kind %q on node %q", v.Kind, v.ID)
	}
	*n = ActivityNode(v)
	return nil
}

// ActivityEdge is a directed edge in an activity diagram.
type ActivityEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Kind  string `json:"kind"`
	Guard string `json:"guard"`
}

// System mirrors the System slot model (Grammar A).
type System struct {
	Components    []Component    `json:"components"`
	Relationships []Relationship `json:"relationships"`
	DynamicViews  []DynamicView  `json:"dynamicViews"`
	// Waivers are conscious, justified exceptions recorded on the System (a CheckItem per waived
	// rule; SYS-SURFACE-ENTRY waives per use case, Section = the use case id).
	Waivers []CheckItem `json:"waivers,omitempty"`
}

// Component is a node in the System static architecture model.
type Component struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Kind                string   `json:"kind"`
	Layer               string   `json:"layer"`
	Encapsulates        string   `json:"encapsulates"`
	AtomicBusinessVerbs []string `json:"atomicBusinessVerbs"`

	// ContractKey is an OPTIONAL pointer to this component's `.serviceContracts[key]`
	// entry. It is the join key the alignment pass uses to resolve a SHARED-goPackage
	// secondary component: when no code package matches the component's own normalized
	// name, ContractKey → serviceContracts[ContractKey].GoPackage names the package
	// that actually implements it (several RA components fronting one git-as-DB
	// aggregate package is the motivating shape). Empty means the component carries no
	// contract pointer — the ordinary name-matched alignment applies unchanged.
	ContractKey string `json:"contractKey,omitempty"`

	// BuildStatus is an OPTIONAL per-component lifecycle marker the design carries so
	// UIs can render a "planned"/"external" badge and the alignment rules can honor
	// the component's intended state. It lives in STATE (slot-5 component JSON), not in
	// the consuming module's test config, so the same value drives both the rendered
	// badge and the gate. Empty (absent) means BUILT — the component is expected to
	// have code. See buildStatus* constants.
	BuildStatus string `json:"buildStatus,omitempty"`

	// Surface is how a Client reaches its users: web and mcpApp are hand-built under
	// webApp/src/<id>/ on the frontend lifecycle (so no Go package of its own), rest is the shared
	// generated internal/client/web, and mcpTools gets generated tool tables in
	// internal/client/<leaf>. A built Client must state one (SYS-CLIENT-SURFACE), never a default.
	Surface Surface `json:"surface,omitempty"`

	// ConstructionProfile is how the component comes to exist. "generated" means no activity
	// builds it: a generated Client appears when the Managers it fronts are integrated.
	ConstructionProfile string `json:"constructionProfile,omitempty"`
}

// isBrowserSurface reports a Client whose code lives in the web project rather than a Go
// package: surface web or mcpApp.
func (c Component) isBrowserSurface() bool {
	k, ok := c.surfaceKind()
	if !ok {
		return false
	}
	switch k.(type) {
	case WebSurface, MCPAppSurface:
		return true
	case RESTSurface, MCPToolsSurface:
		return false
	}
	return false
}

// isMachineClient reports a Client whose surface is a machine one: rest or mcpTools.
func (c Component) isMachineClient() bool {
	k, ok := c.surfaceKind()
	if !ok {
		return false
	}
	switch k.(type) {
	case RESTSurface, MCPToolsSurface:
		return true
	case WebSurface, MCPAppSurface:
		return false
	}
	return false
}

// isBuilt reports a component expected to have code: neither planned nor external.
func (c Component) isBuilt() bool {
	return c.BuildStatus != buildStatusPlanned && c.BuildStatus != buildStatusExternal
}

// isRESTClient reports a Client whose surface is the shared generated REST server.
func (c Component) isRESTClient() bool {
	k, ok := c.surfaceKind()
	if !ok {
		return false
	}
	_, rest := k.(RESTSurface)
	return rest
}

// Relationship is a directed edge between two Components.
type Relationship struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Mode  string `json:"mode"`
	Label string `json:"label"`
	// Ambient marks a dependency on a Utility no use case's flow can honestly narrate:
	// logging, diagnostics, authentication. It is the only way a static relationship may go
	// uncalled by every dynamic view (CC-EDGE-REALIZED), and it is legal only on a Utility
	// target. It exempts nothing else: an operation it would reach still owes CONTRACT-OP-REACHED.
	Ambient bool `json:"ambient,omitempty"`
}

// DynamicView is one call chain per use case, keyed by step. Each step realizes one
// activity-diagram node (Grammar B ActivityNode.ID, via CallStep.ActivityNodeID) as
// the ordered fragment of calls that node's action makes. This mirrors the app-side
// step-keyed model exactly (same wire names) — framework-go keeps its OWN parallel
// string-typed struct rather than importing the app's enum-typed one.
type DynamicView struct {
	UseCaseID string     `json:"useCaseId"`
	Key       string     `json:"key"`
	Title     string     `json:"title"`
	Steps     []CallStep `json:"steps"`
}

// CallStep is one realized activity-diagram node's call fragment: the node it
// realizes (ActivityNodeID) and the ordered calls that node's action makes.
type CallStep struct {
	ActivityNodeID string      `json:"activityNodeId"`
	Calls          []TraceCall `json:"calls"`
}

// TraceCall is one call inside a realized step (rollout rulings 2026-07-31): the
// same directed, moded edge a Relationship carries, PLUS an optional alternative-
// group tag. Calls in ONE step sharing an Alt value are surface-ALTERNATIVES —
// equivalent entries into the same chain (the two surfaces a use case can be
// entered from, say), not a sequence.
//
// WHAT ALT DOES NOT CHANGE: any CC-* verdict, and any PER-EDGE legality rule. Every
// alternative still seeds CC-PATH-CONNECTED's reached set, and each is checked as an
// ordinary call — which is exactly why no rule branches on Alt.
//
// WHAT ALT STILL HAS TO OBEY: the PER-VIEW CARDINALITY rules, which read a view's
// calls as concurrent and do not exempt a group of alternatives. DV-SINGLE-MGR,
// APPC-INT-CLIENT-MULTI-MGR and APPC-INT-MGR-MULTI-QUEUE all see two alternatives
// entering two different Managers as one Client driving two Managers, and fire at
// Error. Alternatives must therefore target the SAME Manager: they are two doors
// into one chain, not two chains. Pinned by
// TestDynamicViewConsistency_AltGroupToDifferentManagersFires.
//
// Empty Alt means absent — methodcheck's structural mirror decodes the app's
// nullable `alt` into its zero value rather than carrying a pointer (see
// ActivityNode.LinkedActorID / Component.BuildStatus for the same convention).
type TraceCall struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Mode  string `json:"mode"`
	Label string `json:"label"`
	Alt   string `json:"alt"`
}

// relationship projects a trace call onto the plain directed edge the WHOLE-VIEW
// suites reason about (DV-*, App-C, TP-*). Those rules ask "which endpoints, which
// mode" — per edge, and in aggregate per view — and neither question reads the
// alternative-group tag: an alternative is checked exactly like any other call, which
// is what makes an alt group subject to the per-view cardinality rules (see
// TraceCall). The CC-* family, which is the one that cares about a call's position in
// a step, consumes TraceCall directly.
func (tc TraceCall) relationship() Relationship {
	return Relationship{From: tc.From, To: tc.To, Mode: tc.Mode, Label: tc.Label}
}

// OperationalConcepts mirrors the OperationalConcepts slot model.
type OperationalConcepts struct {
	Decisions  []OperationalDecision `json:"decisions"`
	Deployment DeploymentTopology    `json:"deployment"`
}

// OperationalDecision is one infrastructure/topology decision.
type OperationalDecision struct {
	Topic               string `json:"topic"`
	Decision            string `json:"decision"`
	JustifyingObjective int    `json:"justifyingObjective"`
}

// DeploymentTopology is the typed C4 deployment model.
type DeploymentTopology struct {
	DeliveryStyle string                  `json:"deliveryStyle"`
	Containers    []DeployContainer       `json:"containers"`
	Environments  []DeploymentEnvironment `json:"environments"`
}

// DeployContainer is a deployable unit (C4 Container) packaging System components by name.
type DeployContainer struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Technology  string   `json:"technology"`
	Description string   `json:"description"`
	Components  []string `json:"components"` // System component NAMES
	// Surface is how this container is consumed — one of the ContainerSurface
	// wire names. Empty means `service` (the back-end default), which is what
	// every document authored before the field existed decodes to.
	Surface string `json:"surface"`
}

// DeploymentEnvironment is the set of nodes for one profile.
//
// Relationships and Persons are AUTHORED per environment rather than globally
// because the profiles genuinely differ: an operated cloud profile fronts the
// app with an edge gateway performing OIDC, while a local dev-boot profile
// binds a loopback port with neither. One global edge list could not describe
// both truthfully.
type DeploymentEnvironment struct {
	Profile       string                   `json:"profile"`
	Title         string                   `json:"title"`
	Nodes         []DeploymentNode         `json:"nodes"`
	Persons       []DeploymentPerson       `json:"persons"`
	Relationships []DeploymentRelationship `json:"relationships"`
}

// DeploymentPerson is a human actor placed in a deployment environment — the
// person the frontend surfaces serve. Deliberately minimal: a person is a label
// and an edge endpoint, not a modelling subsystem.
type DeploymentPerson struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// DeploymentRelationship is one edge between two elements of the SAME
// deployment environment, addressed by their element Keys.
//
// The application edges (SPA→server, server→Postgres, …) are DERIVED from the
// committed System relationships and are not authored here; what is authored is
// only what derivation cannot know, because its endpoints are not System
// components at all — the browser, the edge gateway, and the identity provider.
type DeploymentRelationship struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Label      string `json:"label"`
	Technology string `json:"technology"`
	Mode       string `json:"mode"`
}

// DeploymentNode is a nestable C4 deployment node.
type DeploymentNode struct {
	Key                     string                   `json:"key"`
	Name                    string                   `json:"name"`
	Technology              string                   `json:"technology"`
	Description             string                   `json:"description"`
	Instances               int                      `json:"instances"`
	Tags                    []string                 `json:"tags"`
	Children                []DeploymentNode         `json:"children"`
	InfrastructureNodes     []InfrastructureNode     `json:"infrastructureNodes"`
	ContainerInstances      []ContainerInstance      `json:"containerInstances"`
	SoftwareSystemInstances []SoftwareSystemInstance `json:"softwareSystemInstances"`
}

// ContainerInstance instances a declared DeployContainer inside a node.
//
// Key is the INSTANCE's identity and is distinct from ContainerKey, which says
// which container is instanced. The two differ because one container may
// legitimately be instanced in more than one node — a single-page application
// is both delivered by the web server and executed in the browser — and those
// two instances are distinct edge endpoints.
type ContainerInstance struct {
	Key          string   `json:"key"`
	ContainerKey string   `json:"containerKey"`
	Note         string   `json:"note"`
	Tags         []string `json:"tags"`
}

// InfrastructureNode is non-deployable infra (gateway, DB engine, broker).
type InfrastructureNode struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Technology  string   `json:"technology"`
	Description string   `json:"description"`
	Role        string   `json:"role"`
	Tags        []string `json:"tags"`
}

// SoftwareSystemInstance is an external software system (GitHub, Anthropic, Keycloak).
type SoftwareSystemInstance struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Technology  string   `json:"technology"`
	Description string   `json:"description"`
	Role        string   `json:"role"`
	Tags        []string `json:"tags"`
}

// StandardCheck mirrors the StandardCheck slot model.
type StandardCheck struct {
	Items []CheckItem `json:"items"`
}

// CheckItem is one App C design-standard row.
type CheckItem struct {
	Section       string `json:"section"`
	Guideline     string `json:"guideline"`
	Status        string `json:"status"`
	Justification string `json:"justification"`
}

// ---- the slot + Project envelope ----

// Slot is one populated artifact slot in the committed document. The model is held
// as raw JSON and decoded lazily into a typed model by Project's per-kind getters.
type Slot struct {
	Status int             `json:"status"`
	Kind   int             `json:"kind"`
	Model  json.RawMessage `json:"model,omitempty"`
}

// committed reports whether a slot is architect-approved (status == ReviewCommitted)
// AND carries a model — the exact (status, model-present) gate the server's
// validateProject `committed` helper applies.
func (s Slot) committed() bool {
	return s.Status == reviewCommitted && len(s.Model) > 0
}

// kind ordinals — mirror projectstate.ArtifactKind iota (Phase-1 set is all this
// validator reads; the Phase-2 ordinals are decoded-then-ignored).
const (
	kindMission              = 0
	kindGlossary             = 1
	kindScrubbedRequirements = 2
	kindVolatilities         = 3
	kindCoreUseCases         = 4
	kindSystem               = 5
	kindOperationalConcepts  = 6
	kindStandardCheck        = 7
)

// Project is the structural mirror of the committed project.json envelope. Only the
// fields the rules + alignment read are carried; the slot map is keyed by the
// decimal kind ordinal string ("0".."7", …) exactly as the server writes it.
type Project struct {
	ID    string          `json:"id"`
	Slots map[string]Slot `json:"slots"`

	// ServiceContracts mirrors the top-level `.serviceContracts` map (component key →
	// contract document) the projectstate RA owns. Nil until the first contract is
	// seeded. Decoded leniently — the TP rule family reads it to resolve each step
	// binding's operation against the designed contract surface, and the scenario
	// adapter projects it into scenario.Input.Contracts.
	ServiceContracts map[string]ServiceContract `json:"serviceContracts,omitempty"`

	// PhaseArtifacts mirrors the top-level `.phaseArtifacts` record. Only the
	// per-component test plans are carried — the TP rule family's input. Nil until
	// the first test-plan activity commits.
	PhaseArtifacts *PhaseArtifacts `json:"phaseArtifacts,omitempty"`

	// TestingState mirrors the top-level `.testingState` record: the test runs the
	// venues upload. Nil until the first run is recorded.
	TestingState *TestingState `json:"testingState,omitempty"`

	// ActivityExecution mirrors the per-activity execution rows (`.activityExecution`,
	// keyed by activity id) MINIMALLY: only the facts TP-SKIP reads to decide whether
	// an activity has integrated. LegacyActivityConstruction is the pre-rename
	// `.activityConstruction` map a document committed before the rename still
	// carries; it is consulted only when ActivityExecution is absent, exactly as the
	// server's decoder falls back (activityExecutionOrLegacy).
	ActivityExecution          map[string]ActivityRow `json:"activityExecution,omitempty"`
	LegacyActivityConstruction map[string]ActivityRow `json:"activityConstruction,omitempty"`
}

// ActivityRow is the minimal mirror of one activity's execution row: the head facts the
// server's CoarsePhaseFor reads in precedence, the attempt ledger it falls through to,
// and the two stored roll-ups a legacy row carries (projectstateaccess.go). The mirror
// is ONE struct for both members because a current row simply never carries the two
// legacy members (they decode to zero, which is what the server's carry-forward reads
// them as too) — see integrated() for the derivation.
//
// Every field is in the server's WIRE form. The legacy roll-ups are the integer
// ordinals the server stores (LegacyActivityConstructionRow: ActivityBuildStatus and
// LegacyCoarsePhase), never their names: a string here does not decode the document
// ValidateProjectJSON is handed on every MCP state write.
type ActivityRow struct {
	CompletedAt       json.RawMessage `json:"completedAt,omitempty"`
	FailureReason     int             `json:"failureReason,omitempty"`
	TailFailureDetail string          `json:"tailFailureDetail,omitempty"`
	Attempts          []TaskAttempt   `json:"attempts,omitempty"`
	// Phase and BuildStatus are read only off a LEGACY row (the pre-rename member); a
	// current row stores neither. Ordinals mirror LegacyCoarsePhase / ActivityBuildStatus.
	Phase       int `json:"phase,omitempty"`
	BuildStatus int `json:"buildStatus,omitempty"`
}

// TaskAttempt is the minimal mirror of one attempt in the APPEND-ONLY Figure A-1 task
// ledger (projectstateaccess.go TaskAttempt): the task it was at, its 1-based number
// (the ledger's "latest" is the highest number per task), and its outcome ("passed",
// "rejected", "failed", "skipped", or "" while pending).
type TaskAttempt struct {
	Task    string `json:"task"`
	Attempt int    `json:"attempt"`
	Outcome string `json:"outcome,omitempty"`
}

// Legacy-row ordinals, mirrored from projectstate (LegacyCoarsePhase and
// ActivityBuildStatus). Wire-visible ordinals are never renumbered.
const (
	legacyPhaseDone       = 2
	legacyPhaseFailed     = 3
	legacyBuildIntegrated = 2
)

// attemptPassed is the server's TaskOutcome wire name for a passed attempt, and
// taskIntegrationGate the Integration phase's gate task — the final gate of every
// construction lifecycle that carries an Integration phase (lifecycles.json).
const (
	attemptPassed       = "passed"
	taskIntegrationGate = "testing"
)

// ---- service-contract corpus (mirror projectstate/servicecontract.go) ----

// ServiceContract is the LIGHTWEIGHT structural mirror of one component's contract
// document stored in `.serviceContracts[component]`. It carries only the fields the
// TP rules read (identity, layer, the `$defs` schema map, and the interface's
// operation surface); the app-side owner also carries codegen metadata (goPackage,
// deps, infra, stub) the rules do not consult. Decoded omit-empty-tolerant.
type ServiceContract struct {
	Component string `json:"component"`
	Layer     string `json:"layer"`
	GoPackage string `json:"goPackage,omitempty"`
	// OwnedPaths mirrors the contract's ownedPaths: directories the component owns besides
	// its goPackage, as wire strings the app's decode validates and parses (a
	// module-relative directory, or "@<repo>/<dir>" for a directory of a workspace repo the
	// project declares). The platform reads neither shape.
	OwnedPaths []string                   `json:"ownedPaths,omitempty"`
	Title      string                     `json:"title,omitempty"`
	Defs       map[string]json.RawMessage `json:"$defs,omitempty"`
	Interface  ContractInterface          `json:"interface"`
}

// ContractInterface mirrors the contract document's `interface`: the RPC surface's
// name, its Method layer, and its operations.
type ContractInterface struct {
	Name       string              `json:"name"`
	Layer      string              `json:"layer"`
	Operations []ContractOperation `json:"operations"`
}

// ContractOperation is one method on the interface. A nil Params slice encodes as
// `null` — the never-detailed-designed STUB marker (a contract seeded but not yet
// detailed-designed).
type ContractOperation struct {
	Name   string          `json:"name"`
	Params []ContractParam `json:"params"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  bool            `json:"error"`
	// ReadOnly marks an operation that observes without changing state: only a
	// read-only operation may serve as a probe.
	ReadOnly bool `json:"readOnly"`
	// Blocking marks a read-only operation that waits for something to happen (a long poll). A
	// contracted operation is blocking only if its contract says so; the name list behind
	// PollingOperation classifies drawn, uncontracted operations only.
	Blocking bool `json:"blocking"`
}

// ContractParam is one operation parameter. Schema is a JSON Schema node (raw) —
// either a `$ref` into the contract's `$defs` or an inline schema. Pointer marks a
// nullable pointer parameter (an OPTIONAL param — absence is not a missing-required).
type ContractParam struct {
	Name    string          `json:"name"`
	Pointer bool            `json:"pointer,omitempty"`
	Schema  json.RawMessage `json:"schema"`
}

// ---- per-component test plans (mirror projectstate/phaseartifacts.go) ----

// PhaseArtifacts mirrors the top-level `.phaseArtifacts` record. Only the test plans
// are carried: the component-granular bindings the TP-* rule family validates and
// the testgen emitter consumes (deterministic-component-testing design §3).
type PhaseArtifacts struct {
	TestPlan map[string]TestPlanRecord `json:"testPlan"`
	// UIDesign is each browser surface's typed UI design (uidesign.go); UI test steps
	// target its elements.
	UIDesign map[string]UIDesignRecord `json:"uiDesign"`
	// AcceptancePlan is the one residual use-case plan (Amendment C): it binds the acceptance
	// variants no single client plan covers. It belongs to no component, so it is a singleton.
	AcceptancePlan *AcceptancePlanRecord `json:"acceptancePlan,omitempty"`
	// SRS is each component's requirements note (`.phaseArtifacts.srs[<component>]`), kept raw: the
	// test-plan form attaches it as context for the engineer and never reads it.
	SRS map[string]json.RawMessage `json:"srs,omitempty"`
}

// AcceptancePlanRecord is the acceptance plan: a binding per residual acceptance variant
// ("<scenario>@<client>", scenario.AcceptanceResidual) plus the principals the bindings act
// as. It decodes as strictly as TestPlanRecord (bindings.go).
type AcceptancePlanRecord struct {
	Principals map[string]TestPrincipal `json:"principals"`
	Bindings   []ScenarioBinding        `json:"bindings"` // keyed by variant id
	// BrowserActor is the actor whose browser every web step and web probe runs in: one
	// browser identity per launch (ATP-BROWSER).
	BrowserActor string `json:"browserActor,omitempty"`
	// AuthoredAt is stamped by the recording verb; nothing reads it.
	AuthoredAt string `json:"authoredAt,omitempty"`
}

// TestPlanRecord is one component's test plan: a binding per derived scenario
// (scenario ids come from framework-go/scenario — see DeriveScenarios) plus the
// principals the bindings act as. The record decodes strictly (bindings.go): a
// field the model does not carry — the removed `hook` and `unobservable` — is a
// decode error naming the field.
type TestPlanRecord struct {
	Component  string                   `json:"component"`
	Principals map[string]TestPrincipal `json:"principals"`
	Bindings   []ScenarioBinding        `json:"bindings"`
	// AuthoredAt is the time the recording verb stamped on the record (RFC 3339). Nothing reads
	// it; the record decodes strictly, so a stamp the model did not carry would refuse every
	// plan an app recorded.
	AuthoredAt string `json:"authoredAt,omitempty"`
}

// TestPrincipal is one named actor identity a binding runs as.
type TestPrincipal struct {
	Subject string   `json:"subject"`
	Roles   []string `json:"roles"`
	// OnBehalfOf is the subject of the human this identity acts for: the delegation claim an
	// agent's calls carry. TP-PRINCIPAL-DELEGATION requires it of every agent actor.
	OnBehalfOf string `json:"onBehalfOf,omitempty"`
	// Intents is what the delegating human lets this agent do, in the app's own vocabulary. It is
	// read only when OnBehalfOf is set: TP-PRINCIPAL-DELEGATION refuses intents with no delegator.
	Intents []string `json:"intents,omitempty"`
}

// ScenarioBinding binds one derived scenario to concrete steps, or skips it until a
// named activity lands. Arrange is the typed setup run before the first step.
type ScenarioBinding struct {
	Scenario string        `json:"scenario"`
	Arrange  []ArrangeCall `json:"arrange"`
	Steps    []StepBinding `json:"steps"`
	Skip     *SkipReason   `json:"skip"`
}

// SkipReason is why a scenario is not yet bound and which activity unblocks it.
type SkipReason struct {
	Reason string `json:"reason"`
	Until  string `json:"until"` // activity id, or a calendar day (YYYY-MM-DD) after which the skip is an Error
}

// StepBinding is one bound stimulus: the operation it drives, its concrete inputs
// and expected outcome, the probes that observe downstream effects, and, when set,
// the state asserted before the action (the differential's pre-state).
type StepBinding struct {
	Seq       int       `json:"seq"`
	Operation string    `json:"operation"`
	Inputs    []TestArg `json:"inputs"`
	Expect    Expect    `json:"expect,omitempty"`
	Probes    []Probe   `json:"probes"`
	Before    Expect    `json:"before,omitempty"`
}

// Probe observes the step's effect (For = a node on the scenario's path) by calling a
// read-only component operation after the step.
type Probe struct {
	For       string    `json:"for"`
	Component string    `json:"component"`
	Operation string    `json:"operation"`
	Inputs    []TestArg `json:"inputs"`
	Expect    Expect    `json:"expect,omitempty"`
	// As is the actor the probe runs as (an acceptance plan's cross-actor observation); the
	// step's own actor when empty. ATP-PROBE-AS holds it to the plan's principals.
	As string `json:"as,omitempty"`
}

// ---- check runs (mirror projectstate/phaseartifacts.go TestingState; the Go type
// names keep the TestRun spelling, the concept is the CheckRun record) ----

// TestingState mirrors the top-level `.testingState` record: the check runs the
// venues record after executing a task's checks (scenario tests included).
type TestingState struct {
	TestRuns []TestRun `json:"testRuns"`
}

// TestRun is one check run (the CheckRun record; the type keeps its old name) of a
// component's checks at a revision; Artifact is the venue's results handle (a
// GitHub Actions artifact id, say).
type TestRun struct {
	ID        string           `json:"id"`
	Activity  string           `json:"activity"`
	Component string           `json:"component"`
	Revision  string           `json:"revision"`
	Artifact  string           `json:"artifact"`
	Scenarios []ScenarioResult `json:"scenarios"`
}

// ScenarioResult is one scenario's verdict within a run.
type ScenarioResult struct {
	Scenario   string `json:"scenario"`
	Status     string `json:"status"` // pass|fail|skip
	DurationMs int    `json:"durationMs"`
}

// slotKindActivityList is the activity-list slot's kind ordinal (projectstate's
// KindActivityList).
const slotKindActivityList = 9

// constructionGenerated is the constructionProfile of a component no activity builds.
const constructionGenerated = "generated"

// activityOutcomeSkipped is the server's TaskOutcome wire name for a skipped attempt.
const activityOutcomeSkipped = "skipped"

// componentProgress derives, from the committed activity list and .activityExecution,
// which components' construction is still to come (pending) and which was skipped by an
// operator. Derived rather than stored: the row is the only record of an activity's
// terminality, and a written marker would have to live in a reviewed design slot.
//
// A component is pending until an activity covering it COMPLETES: no row, a row in flight,
// and a row that failed all leave its code legitimately absent. A skipped covering activity
// moves it to skipped. A component with no covering activity appears in neither, so it
// stays obligated. With several covering activities, one that completed wins.
func (p Project) componentProgress() (pending, skipped map[string]bool, err error) {
	pending, skipped = map[string]bool{}, map[string]bool{}
	acts, err := p.buildingActivities()
	if err != nil {
		return nil, nil, err
	}
	rows := p.activityRows()
	done := map[string]bool{}
	for _, a := range acts {
		markProgress(a.ComponentID, rows[a.Name], done, pending, skipped)
	}
	for id := range done {
		delete(pending, id)
		delete(skipped, id)
	}
	for id := range skipped {
		delete(pending, id)
	}
	return pending, skipped, nil
}

// buildingActivity is one activity of the committed activity list that builds a component.
type buildingActivity struct {
	Name        string `json:"name"`
	ComponentID string `json:"componentId"`
}

// buildingActivities is every activity of the committed activity list that builds a component, in list
// order; none when no activity list is committed.
func (p Project) buildingActivities() ([]buildingActivity, error) {
	slot, ok := p.slotByKind(slotKindActivityList)
	if !ok {
		return nil, nil
	}
	var list struct {
		Activities []buildingActivity `json:"activities"`
	}
	if err := json.Unmarshal(slot.Model, &list); err != nil {
		return nil, fmt.Errorf("activity list: %w", err)
	}
	return slices.DeleteFunc(list.Activities, func(a buildingActivity) bool { return a.ComponentID == "" }), nil
}

// activityRows is the per-activity execution rows: .activityExecution, else the legacy
// .activityConstruction a document committed before the rename carries.
func (p Project) activityRows() map[string]ActivityRow {
	if p.ActivityExecution == nil {
		return p.LegacyActivityConstruction
	}
	return p.ActivityExecution
}

// UnintegratedComponents is, by component id (as the activity list names it), every component an
// activity of the committed activity list builds and none of whose building activities has completed,
// each with the first such activity by name: the integration a test that calls the component waits on
// (testplan's DerivedSkip). A component no activity builds is never in it: nothing it waits on can land.
// It is empty when no activity list is committed.
func (p Project) UnintegratedComponents() (map[string]string, error) {
	acts, err := p.buildingActivities()
	if err != nil {
		return nil, err
	}
	rows := p.activityRows()
	completed := map[string]bool{}
	out := map[string]string{}
	for _, a := range acts {
		if rows[a.Name].completed() {
			completed[a.ComponentID] = true
			continue
		}
		if prev, ok := out[a.ComponentID]; !ok || a.Name < prev {
			out[a.ComponentID] = a.Name
		}
	}
	for id := range completed {
		delete(out, id)
	}
	return out, nil
}

// withGeneratedClientsPending adds to pending every generated Client no activity covers, while
// a Manager's construction is still to come. Its package is written when a Manager is
// integrated, so it cannot exist before then, and no activity of its own can say so. Once no
// Manager is pending it is obligated like any other component.
func withGeneratedClientsPending(s System, pending map[string]bool) {
	managerPending := false
	for _, c := range s.Components {
		managerPending = managerPending || (c.Kind == kindManager && pending[c.ID])
	}
	if !managerPending {
		return
	}
	for _, c := range s.Components {
		if c.Kind == kindClient && c.ConstructionProfile == constructionGenerated {
			pending[c.ID] = true
		}
	}
}

// markProgress files one covering activity's row. An absent row is the zero row: pending.
func markProgress(id string, row ActivityRow, done, pending, skipped map[string]bool) {
	switch {
	case row.completed():
		done[id] = true
	case row.skipped():
		skipped[id] = true
	default:
		pending[id] = true
	}
}

// completed reports whether the activity ended without a failure and without a skip.
func (r ActivityRow) completed() bool {
	return len(r.CompletedAt) > 0 && string(r.CompletedAt) != "null" && r.FailureReason == 0 && !r.skipped()
}

// skipped reports whether the row's ledger records a skipped attempt.
func (r ActivityRow) skipped() bool {
	return slices.ContainsFunc(r.Attempts, func(a TaskAttempt) bool { return a.Outcome == activityOutcomeSkipped })
}

// slotByKind returns the committed slot for a kind ordinal, or false when the slot
// is absent or not committed.
func (p Project) slotByKind(kind int) (Slot, bool) {
	for _, s := range p.Slots {
		if s.Kind == kind && s.committed() {
			return s, true
		}
	}
	return Slot{}, false
}

// Typed committed-model getters. Each returns (model, true, error): ok=false when
// the slot is not committed; error only on a malformed model payload.

func (p Project) mission() (MissionStatement, bool, error) {
	s, ok := p.slotByKind(kindMission)
	if !ok {
		return MissionStatement{}, false, nil
	}
	var m MissionStatement
	return m, true, decodeModel(s.Model, &m, "Mission")
}

// GlossaryModel is the committed glossary's raw model, as stored: ok=false when the slot is not
// committed. The test-plan form attaches it as context for the engineer and never reads it.
func (p Project) GlossaryModel() (json.RawMessage, bool) {
	s, ok := p.slotByKind(kindGlossary)
	if !ok {
		return nil, false
	}
	return s.Model, true
}

func (p Project) glossary() (Glossary, bool, error) {
	s, ok := p.slotByKind(kindGlossary)
	if !ok {
		return Glossary{}, false, nil
	}
	var m Glossary
	return m, true, decodeModel(s.Model, &m, "Glossary")
}

func (p Project) scrubbedRequirements() (ScrubbedRequirements, bool, error) {
	s, ok := p.slotByKind(kindScrubbedRequirements)
	if !ok {
		return ScrubbedRequirements{}, false, nil
	}
	var m ScrubbedRequirements
	return m, true, decodeModel(s.Model, &m, "ScrubbedRequirements")
}

func (p Project) volatilities() (Volatilities, bool, error) {
	s, ok := p.slotByKind(kindVolatilities)
	if !ok {
		return Volatilities{}, false, nil
	}
	var m Volatilities
	return m, true, decodeModel(s.Model, &m, "Volatilities")
}

func (p Project) coreUseCases() (CoreUseCases, bool, error) {
	s, ok := p.slotByKind(kindCoreUseCases)
	if !ok {
		return CoreUseCases{}, false, nil
	}
	var m CoreUseCases
	return m, true, decodeModel(s.Model, &m, "CoreUseCases")
}

// System is the committed System model: ok=false when the slot is not committed.
func (p Project) System() (System, bool, error) {
	s, ok := p.slotByKind(kindSystem)
	if !ok {
		return System{}, false, nil
	}
	var m System
	return m, true, decodeModel(s.Model, &m, "System")
}

func (p Project) operationalConcepts() (OperationalConcepts, bool, error) {
	s, ok := p.slotByKind(kindOperationalConcepts)
	if !ok {
		return OperationalConcepts{}, false, nil
	}
	var m OperationalConcepts
	return m, true, decodeModel(s.Model, &m, "OperationalConcepts")
}

func (p Project) standardCheck() (StandardCheck, bool, error) {
	s, ok := p.slotByKind(kindStandardCheck)
	if !ok {
		return StandardCheck{}, false, nil
	}
	var m StandardCheck
	return m, true, decodeModel(s.Model, &m, "StandardCheck")
}

// committedSlotCount returns how many of the Phase-1 slots are committed — used by
// Check to detect a vacuous "nothing validated" run.
func (p Project) committedSlotCount() int {
	n := 0
	for _, kind := range []int{
		kindMission, kindGlossary, kindScrubbedRequirements, kindVolatilities,
		kindCoreUseCases, kindSystem, kindOperationalConcepts, kindStandardCheck,
	} {
		if _, ok := p.slotByKind(kind); ok {
			n++
		}
	}
	return n
}

// decodeModel unmarshals a slot's raw model payload into dst.
func decodeModel(raw json.RawMessage, dst any, kind string) error {
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("methodcheck: decode %s model: %w", kind, err)
	}
	return nil
}

// DecodeProject decodes a raw `.aiarch/state/project.json` document into the
// structural Project envelope. ok=false (with nil error) when the bytes are empty —
// mirroring projectstate.DecodeProjectJSON's empty-input contract. A malformed
// envelope is an error.
func DecodeProject(raw []byte) (Project, bool, error) {
	if len(raw) == 0 {
		return Project{}, false, nil
	}
	var p Project
	if err := json.Unmarshal(raw, &p); err != nil {
		return Project{}, false, fmt.Errorf("methodcheck: decode project.json: %w", err)
	}
	return p, true, nil
}

// ---- Slug (mirror projectstate.Slug) ----

var slugNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// Slug converts a human-readable name into the stable identity token the aiarch
// server assigns: lowercased, non-alphanumeric runs collapsed to single hyphens,
// leading/trailing hyphens trimmed. Byte-identical to projectstate.Slug so the
// name-as-identity uniqueness predicates collide on the same keys.
func Slug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = slugNonAlnum.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

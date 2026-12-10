package testplan

// The rule algebra (SPEC §12): every rule family as data, so the families' structure is machine-checked.
// Gate 4 (gate4_test.go) holds each design twin to its plan family's predicate and holds every concept to
// one deciding function; gate 5 (gate5_test.go) holds every pair of families that judge one facet to a
// row of the interaction table gate 2 replays.

// Tier is which quantifier a family judges with.
type Tier int

const (
	// DesignExists (∃): no legal plan can exist; the design's to cure, judged before any plan.
	DesignExists Tier = iota + 1
	// PlanForAll (∀): this plan breaks a rule; judged over a filled plan.
	PlanForAll
)

// Facet is one aspect of a plan or a design that a family judges. Two families that judge one facet can
// disagree about it, so they must be replayed together (gate 5).
type Facet string

// The facets, a closed set (SPEC §12.5).
const (
	FacetCoverage        Facet = "Coverage"        // the fill answers the form's holes, and no others
	FacetInput           Facet = "Input"           // the values a step's inputs take
	FacetRef             Facet = "Ref"             // a value read from an earlier result
	FacetExpect          Facet = "Expect"          // the outcome a step asserts
	FacetObserve         Facet = "Observe"         // a write's effect, read back by a probe; a reply, observed
	FacetPrecondition    Facet = "Precondition"    // an id a step needs, minted by a setup call
	FacetIdentity        Facet = "Identity"        // the principal a call runs as
	FacetVacuity         Facet = "Vacuity"         // an assertion the op's null would also pass
	FacetUI              Facet = "UI"              // a browser gesture or observation against the UI design
	FacetContractSurface Facet = "ContractSurface" // the ops, results and errors a contract declares
	FacetViewSurface     Facet = "ViewSurface"     // the calls, labels and actors a view or use case draws
)

// Facets is every Facet, in declaration order.
var Facets = []Facet{
	FacetCoverage, FacetInput, FacetRef, FacetExpect, FacetObserve, FacetPrecondition, FacetIdentity,
	FacetVacuity, FacetUI, FacetContractSurface, FacetViewSurface,
}

// RuleSpec is one rule family as data (SPEC §12.4).
type RuleSpec struct {
	ID     Family
	Facets []Facet
	Tier   Tier
	// Owners is the closed set of owner kinds a finding of the family may name (each a zero value of its
	// Owner variant; DetailedDesign's component is not part of its kind).
	Owners []Owner
	// Partner is the twin on the other tier ("" for VALUE and STALE, which have none).
	Partner Family
	// SharedPredicate is the one function the family and its twin both decide through ("" without a
	// twin): the discharge constructor (Discharges), the minting function (Mints), the principal of a
	// stimulus (PrincipalKey), the decidable non-zero kill k2 (returnsKill).
	SharedPredicate string
}

// The shared predicates the twins decide through, by name.
const (
	PredicateDischarges   = "Discharges"
	PredicateMints        = "Mints"
	PredicatePrincipalKey = "PrincipalKey"
	PredicateReturnsKill  = "returnsKill"
)

// Registry is the ten families (SPEC §6).
//
// Each facet a family lists is one it judges; the comment beside it says how.
var Registry = []RuleSpec{
	{ID: OBS, Tier: PlanForAll, Partner: OBSE, SharedPredicate: PredicateDischarges,
		Facets: []Facet{
			FacetObserve, // an effect is probed by a non-blocking read the hole offers; a probe never re-reads its step
			FacetUI,      // a browser reply is observed through the UI design (OBS/no-host when the harness cannot)
		},
		Owners: []Owner{ThisPlan{}, Platform{}}},
	{ID: PRE, Tier: PlanForAll, Partner: PREE, SharedPredicate: PredicateMints,
		Facets: []Facet{
			FacetPrecondition, // a minted id is chosen among the mint options
			FacetInput,        // the mint call's own inputs are holes of the option
			FacetRef,          // the step's id is read from the mint call's result
		},
		Owners: []Owner{ThisPlan{}}},
	{ID: RUNAS, Tier: PlanForAll, Partner: RUNASE, SharedPredicate: PredicatePrincipalKey,
		Facets: []Facet{
			FacetIdentity, // every call runs as a principal of the form; an agent names its delegator; one browser identity
		},
		Owners: []Owner{ThisPlan{}}},
	{ID: DISC, Tier: PlanForAll, Partner: DISCE, SharedPredicate: PredicateReturnsKill,
		Facets: []Facet{
			FacetVacuity, // every stimulated op is killed under its null; every Separate pair conflicts
			FacetExpect,  // k1/k2: a Fails, or a Returns the null does not satisfy; Separate by Returns values and Fails codes
			FacetObserve, // k3: an effect probe kills; Separate by the chosen probe's two expectations
			FacetUI,      // k4: an observation past the gesture kills; Separate by conflicting final pages
		},
		Owners: []Owner{ThisPlan{}, Platform{}}}, // Platform: an admitted no-honest-fill claim (ClaimNoHonestFill)
	{ID: VALUE, Tier: PlanForAll,
		Facets: []Facet{
			FacetInput,           // every Literal fits its schema
			FacetRef,             // a Ref names a target of the hole whose schema fits
			FacetExpect,          // a Returns fits as a subset and is non-empty; a Fails names a code of the error model
			FacetUI,              // UI targets resolve in the surface's UI design; a final page is one page
			FacetContractSurface, // a contract schema that admits no value, or cannot be read (the contract's to cure)
			FacetIdentity,        // a principal or extra subject is well-formed (subject, roles, a key)
			FacetCoverage,        // VALUE/shape: a hole missing, extra or of a kind it does not accept
		},
		Owners: []Owner{ThisPlan{}, DetailedDesign{}, Platform{}}},
	{ID: STALE, Tier: PlanForAll,
		Facets: []Facet{
			FacetCoverage, // the fill answers the current form: a hole missing (or extra) after the form changed
		},
		Owners: []Owner{ThisPlan{}, Platform{}}},
	{ID: OBSE, Tier: DesignExists, Partner: OBS, SharedPredicate: PredicateDischarges,
		Facets: []Facet{
			FacetObserve,         // a stimulated write has a non-blocking read on its surface
			FacetUI,              // a browser surface's replies need its UI-design entry route
			FacetContractSurface, // AddReadOp / MarkNonBlocking / MarkReadOnly / WidenResult on a contract
			FacetViewSurface,     // at architecture, a drawn read (DrawRead)
		},
		Owners: []Owner{DetailedDesign{}, Architecture{}}},
	{ID: PREE, Tier: DesignExists, Partner: PRE, SharedPredicate: PredicateMints,
		Facets: []Facet{
			FacetPrecondition,    // a Precondition has an acyclic mint option
			FacetContractSurface, // AddMintOp / AddWriterOp on a contract
			FacetViewSurface,     // at architecture, a drawn writer (DrawWriter)
		},
		Owners: []Owner{DetailedDesign{}, Architecture{}}},
	{ID: RUNASE, Tier: DesignExists, Partner: RUNAS, SharedPredicate: PredicatePrincipalKey,
		Facets: []Facet{
			FacetIdentity,    // an actor-originated stimulus resolves an actor; one browser actor per variant
			FacetViewSurface, // LinkActor / DrawActorAct / DeclareActor on a use case or view
		},
		Owners: []Owner{UseCases{}, Architecture{}, Platform{}}},
	{ID: DISCE, Tier: DesignExists, Partner: DISC, SharedPredicate: PredicateReturnsKill,
		Facets: []Facet{
			FacetVacuity,         // some assertion can kill each op; some can separate each pair
			FacetContractSurface, // WidenResult / AddReadOp: an error, a result the null fails, values that conflict
			FacetViewSurface,     // a drawn label names no declared op (Relabel)
			FacetObserve,         // k3: a usable effect probe kills; a probe whose outcomes conflict separates
			FacetUI,              // k4: the UI design admits a killing gesture (AddEntryRoute); final pages conflict
		},
		Owners: []Owner{DetailedDesign{}, Architecture{}, Platform{}}},
}

// The mutations of a witness plan gate 2 replays (SPEC §12.2), a closed set.
const (
	MutationDropProbe       = "drop-probe"        // drop a probe
	MutationZeroExpect      = "zero-expect"       // zero an expectation
	MutationEqualSeparate   = "equal-separate"    // make a Separate pair equal
	MutationRemovePrincipal = "remove-principal"  // remove a principal
	MutationDeleteMint      = "delete-mint"       // delete a mint
	MutationBlockingProbe   = "blocking-probe"    // switch a probe to a blocking read
	MutationLowerSetup      = "lower-layer-setup" // point a setup at a lower layer
	MutationJSONForString   = "json-for-string"   // send a JSON value where a string is required
)

// Mutations is every gate-2 mutation, in catalog order.
var Mutations = []string{
	MutationDropProbe, MutationZeroExpect, MutationEqualSeparate, MutationRemovePrincipal,
	MutationDeleteMint, MutationBlockingProbe, MutationLowerSetup, MutationJSONForString,
}

// MutationDesignRemedies marks a row of two design (∃) families: no plan mutation reaches it, so gate 3
// (TestGate3_InteractionRowsUnderDesignRemedies: every remedy of either family, on every gate-3 subject,
// raises no family the design did not have; TestGate3_DesignRemedyYieldsWitness applies them until a
// witness exists) replays it, not gate 2. Only a row of two DesignExists families may name it.
const MutationDesignRemedies = "design-remedies"

// Interaction is one row gate 2 enumerates: a mutation under which families A and B, which judge a
// facet in common, are replayed together, so a remedy of one never raises the other.
type Interaction struct {
	A, B     Family
	Mutation string
}

// Interactions is the interaction table: at least one row per pair of families sharing a facet (gate 5).
// Gate 2 (gate2_test.go) replays each plan-mutation row: its mutation must raise a plan family of the row
// on some fixture (a row of a plan and a design family: raise the plan family on a design whose original
// form had the design family, remedied to its fixpoint), and no remedy may raise a family the plan did not
// have, the row's partner above all;
// and two families one mutated plan raises together must have a row under that mutation. Gate 3
// (TestGate3_InteractionRowsUnderDesignRemedies) replays the MutationDesignRemedies rows. A row's
// mutation is the one that, under S6, raises its plan family.
var Interactions = []Interaction{
	{OBS, OBSE, MutationBlockingProbe},       // Observe, UI: a probe switched to the long poll is refused; its remedy offers non-blocking reads only
	{OBS, VALUE, MutationDropProbe},          // UI: a dropped probe leaves its effect unanswered (VALUE/shape); refilled from the offer, it is no illegal option (OBS)
	{OBS, DISC, MutationBlockingProbe},       // Observe, UI: the probe its remedy picks must still kill (k3) and separate as its rivals' do
	{OBS, DISCE, MutationBlockingProbe},      // Observe, UI: the only probe turns blocking, and with it the op's k3
	{PRE, PREE, MutationLowerSetup},          // Precondition: a mint pointed at a lower layer is no mint option; its remedy picks one the design mints by
	{PRE, VALUE, MutationLowerSetup},         // Input, Ref: a setup call's inputs and its result refs
	{RUNAS, RUNASE, MutationRemovePrincipal}, // Identity
	{RUNAS, VALUE, MutationRemovePrincipal},  // Identity: a principal missing (VALUE/shape) and an agent's delegator gone (RUNAS/delegation)
	{DISC, DISCE, MutationEqualSeparate},     // Vacuity
	{DISC, VALUE, MutationZeroExpect},        // Expect, UI: a zero Returns is empty where its members are optional (VALUE), else the null satisfies it (DISC)
	{DISC, VALUE, MutationDropProbe},         // Observe, Coverage: a dropped probe that was its step's only kill leaves the op unkilled (DISC) and the effect unanswered (VALUE/shape)
	{DISC, OBSE, MutationEqualSeparate},      // Observe, UI: a pair made equal; its remedies restate an expect or a probe's, never needing a read the design lacks
	{VALUE, STALE, MutationDropProbe},        // Coverage: the probe's holes are missing (VALUE/shape) or stale (STALE)
	{VALUE, OBSE, MutationDropProbe},         // UI, ContractSurface: the dropped probe's effect is refilled from the non-blocking reads the design offers
	{VALUE, PREE, MutationDeleteMint},        // ContractSurface: AddMintOp's result schema
	{VALUE, RUNASE, MutationRemovePrincipal}, // Identity: a principal for an actor the design does not resolve
	{VALUE, DISCE, MutationZeroExpect},       // UI, ContractSurface: WidenResult meets the result schema
	// Two design families: replayed by gate 3 under design remedies, not by a plan mutation.
	{OBSE, PREE, MutationDesignRemedies},    // ContractSurface, ViewSurface: AddMintOp adds a write to observe
	{OBSE, RUNASE, MutationDesignRemedies},  // ViewSurface: an actorless chain's effects
	{OBSE, DISCE, MutationDesignRemedies},   // Observe, UI, ContractSurface, ViewSurface: AddReadOp is also a kill
	{PREE, RUNASE, MutationDesignRemedies},  // ViewSurface: a drawn writer, a linked actor
	{PREE, DISCE, MutationDesignRemedies},   // ContractSurface, ViewSurface: AddMintOp, WidenResult on one op
	{RUNASE, DISCE, MutationDesignRemedies}, // ViewSurface: a Kill waits on its actor
}

// Spec is the RuleSpec of family f.
func Spec(f Family) (RuleSpec, bool) {
	for _, s := range Registry {
		if s.ID == f {
			return s, true
		}
	}
	return RuleSpec{}, false
}

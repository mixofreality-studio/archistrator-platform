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
var Registry = []RuleSpec{
	{ID: OBS, Tier: PlanForAll, Partner: OBSE, SharedPredicate: PredicateDischarges,
		Facets: []Facet{FacetObserve, FacetUI},
		Owners: []Owner{ThisPlan{}, Platform{}}},
	{ID: PRE, Tier: PlanForAll, Partner: PREE, SharedPredicate: PredicateMints,
		Facets: []Facet{FacetPrecondition, FacetInput, FacetRef},
		Owners: []Owner{ThisPlan{}}},
	{ID: RUNAS, Tier: PlanForAll, Partner: RUNASE, SharedPredicate: PredicatePrincipalKey,
		Facets: []Facet{FacetIdentity},
		Owners: []Owner{ThisPlan{}}},
	{ID: DISC, Tier: PlanForAll, Partner: DISCE, SharedPredicate: PredicateReturnsKill,
		Facets: []Facet{FacetVacuity, FacetExpect},
		Owners: []Owner{ThisPlan{}}},
	{ID: VALUE, Tier: PlanForAll,
		Facets: []Facet{FacetInput, FacetRef, FacetExpect, FacetUI, FacetContractSurface},
		Owners: []Owner{ThisPlan{}, DetailedDesign{}, Platform{}}},
	{ID: STALE, Tier: PlanForAll,
		Facets: []Facet{FacetCoverage},
		Owners: []Owner{ThisPlan{}, Platform{}}},
	{ID: OBSE, Tier: DesignExists, Partner: OBS, SharedPredicate: PredicateDischarges,
		Facets: []Facet{FacetObserve, FacetUI, FacetContractSurface, FacetViewSurface},
		Owners: []Owner{DetailedDesign{}, Architecture{}}},
	{ID: PREE, Tier: DesignExists, Partner: PRE, SharedPredicate: PredicateMints,
		Facets: []Facet{FacetPrecondition, FacetContractSurface, FacetViewSurface},
		Owners: []Owner{DetailedDesign{}, Architecture{}}},
	{ID: RUNASE, Tier: DesignExists, Partner: RUNAS, SharedPredicate: PredicatePrincipalKey,
		Facets: []Facet{FacetIdentity, FacetViewSurface},
		Owners: []Owner{UseCases{}, Architecture{}, Platform{}}},
	{ID: DISCE, Tier: DesignExists, Partner: DISC, SharedPredicate: PredicateReturnsKill,
		Facets: []Facet{FacetVacuity, FacetContractSurface, FacetViewSurface},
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

// Interaction is one row gate 2 enumerates: a mutation under which families A and B, which judge a
// facet in common, are replayed together, so a remedy of one never raises the other.
type Interaction struct {
	A, B     Family
	Mutation string
}

// Interactions is the interaction table: at least one row per pair of families sharing a facet (gate 5).
// Gate 2 (Task 7.2) replays each row and adds the rows it exercises.
var Interactions = []Interaction{
	{OBS, OBSE, MutationBlockingProbe},       // Observe, UI: the only probe turns blocking
	{OBS, VALUE, MutationDropProbe},          // UI: a dropped probe's holes, then a reply's observation
	{OBSE, VALUE, MutationBlockingProbe},     // UI, ContractSurface: AddReadOp / MarkNonBlocking meet the schemas
	{OBSE, PREE, MutationDeleteMint},         // ContractSurface, ViewSurface: AddMintOp adds a write to observe
	{OBSE, RUNASE, MutationRemovePrincipal},  // ViewSurface: an actorless chain's effects
	{OBSE, DISCE, MutationDropProbe},         // ContractSurface, ViewSurface: AddReadOp is also a kill
	{PRE, PREE, MutationDeleteMint},          // Precondition
	{PRE, VALUE, MutationLowerSetup},         // Input, Ref: a setup call's inputs and its result refs
	{PREE, VALUE, MutationDeleteMint},        // ContractSurface: AddMintOp's result schema
	{PREE, RUNASE, MutationRemovePrincipal},  // ViewSurface
	{PREE, DISCE, MutationDeleteMint},        // ContractSurface, ViewSurface
	{RUNAS, RUNASE, MutationRemovePrincipal}, // Identity
	{RUNASE, DISCE, MutationRemovePrincipal}, // ViewSurface: a Kill waits on its actor
	{DISC, DISCE, MutationEqualSeparate},     // Vacuity
	{DISC, VALUE, MutationZeroExpect},        // Expect: a zero Returns is valid and kills nothing
	{DISCE, VALUE, MutationZeroExpect},       // ContractSurface: WidenResult meets the result schema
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

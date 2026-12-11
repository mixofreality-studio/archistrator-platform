package testplan

import (
	"fmt"
	"slices"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// CodeStaleExtra is the one finding code that is a Warning: a hole in the fill but not in the form,
// dropped on the next record (SPEC §5.9).
const CodeStaleExtra = "STALE/extra"

// Finding is one violation of the test-plan rules (SPEC §5.10). Family is a plan family (∀: OBS, PRE,
// RUNAS, DISC, VALUE, STALE) or a design twin (∃: OBS-E, PRE-E, RUNAS-E, DISC-E); Code is a sub-code such
// as "OBS/no-reader". Owner says who must act and Remedies (never empty: the constructors require one)
// what they may do, typed by owner.
type Finding struct {
	Family Family
	Code   string

	// at, owner, remedies and message are unexported: a Finding is built only by the typed constructors
	// (planFinding, contractFinding, viewFinding, useCaseFinding, platformFinding), so every finding has
	// an owner, at least one remedy of that owner's kind and a message (SPEC §5.10).
	at       Locus
	owner    Owner
	remedies []Remedy
	message  string
}

// At is where the finding sits.
func (f Finding) At() Locus { return f.at }

// Owner is who must act on the finding.
func (f Finding) Owner() Owner { return f.owner }

// Remedies is a copy of the finding's remedies (at least one).
func (f Finding) Remedies() []Remedy { return slices.Clone(f.remedies) }

// Message is the finding's human message.
func (f Finding) Message() string { return f.message }

// Locus is where a finding sits. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type Locus interface{ locus() }

// HoleLocus is a hole of the plan's form.
type HoleLocus struct{ Hole HoleID }

// ContractLocus is one op of a contract.
type ContractLocus struct{ Contract, Op string }

// ViewLocus is a node of a use case's dynamic view.
type ViewLocus struct{ UseCase, Node string }

// UseCaseLocus is a node of a use case.
type UseCaseLocus struct{ UseCase, Node string }

func (HoleLocus) locus()     {}
func (ContractLocus) locus() {}
func (ViewLocus) locus()     {}
func (UseCaseLocus) locus()  {}

// Owner is who must act on a finding. Every switch over it is exhaustive (gochecksumtype).
//
//sumtype:decl
type Owner interface{ owner() }

// ThisPlan owns a finding the plan's own fill can clear.
type ThisPlan struct{}

// DetailedDesign owns a finding that needs a contract change: possibly another component's.
type DetailedDesign struct{ Component string }

// Architecture owns a finding that needs a change to a dynamic view.
type Architecture struct{}

// UseCases owns a finding that needs a change to a use case.
type UseCases struct{}

// Platform owns a harness gap: never the agent's fault, never retried.
type Platform struct{ Capability string }

func (ThisPlan) owner()       {}
func (DetailedDesign) owner() {}
func (Architecture) owner()   {}
func (UseCases) owner()       {}
func (Platform) owner()       {}

// planFinding is a finding owned by this plan: it can offer only plan remedies, and at least one.
func planFinding(f Family, code string, h HoleID, message string, r PlanRemedy, more ...PlanRemedy) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, at: HoleLocus{Hole: h}, owner: ThisPlan{}, remedies: rs, message: message}
}

// contractFinding is a finding owned by the detailed design of a contract.
func contractFinding(f Family, code string, at ContractLocus, owner DetailedDesign, message string, r AmendContract, more ...AmendContract) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, at: at, owner: owner, remedies: rs, message: message}
}

// viewFinding is a finding owned by the architecture.
func viewFinding(f Family, code string, at ViewLocus, message string, r AmendView, more ...AmendView) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, at: at, owner: Architecture{}, remedies: rs, message: message}
}

// useCaseFinding is a finding owned by the use cases.
func useCaseFinding(f Family, code string, at UseCaseLocus, message string, r AmendUseCase, more ...AmendUseCase) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, at: at, owner: UseCases{}, remedies: rs, message: message}
}

// platformFinding is a harness gap: owned by the platform, with exactly its PlatformGap remedy.
func platformFinding(f Family, code string, at Locus, message string, r PlatformGap) Finding {
	return Finding{Family: f, Code: code, at: at, owner: Platform(r), remedies: []Remedy{r}, message: message}
}

// ToMethodcheck renders f as a methodcheck finding: RuleID is the family (waivers key on it), the code
// leads the message, and the severity is Error except for STALE/extra and OBS/no-host (Warnings).
func (f Finding) ToMethodcheck() methodcheck.Finding {
	sev := methodcheck.SeverityError
	if f.Code == CodeStaleExtra || f.Code == CodeObsNoHost {
		sev = methodcheck.SeverityWarning
	}
	return methodcheck.Finding{
		RuleID:   methodcheck.RuleID(f.Family),
		Severity: sev,
		Message:  f.Code + ": " + f.message,
		Location: f.location(),
		Fix:      familyFix[f.Family],
	}
}

// familyFix is the fix line a test-plan finding renders with, by family: a plan finding's own remedies
// are typed (Remedies), and these lines say which of them to take and where. Every family has one
// (TestEveryFamilyHasFix).
var familyFix = map[Family]string{
	OBS:    "Edit the plan's observation hole named in this finding: pick an effect probe the step's write can change, and never one that re-reads the step with the step's own inputs.",
	PRE:    "Edit the plan's precondition hole named in this finding: choose one of the mint options the hole offers, so the precondition is set up by a call that exists.",
	RUNAS:  "Edit the plan's runAs entries named in this finding: give each call a principal key the plan declares, with the delegator an agent needs and none on a non-agent.",
	DISC:   "Edit the plan so some assertion fails under the null subject for the op named in this finding, by stating a result, an error code or an observation that differs between the real and the null run.",
	VALUE:  "Edit the plan's fill named in this finding so it decodes, satisfies the hole's schema and kind, references only earlier results, and states only codes the op's error model declares.",
	STALE:  "Regenerate the plan form from the current contracts, then re-fill the holes it adds and delete the ones it no longer has.",
	OBSE:   "Amend the design as the finding's remedy says: add a non-blocking read that observes the write, or state the reply, so the op's effect can be observed.",
	PREE:   "Amend the design as the finding's remedy says: add a mint option for the precondition, break the cycle, or add a writer the stateful surface's reads can observe.",
	RUNASE: "Amend the design as the finding's remedy says: give the stimulus an actor, or the acceptance variant a single actor on a browser.",
	DISCE:  "Amend the contract as the finding's remedy says: give the op an outcome (a result or an error code) a plan can state.",
}

// location is the methodcheck location of f.At.
func (f Finding) location() *methodcheck.Location {
	switch at := f.at.(type) {
	case HoleLocus:
		return &methodcheck.Location{Section: "hole " + string(at.Hole)}
	case ContractLocus:
		return &methodcheck.Location{Section: fmt.Sprintf("contract %s op %s", at.Contract, at.Op)}
	case ViewLocus:
		return &methodcheck.Location{Section: fmt.Sprintf("view %s node %s", at.UseCase, at.Node), UseCase: at.UseCase}
	case UseCaseLocus:
		return &methodcheck.Location{Section: fmt.Sprintf("use case %s node %s", at.UseCase, at.Node), UseCase: at.UseCase}
	}
	panic(fmt.Sprintf("testplan: finding at unknown locus %T", f.at))
}

package testplan

import (
	"fmt"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// CodeStaleExtra is the one finding code that is a Warning: a hole in the fill but not in the form,
// dropped on the next record (SPEC §5.9).
const CodeStaleExtra = "STALE-EXTRA"

// Finding is one violation of the test-plan rules (SPEC §5.10). Family is a plan family (∀: OBS, PRE,
// RUNAS, DISC, VALUE, STALE) or a design twin (∃: OBS-E, PRE-E, RUNAS-E, DISC-E); Code is a sub-code such
// as "OBS/no-reader". Owner says who must act and Remedies (never empty: the constructors require one)
// what they may do, typed by owner.
type Finding struct {
	Family   Family
	Code     string
	At       Locus
	Owner    Owner
	Remedies []Remedy
	Message  string
}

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
func planFinding(f Family, code string, h HoleID, r PlanRemedy, more ...PlanRemedy) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, At: HoleLocus{Hole: h}, Owner: ThisPlan{}, Remedies: rs}
}

// contractFinding is a finding owned by the detailed design of a contract.
func contractFinding(f Family, code string, at ContractLocus, owner DetailedDesign, r AmendContract, more ...AmendContract) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, At: at, Owner: owner, Remedies: rs}
}

// viewFinding is a finding owned by the architecture.
func viewFinding(f Family, code string, at ViewLocus, r AmendView, more ...AmendView) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, At: at, Owner: Architecture{}, Remedies: rs}
}

// useCaseFinding is a finding owned by the use cases.
func useCaseFinding(f Family, code string, at UseCaseLocus, r AmendUseCase, more ...AmendUseCase) Finding {
	rs := []Remedy{r}
	for _, m := range more {
		rs = append(rs, m)
	}
	return Finding{Family: f, Code: code, At: at, Owner: UseCases{}, Remedies: rs}
}

// platformFinding is a harness gap: owned by the platform, with exactly its PlatformGap remedy.
func platformFinding(f Family, code string, at Locus, r PlatformGap) Finding {
	return Finding{Family: f, Code: code, At: at, Owner: Platform(r), Remedies: []Remedy{r}}
}

// WithMessage is f with its human message set.
func (f Finding) WithMessage(m string) Finding {
	f.Message = m
	return f
}

// ToMethodcheck renders f as a methodcheck finding: RuleID is the family (waivers key on it), the code
// leads the message, and the severity is Error except for STALE-EXTRA (Warning).
func (f Finding) ToMethodcheck() methodcheck.Finding {
	sev := methodcheck.SeverityError
	if f.Code == CodeStaleExtra {
		sev = methodcheck.SeverityWarning
	}
	return methodcheck.Finding{
		RuleID:   methodcheck.RuleID(f.Family),
		Severity: sev,
		Message:  f.Code + ": " + f.Message,
		Location: f.location(),
	}
}

// location is the methodcheck location of f.At.
func (f Finding) location() *methodcheck.Location {
	switch at := f.At.(type) {
	case HoleLocus:
		return &methodcheck.Location{Section: "hole " + string(at.Hole)}
	case ContractLocus:
		return &methodcheck.Location{Section: fmt.Sprintf("contract %s op %s", at.Contract, at.Op)}
	case ViewLocus:
		return &methodcheck.Location{Section: fmt.Sprintf("view %s node %s", at.UseCase, at.Node), UseCase: at.UseCase}
	case UseCaseLocus:
		return &methodcheck.Location{Section: fmt.Sprintf("use case %s node %s", at.UseCase, at.Node), UseCase: at.UseCase}
	}
	return nil
}

package testplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/methodcheck"
)

// ---- a plan's claim that a finding it owns has no honest fill (RUN-050 F3) ----
//
// DISC/separate and DISC/kill are the plan's to clear: the design gates (DISC-E) admitted the contract, so
// some honest fill is supposed to meet every obligation (gate 1, ∃ ⇒ ∀; the witness answers one way per
// branch of a decision that reads a step, separateVariants). When an agent believes none can,
// its only moves used to be a contorted fill (forbidden) or failing the attempt. ClaimNoHonestFill is the
// route out that cannot be used to dodge an honest obligation: the platform re-runs its own branch-honest
// witness of the contract and
//
//   - refuses the claim when the witness meets the finding: an honest fill exists, and the verdict hands
//     the agent the witness's fills of the finding's scenarios as the counter-example to adopt;
//   - refuses it when the design gates name findings of the contract (Unsatisfiable): those are the
//     blockers to report (reportPlanBlocker's ordinary route), not the plan's finding;
//   - admits it only when the design gates admit the contract and no witness meets the finding: then the
//     gates are wrong (a ∃ ⇒ ∀ failure, as RUN-050's was), which is the platform's to fix. The verdict
//     carries that as a Platform-owned DISC/no-honest-fill finding, which RouteByOwner routes as a platform
//     stop and files as a platform defect.

// CodeDiscNoHonestFill is the Platform-owned finding an admitted claim becomes.
const CodeDiscNoHonestFill = "DISC/no-honest-fill"

// HonestFillVerdict is the platform's judgement of a claim (ClaimNoHonestFill).
type HonestFillVerdict struct {
	// Admitted: no witness meets the claimed finding though the design gates admit the
	// contract. Finding is then the Platform-owned DISC/no-honest-fill to route.
	Admitted bool
	Finding  Finding
	// Reason says why the claim was refused (or admitted), for the agent.
	Reason string
	// CounterExample is, when refused because a witness meets the finding, the witness's fills of every
	// hole of the finding's scenarios (the scenario of its locus and, for DISC/separate, the pair's other
	// side): an honest fill to adopt.
	CounterExample map[HoleID]Fill
	// DesignFindings is, when refused because the design gates name findings of the contract, those
	// findings: the report's blockers.
	DesignFindings []Finding
}

// ClaimNoHonestFill judges a plan's claim that its finding code at hole has no honest fill, over p with
// plan (the fill the agent offers, as recordPhaseArtifact takes it) as the contract's plan. Only
// DISC/separate and DISC/kill can be claimed, and the finding must be one Check raises on plan (code and
// locus): a claim names the agent's own current finding.
func ClaimNoHonestFill(p methodcheck.Project, contractKey string, plan json.RawMessage, code string, hole HoleID) (HonestFillVerdict, error) {
	if code != CodeDiscSeparateFill && code != CodeDiscKill {
		return HonestFillVerdict{}, fmt.Errorf("only %s and %s can be claimed to have no honest fill, not %s", CodeDiscSeparateFill, CodeDiscKill, code)
	}
	claimed, ok := findingAt(Check(p, contractKey, plan, CheckOptions{}), code, hole)
	if !ok {
		return HonestFillVerdict{}, fmt.Errorf("the plan has no %s at %s: a claim names a finding Check raises on the plan offered", code, hole)
	}
	if gaps := Unsatisfiable(p, ContractScope{Contract: contractKey}); len(gaps) > 0 {
		return HonestFillVerdict{DesignFindings: gaps, Reason: fmt.Sprintf(
			"refused: the design gates name %d finding(s) of %s; report those (they block the plan), not the plan's %s", len(gaps), contractKey, code)}, nil
	}
	w, werr := claimWitness(p, contractKey)
	var unsat ErrUnsatisfiable
	if errors.As(werr, &unsat) {
		return HonestFillVerdict{DesignFindings: unsat.Findings, Reason: "refused: the design gates refuse the contract at another scope; report those findings"}, nil
	}
	why := "no witness of the contract exists"
	if werr != nil {
		why += ": " + werr.Error()
	} else {
		met, err := witnessMeets(p, contractKey, w, code, hole)
		if err != nil || met {
			return HonestFillVerdict{CounterExample: scenarioFills(w, claimedScenarios(p, contractKey, claimed)), Reason: fmt.Sprintf(
				"refused: the platform's witness meets %s at %s; its fills of the scenarios involved are the counter-example (adopt them, or show where they contradict the scenario's path)", code, hole)}, err
		}
		why = "the platform's own witness cannot meet it either"
	}
	return HonestFillVerdict{Admitted: true, Reason: "admitted: " + why, Finding: platformFinding(DISC, CodeDiscNoHonestFill, HoleLocus{Hole: hole}, fmt.Sprintf(
		"the design gates admit %s, yet no honest fill meets the plan's %s at %s (%s): the obligation is the platform's defect (∃ ⇒ ∀), not the plan's",
		contractKey, code, hole, why), PlatformGap{Capability: "an honest fill of " + code + " at " + string(hole)})}, nil
}

// witnessMeets: Check raises no finding code at hole on the witness w.
func witnessMeets(p methodcheck.Project, contractKey string, w TestPlanRecord, code string, hole HoleID) (bool, error) {
	raw, err := w.MarshalJSON()
	if err != nil {
		return false, err
	}
	_, still := findingAt(Check(p, contractKey, raw, CheckOptions{}), code, hole)
	return !still, nil
}

// claimWitness is the witness a claim is judged by: Witness (a variable only so a test can stand in a
// platform defect, the gate failure an admitted claim reports, which no fixed design reproduces).
var claimWitness = Witness

// findingAt is the finding of fs with code at hole.
func findingAt(fs []Finding, code string, hole HoleID) (Finding, bool) {
	i := slices.IndexFunc(fs, func(f Finding) bool {
		h, ok := f.At().(HoleLocus)
		return f.Code == code && ok && h.Hole == hole
	})
	if i < 0 {
		return Finding{}, false
	}
	return fs[i], true
}

// claimedScenarios is the scenarios a finding's locus and remedies name (the first segment of each hole),
// and, for DISC/separate, the other side of every Separate pair of the locus's scenario.
func claimedScenarios(p methodcheck.Project, contractKey string, f Finding) []string {
	out := findingScenarios(f)
	if f.Code != CodeDiscSeparateFill || len(out) == 0 {
		return out
	}
	obs, err := Obligations(p, contractKey)
	if err != nil {
		return out
	}
	for _, scn := range separatePartners(obs, out[0]) {
		if !slices.Contains(out, scn) {
			out = append(out, scn)
		}
	}
	return out
}

// separatePartners is the scenarios of every Separate pair scn is a side of (scn included).
func separatePartners(obs []Obligation, scn string) []string {
	var out []string
	for _, o := range obs {
		if sp, ok := o.(Separate); ok && (sp.A == scn || sp.B == scn) {
			out = append(out, sp.A, sp.B)
		}
	}
	return out
}

// findingScenarios is the scenarios f's locus and its plan remedies' holes name, locus first.
func findingScenarios(f Finding) []string {
	var holes []HoleID
	if h, ok := f.At().(HoleLocus); ok {
		holes = append(holes, h.Hole)
	}
	for _, r := range f.Remedies() {
		switch r := r.(type) {
		case FillHole:
			holes = append(holes, r.Hole)
		case PickOption:
			holes = append(holes, r.Hole)
		case AmendContract, AmendView, AmendUseCase, PlatformGap:
		}
	}
	var out []string
	for _, h := range holes {
		if scn, _, _ := strings.Cut(string(h), "/"); !slices.Contains(out, scn) {
			out = append(out, scn)
		}
	}
	return out
}

// scenarioFills is the fills of r's holes in scenarios scns.
func scenarioFills(r TestPlanRecord, scns []string) map[HoleID]Fill {
	out := map[HoleID]Fill{}
	for h, f := range r.Holes {
		scn, _, _ := strings.Cut(string(h), "/")
		if slices.Contains(scns, scn) {
			out[h] = f
		}
	}
	return out
}

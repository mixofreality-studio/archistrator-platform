package testplan

// TestPlanRecord is the stored plan, .phaseArtifacts.testPlan[<contractKey>] (SPEC §5.9): the engineer's
// fill of the contract's plan form. It replaces methodcheck's TestPlanRecord and its bindings; the strict
// decode is Task 6.1's.
type TestPlanRecord struct {
	Contract string `json:"contract"`
	// FormDigest is the Digest of the form the fill answers (PlanForm.Digest).
	FormDigest string `json:"formDigest"`
	// Principals are keyed by exactly the form's RunAs actors.
	Principals map[string]Principal    `json:"principals"`
	Subjects   map[string]ExtraSubject `json:"subjects"`
	Holes      map[HoleID]Fill         `json:"holes"`
	AuthoredAt string                  `json:"authoredAt,omitempty"`
}

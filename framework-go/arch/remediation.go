package arch

import (
	"strings"
	"testing"
)

// remediation.go is the fix line of every arch rule. A violation tells an AI agent what is wrong; the
// fix line under it tells the agent what to change and where, in one imperative sentence. Each rule
// listed by RuleIDs has one: TestEveryArchRuleHasRemediation fails for a rule with no entry here, and
// TestArchRemediationsHaveNoOrphans for an entry no rule carries.

// The layering, allowlist, surface and module rule ids. Unlike the file-layout rules they are
// reported by Check, CheckGeneratedSurface and CheckModuleFile, and render as
// `pkg: RULE subject: detail`.
const (
	ruleLayerUnclassified = "ARCH-LAYER-UNCLASSIFIED"
	ruleTemporalLayer     = "ARCH-TEMPORAL-LAYER"
	ruleUpwardImport      = "ARCH-UPWARD-IMPORT" //nolint:gosec // a rule id, not a credential
	ruleSidewaysImport    = "ARCH-SIDEWAYS-IMPORT"
	ruleIfaceMissing      = "ARCH-IFACE-MISSING"
	ruleIfaceErrorResult  = "ARCH-IFACE-ERROR-RESULT"
	ruleDisallowedDep     = "ARCH-DISALLOWED-DEP"
	ruleSurfaceUnexported = "ARCH-SURFACE-UNEXPORTED"
	ruleModuleFile        = "ARCH-MODULE-FILE"
)

var remediations = map[string]string{
	ruleHandActivityRegistration:   "Delete the hand-written activity registration and let the generated registration (the *.gen.go file) register the activity; agents never register activities by hand.",
	ruleWorkflowInImplFile:         "Move the workflow function out of the implementation file into its own workflow file named after the workflow in the Manager package; the implementation file holds no workflow code.",
	ruleFileNotAllowed:             "Delete this hand-written file or move its code into the package's one implementation file (or its generated files); only the layer's allowed file names may exist in the package.",
	ruleWorkflowFuncOutsideManager: "Move the workflow function into a Manager package; workflows live only in the Manager layer, so call the Manager from this package instead of defining a workflow here.",
	ruleWorkflowFileMultipleFuncs:  "Split the workflow file so it holds exactly one workflow entry function, moving each other workflow into its own file named after it.",
	ruleWorkflowFileName:           "Rename the workflow file to the name the violation wants (the entry function's name in snake case), so the file names the workflow it holds.",
	ruleScenarioTestsOnly:          "Delete the extra test file and keep only the generated scenarios test file and the generated null-subject test; scenario tests are generated, never hand-written.",
	ruleTestPackageNotExternal:     "Declare the generated test file in the external test package (the package name with the _test suffix) so it exercises only the component's public contract.",
	ruleTestCompose:                "Delete the hand-written test composition (the hooks file or in-file fake) and let the generated scenariocompose package build the subject under test; re-run generation if it is missing.",
	ruleScenarioComposeTestOnly:    "Remove the production import of the generated scenariocompose package; only test files may import it, so move the code that needs it into a test or compose the subject through the real constructors.",
	ruleNoExportedHandIface:        "Delete the exported hand-written interface and use the package's generated contract interface instead; do not redeclare a contract the generator already owns.",
	ruleNoForeignContractRedecl:    "Delete the interface that duplicates another package's generated contract and import that contract from its owning package instead of redeclaring it.",
	ruleLayerUnclassified:          "Move this package under the layer root that owns it (a Client, Manager, Engine, ResourceAccess, Resource or Utility directory); shared typed models belong to their fronting ResourceAccess, so do not create an out-of-band package.",
	ruleTemporalLayer:              "Remove the Temporal import from this package and move the workflow or activity code into the one layer the detail names as allowed to import Temporal (or ask for a design amendment to list this package in TemporalExemptPackages).",
	ruleUpwardImport:               "Remove the import of the higher-layer package; calls flow downward only, so invert the dependency by having the higher layer pass in what this package needs, or publish a queued event from a Manager.",
	ruleSidewaysImport:             "Remove the import of the same-layer sibling and move the interaction into the Manager that orchestrates both; Method components never call peers in their own layer.",
	ruleIfaceMissing:               "Export an interface in this package whose name matches the layer's naming suffix and that declares the component's contract; the layer's generated contract interface normally provides it, so re-run generation if it is missing.",
	ruleIfaceErrorResult:           "Change the interface method so its last result is error; every operation of this layer returns an error, so update the contract and re-run generation rather than editing the generated port by hand.",
	ruleDisallowedDep:              "Remove the import of this third-party package and use the framework or a sanctioned dependency instead; if it is truly required, ask for a design amendment, because only the platform operator can add it to the allowlist.",
	ruleSurfaceUnexported:          "Unexport the symbol if it is not part of the contract; if callers need it, change the contract in the design and regenerate, and never hand-edit generated code to expose it.",
	ruleModuleFile:                 "Delete the toolchain line and every local-path replace directive from go.mod; the module builds with the job's toolchain and resolves dependencies from released versions.",
	ruleNoNolint:                   "Delete the //nolint comment and fix the code the linter flagged; hand-written code may not suppress a linter, so change the code until the lint passes.",
	ruleNoBuildConstraint:          "Delete the //go:build or // +build line, or rename a file whose name ends in a GOOS or GOARCH suffix, so the file always compiles; a build-constrained file drops out of the build and out of every gate, so put the behavior in unconditional code.",
	ruleNoTestDetect:               "Remove the code that detects it is under test (the testing import, testing.Testing, a test flag lookup or an os.Args[0] test check) and make the code behave the same in production and in tests.",
	ruleNoEnvBranchOnCI:            "Remove the branch on the CI environment variable and take the setting from the component's configuration instead; a Manager, Engine or ResourceAccess must behave the same in CI and in production.",
}

// Remediation is the fix line of the arch rule, or "" for a rule no violation carries.
func Remediation(rule string) string { return remediations[rule] }

// formatViolation renders v as `pkg: RULE subject: detail`, then its fix on the next line:
//
//	example.com/m/internal/engine/x: file-not-allowed f.go: detail
//	  → fix: <text>
//
// A violation with no subject renders `pkg: RULE: detail`.
func formatViolation(v fileLayoutViolation) string {
	return formatFields(v.Pkg, v.File, v.Rule, v.Detail)
}

// formatFields is formatViolation over the four fields a violation of any gate carries.
func formatFields(pkg, subject, rule, detail string) string {
	var b strings.Builder
	b.WriteString(pkg + ": " + rule)
	if subject != "" {
		b.WriteString(" " + subject)
	}
	b.WriteString(": " + detail)
	if fix := Remediation(rule); fix != "" {
		b.WriteString("\n  → fix: " + fix)
	}
	return b.String()
}

// reportViolation routes v to the test as an error: every arch gate reports through it, so every
// violation carries its rule id and its fix line.
func reportViolation(t *testing.T, v fileLayoutViolation) {
	t.Helper()
	t.Errorf("%s", formatViolation(v))
}

// reportFields is reportViolation for a gate whose violation type is its own (contractDupViolation).
func reportFields(t *testing.T, pkg, subject, rule, detail string) {
	t.Helper()
	t.Errorf("%s", formatFields(pkg, subject, rule, detail))
}

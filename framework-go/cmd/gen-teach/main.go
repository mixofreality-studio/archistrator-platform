// Command gen-teach regenerates the test engineer's teaching from the testplan package's source
// (test-plan redesign SPEC §12.6, gate 6): testplan/teach.gen.go, the maps PlanForm.Teach reads, and the
// hole table of the testing skill between its teach markers. Each line is the first sentence of a
// variant's Go doc comment, so a variant is taught by documenting it.
//
// Run from the framework-go module root:
//
//	go run ./cmd/gen-teach
//
// testplan's gate 6 (TestGate6_EveryVariantTaught, TestGate6_SkillTableMatches) fails when either output
// differs from what this writes.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mixofreality-studio/archistrator-platform/framework-go/internal/teachgen"
)

func main() {
	dir := flag.String("dir", "testplan", "the testplan package directory")
	skill := flag.String("skill", filepath.Join("..", "method-assets", "assets", "claude", "skills", "the-method-testing", "SKILL.md"), "the testing skill whose hole table to rewrite")
	flag.Parse()
	if err := run(*dir, *skill); err != nil {
		fmt.Fprintln(os.Stderr, "gen-teach:", err)
		os.Exit(1)
	}
}

func run(dir, skill string) error {
	gen, err := teachgen.Generate(dir)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, teachgen.GoFile), gen.Go, 0o600); err != nil {
		return err
	}
	doc, err := os.ReadFile(skill) //nolint:gosec // skill is the operator's own command-line argument
	if err != nil {
		return err
	}
	spliced, err := teachgen.Splice(doc, gen.Table)
	if err != nil {
		return fmt.Errorf("%s: %w", skill, err)
	}
	return os.WriteFile(skill, spliced, 0o600) //nolint:gosec // skill is the operator's own command-line argument
}
